package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/peasant-labs/schema"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
	"github.com/peasant-labs/village/backend/internal/digest"
	"github.com/peasant-labs/village/backend/internal/storage"
)

const (
	// deleteLockRounds bounds how often one deletion starts over because a
	// subagent was published while it took its locks.
	deleteLockRounds = 5
	// deleteCleanupWorkers is how many transcripts' objects are removed at once.
	deleteCleanupWorkers = 8
	// deleteCleanupTimeout bounds the object removal that follows a commit. It
	// runs detached: the rows are gone, so a client that hangs up must not
	// leave their content behind.
	deleteCleanupTimeout = time.Minute
)

// errSubagentsNotLocked rolls a deletion back when it finds a subagent whose
// publish lock it does not hold.
var errSubagentsNotLocked = errors.New("a subagent was published while the deletion took its locks")

// transcriptRemoval is one row of a deletion: what was read under its row lock,
// which is only evidence, and what the DELETE returned, which names the objects.
type transcriptRemoval struct {
	id           pgtype.UUID
	readBlob     storage.BlobDescriptor
	readMetadata *storage.MetadataObject
	deleted      sqlc.DeleteTranscriptReturningDescriptorRow
}

// transcriptDeletion is how one attempt under the publish locks ended.
type transcriptDeletion struct {
	// notLocked names the subagents to lock before trying again. Nothing was
	// deleted when it is set.
	notLocked []string
	// removed holds every transcript whose row is gone, also when removing its
	// objects failed afterwards.
	removed []pgtype.UUID
	// affected holds the pull request attachments that carried one of them.
	affected []sqlc.PullRequestAttachment
	// status and message are the refusal; status is 0 when all went well.
	status  int
	message string
}

func deletionRefused(status int, message string) transcriptDeletion {
	return transcriptDeletion{status: status, message: message}
}

// DeleteTranscript deletes an owned transcript and every subagent transcript
// under it, at any depth, with their stored content. The rows go in one
// transaction, so a failure leaves all of them or none.
func (h *Handler) DeleteTranscript(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid transcript ID")
		return
	}

	pgID := toPgUUID(id)
	transcript, err := h.queries.GetTranscriptByID(r.Context(), pgID)
	if err != nil {
		writeError(w, http.StatusNotFound, "Transcript not found")
		return
	}

	if transcript.OwnerID != user.PgID() {
		writeError(w, http.StatusForbidden, "Not the transcript owner")
		return
	}

	if h.blobs == nil {
		writeError(w, http.StatusServiceUnavailable, "Encrypted transcript deletion is unavailable because the blob store was not composed in handler.DeleteTranscript before row removal; no database state changed; configure key custody and object storage, then restart and retry")
		return
	}

	subagents, err := h.queries.ListOwnedSubagentTranscripts(r.Context(), sqlc.ListOwnedSubagentTranscriptsParams{TranscriptID: pgID, OwnerID: user.PgID()})
	if err != nil {
		logDeletionFailure("list_subagents", id, err)
		writeError(w, http.StatusInternalServerError, "Failed to delete transcript")
		return
	}
	localIDs := []string{transcript.LocalID}
	for _, subagent := range subagents {
		localIDs = append(localIDs, subagent.LocalID)
	}

	var deletion transcriptDeletion
	for round := 1; ; round++ {
		err = h.withPublishLocksMany(r.Context(), user.PgID(), localIDs, func(conn *pgxpool.Conn) error {
			deletion = h.deleteTranscriptLocked(r.Context(), conn, user, pgID, localIDs)
			return nil
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Failed to serialize transcript deletion; restore PostgreSQL access and retry")
			return
		}
		if len(deletion.notLocked) == 0 {
			break
		}
		if round == deleteLockRounds {
			writeError(w, http.StatusInternalServerError, "Nothing was deleted because subagent transcripts are being published right now; wait until the publish is done and retry")
			return
		}
		// The locks are taken in one sorted order, so a wider set starts over.
		localIDs = append(localIDs, deletion.notLocked...)
	}

	for _, removed := range deletion.removed {
		h.purgeTranscriptContent(removed, purgeDelete)
	}
	// Bindings have cascaded away; refresh the captured attachments after the
	// publish locks are released so the refresh may acquire its own locks. The
	// rows are already gone even if post-commit object cleanup failed.
	if len(deletion.removed) > 0 && h.gh != nil && len(deletion.affected) > 0 {
		ctx, cancel := attachmentWorkContext(r.Context())
		defer cancel()
		if err := h.refreshKnownAttachments(ctx, deletion.affected); err != nil {
			log.Printf("pull request attachment refresh after transcript deletion failed: %v", err)
		}
	}
	if deletion.status != 0 {
		writeError(w, deletion.status, deletion.message)
		return
	}
	writeJSON(w, http.StatusOK, schema.VillageStatusResponse{Status: "deleted"})
}

// deleteTranscriptLocked deletes the transcript id and its subagents while the
// caller holds the publish lock of every session in localIDs. A subagent
// outside that set stops it before anything changes.
func (h *Handler) deleteTranscriptLocked(ctx context.Context, conn *pgxpool.Conn, user *AuthUser, id pgtype.UUID, localIDs []string) transcriptDeletion {
	queries := h.queries
	if conn != nil {
		queries = sqlc.New(conn)
	}
	current, err := queries.GetTranscriptByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return deletionRefused(http.StatusNotFound, "Transcript not found")
	}
	if err != nil {
		// A database failure is not proof the transcript is gone. Nothing
		// was changed, so the owner can retry.
		logDeletionFailure("locked_reread", uuidFromPg(id), err)
		return deletionRefused(http.StatusInternalServerError, "Failed to delete transcript")
	}
	if current.OwnerID != user.PgID() {
		return deletionRefused(http.StatusForbidden, "Not the transcript owner")
	}

	// The locked read supplies reconciliation evidence when the outcome
	// cannot be proved. A known commit deletes the descriptors returned by
	// the DELETE, never a stale pre-lock read.
	root, err := removalOf(current)
	if err != nil {
		return deletionRefused(http.StatusInternalServerError, err.Error())
	}
	root.id = id

	var removals []transcriptRemoval
	var affected []sqlc.PullRequestAttachment
	var notLocked []string
	result := h.inEncryptedTxAsOnConn(ctx, conn, user.PgID(), func(q Querier) error {
		// From here to the commit nobody can publish a session of this owner,
		// so the subagents listed below are all there are.
		if err := q.LockOwnerPublishes(ctx, user.PgID()); err != nil {
			return err
		}
		// An account cascade does not take the publish lock. Hold the rows
		// while collecting dependent state and deleting them, or observe that
		// the account deletion won before making any changes.
		if _, err := lockOwnedTranscript(ctx, q, user.PgID(), id); err != nil {
			return err
		}
		subagents, err := q.ListOwnedSubagentTranscripts(ctx, sqlc.ListOwnedSubagentTranscriptsParams{TranscriptID: id, OwnerID: user.PgID()})
		if err != nil {
			return err
		}
		for _, subagent := range subagents {
			if !slices.Contains(localIDs, subagent.LocalID) {
				notLocked = append(notLocked, subagent.LocalID)
			}
		}
		if len(notLocked) > 0 {
			return errSubagentsNotLocked
		}
		removals = []transcriptRemoval{root}
		ids := []pgtype.UUID{id}
		for _, subagent := range subagents {
			row, err := lockOwnedTranscript(ctx, q, user.PgID(), subagent.ID)
			if err != nil {
				return err
			}
			removal, err := removalOf(row)
			if err != nil {
				return err
			}
			removals = append(removals, removal)
			ids = append(ids, subagent.ID)
		}

		affected, err = pruneAttachmentDigests(ctx, q, user.PgID(), ids)
		if err != nil {
			return err
		}
		for i := range removals {
			// An open flag outlives the row as a content-free record, so a later
			// publish of the same session starts out flagged.
			if err := q.RecordIntegrityTombstone(ctx, removals[i].id); err != nil {
				return err
			}
			if removals[i].deleted, err = q.DeleteTranscriptReturningDescriptor(ctx, removals[i].id); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(result.Err, errSubagentsNotLocked) {
		return transcriptDeletion{notLocked: notLocked}
	}
	decision := cleanupDecision("delete", result.Completion, result.Err == nil)
	if !decision.DeleteTarget {
		if decision.Reconcile {
			for _, removal := range removals {
				removal.emitReconciliation("delete", result.Completion)
			}
		}
		if errors.Is(result.Err, errGenerationGone) {
			return deletionRefused(http.StatusNotFound, "Transcript not found")
		}
		if !decision.Reconcile {
			logDeletionFailure("transaction", uuidFromPg(id), result.Err)
		}
		return deletionRefused(http.StatusInternalServerError, "Failed to delete transcript")
	}

	// The row transaction has committed. The advisory locks are still held, so
	// another writer cannot recreate an object during its deletion.
	deletion := transcriptDeletion{affected: affected}
	for _, removal := range removals {
		deletion.removed = append(deletion.removed, removal.id)
	}
	if err := h.deleteRemovedObjects(ctx, removals, result.Completion); err != nil {
		deletion.status, deletion.message = http.StatusInternalServerError, err.Error()
	}
	return deletion
}

// lockOwnedTranscript takes the row lock of a transcript the owner still holds.
func lockOwnedTranscript(ctx context.Context, q Querier, owner, id pgtype.UUID) (sqlc.Transcript, error) {
	row, err := q.GetTranscriptByIDForUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, errGenerationGone
	}
	if err != nil {
		return row, err
	}
	if row.OwnerID != owner {
		return row, errGenerationGone
	}
	return row, nil
}

func removalOf(row sqlc.Transcript) (transcriptRemoval, error) {
	blob, err := descriptorFromTranscript(row)
	if err != nil {
		return transcriptRemoval{}, err
	}
	metadata, err := metadataObjectFromTranscript(row)
	if err != nil {
		return transcriptRemoval{}, err
	}
	return transcriptRemoval{id: row.ID, readBlob: blob, readMetadata: metadata}, nil
}

func (r transcriptRemoval) emitReconciliation(operation string, completion TransactionCompletion) {
	emitBlobReconciliation(operation, r.id, r.readBlob, completion)
	emitMetadataReconciliation(operation, r.id, r.readMetadata, completion)
}

// pruneAttachmentDigests takes the prompts of the transcripts ids out of every
// stored pull request digest, and returns the attachments that carried them.
func pruneAttachmentDigests(ctx context.Context, q Querier, owner pgtype.UUID, ids []pgtype.UUID) ([]sqlc.PullRequestAttachment, error) {
	affected, err := q.ListAttachmentsContainingTranscripts(ctx, sqlc.ListAttachmentsContainingTranscriptsParams{OwnerID: owner, TranscriptIds: ids})
	if err != nil {
		return nil, err
	}
	gone := make(map[schema.TranscriptID]bool, len(ids))
	for _, id := range ids {
		gone[schema.TranscriptID(uuidFromPg(id).String())] = true
	}
	for _, attachment := range affected {
		if len(attachment.Digest) == 0 {
			continue
		}
		var stored schema.PromptDigest
		if err := json.Unmarshal(attachment.Digest, &stored); err != nil {
			return nil, err
		}
		pruned, err := digest.Restrict(stored, func(itemID schema.TranscriptID) bool { return !gone[itemID] })
		if err != nil {
			return nil, err
		}
		encoded, err := encodeDigest(pruned)
		if err != nil {
			return nil, err
		}
		if err := q.SetPullRequestAttachmentArtifacts(ctx, sqlc.SetPullRequestAttachmentArtifactsParams{ID: attachment.ID, HeadSha: attachment.HeadSha, CommentID: attachment.CommentID, CheckRunID: attachment.CheckRunID, Digest: encoded}); err != nil {
			return nil, err
		}
	}
	return affected, nil
}

// deleteRemovedObjects deletes the stored content of every removed row. One
// failure does not spare the others; each leaves its own reconciliation
// evidence, and the first in removal order is returned.
func (h *Handler) deleteRemovedObjects(ctx context.Context, removals []transcriptRemoval, completion TransactionCompletion) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), deleteCleanupTimeout)
	defer cancel()
	failures := make([]error, len(removals))
	slots := make(chan struct{}, deleteCleanupWorkers)
	var working sync.WaitGroup
	for i, removal := range removals {
		slots <- struct{}{}
		working.Add(1)
		go func() {
			defer func() { <-slots; working.Done() }()
			failures[i] = h.deleteRemovedObject(ctx, removal, completion)
		}()
	}
	working.Wait()
	for _, err := range failures {
		if err != nil {
			return err
		}
	}
	return nil
}

func (h *Handler) deleteRemovedObject(ctx context.Context, removal transcriptRemoval, completion TransactionCompletion) error {
	row := removal.deleted
	blob, blobErr := descriptorFromColumns(row.BlobKey, row.WrappedDataKey, row.EncryptionAlgorithm, row.KeyVersion)
	metadata, metadataErr := metadataObjectFromColumns(row.PublishMetadataKey, row.PublishMetadataHash, row.PublishMetadataSize)
	if err := errors.Join(blobErr, metadataErr); err != nil {
		removal.emitReconciliation(string(cleanupDeleteTarget), completion)
		return err
	}
	_, err := h.deleteGenerationForCleanup(ctx, cleanupDeleteTarget, removal.id, blob, metadata, completion)
	return err
}

func logDeletionFailure(stage string, id uuid.UUID, err error) {
	slog.Error("transcript deletion failed before anything was deleted",
		"operation", "delete", "stage", stage, "transcript_id", id,
		"consequence", "nothing was deleted", "remediation", "retry after PostgreSQL recovers", "error", fmt.Errorf("handler.DeleteTranscript: %w", err))
}

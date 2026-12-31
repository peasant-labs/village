package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/peasant-labs/schema"
	schemaRoute "github.com/peasant-labs/schema/route"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
	"github.com/peasant-labs/village/backend/internal/storage"
)

// A publish can arrive in parts, so a dropped connection costs one part. The
// parts are transport only: they live in their own tables and objects, no read
// that serves transcripts looks at them, and completing an upload runs the same
// publish as one whole request (publishDocuments). Nothing is a transcript
// before that.

// transcriptUploadLimits are the bounds of a publish sent in parts. Production
// uses defaultTranscriptUploadLimits; a test sets its own to stay small.
type transcriptUploadLimits struct {
	// partBytes is the part size a new upload gets. The size is stored on the
	// upload, so changing it here never changes an upload already open.
	partBytes int64
	// openUploads and openBytes bound what one account can hold in storage
	// without publishing it.
	openUploads int64
	openBytes   int64
	// lifetime is how long an upload stays open after it starts.
	lifetime time.Duration
	// writeHold is how long a part may be on its way to storage before the
	// sweep treats the request that sent it as gone.
	writeHold time.Duration
	// responseWindow is the time an answer has after the last part was read.
	responseWindow time.Duration
	// publishWait is how long a complete waits for its turn.
	publishWait time.Duration
}

var defaultTranscriptUploadLimits = transcriptUploadLimits{
	partBytes:      8 << 20,
	openUploads:    16,
	openBytes:      1 << 30,
	lifetime:       24 * time.Hour,
	writeHold:      time.Hour,
	responseWindow: PublishResponseWriteTimeout,
	publishWait:    10 * time.Second,
}

// transcriptUploadCleanupTimeout bounds the removal of parts that no longer
// count. It runs detached from the request, because a client that hangs up is
// one of the reasons to remove a part.
const transcriptUploadCleanupTimeout = 30 * time.Second

func (h *Handler) transcriptUploadLimits() transcriptUploadLimits {
	if h.uploadLimits != nil {
		return *h.uploadLimits
	}
	return defaultTranscriptUploadLimits
}

func pgInterval(d time.Duration) pgtype.Interval {
	return pgtype.Interval{Microseconds: d.Microseconds(), Valid: true}
}

// RegisterTranscriptUploadRoutes mounts the routes of a publish sent in parts.
// A part body gets the publish progress deadline, not the whole-request one.
func (h *Handler) RegisterTranscriptUploadRoutes(r chi.Router) {
	r.With(h.AuthRequired).Post(MountPattern(schemaRoute.VillageStartTranscriptUpload), h.StartTranscriptUpload)
	r.With(h.AuthRequired).Put(MountPattern(schemaRoute.VillagePutTranscriptUploadPart), publishBodyReadDeadline(http.HandlerFunc(h.PutTranscriptUploadPart)).ServeHTTP)
	r.With(h.AuthRequired).Post(MountPattern(schemaRoute.VillageCompleteTranscriptUpload), h.CompleteTranscriptUpload)
	r.With(h.AuthRequired).Delete(MountPattern(schemaRoute.VillageCancelTranscriptUpload), h.CancelTranscriptUpload)
}

const (
	uploadNotFoundMessage = "No open upload has this id. It may have expired, been cancelled or been published. Start a new upload"
	uploadStoreMessage    = "Village could not reach its storage, so nothing changed. Try again"
)

// errUploadLimit is a start refused because the account holds too much already.
var errUploadLimit = errors.New("too many open transcript uploads")

// StartTranscriptUpload opens an upload for the two documents of one publish.
func (h *Handler) StartTranscriptUpload(w http.ResponseWriter, r *http.Request) {
	user := GetUser(r.Context())
	if refuseOversizedUploadDocuments(w, r) {
		return
	}
	var req schema.VillageTranscriptUploadRequest
	if !h.decodeContractBody(w, r, opStartTranscriptUpload, &req) {
		return
	}
	if err := req.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	limits := h.transcriptUploadLimits()
	var id pgtype.UUID
	err := h.inTxAs(r.Context(), user.PgID(), func(q Querier) error {
		if _, err := q.LockUploadOwner(r.Context(), user.PgID()); err != nil {
			return fmt.Errorf("lock upload owner: %w", err)
		}
		open, err := q.SumOpenTranscriptUploads(r.Context(), sqlc.SumOpenTranscriptUploadsParams{OwnerID: user.PgID(), Lifetime: pgInterval(limits.lifetime)})
		if err != nil {
			return fmt.Errorf("count open uploads: %w", err)
		}
		if open.Uploads >= limits.openUploads || open.Bytes+req.MetadataBytes+req.TranscriptBytes > limits.openBytes {
			return errUploadLimit
		}
		id, err = q.CreateTranscriptUpload(r.Context(), sqlc.CreateTranscriptUploadParams{
			OwnerID: user.PgID(), MetadataBytes: req.MetadataBytes, TranscriptBytes: req.TranscriptBytes, PartBytes: limits.partBytes,
		})
		return err
	})
	if errors.Is(err, errUploadLimit) {
		writeError(w, http.StatusTooManyRequests, fmt.Sprintf("Your account has too many unfinished uploads. Village keeps up to %d of them, %d bytes together, for %d hours each. Finish or cancel one, then try again", limits.openUploads, limits.openBytes, int64(limits.lifetime.Hours())))
		return
	}
	if err != nil {
		h.uploadStoreFailed(w, "start", err)
		return
	}
	writeJSON(w, http.StatusCreated, schema.VillageTranscriptUpload{UploadID: villageUUID(id), PartBytes: limits.partBytes})
}

// refuseOversizedUploadDocuments answers 413 for a document over the contract's
// cap. The contract states the cap as a maximum of the body, so its validator
// would answer 400, which tells a client that its request is malformed when the
// document is only too large. Any other body is put back for the validator.
func refuseOversizedUploadDocuments(w http.ResponseWriter, r *http.Request) bool {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxContractBodyBytes+1))
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(raw), r.Body), r.Body}
	if err != nil {
		return false
	}
	var sizes schema.VillageTranscriptUploadRequest
	if json.Unmarshal(raw, &sizes) != nil {
		return false
	}
	if sizes.MetadataBytes <= schema.VillagePublishDocumentMaxBytes && sizes.TranscriptBytes <= schema.VillagePublishDocumentMaxBytes {
		return false
	}
	writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("Village reads up to %d bytes for each of the two documents of a publish. Nothing was started", schema.VillagePublishDocumentMaxBytes))
	return true
}

// openTranscriptUpload reads the upload a request names. On any failure it has
// answered: an unknown upload, one that is over and one of another account get
// the same 404.
func (h *Handler) openTranscriptUpload(w http.ResponseWriter, r *http.Request, operation string) (sqlc.TranscriptUpload, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid upload ID")
		return sqlc.TranscriptUpload{}, false
	}
	upload, err := h.queries.GetOpenTranscriptUpload(r.Context(), sqlc.GetOpenTranscriptUploadParams{
		ID: toPgUUID(id), OwnerID: GetUser(r.Context()).PgID(), Lifetime: pgInterval(h.transcriptUploadLimits().lifetime),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, uploadNotFoundMessage)
		return sqlc.TranscriptUpload{}, false
	}
	if err != nil {
		h.uploadStoreFailed(w, operation, err)
		return sqlc.TranscriptUpload{}, false
	}
	return upload, true
}

// uploadStoreFailed answers 503 for a database or storage failure and logs it
// without the upload, its owner or an object key.
func (h *Handler) uploadStoreFailed(w http.ResponseWriter, operation string, err error) {
	slog.Error("transcript upload failed", "operation", "transcript_upload_"+operation, "consequence", "the client was told to try again", "error", err)
	writeError(w, http.StatusServiceUnavailable, uploadStoreMessage)
}

// transcriptUploadParts is how many parts an upload has.
func transcriptUploadParts(upload sqlc.TranscriptUpload) int64 {
	total := upload.MetadataBytes + upload.TranscriptBytes
	return (total + upload.PartBytes - 1) / upload.PartBytes
}

// transcriptUploadPartSize is the exact size of one part: partBytes, or the rest
// for the last part.
func transcriptUploadPartSize(upload sqlc.TranscriptUpload, number int64) int64 {
	return min(upload.PartBytes, upload.MetadataBytes+upload.TranscriptBytes-(number-1)*upload.PartBytes)
}

// PutTranscriptUploadPart stores one part. Sending a part again replaces it.
func (h *Handler) PutTranscriptUploadPart(w http.ResponseWriter, r *http.Request) {
	upload, ok := h.openTranscriptUpload(w, r, "part")
	if !ok {
		return
	}
	number, err := strconv.ParseInt(chi.URLParam(r, "number"), 10, 32)
	if parts := transcriptUploadParts(upload); err != nil || number < 1 || number > parts {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("This upload has parts 1 to %d. The part was not stored", parts))
		return
	}
	size := transcriptUploadPartSize(upload, number)
	body, err := io.ReadAll(io.LimitReader(r.Body, size+1))
	refreshPublishResponseWriteDeadline(w, h.transcriptUploadLimits().responseWindow)
	var stalled *publishBodyTimeoutError
	if errors.As(err, &stalled) || isPublishReadTimeout(err) {
		writeError(w, http.StatusRequestTimeout, "The part stopped arriving, so it was not stored. Send the part again")
		return
	}
	if err != nil || int64(len(body)) != size {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("Part %d has exactly %d bytes. The part was not stored", number, size))
		return
	}
	stored, err := h.storeTranscriptUploadPart(r.Context(), upload, int32(number), body)
	if err != nil {
		h.uploadStoreFailed(w, "part", err)
		return
	}
	if !stored {
		writeError(w, http.StatusNotFound, uploadNotFoundMessage)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// storeTranscriptUploadPart writes the part's row, then its encrypted object,
// then makes it the stored copy of its number. It reports false when the upload
// ended meanwhile. Whatever happens, an object it wrote is either the stored
// copy or named by a row that says it must go. Once the object is stored the
// client cannot interrupt the rest: a client that hangs up on purpose would
// otherwise leave copies its limits do not count.
func (h *Handler) storeTranscriptUploadPart(ctx context.Context, upload sqlc.TranscriptUpload, number int32, body []byte) (bool, error) {
	lifetime := pgInterval(h.transcriptUploadLimits().lifetime)
	var written storage.BlobDescriptor
	err := h.blobs.WriteRecorded(ctx, uuidFromPg(upload.ID), body, func(d storage.BlobDescriptor, identity storage.ContentIdentity) error {
		rows, err := h.queries.CreateTranscriptUploadPart(ctx, sqlc.CreateTranscriptUploadPartParams{
			ObjectKey: string(d.ObjectKey()), Number: number, WrappedDataKey: d.WrappedDEK(), EncryptionAlgorithm: string(d.Algorithm()),
			KeyVersion: int32(d.KeyVersion()), ContentHash: string(identity.Hash()), UploadID: upload.ID, OwnerID: upload.OwnerID, Lifetime: lifetime,
		})
		if err != nil {
			return fmt.Errorf("record upload part: %w", err)
		}
		if rows == 0 {
			return errUploadEnded
		}
		written = d
		return nil
	})
	if errors.Is(err, errUploadEnded) {
		return false, nil
	}
	if err != nil {
		if written.ObjectKey() != "" {
			// The row stays: a write whose answer was lost can still land after
			// this delete, and the sweep then finds the object by its row.
			h.deleteTranscriptUploadObject(ctx, written)
		}
		return false, err
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), transcriptUploadCleanupTimeout)
	defer cancel()
	var replaced []storage.BlobDescriptor
	result := h.inEncryptedTx(ctx, upload.OwnerID, func(q Querier) error {
		if _, err := q.LockOpenTranscriptUpload(ctx, sqlc.LockOpenTranscriptUploadParams{ID: upload.ID, OwnerID: upload.OwnerID, Lifetime: lifetime}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return errUploadEnded
			}
			return fmt.Errorf("lock upload: %w", err)
		}
		rows, err := q.ReplaceStoredTranscriptUploadPart(ctx, sqlc.ReplaceStoredTranscriptUploadPartParams{UploadID: upload.ID, Number: number})
		if err != nil {
			return fmt.Errorf("replace stored upload part: %w", err)
		}
		for _, row := range rows {
			d, err := descriptorFromUploadPart(row)
			if err != nil {
				return err
			}
			replaced = append(replaced, d)
		}
		marked, err := q.MarkTranscriptUploadPartStored(ctx, string(written.ObjectKey()))
		if err != nil {
			return fmt.Errorf("mark upload part stored: %w", err)
		}
		if marked == 0 {
			return errUploadEnded
		}
		return nil
	})
	if result.Err != nil {
		// After an ambiguous commit this copy may be the stored one, so it is
		// kept. The part sent again replaces it if it is, and the sweep removes it
		// if it is not.
		if result.Completion == TransactionKnownRollback {
			h.dropTranscriptUploadParts(ctx, written)
		}
		if errors.Is(result.Err, errUploadEnded) {
			return false, nil
		}
		return false, result.Err
	}
	h.dropTranscriptUploadParts(ctx, replaced...)
	return true, nil
}

// errUploadEnded is a part whose upload was published, cancelled or expired
// while the part was on its way.
var errUploadEnded = errors.New("transcript upload is over")

func descriptorFromUploadPart(row sqlc.TranscriptUploadPart) (storage.BlobDescriptor, error) {
	return descriptorFromColumns(row.ObjectKey, row.WrappedDataKey, row.EncryptionAlgorithm, row.KeyVersion)
}

// dropTranscriptUploadParts deletes objects that do not count, then their rows.
// An object that cannot be deleted keeps its row, so the sweep tries again.
func (h *Handler) dropTranscriptUploadParts(ctx context.Context, parts ...storage.BlobDescriptor) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), transcriptUploadCleanupTimeout)
	defer cancel()
	for _, d := range parts {
		if err := h.dropTranscriptUploadPart(ctx, d); err != nil {
			slog.Warn("upload part removal failed", "operation", "transcript_upload_drop_part", "consequence", "the encrypted part stays until the sweep removes it with its upload", "error", err)
		}
	}
}

// deleteTranscriptUploadObject deletes the object of a failed write and leaves its
// row to the sweep.
func (h *Handler) deleteTranscriptUploadObject(ctx context.Context, d storage.BlobDescriptor) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), transcriptUploadCleanupTimeout)
	defer cancel()
	if err := h.blobs.Delete(ctx, d); err != nil {
		slog.Warn("upload part removal failed", "operation", "transcript_upload_drop_part", "consequence", "the encrypted part stays until the sweep removes it", "error", err)
	}
}

func (h *Handler) dropTranscriptUploadPart(ctx context.Context, d storage.BlobDescriptor) error {
	if err := h.blobs.Delete(ctx, d); err != nil {
		return err
	}
	if err := h.queries.DeleteTranscriptUploadPart(ctx, string(d.ObjectKey())); err != nil {
		return fmt.Errorf("delete upload part row: %w", err)
	}
	return nil
}

// CompleteTranscriptUpload publishes an upload whose parts all arrived. The
// upload ends in the transaction that stores the transcript, so a cancel that
// was answered stops the publish, and one upload publishes once.
func (h *Handler) CompleteTranscriptUpload(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.openTranscriptUpload(w, r, "complete"); !ok {
		return
	}
	release, ok := h.takeUploadPublishTurn(r.Context(), GetUser(r.Context()).ID)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Village is publishing other large transcripts. Nothing was published and the upload stays open. Complete it again in a moment")
		return
	}
	defer release()
	// The upload may have been published or cancelled during the wait.
	upload, ok := h.openTranscriptUpload(w, r, "complete")
	if !ok {
		return
	}
	parts, err := h.queries.ListStoredTranscriptUploadParts(r.Context(), upload.ID)
	if err != nil {
		h.uploadStoreFailed(w, "complete", err)
		return
	}
	// The stored parts have distinct numbers from 1 to the number of parts, so
	// comparing the counts is enough.
	if missing := transcriptUploadParts(upload) - int64(len(parts)); missing != 0 {
		writeError(w, http.StatusPreconditionFailed, fmt.Sprintf("%d of %d parts are missing. Nothing was published and the upload stays open. Send them, then complete the upload again", missing, transcriptUploadParts(upload)))
		return
	}
	documents, err := h.readTranscriptUpload(w, r, upload, parts)
	if err != nil {
		// A cancel takes the parts away while they are read.
		if _, open := h.openTranscriptUpload(w, r, "complete"); open {
			h.uploadStoreFailed(w, "complete", err)
		}
		return
	}
	metadata, transcript := documents[:upload.MetadataBytes:upload.MetadataBytes], documents[upload.MetadataBytes:]
	ended := false
	h.publishDocuments(w, r, metadata, func() ([]byte, int64, error) { return transcript, upload.TranscriptBytes, nil }, func(ctx context.Context, q Querier) error {
		rows, err := q.EndTranscriptUpload(ctx, h.endTranscriptUploadParams(upload))
		if err != nil {
			return fmt.Errorf("end the upload with its publish: %w", err)
		}
		if rows == 0 {
			return errUploadEnded
		}
		ended = true
		return nil
	})
	if ended {
		h.nudgeUploadSweep()
	}
}

// uploadPublishSlots is how many uploads one process puts back together at a
// time. Each holds both documents in memory, up to 256 MiB, and unlike a publish
// in one request it costs the client one small call, so nothing else slows a
// client that repeats it.
const uploadPublishSlots = 4

// uploadPublishTurns hands out the slots. An account waits for its own turn
// first, so it holds one slot at most and one that repeats a large complete
// cannot keep the others out.
type uploadPublishTurns struct {
	slots    chan struct{}
	mu       sync.Mutex
	accounts map[uuid.UUID]*uploadAccountTurn
}

type uploadAccountTurn struct {
	turn chan struct{}
	// users counts the requests that hold or wait for the turn, so the entry
	// goes with the last of them.
	users int
}

func newUploadPublishTurns() *uploadPublishTurns {
	return &uploadPublishTurns{slots: make(chan struct{}, uploadPublishSlots), accounts: map[uuid.UUID]*uploadAccountTurn{}}
}

// takeUploadPublishTurn waits for a turn to publish an upload. It reports false
// when none came in time.
func (h *Handler) takeUploadPublishTurn(ctx context.Context, account uuid.UUID) (func(), bool) {
	t := h.uploadPublishes
	if t == nil {
		return func() {}, true
	}
	ctx, cancel := context.WithTimeout(ctx, h.transcriptUploadLimits().publishWait)
	defer cancel()

	t.mu.Lock()
	mine := t.accounts[account]
	if mine == nil {
		mine = &uploadAccountTurn{turn: make(chan struct{}, 1)}
		t.accounts[account] = mine
	}
	mine.users++
	t.mu.Unlock()
	leave := func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if mine.users--; mine.users == 0 {
			delete(t.accounts, account)
		}
	}

	select {
	case mine.turn <- struct{}{}:
	case <-ctx.Done():
		leave()
		return nil, false
	}
	select {
	case t.slots <- struct{}{}:
		return func() { <-t.slots; <-mine.turn; leave() }, true
	case <-ctx.Done():
		<-mine.turn
		leave()
		return nil, false
	}
}

// readTranscriptUpload puts the parts back together. Each part is authenticated
// against the size and hash recorded when it arrived.
func (h *Handler) readTranscriptUpload(w http.ResponseWriter, r *http.Request, upload sqlc.TranscriptUpload, parts []sqlc.TranscriptUploadPart) ([]byte, error) {
	window := h.transcriptUploadLimits().responseWindow
	documents := make([]byte, 0, upload.MetadataBytes+upload.TranscriptBytes)
	for _, part := range parts {
		// Reading a large upload back takes longer than one response window, and
		// the server ends a request whose read or write deadline passes. Each
		// part read is progress, so each one starts the window again.
		holdRequestOpen(w, window)
		d, err := descriptorFromUploadPart(part)
		if err != nil {
			return nil, err
		}
		identity, err := storage.NewContentIdentity(part.ContentHash, transcriptUploadPartSize(upload, int64(part.Number)))
		if err != nil {
			return nil, err
		}
		body, _, err := h.blobs.Read(r.Context(), uuidFromPg(upload.ID), d, storage.NewKnownContentIdentity(identity))
		if err != nil {
			return nil, err
		}
		documents = append(documents, body...)
	}
	holdRequestOpen(w, window)
	return documents, nil
}

// holdRequestOpen moves both connection deadlines to a new window. The router
// gives every request a read deadline, and it counts here although a complete
// has no body: when it passes, the server cancels the request.
func holdRequestOpen(w http.ResponseWriter, window time.Duration) {
	refreshPublishResponseWriteDeadline(w, window)
	if err := http.NewResponseController(w).SetReadDeadline(time.Now().Add(window)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		slog.Warn("request read deadline update failed", "operation", "transcript_upload_complete", "consequence", "a long publish may be cut off", "error", err)
	}
}

// CancelTranscriptUpload drops an unfinished upload and its parts.
func (h *Handler) CancelTranscriptUpload(w http.ResponseWriter, r *http.Request) {
	upload, ok := h.openTranscriptUpload(w, r, "cancel")
	if !ok {
		return
	}
	ended, err := h.endTranscriptUpload(r.Context(), upload)
	if err != nil {
		h.uploadStoreFailed(w, "cancel", err)
		return
	}
	if !ended {
		writeError(w, http.StatusNotFound, uploadNotFoundMessage)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), transcriptUploadCleanupTimeout)
	defer cancel()
	holdRequestOpen(w, 2*transcriptUploadCleanupTimeout)
	if err := h.removeTranscriptUpload(ctx, upload.ID); err != nil {
		slog.Warn("cancelled upload could not be removed", "operation", "transcript_upload_cancel", "consequence", "its encrypted parts stay until the sweep removes them", "error", err)
		h.nudgeUploadSweep()
		writeError(w, http.StatusServiceUnavailable, "The upload is cancelled and nothing was published, but some of its encrypted parts could not be deleted yet. Village keeps trying")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// endTranscriptUpload takes the upload away from its owner, so no request can
// reach it again. It is detached from the request, because a client that cancels
// may hang up without waiting for the answer.
func (h *Handler) endTranscriptUpload(ctx context.Context, upload sqlc.TranscriptUpload) (bool, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), transcriptUploadCleanupTimeout)
	defer cancel()
	rows, err := h.queries.EndTranscriptUpload(ctx, h.endTranscriptUploadParams(upload))
	return rows > 0, err
}

func (h *Handler) endTranscriptUploadParams(upload sqlc.TranscriptUpload) sqlc.EndTranscriptUploadParams {
	return sqlc.EndTranscriptUploadParams{ID: upload.ID, OwnerID: upload.OwnerID, Lifetime: pgInterval(h.transcriptUploadLimits().lifetime)}
}

// removeTranscriptUpload deletes the objects of an upload that is over, then its
// rows. A part still on its way to storage stays for the request that sends it.
func (h *Handler) removeTranscriptUpload(ctx context.Context, id pgtype.UUID) error {
	parts, err := h.queries.ListRemovableTranscriptUploadParts(ctx, sqlc.ListRemovableTranscriptUploadPartsParams{UploadID: id, WriteHold: pgInterval(h.transcriptUploadLimits().writeHold)})
	if err != nil {
		return fmt.Errorf("list upload parts: %w", err)
	}
	var failures []error
	for _, part := range parts {
		d, err := descriptorFromUploadPart(part)
		if err == nil {
			err = h.dropTranscriptUploadPart(ctx, d)
		}
		if err != nil {
			failures = append(failures, err)
		}
	}
	if len(failures) > 0 {
		return errors.Join(failures...)
	}
	if err := h.queries.DeleteEmptyTranscriptUpload(ctx, id); err != nil {
		return fmt.Errorf("delete upload: %w", err)
	}
	return nil
}

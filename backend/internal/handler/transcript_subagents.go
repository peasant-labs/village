package handler

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

// Subagents follow the transcript that started them when their owner deletes
// it, takes it out of a collective or makes it private. The set is always
// ListOwnedSubagentTranscripts: every depth, one owner.

// subagentLockRounds bounds how often one change starts over because a subagent
// was published while it took its locks.
const subagentLockRounds = 5

var (
	// errSubagentsNotLocked rolls a change back when it finds a subagent whose
	// publish lock it does not hold.
	errSubagentsNotLocked = errors.New("a subagent was published while the change took its locks")
	// errSubagentsKeepAppearing is the end of subagentLockRounds. Nothing changed.
	errSubagentsKeepAppearing = errors.New("subagents were published in every round of locks; nothing changed")
)

// withWideningPublishLocks runs attempt while it holds the publish lock of every
// session in localIDs. The locks are taken in one sorted order, so when attempt
// names sessions it found without their lock, it runs again with a wider set.
func (h *Handler) withWideningPublishLocks(ctx context.Context, owner pgtype.UUID, localIDs []string, attempt func(conn *pgxpool.Conn, localIDs []string) (notLocked []string, err error)) error {
	for range subagentLockRounds {
		var notLocked []string
		if err := h.withPublishLocksMany(ctx, owner, localIDs, func(conn *pgxpool.Conn) error {
			var err error
			notLocked, err = attempt(conn, localIDs)
			return err
		}); err != nil {
			return err
		}
		if len(notLocked) == 0 {
			return nil
		}
		localIDs = append(localIDs, notLocked...)
	}
	return errSubagentsKeepAppearing
}

// lockTranscriptAndListSubagents locks the owner's transcript id and lists its
// subagents. From here to the commit nobody can publish a session of this
// owner, so the list is complete. It fails with errSubagentsNotLocked, and names
// the sessions, when one of them is outside localIDs.
func lockTranscriptAndListSubagents(ctx context.Context, q Querier, owner, id pgtype.UUID, localIDs []string) (subagents []sqlc.ListOwnedSubagentTranscriptsRow, notLocked []string, err error) {
	if err := q.LockOwnerPublishes(ctx, owner); err != nil {
		return nil, nil, err
	}
	if _, err := lockOwnedTranscript(ctx, q, owner, id); err != nil {
		return nil, nil, err
	}
	subagents, err = q.ListOwnedSubagentTranscripts(ctx, sqlc.ListOwnedSubagentTranscriptsParams{TranscriptID: id, OwnerID: owner})
	if err != nil {
		return nil, nil, err
	}
	for _, subagent := range subagents {
		if !slices.Contains(localIDs, subagent.LocalID) {
			notLocked = append(notLocked, subagent.LocalID)
		}
	}
	if len(notLocked) > 0 {
		return nil, notLocked, errSubagentsNotLocked
	}
	return subagents, nil, nil
}

// subagentFamily is a transcript and, when its subagents follow a change, those
// subagents: the publish locks they need and the list of them.
type subagentFamily struct {
	h          *Handler
	owner      pgtype.UUID
	transcript sqlc.Transcript
	// follow is false for a change that leaves the subagents alone.
	follow bool
	// groups are the collectives whose submissions the change writes. Nil means
	// those that hold a live submission of the transcript.
	groups    []pgtype.UUID
	localIDs  []string
	notLocked []string
}

// withPublishLocks runs change under the publish lock of every session in the
// family. change must call lockSubagents in its transaction before it writes: it
// runs again, with more locks, when that finds a subagent without its lock.
func (f *subagentFamily) withPublishLocks(ctx context.Context, change func(conn *pgxpool.Conn) error) error {
	if !f.follow {
		return f.h.withPublishLocks(ctx, f.owner, f.transcript.LocalID, nil, change)
	}
	listed, err := f.h.queries.ListOwnedSubagentTranscripts(ctx, sqlc.ListOwnedSubagentTranscriptsParams{TranscriptID: f.transcript.ID, OwnerID: f.owner})
	if err != nil {
		return fmt.Errorf("list the subagents: %w", err)
	}
	localIDs := []string{f.transcript.LocalID}
	for _, subagent := range listed {
		localIDs = append(localIDs, subagent.LocalID)
	}
	return f.h.withWideningPublishLocks(ctx, f.owner, localIDs, func(conn *pgxpool.Conn, localIDs []string) ([]string, error) {
		f.localIDs, f.notLocked = localIDs, nil
		if err := change(conn); !errors.Is(err, errSubagentsNotLocked) {
			return nil, err
		}
		return f.notLocked, nil
	})
}

// inTx runs change in one transaction on the connection that holds the publish
// locks. A change that subagents follow writes many submissions, so it also
// takes the authority lock of their collectives, as a review, a removal and a
// member who leaves do: without it they lock the same submissions in another
// order. The collectives are read before the transaction. That is enough while
// the transcript's publish lock is held, because only a share adds one.
func (f *subagentFamily) inTx(ctx context.Context, conn *pgxpool.Conn, change func(q Querier) error) error {
	if !f.follow {
		return f.h.inTxAsOnConn(ctx, conn, f.owner, change)
	}
	groups := f.groups
	if groups == nil {
		q := f.h.queries
		if conn != nil {
			q = sqlc.New(conn)
		}
		var err error
		if groups, err = liveShareGroups(ctx, q, f.transcript.ID); err != nil {
			return err
		}
	}
	return f.h.inCollectiveAuthorityTx(ctx, conn, f.owner, groups, func(_ context.Context, q Querier) error { return change(q) })
}

// lockSubagents locks the transcript and lists the subagents that follow it.
func (f *subagentFamily) lockSubagents(ctx context.Context, q Querier) ([]pgtype.UUID, error) {
	if !f.follow {
		return nil, nil
	}
	subagents, notLocked, err := lockTranscriptAndListSubagents(ctx, q, f.owner, f.transcript.ID, f.localIDs)
	f.notLocked = notLocked
	if err != nil {
		return nil, err
	}
	ids := make([]pgtype.UUID, 0, len(subagents))
	for _, subagent := range subagents {
		ids = append(ids, subagent.ID)
	}
	return ids, nil
}

// subagentsFollowToPrivate applies followToPrivate to every subagent of a
// transcript that has just become private, and returns those that changed.
func subagentsFollowToPrivate(ctx context.Context, q Querier, transcriptID pgtype.UUID, subagents []pgtype.UUID) ([]pgtype.UUID, error) {
	if len(subagents) == 0 {
		return nil, nil
	}
	held, err := liveShareGroups(ctx, q, transcriptID)
	if err != nil {
		return nil, err
	}
	var followed []pgtype.UUID
	for _, subagent := range subagents {
		changed, err := followToPrivate(ctx, q, subagent, held)
		if err != nil {
			return nil, err
		}
		if changed {
			followed = append(followed, subagent)
		}
	}
	return followed, nil
}

// liveShareGroups lists the collectives that hold a live submission of the
// transcript. A live one always has a derived row; the ledger says whether it
// is live, by the check every share path uses.
func liveShareGroups(ctx context.Context, q Querier, transcriptID pgtype.UUID) ([]pgtype.UUID, error) {
	shares, err := q.ListTranscriptShares(ctx, transcriptID)
	if err != nil {
		return nil, fmt.Errorf("list the collectives of the transcript: %w", err)
	}
	var live []pgtype.UUID
	for _, share := range shares {
		latest, err := q.GetLatestShareAttempt(ctx, sqlc.GetLatestShareAttemptParams{TranscriptID: transcriptID, GroupID: share.GroupID})
		if err != nil {
			return nil, fmt.Errorf("read the latest submission: %w", err)
		}
		if shareAttemptIsLive(latest.Status) {
			live = append(live, share.GroupID)
		}
	}
	return live, nil
}

// followToPrivate ends what a subagent shares with the transcript above it once
// that one is private. held are the collectives with a live submission of the
// transcript above. A subagent that is in no other collective becomes private
// and, like the transcript above, stays held by them. One that is also in another
// collective stays shared there and leaves these. A public one stays public. It
// reports whether anything changed.
func followToPrivate(ctx context.Context, q Querier, subagent pgtype.UUID, held []pgtype.UUID) (bool, error) {
	pre, err := q.GetTranscriptGovernanceForUpdate(ctx, subagent)
	if err != nil {
		return false, fmt.Errorf("lock the subagent before narrowing it: %w", err)
	}
	if pre.Visibility != dbVisibilityShared {
		return false, nil
	}
	live, err := liveShareGroups(ctx, q, subagent)
	if err != nil {
		return false, err
	}
	elsewhere := slices.ContainsFunc(live, func(group pgtype.UUID) bool { return !slices.Contains(held, group) })
	if !elsewhere {
		private := dbVisibilityPrivate
		if _, err := applyMetadataPatch(ctx, q, subagent, metadataPatch{Visibility: &private}); err != nil {
			return false, fmt.Errorf("narrow the subagent: %w", err)
		}
		return true, nil
	}
	changed := false
	for _, group := range live {
		if !slices.Contains(held, group) {
			continue
		}
		withdrawn, err := withdrawLiveShare(ctx, q, subagent, group)
		if err != nil {
			return false, err
		}
		changed = changed || withdrawn
	}
	return changed, nil
}

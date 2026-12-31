package backfill

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

const (
	// A batch commits before the next one starts, so a row is locked for one
	// batch at most.
	sessionScopeBatchSize = 100
	// sessionScopePause leaves the database to the site between batches.
	sessionScopePause = 100 * time.Millisecond
	// sessionScopePassPause comes before another pass over rows that were held.
	sessionScopePassPause = 500 * time.Millisecond
	// sessionScopeIdlePasses is how many passes in a row may delete nothing
	// before the run gives up on what is still held.
	sessionScopeIdlePasses = 10
	// A batch skips what a request holds and so waits for nothing. These two end
	// one that is slow all the same. The lock timeout is shorter than
	// PostgreSQL's one-second deadlock check, so the batch gives way and never
	// the request.
	sessionScopeLockTimeout      = "500ms"
	sessionScopeStatementTimeout = "5s"
	// sessionScopeRecountTimeout bounds the count after a run that ended early.
	sessionScopeRecountTimeout = 5 * time.Second

	sqlStateLockNotAvailable = "55P03"
	sqlStateDeadlockDetected = "40P01"
)

// ParseSessionScopeCleanupMode reports whether the operator asked to delete
// ("apply") or only to count ("dry-run").
func ParseSessionScopeCleanupMode(value string) (apply bool, err error) {
	switch value {
	case "dry-run":
		return false, nil
	case "apply":
		return true, nil
	default:
		return false, errors.New("the session scope cleanup mode is not one of dry-run or apply; nothing was read or deleted; choose exactly dry-run or apply")
	}
}

// SessionScopeCleanupResult is what one run did. The counts of stored rows are
// nil when the database could not be asked, so a failed count never reads as 0.
type SessionScopeCleanupResult struct {
	// AllAnnotations, Found and Accounts are from the start of the run.
	AllAnnotations, Found, Accounts *int64
	Deleted, Batches                int64
	// Remaining and NewestWrite are from the end of the run.
	Remaining   *int64
	NewestWrite string
}

// SessionScopeCleanup counts the stored metadata.session_scope annotations and,
// with apply, deletes them for good. The table is the only state: a run that is
// stopped keeps what it committed, and the next run goes on from there. The
// result is valid with an error too.
func SessionScopeCleanup(ctx context.Context, pool *pgxpool.Pool, apply bool, logger *slog.Logger) (SessionScopeCleanupResult, error) {
	var result SessionScopeCleanupResult
	q := sqlc.New(pool)
	all, err := q.CountAllAnnotations(ctx)
	if err != nil {
		return result, fmt.Errorf("session scope cleanup could not count the stored annotations; nothing was deleted; restore database access and rerun: %w", err)
	}
	result.AllAnnotations = &all
	before, err := q.CountSessionScopeAnnotations(ctx)
	if err != nil {
		return result, fmt.Errorf("session scope cleanup could not count the stored annotations; nothing was deleted; restore database access and rerun: %w", err)
	}
	result.Found, result.Accounts = &before.Annotations, &before.Accounts
	result.Remaining, result.NewestWrite = &before.Annotations, before.NewestWrite
	if !apply {
		return result, nil
	}

	for idle := 0; ; {
		deleted, err := sessionScopePass(ctx, pool, &result, logger)
		if err != nil {
			// The connection may be gone or the run stopped, so what is left is
			// counted apart from both.
			result.Remaining = nil
			recountCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sessionScopeRecountTimeout)
			defer cancel()
			left := "what is left could not be counted"
			if now, countErr := q.CountSessionScopeAnnotations(recountCtx); countErr == nil {
				result.Remaining, result.NewestWrite = &now.Annotations, now.NewestWrite
				left = fmt.Sprintf("%d are left", now.Annotations)
			}
			return result, fmt.Errorf("session scope cleanup ended early after deleting %d annotations; %s; the deleted ones stay deleted and a rerun goes on from here: %w", result.Deleted, left, err)
		}
		now, err := q.CountSessionScopeAnnotations(ctx)
		if err != nil {
			result.Remaining = nil
			return result, fmt.Errorf("session scope cleanup deleted %d annotations but could not count what is left; run it again: %w", result.Deleted, err)
		}
		result.Remaining, result.NewestWrite = &now.Annotations, now.NewestWrite
		if now.Annotations == 0 {
			return result, nil
		}
		if idle++; deleted > 0 {
			idle = 0
		}
		if idle == sessionScopeIdlePasses {
			return result, fmt.Errorf("session scope cleanup deleted %d annotations and %d are left; something else held those, or their transcripts, through %d passes in a row; rerun when that is done", result.Deleted, now.Annotations, idle)
		}
		if err := sessionScopeWait(ctx, sessionScopePassPause); err != nil {
			return result, fmt.Errorf("session scope cleanup was stopped after deleting %d annotations; %d are left; the deleted ones stay deleted and a rerun goes on from here: %w", result.Deleted, now.Annotations, err)
		}
	}
}

// sessionScopePass goes through the stored rows once, in id order, and leaves
// out a row that is held. It adds each committed batch to result.
func sessionScopePass(ctx context.Context, pool *pgxpool.Pool, result *SessionScopeCleanupResult, logger *slog.Logger) (deleted int64, err error) {
	after := pgtype.UUID{Valid: true}
	for {
		last, n, err := deleteSessionScopeBatch(ctx, pool, after)
		if err != nil && !gaveWay(err) {
			return deleted, err
		}
		if !last.Valid {
			return deleted, nil
		}
		after = last
		if n > 0 {
			deleted += n
			result.Deleted += n
			result.Batches++
			if result.Batches%100 == 0 {
				logger.Info("session_scope_cleanup_progress", "deleted", result.Deleted)
			}
		}
		if err := sessionScopeWait(ctx, sessionScopePause); err != nil {
			return deleted, err
		}
	}
}

func sessionScopeWait(ctx context.Context, pause time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(pause):
		return nil
	}
}

// deleteSessionScopeBatch deletes one batch in its own transaction and returns
// the last id it looked at, or no id when none is left after the given one. The
// timeouts end with the transaction and do not reach other pooled queries.
func deleteSessionScopeBatch(ctx context.Context, pool *pgxpool.Pool, after pgtype.UUID) (last pgtype.UUID, deleted int64, err error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return last, 0, err
	}
	defer rollbackMaintenanceTransaction(tx, "session_scope_cleanup")
	if _, err := tx.Exec(ctx, "SELECT set_config('lock_timeout', $1, true), set_config('statement_timeout', $2, true)", sessionScopeLockTimeout, sessionScopeStatementTimeout); err != nil {
		return last, 0, err
	}
	q := sqlc.New(tx)
	ids, err := q.PickSessionScopeAnnotations(ctx, sqlc.PickSessionScopeAnnotationsParams{AfterID: after, BatchSize: sessionScopeBatchSize})
	if err != nil || len(ids) == 0 {
		return last, 0, err
	}
	last = ids[len(ids)-1]
	if deleted, err = q.DeleteFreeSessionScopeAnnotations(ctx, ids); err != nil {
		return last, 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return last, 0, fmt.Errorf("the answer to the last commit was lost, so up to %d more may be deleted: %w", deleted, err)
	}
	return last, deleted, nil
}

func gaveWay(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == sqlStateLockNotAvailable || pgErr.Code == sqlStateDeadlockDetected)
}

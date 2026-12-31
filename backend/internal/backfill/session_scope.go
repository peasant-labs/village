package backfill

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

const (
	// A batch commits before the next one starts, so a row is locked for one
	// batch at most.
	sessionScopeBatchSize = 100
	// sessionScopePause leaves the database to the site between batches.
	sessionScopePause      = 100 * time.Millisecond
	sessionScopeRetryPause = 500 * time.Millisecond
	// sessionScopeLockTimeout is how long a batch waits for a transcript that a
	// request holds. It is shorter than PostgreSQL's one-second deadlock check,
	// so the batch gives way and never the request.
	sessionScopeLockTimeout = "500ms"
	// sessionScopeStatementTimeout ends a batch that is slow for another reason.
	sessionScopeStatementTimeout = "5s"
	// sessionScopeMaxRetries is how many batches in a row may find every row
	// held, sessionScopeRetryPause apart.
	sessionScopeMaxRetries = 20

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

// SessionScopeCleanupResult is what one run did. A run that ends early reports
// what it still expects to delete as Remaining.
type SessionScopeCleanupResult struct {
	Found, Accounts, Deleted, Batches, Retried, Remaining int64
	NewestWrite                                           string
}

// SessionScopeCleanup counts the stored metadata.session_scope annotations and,
// with apply, deletes them for good. The table is the only state: a run that is
// stopped keeps what it committed, and the next run goes on from there.
func SessionScopeCleanup(ctx context.Context, pool *pgxpool.Pool, apply bool, logger *slog.Logger) (SessionScopeCleanupResult, error) {
	var result SessionScopeCleanupResult
	q := sqlc.New(pool)
	before, err := q.CountSessionScopeAnnotations(ctx)
	if err != nil {
		return result, fmt.Errorf("session scope cleanup could not count the stored annotations; nothing was deleted; restore database access and rerun: %w", err)
	}
	result.Found, result.Accounts = before.Annotations, before.Accounts
	result.Remaining, result.NewestWrite = before.Annotations, before.NewestWrite
	if !apply {
		return result, nil
	}

	for retries := 0; ; {
		deleted, err := deleteSessionScopeBatch(ctx, pool)
		if err != nil && !gaveWay(err) {
			return result, fmt.Errorf("session scope cleanup stopped after deleting %d annotations; those stay deleted, the batch that failed was rolled back, and a rerun goes on from here: %w", result.Deleted, err)
		}
		pause := sessionScopePause
		if deleted > 0 {
			retries = 0
			result.Deleted += deleted
			result.Remaining = max(result.Remaining-deleted, 0)
			result.Batches++
			if result.Batches%100 == 0 {
				logger.Info("session_scope_cleanup_progress", "deleted", result.Deleted, "found", result.Found)
			}
		} else {
			// Nothing is left, or what is left is held by a request or another run.
			now, err := q.CountSessionScopeAnnotations(ctx)
			if err != nil {
				return result, fmt.Errorf("session scope cleanup deleted %d annotations but could not count what is left; a rerun goes on from here: %w", result.Deleted, err)
			}
			result.Remaining, result.NewestWrite = now.Annotations, now.NewestWrite
			if result.Remaining == 0 {
				return result, nil
			}
			if retries == sessionScopeMaxRetries {
				return result, fmt.Errorf("session scope cleanup deleted %d annotations and gave up on %d that stayed held for %d tries in a row; nothing is half done, so rerun when the site is quieter", result.Deleted, result.Remaining, retries)
			}
			retries++
			result.Retried++
			pause = sessionScopeRetryPause
		}
		select {
		case <-ctx.Done():
			return result, fmt.Errorf("session scope cleanup was stopped after deleting %d annotations; those stay deleted, and a rerun goes on from here: %w", result.Deleted, ctx.Err())
		case <-time.After(pause):
		}
	}
}

// deleteSessionScopeBatch deletes one batch in its own transaction. The
// timeouts end with the transaction and do not reach other pooled queries.
func deleteSessionScopeBatch(ctx context.Context, pool *pgxpool.Pool) (int64, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer rollbackMaintenanceTransaction(tx, "session_scope_cleanup")
	if _, err := tx.Exec(ctx, "SELECT set_config('lock_timeout', $1, true), set_config('statement_timeout', $2, true)", sessionScopeLockTimeout, sessionScopeStatementTimeout); err != nil {
		return 0, err
	}
	deleted, err := sqlc.New(tx).DeleteSessionScopeAnnotationBatch(ctx, sessionScopeBatchSize)
	if err != nil {
		return 0, err
	}
	return deleted, tx.Commit(ctx)
}

func gaveWay(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == sqlStateLockNotAvailable || pgErr.Code == sqlStateDeadlockDetected)
}

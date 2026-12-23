package handler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

const (
	// uploadSweepInterval is the longest wait between two sweeps; a nudge
	// starts one sooner.
	uploadSweepInterval = time.Hour
	// uploadSweepPageSize is how many uploads one page lists.
	uploadSweepPageSize = 100
)

// uploadSweeper removes the parts of uploads that are over: published,
// cancelled, expired, or left by a deleted account. The work is derived from
// the rows, so a restart or a missed nudge loses nothing.
type uploadSweeper struct {
	wake   chan struct{}
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func newUploadSweeper() *uploadSweeper {
	return &uploadSweeper{wake: make(chan struct{}, 1)}
}

// StartUploadSweeper starts the sweep. It runs once at the start, so parts left
// by a process that crashed do not wait for the timer.
func (h *Handler) StartUploadSweeper() {
	s := h.uploadSweeper
	if s == nil || h.pool == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ticker := time.NewTicker(uploadSweepInterval)
		defer ticker.Stop()
		for {
			if err := h.sweepTranscriptUploads(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("upload sweep failed", "operation", "transcript_upload_sweep", "consequence", "the encrypted parts it could not remove stay until the next sweep", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-s.wake:
			}
		}
	}()
}

// DrainUploadSweeper stops the sweep and waits, until ctx ends, for one in
// flight. A sweep that is cut off leaves rows the next one finds.
func (h *Handler) DrainUploadSweeper(ctx context.Context) error {
	s := h.uploadSweeper
	if s == nil || s.cancel == nil {
		return nil
	}
	s.cancel()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("upload sweep still in flight at shutdown: %w", ctx.Err())
	}
}

// nudgeUploadSweep asks for a sweep now. It never blocks.
func (h *Handler) nudgeUploadSweep() {
	if h.uploadSweeper == nil {
		return
	}
	select {
	case h.uploadSweeper.wake <- struct{}{}:
	default:
	}
}

// sweepTranscriptUploads removes the copies of parts that never counted, also of
// uploads still open, and then every upload that is over. One removal that fails
// does not stop the others.
func (h *Handler) sweepTranscriptUploads(ctx context.Context) error {
	return errors.Join(h.sweepUnstoredUploadParts(ctx), h.sweepEndedUploads(ctx))
}

func (h *Handler) sweepUnstoredUploadParts(ctx context.Context) error {
	hold, after := pgInterval(h.transcriptUploadLimits().writeHold), ""
	var failures []error
	for {
		parts, err := h.queries.ListUnstoredTranscriptUploadParts(ctx, sqlc.ListUnstoredTranscriptUploadPartsParams{WriteHold: hold, AfterKey: after, PageSize: uploadSweepPageSize})
		if err != nil {
			return errors.Join(append(failures, fmt.Errorf("list upload parts that never counted: %w", err))...)
		}
		for _, part := range parts {
			after = part.ObjectKey
			d, err := descriptorFromUploadPart(part)
			if err == nil {
				err = withUploadRemovalTimeout(ctx, func(ctx context.Context) error { return h.dropTranscriptUploadPart(ctx, d) })
			}
			if err != nil {
				failures = append(failures, err)
			}
		}
		if len(parts) < uploadSweepPageSize {
			return errors.Join(failures...)
		}
	}
}

// withUploadRemovalTimeout bounds one removal, so a store that never answers
// cannot stop the sweep for good.
func withUploadRemovalTimeout(ctx context.Context, remove func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, transcriptUploadCleanupTimeout)
	defer cancel()
	return remove(ctx)
}

func (h *Handler) sweepEndedUploads(ctx context.Context) error {
	lifetime := pgInterval(h.transcriptUploadLimits().lifetime)
	after := pgtype.UUID{Valid: true}
	var failures []error
	for {
		ids, err := h.queries.ListEndedTranscriptUploads(ctx, sqlc.ListEndedTranscriptUploadsParams{Lifetime: lifetime, AfterID: after, PageSize: uploadSweepPageSize})
		if err != nil {
			return errors.Join(append(failures, fmt.Errorf("list ended uploads: %w", err))...)
		}
		for _, id := range ids {
			if err := withUploadRemovalTimeout(ctx, func(ctx context.Context) error { return h.removeTranscriptUpload(ctx, id) }); err != nil {
				failures = append(failures, err)
			}
			after = id
		}
		if len(ids) < uploadSweepPageSize {
			return errors.Join(failures...)
		}
	}
}

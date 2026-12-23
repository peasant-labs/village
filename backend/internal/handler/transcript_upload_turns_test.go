package handler

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestUploadPublishTurnsKeepOneAccountFromBlockingTheOthers lets one account ask
// for more turns than there are slots. It gets one, everybody else still gets
// theirs, and nothing is left once all of them are done.
func TestUploadPublishTurnsKeepOneAccountFromBlockingTheOthers(t *testing.T) {
	limits := defaultTranscriptUploadLimits
	limits.publishWait = 50 * time.Millisecond
	h := &Handler{uploadLimits: &limits, uploadPublishes: newUploadPublishTurns()}
	ctx, greedy := context.Background(), uuid.New()

	release, ok := h.takeUploadPublishTurn(ctx, greedy)
	if !ok {
		t.Fatal("the first complete got no turn")
	}
	for range uploadPublishSlots {
		if _, ok := h.takeUploadPublishTurn(ctx, greedy); ok {
			t.Fatal("one account holds two turns")
		}
	}
	releases := []func(){release}
	for range uploadPublishSlots - 1 {
		release, ok := h.takeUploadPublishTurn(ctx, uuid.New())
		if !ok {
			t.Fatal("another account got no turn")
		}
		releases = append(releases, release)
	}
	late := uuid.New()
	if _, ok := h.takeUploadPublishTurn(ctx, late); ok {
		t.Fatal("more uploads are put back together than there are slots")
	}
	releases[0]()
	if release, ok = h.takeUploadPublishTurn(ctx, late); !ok {
		t.Fatal("a freed slot was not given out")
	}
	releases[0] = release
	for _, release := range releases {
		release()
	}
	if len(h.uploadPublishes.accounts) != 0 || len(h.uploadPublishes.slots) != 0 {
		t.Fatalf("%d accounts and %d slots are still held", len(h.uploadPublishes.accounts), len(h.uploadPublishes.slots))
	}
}

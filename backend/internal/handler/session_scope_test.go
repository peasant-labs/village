package handler

import (
	"context"
	_ "embed"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/peasant-labs/schema"
	schemaRoute "github.com/peasant-labs/schema/route"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

// releasedPushJSON is the body Peasant v0.49.1 sent for two synthetic sessions,
// recorded from its own classifiers and its own annotation push.
//
//go:embed testdata/session_scope/released_push.json
var releasedPushJSON []byte

func releasedPush(t *testing.T) schema.AnnotationPushRequest {
	t.Helper()
	var req schema.AnnotationPushRequest
	if err := json.Unmarshal(releasedPushJSON, &req); err != nil {
		t.Fatal(err)
	}
	if scope := countSessionScope(req); scope == 0 || scope == len(req.Annotations) {
		t.Fatalf("recorded push has %d session scope items of %d, want a mix", scope, len(req.Annotations))
	}
	return req
}

func countSessionScope(req schema.AnnotationPushRequest) (n int) {
	for _, item := range req.Annotations {
		if isSessionScope(item) {
			n++
		}
	}
	return n
}

// onlySessionScope is what an account with no other annotation sends.
func onlySessionScope(req schema.AnnotationPushRequest) schema.AnnotationPushRequest {
	req.Annotations = slices.DeleteFunc(slices.Clone(req.Annotations), func(item schema.AnnotationPushItem) bool {
		return !isSessionScope(item)
	})
	return req
}

// TestUploadAnnotations_LeavesOutSessionScope pushes what a released Peasant
// sends. The session scope items never reach the store, and the answer counts
// them as skipped, in input order, beside the ones that were stored.
func TestUploadAnnotations_LeavesOutSessionScope(t *testing.T) {
	req := releasedPush(t)
	var stored []bulkAnnotationRecord
	h := newTestHandler(&mockQuerier{
		bulkUpsertAnnotations: func(_ context.Context, arg sqlc.BulkUpsertAnnotationsParams) ([]sqlc.BulkUpsertAnnotationsRow, error) {
			if err := json.Unmarshal(arg.Items, &stored); err != nil {
				t.Fatal(err)
			}
			rows := make([]sqlc.BulkUpsertAnnotationsRow, 0, len(stored))
			for _, record := range stored {
				rows = append(rows, sqlc.BulkUpsertAnnotationsRow{ContentHash: record.ContentHash, Created: true})
			}
			return rows, nil
		},
	}, nil)
	w := postAnnotationPush(t, h, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	for _, record := range stored {
		if record.TypeID == sessionScopeTypeID {
			t.Fatalf("stored %+v", record)
		}
	}
	resp, scope := decodePushResp(t, w), countSessionScope(req)
	if resp.Created != len(req.Annotations)-scope || resp.Skipped != scope || resp.Updated != 0 || resp.Errors != 0 {
		t.Fatalf("counts = %+v, want %d created and %d skipped", resp, len(req.Annotations)-scope, scope)
	}
	if len(resp.Results) != len(req.Annotations) {
		t.Fatalf("%d results for %d items", len(resp.Results), len(req.Annotations))
	}
	for i, item := range req.Annotations {
		want := schema.PushStatusCreated
		if isSessionScope(item) {
			want = schema.PushStatusSkipped
		}
		if got := resp.Results[i]; got.ContentHash != item.ContentHash || got.Status != want || got.Error != "" {
			t.Errorf("result %d = %+v, want %s %s", i, got, item.ContentHash, want)
		}
	}
}

// TestUploadAnnotations_OnlySessionScope: the mock panics if the push stores
// anything.
func TestUploadAnnotations_OnlySessionScope(t *testing.T) {
	req := onlySessionScope(releasedPush(t))
	h := newTestHandler(&mockQuerier{}, nil)
	w := postAnnotationPush(t, h, req)
	if resp := decodePushResp(t, w); w.Code != http.StatusOK || resp.Skipped != len(req.Annotations) || resp.Created+resp.Updated+resp.Errors != 0 {
		t.Fatalf("status = %d, counts = %+v, want %d skipped", w.Code, resp, len(req.Annotations))
	}
}

func TestSchemaVersionDoesNotOfferSessionScope(t *testing.T) {
	w := httptest.NewRecorder()
	newTestHandler(&mockQuerier{}, nil).GetSchemaVersion(w, httptest.NewRequest(http.MethodGet, schemaRoute.VillageGetSchemaVersion.Pattern(), nil))
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), sessionScopeTypeID) {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body)
	}
}

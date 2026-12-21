//go:build integration

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peasant-labs/schema"
	"github.com/peasant-labs/schema/route"
)

// authoritativeRepositoryRequest builds an authoritative publish request whose
// one commit names repository.
func authoritativeRepositoryRequest(t *testing.T, localID string, content []byte, repository string) schema.AuthoritativePublishRequest {
	t.Helper()
	remote := "git@github.com:acme/polyrepo.git"
	return schema.AuthoritativePublishRequest{
		Identity:  schema.AuthoritativeSessionIdentity{SessionID: schema.SessionID(localID), SchemaVersion: 2},
		Model:     schema.AuthoritativeModelInfo{Harness: schema.HarnessClaudeCode, Model: "fixture-model"},
		Timestamp: schema.AuthoritativeTimestampInfo{Start: 1700000000000, End: 1700000001000},
		Source:    schema.AuthoritativeSourceInfo{FilePath: "/fixture/session.jsonl", Format: schema.SourceFormatJSONL},
		Project:   schema.AuthoritativeProjectContext{Hash: schema.ProjectHash("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"), Name: "fixture"},
		Git: schema.AuthoritativeGitContext{
			Remote: &remote,
			Commits: []schema.AuthoritativeCommitInfo{{
				Hash:        "abc1234",
				Message:     "m",
				AuthorName:  "A",
				AuthorEmail: "a@example.com",
				CommitTime:  1700000000000,
				AuthorTime:  1700000000000,
				Repository:  repository,
			}},
		},
		ContentHash:      schema.ComputeTranscriptContentHash(content),
		VisibilityIntent: schema.VisibilityIntentPrivate,
	}
}

func mountedAuthoritativeRepositoryPublish(t *testing.T, h *Handler, owner pgtype.UUID, localID string, content []byte, repository string) *httptest.ResponseRecorder {
	t.Helper()
	request := authoritativeRepositoryRequest(t, localID, content, repository)
	metadata, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	body, boundary := multipartBody(t, map[string]string{"metadata": string(metadata)}, string(content))
	r := httptest.NewRequest(http.MethodPost, route.VillagePublishTranscript.Pattern(), body)
	r.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	r = r.WithContext(context.WithValue(context.Background(), UserContextKey, &AuthUser{ID: uuid.UUID(owner.Bytes), Username: "auth-repo-owner"}))
	w := httptest.NewRecorder()
	h.PublishTranscript(w, r)
	return w
}

// TestAuthoritativePublishPersistsChangedCommitRepository proves the replay
// guard for the pinned schema's fingerprint: its accepted-operation frame does
// not cover CommitInfo.Repository, so a republish changing only a commit's
// repository has the same fingerprint as the accepted operation. Village must
// persist the changed repository instead of replaying the prior state.
func TestAuthoritativePublishPersistsChangedCommitRepository(t *testing.T) {
	h, pool, _, _ := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 991032)
	defer cleanupOwners(t, ctx, pool, owner)

	content := []byte(`[{"role":"user","content":"repository replay"}]`)
	localID := "550e8400-e29b-41d4-a716-446655440032"
	firstRepo := "git@github.com:acme/peasant.git"
	secondRepo := "git@github.com:acme/schema.git"

	firstRequest := authoritativeRepositoryRequest(t, localID, content, firstRepo)
	secondRequest := authoritativeRepositoryRequest(t, localID, content, secondRepo)
	firstOp, err := schema.CanonicalizePublishRequest(firstRequest)
	if err != nil {
		t.Fatal(err)
	}
	firstFingerprint, err := schema.FingerprintPublishOperation(firstOp)
	if err != nil {
		t.Fatal(err)
	}
	secondOp, err := schema.CanonicalizePublishRequest(secondRequest)
	if err != nil {
		t.Fatal(err)
	}
	secondFingerprint, err := schema.FingerprintPublishOperation(secondOp)
	if err != nil {
		t.Fatal(err)
	}
	if firstFingerprint != secondFingerprint {
		t.Fatalf("schema fingerprint now distinguishes commit repositories (%s vs %s); update the village replay guard and this test", firstFingerprint, secondFingerprint)
	}

	created := mountedAuthoritativeRepositoryPublish(t, h, owner, localID, content, firstRepo)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status = %d (%s), want 201", created.Code, created.Body.String())
	}
	var createResponse schema.AuthoritativePublishResponse
	if err := json.Unmarshal(created.Body.Bytes(), &createResponse); err != nil {
		t.Fatal(err)
	}
	transcriptID := pgtype.UUID{Bytes: uuid.MustParse(createResponse.TranscriptID.String()), Valid: true}

	// A repository-only change produces the same fingerprint; the guard must
	// not replay and leave the stored repository at its prior value.
	updated := mountedAuthoritativeRepositoryPublish(t, h, owner, localID, content, secondRepo)
	if updated.Code != http.StatusOK {
		t.Fatalf("repository-only update status = %d (%s), want 200", updated.Code, updated.Body.String())
	}
	rows, err := h.queries.ListTranscriptCommits(ctx, transcriptID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("stored commits after repository-only update = %d, want 1", len(rows))
	}
	if !rows[0].Repository.Valid || rows[0].Repository.String != secondRepo {
		t.Fatalf("stored commit repository = %+v, want %q", rows[0].Repository, secondRepo)
	}
}

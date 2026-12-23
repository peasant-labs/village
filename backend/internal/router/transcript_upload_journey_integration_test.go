//go:build integration

package router

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/peasant-labs/schema"
	schemaroute "github.com/peasant-labs/schema/route"

	"github.com/peasant-labs/village/backend/internal/auth"
)

// TestHalfSentTranscriptIsNowhere sends a transcript of several real parts
// through the production router. With every part sent and only the complete
// missing, each list and each address answers exactly as it did before the
// upload started, for the owner, for another account and signed out. After the
// complete, only the owner's answers change.
func TestHalfSentTranscriptIsNowhere(t *testing.T) {
	w := newSessionLifecycleWorld(t)
	owner, ownerLogin := w.insertUser(t, "upload-owner")
	stranger, strangerLogin := w.insertUser(t, "upload-stranger")
	signAs := func(id uuid.UUID, login string) func(*http.Request) {
		session, err := auth.CreateToken(w.secret, id, login)
		if err != nil {
			t.Fatalf("sign %s's session: %v", login, err)
		}
		return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+session) }
	}
	signOwner := signAs(owner, ownerLogin)
	callers := map[string]func(*http.Request){"owner": signOwner, "stranger": signAs(stranger, strangerLogin), "signed out": func(*http.Request) {}}

	content, err := json.Marshal([]map[string]string{{"role": "user", "content": strings.Repeat("a long session ", 17<<20/15)}})
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := json.Marshal(schema.AuthoritativePublishRequest{
		Identity:         schema.AuthoritativeSessionIdentity{SessionID: schema.SessionID(uuid.NewString()), SchemaVersion: 2},
		Model:            schema.AuthoritativeModelInfo{Harness: schema.HarnessClaudeCode, Model: "fixture-model"},
		Timestamp:        schema.AuthoritativeTimestampInfo{Start: 1700000000000, End: 1700000001000},
		Source:           schema.AuthoritativeSourceInfo{FilePath: "/fixture/session.jsonl", Format: schema.SourceFormatJSONL},
		Project:          schema.AuthoritativeProjectContext{Hash: schema.ProjectHash(strings.Repeat("7", 64)), Name: "upload"},
		ContentHash:      schema.ComputeTranscriptContentHash(content),
		VisibilityIntent: schema.VisibilityIntentPrivate,
	})
	if err != nil {
		t.Fatal(err)
	}
	documents := append(bytes.Clone(metadata), content...)

	must := func(path string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	// uploadID stands in for a transcript id before the upload exists too, so
	// the answers can be compared.
	uploadID := uuid.NewString()
	read := func() map[string]string {
		answers := map[string]string{}
		for caller, sign := range callers {
			for name, path := range map[string]string{
				"list":         schemaroute.VillageListTranscripts.Pattern(),
				"search":       schemaroute.VillageListTranscripts.Pattern() + "?q=upload",
				"pull list":    schemaroute.VillageListPullableTranscripts.Pattern(),
				"metadata":     must(schemaroute.VillageGetTranscriptMetadataPath(uploadID)),
				"content":      must(schemaroute.VillageGetTranscriptContentPath(uploadID)),
				"pull content": must(schemaroute.VillageGetPullTranscriptContentPath(uploadID)),
			} {
				rec := w.serve(t, http.MethodGet, path, "", sign)
				if rec.Code >= http.StatusInternalServerError {
					t.Fatalf("%s reads the %s = %d %s", caller, name, rec.Code, rec.Body.String())
				}
				answers[caller+"/"+name] = fmt.Sprint(rec.Code, " ", rec.Body.String())
			}
		}
		return answers
	}
	before := read()

	start := w.serve(t, http.MethodPost, schemaroute.VillageStartTranscriptUpload.Pattern(), fmt.Sprintf(`{"metadataBytes":%d,"transcriptBytes":%d}`, len(metadata), len(content)), signOwner)
	var upload schema.VillageTranscriptUpload
	if start.Code != http.StatusCreated || json.Unmarshal(start.Body.Bytes(), &upload) != nil || upload.Validate() != nil {
		t.Fatalf("start = %d %s, want 201 with an upload", start.Code, start.Body.String())
	}
	uploadID = string(upload.UploadID)
	parts := 0
	for offset := 0; offset < len(documents); offset += int(upload.PartBytes) {
		parts++
		body := documents[offset:min(offset+int(upload.PartBytes), len(documents))]
		if sent := w.serve(t, http.MethodPut, must(schemaroute.VillagePutTranscriptUploadPartPath(uploadID, parts)), string(body), signOwner); sent.Code != http.StatusNoContent {
			t.Fatalf("part %d = %d %s, want 204", parts, sent.Code, sent.Body.String())
		}
	}
	if parts < 2 {
		t.Fatalf("the transcript went in %d part, too few to be half-sent", parts)
	}
	for name, answer := range read() {
		if answer != before[name] {
			t.Errorf("a half-sent transcript changed %s from\n%.300s\nto\n%.300s", name, before[name], answer)
		}
	}

	done := w.serve(t, http.MethodPost, must(schemaroute.VillageCompleteTranscriptUploadPath(uploadID)), "", signOwner)
	var receipt schema.AuthoritativePublishResponse
	if done.Code != http.StatusCreated || json.Unmarshal(done.Body.Bytes(), &receipt) != nil {
		t.Fatalf("complete = %d %s, want 201 with a receipt", done.Code, done.Body.String())
	}
	transcript := uuid.MustParse(string(receipt.TranscriptID))
	t.Cleanup(func() {
		w.deleteTranscriptsAsSystem(t, transcript)
		if _, err := w.pool.Exec(context.Background(), `DELETE FROM users WHERE id = ANY($1::uuid[])`, []uuid.UUID{owner, stranger}); err != nil {
			t.Errorf("delete the accounts: %v", err)
		}
		w.purgeAudit(t, transcript)
	})
	if receipt.Visibility != schema.VisibilityPrivate {
		t.Fatalf("visibility = %q, want private: the publish named no collective", receipt.Visibility)
	}
	for name, answer := range read() {
		if !strings.HasPrefix(name, "owner/") && answer != before[name] {
			t.Errorf("a private transcript changed %s from\n%.300s\nto\n%.300s", name, before[name], answer)
		}
	}
	uploadID = string(receipt.TranscriptID)
	for name, answer := range read() {
		caller, what, _ := strings.Cut(name, "/")
		switch {
		case what != "metadata" && what != "content" && what != "pull content":
		case caller == "owner" && !strings.HasPrefix(answer, "200 "):
			t.Errorf("the owner reads the %s = %.200s, want 200", what, answer)
		case caller != "owner" && strings.HasPrefix(answer, "200 "):
			t.Errorf("%s reads the %s of a private transcript", caller, what)
		}
	}
}

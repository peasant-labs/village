//go:build integration

package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peasant-labs/schema"
	schemaRoute "github.com/peasant-labs/schema/route"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

// TestSessionScopeAnnotationsAreNeverServedOrStored puts session scope rows in
// the table the way an older server would, one per way to target a transcript,
// and reads every route that answers with annotations, their hashes or their
// count. It then pushes what a released Peasant sends. Every row that was there
// stays byte for byte, so going back to the older server loses nothing.
func TestSessionScopeAnnotationsAreNeverServedOrStored(t *testing.T) {
	ctx := context.Background()
	pool := govTestPool(t)
	defer pool.Close()
	h := &Handler{pool: pool, queries: sqlc.New(pool)}
	owner := pullInsertUser(t, ctx, pool, 962001, "scope-owner")
	reader := pullInsertUser(t, ctx, pool, 962002, "scope-reader")
	defer cleanupOwners(t, ctx, pool, owner, reader)
	ownerUser := &AuthUser{ID: uuid.UUID(owner.Bytes), Username: "scope-owner"}
	readerUser := &AuthUser{ID: uuid.UUID(reader.Bytes), Username: "scope-reader"}

	push := releasedPush(t)
	localID := *push.Annotations[0].SessionID
	transcript := govStore(t, ctx, h, owner, localID, schema.LicenseCC0).ID
	execAsSystem(t, ctx, pool, `UPDATE transcripts SET visibility = 'shared' WHERE id = $1`, transcript)
	group := pullInsertGroup(t, ctx, pool, owner, "scope-collective")
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM groups WHERE id = $1`, group) }()
	pullAddMember(t, ctx, pool, group, reader, "member")
	pullShare(t, ctx, pool, transcript, group, "approved")

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO transcript_associations (owner_id, association_id, transcript_id, observed_commit_sha) VALUES ($1, 'scope-association', $2, 'commit-one')`, owner, transcript)
	// One row per target, first of the removed type and then of a kept one.
	const older = `INSERT INTO annotations (owner_id, content_hash, type_id, value, reason, target_kind, session_id, entry_session_id, entry_index, target_transcript_id, target_association_id)
		SELECT $1, kind || '-' || target_kind || n, kind, '/home/sample-user/projects/demo', 'synthetic', target_kind, s, e, i, t, a
		FROM (VALUES (1, 'session', $2::text, NULL::text, NULL::int, NULL::uuid, NULL::text), (2, 'entry', NULL, $2, 1, NULL, NULL), (3, 'entry', NULL, 'elsewhere', 1, $3, NULL), (4, 'association', NULL, NULL, NULL, NULL, 'scope-association')) AS v(n, target_kind, s, e, i, t, a), unnest($4::text[]) kind`
	exec(older, owner, localID, transcript, []string{sessionScopeTypeID, "quality.session_outcome"})
	kept := []string{"quality.session_outcome-association4", "quality.session_outcome-entry2", "quality.session_outcome-entry3", "quality.session_outcome-session1"}

	router := publicOwnerRouter(h)
	read := func(user *AuthUser, target, contract string) []byte {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, target, nil)
		if user != nil {
			r = r.WithContext(context.WithValue(ctx, UserContextKey, user))
		}
		if contract != "" {
			r.Header.Set(schema.PullContractHeader, contract)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s = %d: %s", target, w.Code, w.Body)
		}
		return w.Body.Bytes()
	}
	type hashed struct {
		ContentHash string `json:"contentHash"`
	}
	requireKept := func(where string, body []byte, rows []hashed) {
		t.Helper()
		got := make([]string, 0, len(rows))
		for _, row := range rows {
			got = append(got, row.ContentHash)
		}
		slices.Sort(got)
		if !slices.Equal(got, kept) || bytes.Contains(body, []byte(sessionScopeTypeID)) {
			t.Errorf("%s serves %v, want %v", where, got, kept)
		}
	}
	id := uuid.UUID(transcript.Bytes).String()
	for _, user := range []*AuthUser{ownerUser, readerUser} {
		body := read(user, "/transcripts/"+id+"/annotations", "")
		var web struct{ Annotations []hashed }
		mustDecode(t, body, &web)
		requireKept(user.Username+" transcript annotations", body, web.Annotations)
		for _, contract := range []string{"", schema.PublicOwnerPullContractVersion.String()} {
			body = read(user, "/pull/transcripts/"+id+"/annotations", contract)
			var pulled []hashed
			mustDecode(t, body, &pulled)
			requireKept(user.Username+" pull annotations "+contract, body, pulled)

			var info struct{ AnnotationCount int }
			mustDecode(t, read(user, "/pull/transcripts/"+id, contract), &info)
			if info.AnnotationCount != len(kept) {
				t.Errorf("%s pull counts %d, want %d", user.Username, info.AnnotationCount, len(kept))
			}
			for _, list := range []string{"/pull/transcripts", "/pull/transcripts?collectives=" + uuid.UUID(group.Bytes).String()} {
				var page struct {
					Transcripts []struct{ AnnotationCount int }
				}
				if user == ownerUser && list != "/pull/transcripts" {
					continue // the owner is not a member of the collective
				}
				body = read(user, list, contract)
				mustDecode(t, body, &page)
				if len(page.Transcripts) != 1 || page.Transcripts[0].AnnotationCount != len(kept) {
					t.Errorf("%s %s = %s, want one transcript with %d annotations", user.Username, list, body, len(kept))
				}
			}
		}
	}
	manifest := func() []string {
		t.Helper()
		w := httptest.NewRecorder()
		h.GetAnnotationManifest(w, httptest.NewRequest(http.MethodGet, schemaRoute.VillageGetAnnotationManifest.Pattern(), nil).WithContext(context.WithValue(ctx, UserContextKey, ownerUser)))
		var resp schema.AnnotationManifestResponse
		mustDecode(t, w.Body.Bytes(), &resp)
		return resp.Hashes
	}
	if got := manifest(); !slices.Equal(got, kept) {
		t.Errorf("manifest = %v, want %v", got, kept)
	}
	gate := callSkipGate(t, h, ownerUser.ID, schema.PullSkipGateRequest{Items: []schema.PullSkipGateItem{{TranscriptID: wireTranscriptID(transcript), AnnotationHashes: kept}}})
	if len(gate.Results) != 1 || !gate.Results[0].AnnotationsCurrent {
		t.Errorf("skip gate = %+v, want the served annotations to be current", gate)
	}

	stored := func(who pgtype.UUID) map[string]string {
		t.Helper()
		out := map[string]string{}
		rows, err := pool.Query(ctx, `SELECT content_hash, a::text FROM annotations a WHERE owner_id = $1`, who)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var hash, row string
			if err := rows.Scan(&hash, &row); err != nil {
				t.Fatal(err)
			}
			out[hash] = row
		}
		return out
	}

	// An account that has nothing else to send gets a plain answer.
	only := onlySessionScope(push)
	before := stored(owner)
	if got := postBulkAnnotations(t, h, readerUser.ID, only); got.Skipped != len(only.Annotations) || got.Created+got.Updated+got.Errors != 0 {
		t.Errorf("push of session scope only = %+v", got)
	}
	if got := stored(reader); len(got) != 0 {
		t.Errorf("push of session scope only stored %v", got)
	}
	if !maps.Equal(stored(owner), before) {
		t.Error("another account's push changed the owner's annotations")
	}

	// The full push stores the other types only.
	scope := len(only.Annotations)
	if got := postBulkAnnotations(t, h, ownerUser.ID, push); got.Created != len(push.Annotations)-scope || got.Skipped != scope || got.Updated+got.Errors != 0 {
		t.Errorf("first push = %+v", got)
	}
	after := stored(owner)
	if len(before) != 2*len(kept) || len(after) != len(before)+len(push.Annotations)-scope {
		t.Errorf("stored after the push = %v", slices.Sorted(maps.Keys(after)))
	}
	for hash, row := range before {
		if after[hash] != row {
			t.Errorf("%s changed: %q, want %q", hash, after[hash], row)
		}
	}
	for _, item := range only.Annotations {
		if _, found := after[item.ContentHash]; found {
			t.Errorf("stored %s, which was answered as skipped", item.ContentHash)
		}
	}
	if got := postBulkAnnotations(t, h, ownerUser.ID, push); got.Updated != len(push.Annotations)-scope || got.Skipped != scope || got.Created+got.Errors != 0 {
		t.Errorf("second push = %+v", got)
	}
	if raw, _ := json.Marshal(manifest()); bytes.Contains(raw, []byte(only.Annotations[0].ContentHash)) {
		t.Error("the manifest lists an annotation that was left out")
	}

	// A left-out item is not looked up either: one that names an association this
	// account never published cannot refuse the items beside it.
	associated := push
	associated.Annotations = slices.Clone(push.Annotations)
	unknown := schema.AssociationID("scope-association-unknown")
	for i := range associated.Annotations {
		if item := &associated.Annotations[i]; isSessionScope(*item) {
			item.TargetKind, item.SessionID, item.TargetAssociationID = schema.TargetAssociation, nil, &unknown
			item.ContentHash = item.ComputeContentHash()
		}
	}
	if got := postBulkAnnotations(t, h, ownerUser.ID, associated); got.Updated != len(push.Annotations)-scope || got.Skipped != scope || got.Created+got.Errors != 0 {
		t.Errorf("push with an unknown association on the left-out items = %+v", got)
	}
	if got := stored(owner); len(got) != len(after) {
		t.Errorf("push with an unknown association left %d rows, want %d", len(got), len(after))
	}

	// Taking back one annotation deletes that row and no other, so the stored
	// session scope rows stay here too.
	want := stored(owner)
	delete(want, kept[0])
	if got := postBulkAnnotations(t, h, ownerUser.ID, schema.AnnotationPushRequest{Annotations: []schema.AnnotationPushItem{}, Retractions: kept[:1]}); got.Errors != 0 {
		t.Errorf("retraction = %+v", got)
	}
	if got := stored(owner); !maps.Equal(got, want) {
		t.Errorf("rows after one retraction = %v, want %v", slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
	}
}

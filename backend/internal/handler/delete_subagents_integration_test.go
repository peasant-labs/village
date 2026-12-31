//go:build integration

package handler

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

//go:embed testdata/delete-subagents.yaml
var deleteSubagentsYAML []byte

type deleteSubagentsSession struct {
	ID         string `yaml:"id"`
	Parent     string `yaml:"parent"`
	Owner      string `yaml:"owner"`
	SameIDAs   string `yaml:"same_id_as"`
	Visibility string `yaml:"visibility"`
	HeldBy     string `yaml:"held_by"`
	Flagged    bool   `yaml:"flagged"`
}

type deleteSubagentsCase struct {
	Name     string                   `yaml:"name"`
	Sessions []deleteSubagentsSession `yaml:"sessions"`
	Delete   string                   `yaml:"delete"`
	Gone     []string                 `yaml:"gone"`
}

var requiredDeleteSubagentsCases = []string{
	"a_transcript_without_subagents_goes_alone",
	"subagents_go_at_every_depth",
	"a_subagent_shared_or_public_on_its_own_goes_too",
	"a_subagent_of_someone_else_stays",
	"a_subagent_of_another_transcript_stays",
	"deleting_a_subagent_keeps_what_started_it",
	"a_session_whose_parent_is_not_published_stays",
	"sessions_that_name_each_other_are_not_each_others_subagents",
	"a_session_that_names_itself_goes_once",
	"an_open_flag_outlives_a_subagent",
	"someone_elses_session_above_does_not_hide_a_subagent",
	"someone_elses_session_further_above_does_not_hide_a_subagent",
}

func loadDeleteSubagentsCases(t *testing.T) map[string]deleteSubagentsCase {
	t.Helper()
	document, err := decodeFixtureDocument[struct {
		Cases []deleteSubagentsCase `yaml:"cases"`
	}](deleteSubagentsYAML)
	if err != nil {
		t.Fatalf("the subagent deletion cases: %v", err)
	}
	cases := map[string]deleteSubagentsCase{}
	present := map[string]struct{}{}
	for _, c := range document.Cases {
		if _, seen := cases[c.Name]; seen {
			t.Fatalf("duplicate case %q", c.Name)
		}
		cases[c.Name], present[c.Name] = c, struct{}{}
	}
	assertExactTitleFixtureNames(t, "delete-subagents", present, requiredDeleteSubagentsCases)
	return cases
}

// deleteSubagentsWorld is one case's sessions, published through the handler.
type deleteSubagentsWorld struct {
	pool     *pgxpool.Pool
	h        *Handler
	blobs    *cleanupFailureTranscriptBlobStore
	owner    pgtype.UUID
	stranger pgtype.UUID
	rows     map[string]sqlc.Transcript
	local    map[string]string
}

func newDeleteSubagentsWorld(t *testing.T, sessions []deleteSubagentsSession) *deleteSubagentsWorld {
	t.Helper()
	ctx := context.Background()
	pool := govTestPool(t)
	t.Cleanup(pool.Close)
	w := &deleteSubagentsWorld{
		pool:  pool,
		blobs: &cleanupFailureTranscriptBlobStore{recordingTranscriptBlobStore: newRecordingTranscriptBlobStore()},
		owner: associationFixtureUser(t, ctx, pool, 1, "delete-owner"),
		rows:  map[string]sqlc.Transcript{},
		local: map[string]string{"missing": uuid.NewString()},
	}
	other := associationFixtureUser(t, ctx, pool, 2, "delete-other")
	w.stranger = other
	w.h = &Handler{cfg: minimalConfig(), pool: pool, queries: sqlc.New(pool), blobs: w.blobs}
	t.Cleanup(func() {
		ids := []pgtype.UUID{}
		for _, row := range w.rows {
			ids = append(ids, row.ID)
		}
		cleanupOwners(t, context.Background(), pool, w.owner, other)
		purgeAuditRows(t, context.Background(), pool, ids)
	})
	var group pgtype.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO groups (name, created_by) VALUES ($1, $2) RETURNING id`, "delete-"+uuid.NewString(), other).Scan(&group); err != nil {
		t.Fatalf("create the collective: %v", err)
	}
	for _, s := range sessions {
		w.local[s.ID] = uuid.NewString()
	}
	for _, s := range sessions {
		if s.SameIDAs != "" {
			w.local[s.ID] = w.local[s.SameIDAs]
		}
	}
	for _, s := range sessions {
		owner := w.owner
		if s.Owner == "someone_else" {
			owner = other
		}
		w.publish(t, owner, s)
		id := w.rows[s.ID].ID
		if s.HeldBy != "" {
			if _, err := pool.Exec(ctx, `INSERT INTO transcript_share_attempts (transcript_id, group_id, event_num, status) VALUES ($1, $2, 1, $3)`, id, group, s.HeldBy); err != nil {
				t.Fatalf("share %s: %v", s.ID, err)
			}
		}
		if s.Flagged {
			if _, err := pool.Exec(ctx, `INSERT INTO transcript_integrity_inherited_flags (transcript_id, flagged_at) VALUES ($1, now())`, id); err != nil {
				t.Fatalf("flag %s: %v", s.ID, err)
			}
		}
	}
	return w
}

// publish stores the session through the publish handler, then records what
// started it and who can read it.
func (w *deleteSubagentsWorld) publish(t *testing.T, owner pgtype.UUID, s deleteSubagentsSession) {
	t.Helper()
	ctx := context.Background()
	if outcome := mountedCleanupPublish(t, ctx, w.h, owner, w.local[s.ID], "session "+s.ID); outcome.status != http.StatusCreated {
		t.Fatalf("publish %s: status %d: %s", s.ID, outcome.status, outcome.body)
	}
	row := cleanupFixtureTranscript(t, ctx, sqlc.New(w.pool), owner, w.local[s.ID])
	visibility := s.Visibility
	if visibility == "" {
		visibility = "private"
	}
	parent := pgtype.Text{String: w.local[s.Parent], Valid: s.Parent != ""}
	execAsSystem(t, ctx, w.pool, "UPDATE transcripts SET parent_session_id = $2, visibility = $3 WHERE id = $1", row.ID, parent, visibility)
	w.rows[s.ID] = row
}

func (w *deleteSubagentsWorld) delete(id string) *httptest.ResponseRecorder {
	return w.deleteAs(context.Background(), w.owner, id)
}

func (w *deleteSubagentsWorld) deleteAs(ctx context.Context, user pgtype.UUID, id string) *httptest.ResponseRecorder {
	transcriptID := uuidFromPg(w.rows[id].ID).String()
	r := httptest.NewRequest(http.MethodDelete, "/", nil)
	r = withChiURLParam(r.WithContext(ctx), "id", transcriptID)
	r = r.WithContext(withUserID(r.Context(), uuidFromPg(user)))
	response := httptest.NewRecorder()
	w.h.DeleteTranscript(response, r)
	return response
}

// assertGone checks every session of the world: its row, its stored content and
// how many deletions the audit records for it.
func (w *deleteSubagentsWorld) assertGone(t *testing.T, gone []string) {
	t.Helper()
	ctx := context.Background()
	for id, row := range w.rows {
		want := slices.Contains(gone, id)
		var exists bool
		var retractions int
		if err := w.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM transcripts WHERE id = $1),
			(SELECT count(*) FROM transcript_governance_events_audit WHERE transcript_id = $1 AND event_type = 'retracted' AND changed_by = $2)`,
			row.ID, w.owner).Scan(&exists, &retractions); err != nil {
			t.Fatal(err)
		}
		w.blobs.mu.Lock()
		_, stored := w.blobs.blobs[row.BlobKey]
		w.blobs.mu.Unlock()
		if exists == want {
			t.Errorf("%s: row present = %v, want gone = %v", id, exists, want)
		}
		if stored == want {
			t.Errorf("%s: content stored = %v, want gone = %v", id, stored, want)
		}
		if (want && retractions != 1) || (!want && retractions != 0) {
			t.Errorf("%s: %d recorded deletions, want gone = %v", id, retractions, want)
		}
	}
}

func TestDeletingATranscriptTakesItsSubagents_RealPostgres(t *testing.T) {
	for name, c := range loadDeleteSubagentsCases(t) {
		t.Run(name, func(t *testing.T) {
			w := newDeleteSubagentsWorld(t, c.Sessions)
			response := w.delete(c.Delete)
			if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != `{"status":"deleted"}` {
				t.Fatalf("delete: status %d: %s", response.Code, response.Body.String())
			}
			w.assertGone(t, c.Gone)
			for _, s := range c.Sessions {
				if !s.Flagged {
					continue
				}
				var recorded bool
				if err := w.pool.QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM integrity_flag_tombstones WHERE owner_id = $1 AND local_id = $2)`, w.owner, w.local[s.ID]).Scan(&recorded); err != nil {
					t.Fatal(err)
				}
				if !recorded {
					t.Errorf("%s: its open flag left no record", s.ID)
				}
			}
			// The same request again finds nothing and changes nothing.
			if again := w.delete(c.Delete); again.Code != http.StatusNotFound {
				t.Fatalf("repeat: status %d: %s, want 404", again.Code, again.Body.String())
			}
			w.assertGone(t, c.Gone)
		})
	}
}

var deleteFamily = []deleteSubagentsSession{
	{ID: "root"},
	{ID: "child", Parent: "root"},
	{ID: "grandchild", Parent: "child", Visibility: "public"},
}

func TestDeletionThatFailsHalfWayDeletesNothing_RealPostgres(t *testing.T) {
	w := newDeleteSubagentsWorld(t, deleteFamily)
	ctx := context.Background()
	// Ids are random, so refuse the subagent that is deleted last: every other
	// row has been deleted by then.
	last := w.rows["child"].ID
	if id := w.rows["grandchild"].ID; bytes.Compare(id.Bytes[:], last.Bytes[:]) > 0 {
		last = id
	}
	name := "delete_failure_" + strings.ReplaceAll(uuidFromPg(last).String(), "-", "")
	installRepublishFailureTrigger(t, ctx, w.pool, name, `CREATE TRIGGER `+name+` BEFORE DELETE ON transcripts FOR EACH ROW
		WHEN (OLD.id = '`+uuidFromPg(last).String()+`') EXECUTE FUNCTION `+name+`()`)

	if response := w.delete("root"); response.Code != http.StatusInternalServerError {
		t.Fatalf("status %d: %s, want 500", response.Code, response.Body.String())
	}
	w.assertGone(t, nil)

	if _, err := w.pool.Exec(ctx, `DROP TRIGGER `+name+` ON transcripts`); err != nil {
		t.Fatal(err)
	}
	if response := w.delete("root"); response.Code != http.StatusOK {
		t.Fatalf("retry: status %d: %s, want 200", response.Code, response.Body.String())
	}
	w.assertGone(t, []string{"root", "child", "grandchild"})
}

func TestDeletionReportsEveryObjectItCouldNotRemove_RealPostgres(t *testing.T) {
	w := newDeleteSubagentsWorld(t, deleteFamily)
	w.blobs.deleteErr = errors.New("fixture object store unavailable")
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(previous)

	if response := w.delete("root"); response.Code != http.StatusInternalServerError {
		t.Fatalf("status %d: %s, want 500", response.Code, response.Body.String())
	}
	for id, row := range w.rows {
		if _, err := w.h.queries.GetTranscriptByID(context.Background(), row.ID); err == nil {
			t.Errorf("%s is still there", id)
		}
		if strings.Count(logs.String(), "object_key="+row.BlobKey) != 1 {
			t.Errorf("%s: its content was left behind without a record", id)
		}
	}
}

func TestTwoDeletionsAtOnceDeleteOnce_RealPostgres(t *testing.T) {
	// The second one asks for a subagent the first one takes, or for the same
	// transcript.
	for _, second := range []string{"root", "child"} {
		t.Run(second, func(t *testing.T) {
			w := newDeleteSubagentsWorld(t, deleteFamily)
			codes := make([]int, 2)
			start := make(chan struct{})
			var both sync.WaitGroup
			for i, id := range []string{"root", second} {
				both.Add(1)
				go func() {
					defer both.Done()
					<-start
					codes[i] = w.delete(id).Code
				}()
			}
			close(start)
			both.Wait()
			if codes[0] != http.StatusOK {
				// Asked for the same transcript, either one may be first.
				if second != "root" || codes[0] != http.StatusNotFound || codes[1] != http.StatusOK {
					t.Fatalf("statuses %v", codes)
				}
			} else if codes[1] != http.StatusNotFound && (second == "root" || codes[1] != http.StatusOK) {
				t.Fatalf("statuses %v", codes)
			}
			w.assertGone(t, []string{"root", "child", "grandchild"})
		})
	}
}

// A session that becomes a subagent while the deletion waits for its locks goes
// too, and only once the deletion holds that session's own publish lock.
func TestDeletionLocksASubagentItFindsLate_RealPostgres(t *testing.T) {
	w := newDeleteSubagentsWorld(t, append([]deleteSubagentsSession{{ID: "late"}}, deleteFamily...))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	done := make(chan *httptest.ResponseRecorder, 1)
	if err := w.h.withPublishLocks(ctx, w.owner, w.local["late"], nil, func(*pgxpool.Conn) error {
		if err := w.h.withPublishLocks(ctx, w.owner, w.local["child"], nil, func(*pgxpool.Conn) error {
			go func() { done <- w.delete("root") }()
			if err := awaitAdvisoryWait(ctx, w.pool); err != nil {
				return err
			}
			execAsSystem(t, ctx, w.pool, "UPDATE transcripts SET parent_session_id = $2 WHERE id = $1", w.rows["late"].ID, w.local["grandchild"])
			return nil
		}); err != nil {
			return err
		}
		// The family's own locks are free now, so the deletion can only be
		// waiting for the late one, and must not have deleted anything.
		if err := awaitAdvisoryWait(ctx, w.pool); err != nil {
			return err
		}
		w.assertGone(t, nil)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case response := <-done:
		if response.Code != http.StatusOK {
			t.Fatalf("status %d: %s", response.Code, response.Body.String())
		}
	case <-ctx.Done():
		t.Fatal("the deletion did not finish")
	}
	w.assertGone(t, []string{"root", "child", "grandchild", "late"})
}

// A publish that began first finishes first: a session that gains its parent in
// a publish still running when the deletion starts goes too. The deletion waits
// for the lock every publish transaction takes, so its list of subagents is
// complete until it commits.
func TestDeletionWaitsForAPublishThatIsRunning_RealPostgres(t *testing.T) {
	w := newDeleteSubagentsWorld(t, append([]deleteSubagentsSession{{ID: "late"}}, deleteFamily...))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	publish, err := w.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = publish.Rollback(context.Background()) }()
	if err := sqlc.New(publish).LockPublishOwner(ctx, w.owner); err != nil {
		t.Fatal(err)
	}
	if _, err := publish.Exec(ctx, "SELECT set_config('app.actor_id', $1, true), set_config('app.transcript_writer_version', '1', true)", uuidFromPg(w.owner).String()); err != nil {
		t.Fatal(err)
	}
	if _, err := publish.Exec(ctx, "UPDATE transcripts SET parent_session_id = $2 WHERE id = $1", w.rows["late"].ID, w.local["grandchild"]); err != nil {
		t.Fatal(err)
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- w.delete("root") }()
	for waiting := false; !waiting; {
		select {
		case response := <-done:
			t.Fatalf("the deletion did not wait for the publish: status %d: %s", response.Code, response.Body.String())
		case <-ctx.Done():
			t.Fatal("the deletion never waited for the publish")
		case <-time.After(10 * time.Millisecond):
		}
		if err := w.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock' AND wait_event <> 'advisory')`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	if err := publish.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if response := <-done; response.Code != http.StatusOK {
		t.Fatalf("status %d: %s", response.Code, response.Body.String())
	}
	w.assertGone(t, []string{"root", "child", "grandchild", "late"})
}

// The owner is checked three times: for the request, again under the publish
// locks, and again on each locked row. Each check is reached here on its own, so
// that none of them hides that another is missing.
func TestAStrangerDeletesNothing_RealPostgres(t *testing.T) {
	w := newDeleteSubagentsWorld(t, []deleteSubagentsSession{
		{ID: "root", Visibility: "public"},
		{ID: "child", Parent: "root", Visibility: "public"},
		{ID: "grandchild", Parent: "child", Visibility: "public"},
	})
	ctx := context.Background()
	refuse := func(t *testing.T, status int) {
		t.Helper()
		if status != http.StatusForbidden {
			t.Errorf("status %d, want 403", status)
		}
		w.assertGone(t, nil)
	}
	t.Run("a parent and a subagent", func(t *testing.T) {
		for _, id := range []string{"root", "child"} {
			refuse(t, w.deleteAs(ctx, w.stranger, id).Code)
		}
	})
	t.Run("the request alone", func(t *testing.T) {
		// Without a store an owner is told so, with 503. A stranger is refused first.
		alone := *w
		alone.h = &Handler{cfg: minimalConfig(), pool: w.pool, queries: w.h.queries}
		refuse(t, alone.deleteAs(ctx, w.stranger, "root").Code)
	})
	t.Run("under the publish locks", func(t *testing.T) {
		var deletion transcriptDeletion
		if err := w.h.withPublishLocks(ctx, w.stranger, w.local["root"], nil, func(conn *pgxpool.Conn) error {
			deletion = w.h.deleteTranscriptLocked(ctx, conn, &AuthUser{ID: uuidFromPg(w.stranger)}, w.rows["root"].ID, []string{w.local["root"]})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		refuse(t, deletion.status)
	})
	t.Run("on the locked row", func(t *testing.T) {
		if err := w.h.inTxAs(ctx, w.stranger, func(q Querier) error {
			_, err := lockOwnedTranscript(ctx, q, w.stranger, w.rows["root"].ID)
			return err
		}); !errors.Is(err, errGenerationGone) {
			t.Fatalf("a stranger locked the row: %v", err)
		}
	})
}

// The rows are gone when the content is removed, so a client that hangs up
// then must not stop it.
func TestContentIsRemovedAfterTheClientHangsUp_RealPostgres(t *testing.T) {
	w := newDeleteSubagentsWorld(t, deleteFamily)
	ctx, hangUp := context.WithCancel(context.Background())
	defer hangUp()
	w.blobs.beforeDelete = hangUp
	w.deleteAs(ctx, w.owner, "root")
	if ctx.Err() == nil {
		t.Fatal("the client never hung up")
	}
	w.assertGone(t, []string{"root", "child", "grandchild"})
}

func TestDeletionDropsTheCachedContentOfEveryTranscript_RealPostgres(t *testing.T) {
	unrelated := deleteSubagentsSession{ID: "unrelated"}
	w := newDeleteSubagentsWorld(t, append([]deleteSubagentsSession{unrelated}, deleteFamily...))
	w.h.contentCache = newTranscriptContentCache(transcriptContentCacheConfig{})
	keys := map[string]transcriptCacheKey{}
	for id := range w.rows {
		key := cacheTestKey(len(keys))
		key.ID = uuidFromPg(w.rows[id].ID)
		opened := cacheTestOpened(t, key, 512, 0)
		load := func(context.Context) (*openedTranscript, error) { return opened, nil }
		if _, err := w.h.contentCache.Acquire(context.Background(), key, transcriptCacheLoad{Owner: uuidFromPg(w.owner), Weight: 512}, load); err != nil {
			t.Fatalf("cache %s: %v", id, err)
		}
		if keys[id] = key; !w.h.contentCache.has(key) {
			t.Fatalf("%s was not cached", id)
		}
	}
	if response := w.delete("root"); response.Code != http.StatusOK {
		t.Fatalf("status %d: %s", response.Code, response.Body.String())
	}
	for id, key := range keys {
		if cached := w.h.contentCache.has(key); cached != (id == unrelated.ID) {
			t.Errorf("%s: cached = %v after the deletion", id, cached)
		}
	}
}

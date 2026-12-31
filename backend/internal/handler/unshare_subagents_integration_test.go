//go:build integration

package handler

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

//go:embed testdata/unshare-subagents.yaml
var unshareSubagentsYAML []byte

type unshareSubagentsState struct {
	Visibility string            `yaml:"visibility"`
	In         map[string]string `yaml:"in"`
}

type unshareSubagentsSession struct {
	ID         string                 `yaml:"id"`
	Parent     string                 `yaml:"parent"`
	Owner      string                 `yaml:"owner"`
	SameIDAs   string                 `yaml:"same_id_as"`
	Visibility string                 `yaml:"visibility"`
	In         map[string]string      `yaml:"in"`
	Then       *unshareSubagentsState `yaml:"then"`
}

func (s unshareSubagentsSession) before() unshareSubagentsState {
	return unshareSubagentsState{Visibility: s.Visibility, In: s.In}
}

func (s unshareSubagentsSession) after() unshareSubagentsState {
	if s.Then == nil {
		return s.before()
	}
	return *s.Then
}

type unshareSubagentsCase struct {
	Name     string                    `yaml:"name"`
	Sessions []unshareSubagentsSession `yaml:"sessions"`
	Act      string                    `yaml:"act"`
	On       string                    `yaml:"on"`
}

var requiredUnshareSubagentsCases = []string{
	"taking_out_a_transcript_without_subagents",
	"subagents_leave_at_every_depth",
	"a_subagent_under_one_that_was_never_shared_leaves_too",
	"a_subagent_that_waits_for_approval_leaves_too",
	"a_subagent_stays_in_another_collective",
	"the_transcript_stays_in_another_collective_with_its_subagents",
	"a_public_subagent_leaves_and_stays_public",
	"a_private_subagent_that_the_collective_holds_leaves_too",
	"someone_elses_subagent_stays",
	"taking_out_a_subagent_keeps_what_started_it",
	"sessions_that_name_each_other_are_not_each_others_subagents",
	"subagents_left_behind_earlier_leave_when_it_is_taken_out_again",
	"making_it_private_makes_its_subagents_private",
	"making_it_private_leaves_a_subagent_in_a_collective_of_its_own",
	"a_collective_that_rejected_a_subagent_does_not_keep_it_shared",
	"making_it_private_leaves_a_public_subagent_public",
	"making_it_private_leaves_someone_elses_subagent",
	"saving_a_transcript_that_is_already_private_changes_no_subagent",
	"leaving_takes_out_subagents_with_everything_else",
}

func loadUnshareSubagentsCases(t *testing.T) map[string]unshareSubagentsCase {
	t.Helper()
	document, err := decodeFixtureDocument[struct {
		Cases []unshareSubagentsCase `yaml:"cases"`
	}](unshareSubagentsYAML)
	if err != nil {
		t.Fatalf("the unshare cases: %v", err)
	}
	cases := map[string]unshareSubagentsCase{}
	present := map[string]struct{}{}
	for _, c := range document.Cases {
		if _, seen := cases[c.Name]; seen {
			t.Fatalf("duplicate case %q", c.Name)
		}
		cases[c.Name], present[c.Name] = c, struct{}{}
	}
	assertExactTitleFixtureNames(t, "unshare-subagents", present, requiredUnshareSubagentsCases)
	return cases
}

// unshareSubagentsWorld is one case's sessions in two collectives of someone
// else. I am a contributor of both.
type unshareSubagentsWorld struct {
	*deleteSubagentsWorld
	sessions []unshareSubagentsSession
	groups   map[string]pgtype.UUID
	auditSeq int64
}

func newUnshareSubagentsWorld(t *testing.T, sessions []unshareSubagentsSession) *unshareSubagentsWorld {
	t.Helper()
	ctx := context.Background()
	published := []deleteSubagentsSession{}
	for _, s := range sessions {
		published = append(published, deleteSubagentsSession{ID: s.ID, Parent: s.Parent, Owner: s.Owner, SameIDAs: s.SameIDAs, Visibility: s.Visibility})
	}
	w := &unshareSubagentsWorld{deleteSubagentsWorld: newDeleteSubagentsWorld(t, published), sessions: sessions, groups: map[string]pgtype.UUID{}}
	for _, name := range []string{"lab", "club"} {
		var group pgtype.UUID
		if err := w.pool.QueryRow(ctx, `INSERT INTO groups (name, created_by) VALUES ($1, $2) RETURNING id`, name+"-"+uuid.NewString(), w.stranger).Scan(&group); err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		if _, err := w.pool.Exec(ctx, `INSERT INTO group_members (group_id, user_id, role, origin) VALUES ($1, $2, 'contributor', 'legacy')`, group, w.owner); err != nil {
			t.Fatalf("join %s: %v", name, err)
		}
		w.groups[name] = group
	}
	for _, s := range sessions {
		for name, status := range s.In {
			if _, err := w.pool.Exec(ctx, `INSERT INTO transcript_share_attempts (transcript_id, group_id, event_num, status) VALUES ($1, $2, 1, $3)`, w.rows[s.ID].ID, w.groups[name], status); err != nil {
				t.Fatalf("share %s with %s: %v", s.ID, name, err)
			}
		}
	}
	if err := w.pool.QueryRow(ctx, `SELECT COALESCE(max(seq), 0) FROM transcript_governance_events_audit`).Scan(&w.auditSeq); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *unshareSubagentsWorld) act(user pgtype.UUID, act, on string) *httptest.ResponseRecorder {
	id := uuidFromPg(w.rows[on].ID).String()
	lab := uuidFromPg(w.groups["lab"]).String()
	serve := func(handle http.HandlerFunc, method, target, body string, params ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		route := chi.NewRouteContext()
		for i := 0; i < len(params); i += 2 {
			route.URLParams.Add(params[i], params[i+1])
		}
		r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, route))
		response := httptest.NewRecorder()
		handle(response, r.WithContext(withUserID(r.Context(), uuidFromPg(user))))
		return response
	}
	switch act {
	case "delete_it":
		return serve(w.h.DeleteTranscript, http.MethodDelete, "/", "", "id", id)
	case "approve":
		return serve(w.h.ReviewShare, http.MethodPatch, "/", `{"status":"approved"}`, "id", lab, "transcriptID", id)
	case "take_out":
		return serve(w.h.UnshareTranscript, http.MethodDelete, "/", "", "id", id, "groupID", lab)
	case "make_private":
		return serve(w.h.UpdateTranscript, http.MethodPatch, "/", `{"visibility":"private"}`, "id", id)
	case "leave":
		return serve(w.h.RemoveGroupMember, http.MethodDelete, "/?retract=true", "", "id", lab, "userID", uuidFromPg(user).String())
	default:
		panic("no such act: " + act)
	}
}

// assertStates checks every session of the world: its visibility, which
// collectives hold it by the ledger and by the derived rows, and that the audit
// has one change by me for a visibility that moved, and none for any other.
func (w *unshareSubagentsWorld) assertStates(t *testing.T, want func(unshareSubagentsSession) unshareSubagentsState) {
	t.Helper()
	ctx := context.Background()
	names := map[pgtype.UUID]string{}
	for name, id := range w.groups {
		names[id] = name
	}
	for _, s := range w.sessions {
		id, state := w.rows[s.ID].ID, want(s)
		if got := readTranscriptVisibility(t, ctx, w.pool, id); got != state.Visibility {
			t.Errorf("%s: visibility = %q, want %q", s.ID, got, state.Visibility)
		}
		for source, query := range map[string]string{
			"the ledger": `SELECT group_id, status FROM (SELECT DISTINCT ON (group_id) group_id, status FROM transcript_share_attempts
				WHERE transcript_id = $1 ORDER BY group_id, event_num DESC) latest WHERE status IN ('pending', 'approved', 'rejected')`,
			"the derived rows": `SELECT group_id, status FROM transcript_shares WHERE transcript_id = $1`,
		} {
			rows, err := w.pool.Query(ctx, query, id)
			if err != nil {
				t.Fatal(err)
			}
			held := map[string]string{}
			for rows.Next() {
				var group pgtype.UUID
				var status string
				if err := rows.Scan(&group, &status); err != nil {
					t.Fatal(err)
				}
				held[names[group]] = status
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(held, state.In) {
				t.Errorf("%s: %s say it is in %v, want %v", s.ID, source, held, state.In)
			}
		}
		moved := 0
		if state.Visibility != s.Visibility {
			moved = 1
		}
		var events, mine int
		if err := w.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE event_type = 'visibility_changed' AND changed_by = $3)
			FROM transcript_governance_events_audit WHERE transcript_id = $1 AND seq > $2`, id, w.auditSeq, w.owner).Scan(&events, &mine); err != nil {
			t.Fatal(err)
		}
		if events != moved || mine != moved {
			t.Errorf("%s: %d recorded changes, %d of them my visibility change, want %d", s.ID, events, mine, moved)
		}
	}
}

func TestSubagentsFollowTheTranscriptThatStartedThem_RealPostgres(t *testing.T) {
	for name, c := range loadUnshareSubagentsCases(t) {
		t.Run(name, func(t *testing.T) {
			w := newUnshareSubagentsWorld(t, c.Sessions)
			w.assertStates(t, unshareSubagentsSession.before)
			for _, turn := range []string{"first", "repeat"} {
				if response := w.act(w.owner, c.Act, c.On); response.Code != http.StatusOK {
					t.Fatalf("%s: status %d: %s", turn, response.Code, response.Body.String())
				}
				w.assertStates(t, unshareSubagentsSession.after)
			}
		})
	}
}

// unshareFamily is taken out of the lab, or made private, whole.
func unshareFamily(act string) []unshareSubagentsSession {
	gone := &unshareSubagentsState{Visibility: "private", In: map[string]string{}}
	if act == "make_private" {
		gone.In = map[string]string{"lab": "approved"}
	}
	in := map[string]string{"lab": "approved"}
	return []unshareSubagentsSession{
		{ID: "root", Visibility: "shared", In: in, Then: gone},
		{ID: "child", Parent: "root", Visibility: "shared", In: in, Then: gone},
		{ID: "grandchild", Parent: "child", Visibility: "shared", In: in, Then: gone},
	}
}

var unshareFamilyActs = []string{"take_out", "make_private"}

func TestUnshareThatFailsHalfWayChangesNothing_RealPostgres(t *testing.T) {
	for _, act := range unshareFamilyActs {
		t.Run(act, func(t *testing.T) {
			w := newUnshareSubagentsWorld(t, unshareFamily(act))
			ctx := context.Background()
			// Ids are random, so refuse the subagent that is changed last: every
			// other one has been changed by then.
			last := w.rows["child"].ID
			if id := w.rows["grandchild"].ID; bytes.Compare(id.Bytes[:], last.Bytes[:]) > 0 {
				last = id
			}
			name := "unshare_failure_" + strings.ReplaceAll(uuidFromPg(last).String(), "-", "")
			installRepublishFailureTrigger(t, ctx, w.pool, name, `CREATE TRIGGER `+name+` BEFORE UPDATE OF visibility ON transcripts FOR EACH ROW
				WHEN (OLD.id = '`+uuidFromPg(last).String()+`') EXECUTE FUNCTION `+name+`()`)
			if response := w.act(w.owner, act, "root"); response.Code != http.StatusInternalServerError {
				t.Fatalf("status %d: %s, want 500", response.Code, response.Body.String())
			}
			w.assertStates(t, unshareSubagentsSession.before)
			if _, err := w.pool.Exec(ctx, `DROP TRIGGER `+name+` ON transcripts`); err != nil {
				t.Fatal(err)
			}
			if response := w.act(w.owner, act, "root"); response.Code != http.StatusOK {
				t.Fatalf("retry: status %d: %s, want 200", response.Code, response.Body.String())
			}
			w.assertStates(t, unshareSubagentsSession.after)
		})
	}
}

func TestTwoUnsharesAtOnceChangeOnce_RealPostgres(t *testing.T) {
	for _, act := range unshareFamilyActs {
		// The second one asks for the same transcript, or for a subagent of it.
		for _, second := range []string{"root", "child"} {
			t.Run(act+"/"+second, func(t *testing.T) {
				w := newUnshareSubagentsWorld(t, unshareFamily(act))
				codes := make([]int, 2)
				start := make(chan struct{})
				var both sync.WaitGroup
				for i, id := range []string{"root", second} {
					both.Add(1)
					go func() {
						defer both.Done()
						<-start
						codes[i] = w.act(w.owner, act, id).Code
					}()
				}
				close(start)
				both.Wait()
				if codes[0] != http.StatusOK || codes[1] != http.StatusOK {
					t.Fatalf("statuses %v, want 200 twice", codes)
				}
				w.assertStates(t, unshareSubagentsSession.after)
			})
		}
	}
}

func TestAStrangerUnsharesNothing_RealPostgres(t *testing.T) {
	for _, act := range unshareFamilyActs {
		for _, on := range []string{"root", "child"} {
			t.Run(act+"/"+on, func(t *testing.T) {
				w := newUnshareSubagentsWorld(t, unshareFamily(act))
				if response := w.act(w.stranger, act, on); response.Code != http.StatusForbidden {
					t.Errorf("status %d: %s, want 403", response.Code, response.Body.String())
				}
				w.assertStates(t, unshareSubagentsSession.before)
			})
		}
	}
}

// A session that becomes a subagent while the change waits for its locks follows
// too, and only once the change holds that session's own publish lock.
func TestUnshareLocksASubagentItFindsLate_RealPostgres(t *testing.T) {
	for _, act := range unshareFamilyActs {
		t.Run(act, func(t *testing.T) {
			family := unshareFamily(act)
			late := family[0]
			late.ID = "late"
			w := newUnshareSubagentsWorld(t, append(family, late))
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			done := make(chan *httptest.ResponseRecorder, 1)
			if err := w.h.withPublishLocks(ctx, w.owner, w.local["late"], nil, func(*pgxpool.Conn) error {
				if err := w.h.withPublishLocks(ctx, w.owner, w.local["child"], nil, func(*pgxpool.Conn) error {
					go func() { done <- w.act(w.owner, act, "root") }()
					if err := awaitAdvisoryWait(ctx, w.pool); err != nil {
						return err
					}
					execAsSystem(t, ctx, w.pool, "UPDATE transcripts SET parent_session_id = $2 WHERE id = $1", w.rows["late"].ID, w.local["grandchild"])
					return nil
				}); err != nil {
					return err
				}
				// The family's own locks are free now, so the change can only be
				// waiting for the late one, and must not have changed anything.
				if err := awaitAdvisoryWait(ctx, w.pool); err != nil {
					return err
				}
				w.assertStates(t, unshareSubagentsSession.before)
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
				t.Fatal("the change did not finish")
			}
			w.assertStates(t, unshareSubagentsSession.after)
		})
	}
}

// A decision of a review names the person who decides, and so locks their
// account's row. The owner of a collective can decide their own waiting subagent
// while the transcript that started it is being deleted or taken out: neither
// may wait for the other while it holds what the other needs.
func TestAReviewDoesNotDeadlockWithAChangeToTheFamily_RealPostgres(t *testing.T) {
	for _, act := range []string{"delete_it", "take_out"} {
		t.Run(act, func(t *testing.T) {
			family := unshareFamily(act)
			family[1].In = map[string]string{"lab": "pending"}
			w := newUnshareSubagentsWorld(t, family)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if _, err := w.pool.Exec(ctx, `UPDATE group_members SET role = 'owner' WHERE group_id = $1 AND user_id = $2`, w.groups["lab"], w.owner); err != nil {
				t.Fatal(err)
			}
			// The change has its locks on the account, and waits for this row.
			hold, err := w.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = hold.Rollback(context.Background()) }()
			if _, err := hold.Exec(ctx, `SELECT id FROM transcripts WHERE id = $1 FOR UPDATE`, w.rows["root"].ID); err != nil {
				t.Fatal(err)
			}
			changed := make(chan *httptest.ResponseRecorder, 1)
			go func() { changed <- w.act(w.owner, act, "root") }()
			awaitRowWait(t, ctx, w.pool)

			reviewed := make(chan *httptest.ResponseRecorder, 1)
			go func() { reviewed <- w.act(w.owner, "approve", "child") }()
			// A review may wait for the collective's authority, which a change to
			// its shares holds, but not in a circle: both answer 200.
			var review *httptest.ResponseRecorder
			select {
			case review = <-reviewed:
			case <-time.After(500 * time.Millisecond):
			}
			if err := hold.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			if response := <-changed; response.Code != http.StatusOK {
				t.Fatalf("the change: status %d: %s", response.Code, response.Body.String())
			}
			if review == nil {
				review = <-reviewed
			}
			if review.Code != http.StatusOK {
				t.Errorf("the review: status %d: %s", review.Code, review.Body.String())
			}
			if act == "delete_it" {
				w.assertGone(t, []string{"root", "child", "grandchild"})
			} else {
				w.assertStates(t, unshareSubagentsSession.after)
			}
		})
	}
}

// A batch review and the change write the same submissions, each in its own
// order. The collective's authority lock keeps one waiting for the other.
func TestAChangeAndABatchReviewOfTheFamilyDoNotCollide_RealPostgres(t *testing.T) {
	for _, act := range []string{"take_out", "make_private"} {
		t.Run(act, func(t *testing.T) {
			for round := range 12 {
				family := []unshareSubagentsSession{{ID: "root", Visibility: "shared", In: map[string]string{"lab": "approved"}}}
				ids := []string{"root"}
				// Taken out of the lab in both acts: the club holds it as well.
				in := map[string]string{"lab": "pending", "club": "approved"}
				for i := range 12 {
					id := "child-" + string(rune('a'+i))
					family = append(family, unshareSubagentsSession{ID: id, Parent: "root", Visibility: "shared", In: in,
						Then: &unshareSubagentsState{Visibility: "shared", In: map[string]string{"club": "approved"}}})
					ids = append(ids, id)
				}
				family[0].Then = &unshareSubagentsState{Visibility: "private", In: map[string]string{}}
				if act == "make_private" {
					family[0].Then.In = family[0].In
				}
				w := newUnshareSubagentsWorld(t, family)
				if _, err := w.pool.Exec(context.Background(), `INSERT INTO group_members (group_id, user_id, role, origin) VALUES ($1, $2, 'owner', 'legacy')`, w.groups["lab"], w.stranger); err != nil {
					t.Fatal(err)
				}
				var changed, reviewed *httptest.ResponseRecorder
				start := make(chan struct{})
				var both sync.WaitGroup
				both.Add(2)
				go func() { defer both.Done(); <-start; changed = w.act(w.owner, act, "root") }()
				go func() { defer both.Done(); <-start; reviewed = w.batchApprove(ids[1:]) }()
				close(start)
				both.Wait()
				if changed.Code != http.StatusOK || reviewed.Code != http.StatusOK {
					t.Fatalf("round %d: the change %d %s, the review %d %s", round, changed.Code, changed.Body.String(), reviewed.Code, reviewed.Body.String())
				}
				w.assertStates(t, unshareSubagentsSession.after)
			}
		})
	}
}

// batchApprove approves the sessions in the lab, last one first, as its owner.
func (w *unshareSubagentsWorld) batchApprove(ids []string) *httptest.ResponseRecorder {
	request := batchReviewRequest{Status: string(ShareStatusApproved)}
	for _, id := range slices.Backward(ids) {
		request.TranscriptIDs = append(request.TranscriptIDs, uuidFromPg(w.rows[id].ID).String())
	}
	body, err := json.Marshal(request)
	if err != nil {
		panic(err)
	}
	r := withChiURLParam(httptest.NewRequest(http.MethodPatch, "/", bytes.NewReader(body)), "id", uuidFromPg(w.groups["lab"]).String())
	response := httptest.NewRecorder()
	w.h.BatchReviewShares(response, r.WithContext(withUserID(r.Context(), uuidFromPg(w.stranger))))
	return response
}

// The change waits for whoever decides in a collective it takes submissions from.
func TestUnshareWaitsForTheCollectivesAuthority_RealPostgres(t *testing.T) {
	for _, act := range unshareFamilyActs {
		t.Run(act, func(t *testing.T) {
			w := newUnshareSubagentsWorld(t, unshareFamily(act))
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			done := make(chan *httptest.ResponseRecorder, 1)
			if err := w.h.inCollectiveAuthorityTx(ctx, nil, w.stranger, []pgtype.UUID{w.groups["lab"]}, func(ctx context.Context, _ Querier) error {
				go func() { done <- w.act(w.owner, act, "root") }()
				if err := awaitAdvisoryWait(ctx, w.pool); err != nil {
					return err
				}
				w.assertStates(t, unshareSubagentsSession.before)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if response := <-done; response.Code != http.StatusOK {
				t.Fatalf("status %d: %s", response.Code, response.Body.String())
			}
			w.assertStates(t, unshareSubagentsSession.after)
		})
	}
}

// awaitRowWait returns once a session waits for a lock that is not advisory.
func awaitRowWait(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	for waiting := false; !waiting; time.Sleep(10 * time.Millisecond) {
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock' AND wait_event <> 'advisory')`).Scan(&waiting); err != nil {
			t.Fatalf("nothing waited for the row: %v", err)
		}
	}
}

func TestUnshareDropsTheCachedContentOfEverySubagent_RealPostgres(t *testing.T) {
	for _, act := range unshareFamilyActs {
		t.Run(act, func(t *testing.T) {
			unrelated := unshareSubagentsSession{ID: "unrelated", Visibility: "private"}
			w := newUnshareSubagentsWorld(t, append(unshareFamily(act), unrelated))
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
				keys[id] = key
			}
			if response := w.act(w.owner, act, "root"); response.Code != http.StatusOK {
				t.Fatalf("status %d: %s", response.Code, response.Body.String())
			}
			for id, key := range keys {
				if cached := w.h.contentCache.has(key); cached != (id == unrelated.ID) {
					t.Errorf("%s: cached = %v afterwards", id, cached)
				}
			}
		})
	}
}

// A pull request's check says whether anyone besides the author can read what is
// attached. An attached subagent that becomes private with the transcript that
// started it changes that answer.
func TestUnshareRefreshesTheCheckOfAnAttachedSubagent_RealPostgres(t *testing.T) {
	for i, act := range unshareFamilyActs {
		t.Run(act, func(t *testing.T) {
			ctx := context.Background()
			attached := newSharedAttachedWorld(t, int64(992081+10*i), false, "informational")
			postedNow(attached.fake).assertListed(t, false, "success")
			owner := attached.owner.PgID()
			localID := uuid.NewString()
			if outcome := mountedCleanupPublish(t, ctx, attached.h, owner, localID, "what started it"); outcome.status != http.StatusCreated {
				t.Fatalf("publish the parent: status %d: %s", outcome.status, outcome.body)
			}
			parent := cleanupFixtureTranscript(t, ctx, sqlc.New(attached.pool), owner, localID)
			t.Cleanup(func() { purgeAuditRows(t, context.Background(), attached.pool, []pgtype.UUID{parent.ID}) })
			execAsSystem(t, ctx, attached.pool, "UPDATE transcripts SET parent_session_id = $2 WHERE id = $1", attached.transcriptID, localID)
			execAsSystem(t, ctx, attached.pool, "UPDATE transcripts SET visibility = 'shared' WHERE id = $1", parent.ID)
			if _, err := attached.pool.Exec(ctx, `INSERT INTO transcript_share_attempts (transcript_id, group_id, event_num, status) VALUES ($1, $2, 1, 'approved')`, parent.ID, attached.groupID); err != nil {
				t.Fatal(err)
			}
			w := &unshareSubagentsWorld{
				deleteSubagentsWorld: &deleteSubagentsWorld{h: attached.h, rows: map[string]sqlc.Transcript{"root": parent}},
				groups:               map[string]pgtype.UUID{"lab": attached.groupID},
			}
			if response := w.act(owner, act, "root"); response.Code != http.StatusOK {
				t.Fatalf("status %d: %s", response.Code, response.Body.String())
			}
			if visibility := readTranscriptVisibility(t, ctx, attached.pool, attached.transcriptID); visibility != dbVisibilityPrivate {
				t.Fatalf("the attached subagent is %s, want private", visibility)
			}
			postedNow(attached.fake).assertListed(t, false, "neutral")
		})
	}
}

//go:build integration

package handler

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/peasant-labs/schema"
	"github.com/peasant-labs/village/backend/internal/config"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

// Reads through a collective whose data_access is public, on real PostgreSQL
// and the encrypted store, through the production read and list handlers. The
// grant lives in SQL rows (share status, collective policy, visibility) and in
// the one read policy every route calls, so only a real-database read observes
// it. Shares are written as attempts, the documented fixture path; the
// collective policy flip goes through the real PATCH handler.
//
// The driver mounts the handlers on its own mux and injects the viewer, so it
// does not prove the session middleware. internal/router
// TestSegmentedReadJourneyThroughProductionRouter reads a public-collective
// transcript anonymously through router.New, which proves that wiring.

//go:embed testdata/public-collective-reads.yaml
var publicCollectiveReadsYAML []byte

type publicCollectiveRoute struct {
	Method string `yaml:"method"`
	Suffix string `yaml:"suffix"`
}

type publicCollectiveSpec struct {
	DataAccess string                     `yaml:"data_access"`
	Share      string                     `yaml:"share"`
	Submitted  publicCollectiveSubmission `yaml:"submitted"`
}

type publicCollectiveListExpect struct {
	Rows             []string `yaml:"rows"`
	Count            int32    `yaml:"count"`
	PullRequestCount int32    `yaml:"pull_request_count"`
	// UnreadableAggregates, when set, asserts the base behaviour kept for a
	// viewer the view_collective_page row refuses: can_read is false, no row is
	// listed, and the stats, models and contributors aggregates are still
	// served, each counting this many transcripts.
	UnreadableAggregates *int32 `yaml:"unreadable_aggregates"`
}

// The fixture's own closed vocabularies. Each case field decodes into one of
// these sets, and the driver switches over their members.

// publicCollectiveFamily selects which surfaces a case reads.
type publicCollectiveFamily string

const (
	familyRead        publicCollectiveFamily = "read"
	familyPull        publicCollectiveFamily = "pull"
	familyList        publicCollectiveFamily = "list"
	familyPendingList publicCollectiveFamily = "pending-list"
	// familyGlobalList reads the global lists: the flat list, its grouped
	// view and the project page. They ask list_transcript_globally (the owner
	// and member alternatives only), for an approved share only, plus the
	// collective owner's view of any share.
	familyGlobalList publicCollectiveFamily = "global-list"
)

// publicCollectiveGlobalRoute is one read of a global list, narrowed to the
// subject's owner, repository or project so the rows of other tests sharing
// the database never appear.
type publicCollectiveGlobalRoute string

const (
	globalFlatByOwner         publicCollectiveGlobalRoute = "flat-by-owner"
	globalGroupedByOwner      publicCollectiveGlobalRoute = "grouped-by-owner"
	globalFlatByRepository    publicCollectiveGlobalRoute = "flat-by-repository"
	globalGroupedByRepository publicCollectiveGlobalRoute = "grouped-by-repository"
	globalProjectPage         publicCollectiveGlobalRoute = "project-page"
)

// publicCollectiveRouteSet selects which web read routes a read case reads:
// all of read_routes, or core_routes when the field is empty.
type publicCollectiveRouteSet string

const routeSetAll publicCollectiveRouteSet = "all"

// publicCollectiveViewer is who reads in a case.
type publicCollectiveViewer string

const (
	viewerAnonymous     publicCollectiveViewer = "anonymous"
	viewerNonmember     publicCollectiveViewer = "nonmember"
	viewerPendingMember publicCollectiveViewer = "pending-member"
	viewerMember        publicCollectiveViewer = "member"
	// viewerSelfJoiner holds role contributor: a member who joined by their
	// own act.
	viewerSelfJoiner      publicCollectiveViewer = "self-joiner"
	viewerCollectiveOwner publicCollectiveViewer = "collective-owner"
)

// publicCollectiveOutcome is the answer a read or pull case expects.
type publicCollectiveOutcome string

const (
	outcomeOK       publicCollectiveOutcome = "ok"
	outcomeNotFound publicCollectiveOutcome = "not_found"
)

// publicCollectiveSubmission is when the subject was submitted against the
// collective's data_access; the fixture header defines each member.
type publicCollectiveSubmission string

const (
	submittedUnderPolicy         publicCollectiveSubmission = ""
	submittedAfterPublic         publicCollectiveSubmission = "after-public"
	submittedBeforePublic        publicCollectiveSubmission = "before-public"
	submittedPendingBeforePublic publicCollectiveSubmission = "pending-before-public"
	submittedBeforeConsentRecord publicCollectiveSubmission = "before-consent-record"
)

// publicCollectiveStep is a change a case makes before it reads.
type publicCollectiveStep string

const (
	stepPatchMembersOnly  publicCollectiveStep = "patch-data-access-members-only"
	stepAttachPullRequest publicCollectiveStep = "attach-pull-request"
	// stepFailMembershipRead makes every membership read of the collective
	// page fail with a database fault, as a lost connection would.
	stepFailMembershipRead publicCollectiveStep = "fail-membership-read"
)

type publicCollectiveCase struct {
	Name        string                   `yaml:"name"`
	Family      publicCollectiveFamily   `yaml:"family"`
	Routes      publicCollectiveRouteSet `yaml:"routes"`
	Collectives []publicCollectiveSpec   `yaml:"collectives"`
	Visibility  string                   `yaml:"visibility"`
	Viewer      publicCollectiveViewer   `yaml:"viewer"`
	Steps       []publicCollectiveStep   `yaml:"steps"`
	ExtraRows   []struct {
		Visibility string `yaml:"visibility"`
	} `yaml:"extra_rows"`
	Expect     publicCollectiveOutcome     `yaml:"expect"`
	ExpectList *publicCollectiveListExpect `yaml:"expect_list"`
}

type publicCollectiveFixture struct {
	ReadRoutes   []publicCollectiveRoute       `yaml:"read_routes"`
	CoreRoutes   []string                      `yaml:"core_routes"`
	PullRoutes   []publicCollectiveRoute       `yaml:"pull_routes"`
	ListRoutes   []string                      `yaml:"list_routes"`
	GlobalRoutes []publicCollectiveGlobalRoute `yaml:"global_routes"`
	Cases        []publicCollectiveCase        `yaml:"cases"`
}

var requiredPublicCollectiveReads = []string{
	"public-approved-anonymous-reads", "public-approved-nonmember-reads", "public-approved-pending-member-reads",
	"public-pending-anonymous-404", "public-rejected-nonmember-404", "public-withdrawn-anonymous-404",
	"public-approved-private-row-anonymous-404", "members-only-approved-anonymous-404", "members-only-approved-nonmember-404",
	"contributors-approved-anonymous-404", "contributors-approved-nonmember-404", "members-only-approved-member-still-reads",
	"one-public-of-two-collectives-anonymous-reads", "public-flipped-back-revokes-anonymous", "public-flipped-back-revokes-nonmember",
	"public-approved-nonmember-pull-404",
	"public-list-anonymous-lists-shared-row", "public-list-nonmember-lists-shared-row",
	"public-list-anonymous-excludes-private-row", "public-list-nonmember-excludes-private-row",
	"members-only-list-member-excludes-private-row", "members-only-list-collective-owner-excludes-private-row",
	"public-list-anonymous-excludes-pending-row", "members-only-list-anonymous-lists-nothing",
	"public-list-anonymous-with-attached-pull-request", "public-list-anonymous-private-row-pull-request-not-counted",
	"public-list-anonymous-lists-shared-row-beside-private-row", "pending-review-collective-owner-lists-shared-row", "pending-review-collective-owner-excludes-private-row",
	"public-revoked-anonymous-404", "public-list-flipped-back-revokes-anonymous",
	"public-list-flipped-back-revokes-nonmember", "contributors-list-anonymous-lists-nothing",
	"approved-after-switch-to-public-anonymous-reads", "approved-before-switch-to-public-anonymous-404",
	"approved-before-switch-to-public-nonmember-404", "approved-before-switch-to-public-member-still-reads",
	"submitted-before-switch-approved-after-anonymous-404", "already-public-at-deploy-old-approval-anonymous-404",
	"already-public-at-deploy-old-approval-nonmember-404", "approved-before-switch-to-public-pull-404",
	"public-list-anonymous-excludes-approval-before-switch", "public-list-pending-member-excludes-approval-before-switch",
	"public-list-member-lists-approval-before-switch", "public-list-anonymous-excludes-old-approval-at-deploy",
	"public-list-anonymous-lists-public-row-approved-before-switch",
	"public-list-member-counts-the-pull-request-of-an-approval-before-switch",
	// the owner and member alternatives on the web reads and the collective page
	"self-joiner-of-a-members-only-collective-lists-nothing", "members-only-approved-self-joiner-404",
	"contributors-list-self-joiner-lists-shared-row", "members-only-approved-pending-member-404",
	"collective-owner-still-previews",
	"stray-read-value-anonymous-404", "stray-read-value-nonmember-404", "stray-read-value-pending-member-404",
	"stray-read-value-member-reads", "stray-read-value-self-joiner-404", "stray-read-value-collective-owner-reads",
	"stray-read-value-list-member-lists-shared-row", "stray-read-value-list-self-joiner-lists-nothing",
	"stray-read-value-list-collective-owner-lists-shared-row",
	// the global lists
	"global-lists-member-lists-an-approved-row", "global-lists-self-joiner-of-a-members-only-collective-lists-nothing",
	"join-request-lists-nothing", "join-request-in-a-public-collective-lists-nothing",
	"global-lists-hide-a-pending-submission", "global-lists-hide-a-rejected-submission",
	"global-lists-keep-the-collective-owners-view", "global-lists-drop-the-collective-owners-view-of-a-rejected-submission",
	"global-lists-do-not-carry-collective-is-public-anonymous", "global-lists-do-not-carry-collective-is-public-nonmember",
	"global-lists-public-collective-member-lists-an-approved-row",
	"stray-read-value-global-member-lists-the-row", "stray-read-value-global-collective-owner-lists-the-row",
	"contributors-approved-self-joiner-reads", "global-lists-self-joiner-in-a-contributors-collective-lists-an-approved-row",
	"stray-read-value-global-anonymous-lists-nothing", "stray-read-value-global-nonmember-lists-nothing",
	"unreadable-page-serves-aggregates-and-no-rows",
	"membership-fault-serves-the-page-unreadable",
	"global-lists-anonymous-members-only-lists-nothing", "global-lists-anonymous-contributors-lists-nothing",
}

func TestPublicCollectiveReads(t *testing.T) {
	fixture, err := decodeFixtureDocument[publicCollectiveFixture](publicCollectiveReadsYAML)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range fixture.Cases {
		names = append(names, c.Name)
	}
	want := slices.Clone(requiredPublicCollectiveReads)
	slices.Sort(names)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("public-collective-reads.yaml names %v, the manifest requires %v", names, want)
	}
	readRoutes := map[string]publicCollectiveRoute{}
	for _, route := range fixture.ReadRoutes {
		readRoutes[route.Suffix] = route
	}
	content, err := decodeFixtureDocument[struct {
		Content        string                       `yaml:"content"`
		HistoryContent string                       `yaml:"history_content"`
		Cases          []contentSourceEncryptedCase `yaml:"cases"`
	}](contentSourceEncryptedYAML)
	if err != nil {
		t.Fatal(err)
	}
	pool := publishLockPool(t, 8)
	t.Cleanup(pool.Close)
	objects := publishEvidenceObjects(t)

	for n, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			w := newOrderingWorld(t, pool, objects, 63000+n*4, []byte(content.Content))
			ctx := w.ctx
			h := w.handler
			newUser := func(k int, role string) pgtype.UUID {
				id := pullInsertUser(t, ctx, pool, int64(7_300_000+n*10+k), "pcr-"+role+"-"+uuid.NewString()[:8])
				t.Cleanup(func() { cleanupOwners(t, context.Background(), pool, id) })
				return id
			}
			curator := newUser(1, "curator")
			member := newUser(2, "member")
			pending := newUser(3, "pending")
			stranger := newUser(4, "stranger")
			selfJoiner := newUser(5, "self-joiner")
			var groups []pgtype.UUID
			for i, spec := range c.Collectives {
				group := pullInsertGroup(t, ctx, pool, curator, fmt.Sprintf("pcr-%d-%s", i, uuid.NewString()[:8]))
				t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DELETE FROM groups WHERE id=$1", group) })
				setDataAccess := func(value string) {
					t.Helper()
					if _, err := pool.Exec(ctx, "UPDATE groups SET data_access=$2 WHERE id=$1", group, value); err != nil {
						t.Fatal(err)
					}
				}
				pullAddMember(t, ctx, pool, group, curator, "owner")
				pullAddMember(t, ctx, pool, group, member, "member")
				pullAddMember(t, ctx, pool, group, pending, "pending")
				pullAddMember(t, ctx, pool, group, selfJoiner, "contributor")
				membersOnly := string(schema.VillageCollectiveDataAccessMembersOnly)
				switch spec.Submitted {
				case submittedUnderPolicy:
					setDataAccess(spec.DataAccess)
					pullShare(t, ctx, pool, w.id, group, spec.Share)
				case submittedAfterPublic:
					setDataAccess(membersOnly)
					setDataAccess(spec.DataAccess)
					pullShare(t, ctx, pool, w.id, group, spec.Share)
				case submittedBeforePublic:
					setDataAccess(membersOnly)
					pullShare(t, ctx, pool, w.id, group, spec.Share)
					setDataAccess(spec.DataAccess)
				case submittedPendingBeforePublic:
					setDataAccess(membersOnly)
					pullShare(t, ctx, pool, w.id, group, string(ShareStatusPending))
					setDataAccess(spec.DataAccess)
					if _, err := pool.Exec(ctx, `UPDATE transcript_share_attempts SET status=$3, decided_at=now(), decided_by=$4
						WHERE transcript_id=$1 AND group_id=$2 AND status='pending'`, w.id, group, spec.Share, curator); err != nil {
						t.Fatal(err)
					}
				case submittedBeforeConsentRecord:
					setDataAccess(spec.DataAccess)
					shareBeforeConsentRecord(t, ctx, pool, w.id, group, spec.Share)
				default:
					t.Fatalf("unknown submitted %q", spec.Submitted)
				}
				groups = append(groups, group)
			}
			execAsSystem(t, ctx, pool, "UPDATE transcripts SET visibility=$2 WHERE id=$1", w.id, c.Visibility)
			rowNames := map[string]string{"subject": uuidFromPg(w.id).String()}
			for i, extra := range c.ExtraRows {
				other := newOrderingWorld(t, pool, objects, 63000+n*4+1+i, []byte(content.Content))
				pullShare(t, ctx, pool, other.id, groups[0], string(ShareStatusApproved))
				execAsSystem(t, ctx, pool, "UPDATE transcripts SET visibility=$2 WHERE id=$1", other.id, extra.Visibility)
				rowNames[fmt.Sprintf("extra-%d", i)] = uuidFromPg(other.id).String()
			}
			// The public owner projection counts discoverable contributors only.
			if _, err := pool.Exec(ctx, "UPDATE users SET is_discoverable=true WHERE id=$1", w.owner.PgID()); err != nil {
				t.Fatal(err)
			}

			mux := chi.NewRouter()
			mux.Get("/transcripts/{id}", h.GetTranscript)
			mux.Get("/transcripts/{id}/content", h.GetTranscriptContent)
			mux.Get("/transcripts/{id}/segments", h.GetTranscriptSegments)
			mux.Get("/transcripts/{id}/segments/{index}", h.GetTranscriptSegment)
			mux.Get("/transcripts/{id}/window", h.GetTranscriptWindow)
			mux.Get("/transcripts/{id}/header", h.GetTranscriptHeader)
			mux.Post("/transcripts/{id}/segments/locate", h.LocateTranscriptEntry)
			mux.Get("/transcripts/{id}/attestations", h.ListTranscriptAttestations)
			mux.Get("/transcripts/{id}/annotations", h.ListTranscriptAnnotations)
			mux.Get("/transcripts/{id}/commits", h.ListTranscriptCommits)
			mux.Get("/transcripts/{id}/collectives", h.ListTranscriptCollectives)
			mux.Get("/transcripts/{id}/pulls", h.ListTranscriptPullRequests)
			mux.Get("/pull/transcripts/{id}", h.GetPullTranscript)
			mux.Get("/pull/transcripts/{id}/content", h.GetPullTranscriptContent)
			// The collective routes read no transcript content. Their grouped
			// views replay the scopes the collective browse routes register.
			lists := New(&config.Config{}, pool, nil)
			if err := lists.registerCollectiveGroupedScopes(); err != nil {
				t.Fatal(err)
			}
			mux.Get("/collectives/{id}", lists.GetGroup)
			mux.Get("/collectives/{id}/pending", lists.ListPendingShares)
			mux.Patch("/collectives/{id}", lists.UpdateGroup)
			for _, variant := range []GroupedRouteVariant{GroupedRouteTranscripts, GroupedRouteProfile, GroupedRouteProject} {
				if err := lists.RegisterGroupedScope(variant, lists.resolveGroupedTranscripts); err != nil {
					t.Fatal(err)
				}
			}
			mux.Get("/transcripts", lists.ListTranscripts)
			mux.Get("/users/{username}/projects/{projectHash}", lists.GetUserProject)

			serve := func(method, target, body string, viewer *AuthUser) *httptest.ResponseRecorder {
				req := httptest.NewRequest(method, target, strings.NewReader(body))
				if body != "" {
					req.Header.Set("Content-Type", "application/json")
				}
				if viewer != nil {
					req = req.WithContext(context.WithValue(req.Context(), UserContextKey, viewer))
				}
				out := httptest.NewRecorder()
				mux.ServeHTTP(out, req)
				return out
			}
			var viewer *AuthUser
			switch c.Viewer {
			case viewerAnonymous:
			case viewerNonmember:
				viewer = &AuthUser{ID: uuidFromPg(stranger)}
			case viewerPendingMember:
				viewer = &AuthUser{ID: uuidFromPg(pending)}
			case viewerMember:
				viewer = &AuthUser{ID: uuidFromPg(member)}
			case viewerSelfJoiner:
				viewer = &AuthUser{ID: uuidFromPg(selfJoiner)}
			case viewerCollectiveOwner:
				viewer = &AuthUser{ID: uuidFromPg(curator)}
			default:
				t.Fatalf("unknown viewer %q", c.Viewer)
			}

			for _, step := range c.Steps {
				switch step {
				case stepPatchMembersOnly:
					// Read once while public so the flip is a revocation, not a
					// state the read never saw.
					if got := serve(http.MethodGet, "/transcripts/"+rowNames["subject"], "", viewer); got.Code != http.StatusOK {
						t.Fatalf("before the flip the read answered %d: %s", got.Code, got.Body.String())
					}
					out := serve(http.MethodPatch, "/collectives/"+uuidFromPg(groups[0]).String(), `{"data_access":"members_only"}`, &AuthUser{ID: uuidFromPg(curator)})
					if out.Code != http.StatusOK {
						t.Fatalf("PATCH data_access answered %d: %s", out.Code, out.Body.String())
					}
				case stepFailMembershipRead:
					lists.queries = failingMembershipQueries{Querier: lists.queries}
				case stepAttachPullRequest:
					attachPublicPullRequest(t, ctx, w, groups[0], curator)
				default:
					t.Fatalf("unknown step %q", step)
				}
			}

			id := rowNames["subject"]
			missing := uuid.NewString()
			compare404 := func(prefix string, route publicCollectiveRoute) {
				t.Helper()
				body := ""
				if route.Method == http.MethodPost {
					body = "{}"
				}
				got, absent := serve(route.Method, prefix+id+route.Suffix, body, viewer), serve(route.Method, prefix+missing+route.Suffix, body, viewer)
				if got.Code != http.StatusNotFound || absent.Code != http.StatusNotFound || got.Body.String() != absent.Body.String() || !reflect.DeepEqual(got.Header(), absent.Header()) {
					t.Fatalf("%s%s: got %d %v %q, missing id %d %v %q", prefix, route.Suffix, got.Code, got.Header(), got.Body.String(), absent.Code, absent.Header(), absent.Body.String())
				}
			}
			switch c.Family {
			case "", familyRead:
				routes := fixture.ReadRoutes
				if c.Routes != routeSetAll {
					routes = nil
					for _, suffix := range fixture.CoreRoutes {
						routes = append(routes, readRoutes[suffix])
					}
				}
				for _, route := range routes {
					switch c.Expect {
					case outcomeOK:
						body := ""
						if route.Method == http.MethodPost {
							body = "{}"
						}
						out := serve(route.Method, "/transcripts/"+id+route.Suffix, body, viewer)
						if route.Method == http.MethodPost {
							// The read gate runs before the locate body is checked,
							// so an authorized empty probe is a 400, never the
							// nondisclosing 404 a refused read answers.
							if out.Code != http.StatusBadRequest {
								t.Fatalf("POST %s with an empty probe answered %d, want the authorized 400: %s", route.Suffix, out.Code, out.Body.String())
							}
							continue
						}
						if out.Code != http.StatusOK {
							t.Fatalf("%s %s answered %d: %s", route.Method, route.Suffix, out.Code, out.Body.String())
						}
						cache := out.Header().Get("Cache-Control")
						if strings.Contains(cache, "public") || strings.Contains(cache, "max-age") || strings.Contains(cache, "s-maxage") {
							t.Fatalf("%s answered a shared-cacheable Cache-Control %q", route.Suffix, cache)
						}
						if (strings.HasPrefix(route.Suffix, "/segments") || route.Suffix == "/window?v=2" || route.Suffix == "/header") && !strings.Contains(cache, "no-store") {
							t.Fatalf("%s answered Cache-Control %q, want no-store", route.Suffix, cache)
						}
						if route.Suffix == "" {
							requireSharesListPublicCollective(t, out.Body.Bytes(), c, groups)
						}
					case outcomeNotFound:
						compare404("/transcripts/", route)
					default:
						t.Fatalf("unknown expect %q", c.Expect)
					}
				}
			case familyPull:
				for _, route := range fixture.PullRoutes {
					compare404("/pull/transcripts/", route)
				}
			case familyList:
				for _, suffix := range fixture.ListRoutes {
					out := serve(http.MethodGet, "/collectives/"+uuidFromPg(groups[0]).String()+suffix, "", viewer)
					if out.Code != http.StatusOK {
						t.Fatalf("GET /collectives/{id}%s answered %d: %s", suffix, out.Code, out.Body.String())
					}
					requireCollectiveList(t, suffix, out.Body.Bytes(), c.ExpectList, rowNames)
				}
			case familyGlobalList:
				readGlobalLists(t, ctx, w, fixture.GlobalRoutes, serve, viewer, c.ExpectList, rowNames)
			case familyPendingList:
				out := serve(http.MethodGet, "/collectives/"+uuidFromPg(groups[0]).String()+"/pending?view=grouped", "", viewer)
				if out.Code != http.StatusOK {
					t.Fatalf("pending review answered %d: %s", out.Code, out.Body.String())
				}
				var list schema.VillageSessionListPayload
				if err := json.Unmarshal(out.Body.Bytes(), &list); err != nil {
					t.Fatal(err)
				}
				requireListedRows(t, "pending", groupedRowIDs(list), c.ExpectList.Rows, rowNames)
			default:
				t.Fatalf("unknown family %q", c.Family)
			}
		})
	}
}

// shareBeforeConsentRecord inserts a share attempt the way one stood when
// migration 058 ran: the record trigger is disabled inside the inserting
// transaction, so submitted_while_public keeps the false default the migration
// gives every existing attempt. ALTER TABLE is transactional, so no other
// session ever sees the trigger disabled; it waits on the table lock instead.
func shareBeforeConsentRecord(t *testing.T, ctx context.Context, pool *pgxpool.Pool, transcript, group pgtype.UUID, status string) {
	t.Helper()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	for _, statement := range []string{
		"ALTER TABLE transcript_share_attempts DISABLE TRIGGER trg_share_attempt_public_policy",
		"INSERT INTO transcript_share_attempts (transcript_id, group_id, event_num, status) VALUES ($1, $2, 1, $3)",
		"ALTER TABLE transcript_share_attempts ENABLE TRIGGER trg_share_attempt_public_policy",
	} {
		var args []any
		if strings.HasPrefix(statement, "INSERT") {
			args = []any{transcript, group, status}
		}
		if _, err := tx.Exec(ctx, statement, args...); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	var recorded bool
	if err := tx.QueryRow(ctx, "SELECT submitted_while_public FROM transcript_share_attempts WHERE transcript_id=$1 AND group_id=$2", transcript, group).Scan(&recorded); err != nil {
		t.Fatal(err)
	}
	if recorded {
		t.Fatal("an attempt inserted before the consent record exists recorded submitted_while_public")
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

// attachPublicPullRequest binds the subject to an attached pull request in a
// public repository linked to the collective.
func attachPublicPullRequest(t *testing.T, ctx context.Context, w *orderingWorld, group, linkedBy pgtype.UUID) {
	t.Helper()
	repoOwner := "pcr-" + uuid.NewString()[:8]
	if _, err := w.pool.Exec(ctx, `INSERT INTO collective_repositories (group_id, owner, name, installation_id, is_private, linked_by)
		VALUES ($1, $2, 'pcr-repo', $3, false, $4)`, group, repoOwner, int64(uuid.New().ID()), linkedBy); err != nil {
		t.Fatal(err)
	}
	var attachment pgtype.UUID
	if err := w.pool.QueryRow(ctx, `INSERT INTO pull_request_attachments (repo_owner, repo_name, github_repo_id, number, head_sha,
			base_remote, head_remote, author_id, requester_github_id, state, group_id)
		SELECT $1, 'pcr-repo', $2, 7, 'deadbeef', 'github.com/x/y', 'github.com/x/y', u.id, u.github_id, 'attached', $3
		FROM users u WHERE u.id = $4 RETURNING id`, repoOwner, int64(uuid.New().ID()), group, w.owner.PgID()).Scan(&attachment); err != nil {
		t.Fatal(err)
	}
	if _, err := w.pool.Exec(ctx, `INSERT INTO pull_request_attachment_transcripts (attachment_id, transcript_id, position, previous_visibility)
		SELECT $1, t.id, 0, t.visibility FROM transcripts t WHERE t.id = $2`, attachment, w.id); err != nil {
		t.Fatal(err)
	}
}

// requireSharesListPublicCollective checks the detail body discloses the
// public collective that granted the read.
func requireSharesListPublicCollective(t *testing.T, body []byte, c publicCollectiveCase, groups []pgtype.UUID) {
	t.Helper()
	var response struct {
		Shares []struct {
			GroupID string `json:"group_id"`
		} `json:"shares"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		t.Fatal(err)
	}
	for i, spec := range c.Collectives {
		if spec.DataAccess != string(schema.VillageCollectiveDataAccessPublic) || spec.Share != string(ShareStatusApproved) {
			continue
		}
		for _, share := range response.Shares {
			if share.GroupID == uuidFromPg(groups[i]).String() {
				return
			}
		}
		t.Fatalf("the detail shares %+v do not list the public collective %s", response.Shares, uuidFromPg(groups[i]))
	}
}

func groupedRowIDs(list schema.VillageSessionListPayload) []string {
	var ids []string
	for _, item := range list.Items {
		if item.Transcript != nil {
			ids = append(ids, string(item.Transcript.Session.ID))
		}
	}
	return ids
}

func requireListedRows(t *testing.T, where string, got, wantNames []string, rowNames map[string]string) {
	t.Helper()
	var want []string
	for _, name := range wantNames {
		id, ok := rowNames[name]
		if !ok {
			t.Fatalf("expect names unknown row %q", name)
		}
		want = append(want, id)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("%s lists %v, want %v", where, got, want)
	}
}

// requireCollectiveList checks the rows, the stats and that models and
// contributors count exactly the listed rows when the viewer can read.
func requireCollectiveList(t *testing.T, suffix string, body []byte, expect *publicCollectiveListExpect, rowNames map[string]string) {
	t.Helper()
	if expect == nil {
		t.Fatal("a list case needs expect_list")
	}
	var common struct {
		Stats        schema.VillageCollectiveTranscriptStats `json:"stats"`
		Models       []collectivePageCount                   `json:"models"`
		Contributors []collectivePageCount                   `json:"contributors"`
		CanRead      bool                                    `json:"can_read"`
		Transcripts  []struct {
			ID string `json:"id"`
		} `json:"transcripts"`
		TranscriptList schema.VillageSessionListPayload `json:"transcriptList"`
	}
	if err := json.Unmarshal(body, &common); err != nil {
		t.Fatal(err)
	}
	var rows []string
	if suffix == "" {
		for _, row := range common.Transcripts {
			rows = append(rows, row.ID)
		}
	} else {
		rows = groupedRowIDs(common.TranscriptList)
	}
	where := "GET /collectives/{id}" + suffix
	requireListedRows(t, where, rows, expect.Rows, rowNames)
	if common.Stats.TotalTranscripts != expect.Count {
		t.Fatalf("%s stats.total_transcripts = %d, want %d", where, common.Stats.TotalTranscripts, expect.Count)
	}
	if common.Stats.PullRequestCount != expect.PullRequestCount {
		t.Fatalf("%s stats.pull_request_count = %d, want %d", where, common.Stats.PullRequestCount, expect.PullRequestCount)
	}
	if expect.UnreadableAggregates != nil {
		want := *expect.UnreadableAggregates
		if common.CanRead || len(rows) != 0 {
			t.Fatalf("%s can_read=%v with %d rows, want can_read false and no row", where, common.CanRead, len(rows))
		}
		if common.Stats.TotalTranscripts != want || sumCounted(common.Models) != want || sumCounted(common.Contributors) != want {
			t.Fatalf("%s serves stats %d, models %d, contributors %d; the base serves all three (%d) when can_read is false",
				where, common.Stats.TotalTranscripts, sumCounted(common.Models), sumCounted(common.Contributors), want)
		}
		return
	}
	if !common.CanRead {
		return
	}
	if got := sumCounted(common.Models); got != int32(len(expect.Rows)) {
		t.Fatalf("%s models count %d transcripts, want the %d listed rows", where, got, len(expect.Rows))
	}
	if got := sumCounted(common.Contributors); got != int32(len(expect.Rows)) {
		t.Fatalf("%s contributors count %d transcripts, want the %d listed rows", where, got, len(expect.Rows))
	}
}

// readGlobalLists gives the subject a project and a repository unique to this
// case, then reads every global list route as the viewer and requires exactly
// the expected rows. A route is narrowed to the subject's owner, repository or
// project, so rows of other tests in the same database never appear.
func readGlobalLists(t *testing.T, ctx context.Context, w *orderingWorld, routes []publicCollectiveGlobalRoute,
	serve func(method, target, body string, viewer *AuthUser) *httptest.ResponseRecorder,
	viewer *AuthUser, expect *publicCollectiveListExpect, rowNames map[string]string) {
	t.Helper()
	if expect == nil {
		t.Fatal("a global-list case needs expect_list")
	}
	if len(routes) == 0 {
		t.Fatal("public-collective-reads.yaml names no global_routes")
	}
	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	projectHash := strings.Repeat("b", 52) + suffix
	repository := "github.com/pcr-" + suffix + "/global"
	execAsSystem(t, ctx, w.pool, "UPDATE transcripts SET project_hash=$2, project_name=$3, git_remote=$4 WHERE id=$1",
		w.id, projectHash, "pcr-project-"+suffix, repository)
	var ownerName string
	if err := w.pool.QueryRow(ctx, "SELECT github_username FROM users WHERE id=$1", w.owner.PgID()).Scan(&ownerName); err != nil {
		t.Fatal(err)
	}
	for _, route := range routes {
		var target string
		switch route {
		case globalFlatByOwner:
			target = "/transcripts?owner=" + ownerName
		case globalGroupedByOwner:
			target = "/transcripts?view=grouped&owner=" + ownerName
		case globalFlatByRepository:
			target = "/transcripts?repo=pcr-" + suffix
		case globalGroupedByRepository:
			target = "/transcripts?view=grouped&repo=pcr-" + suffix
		case globalProjectPage:
			target = "/users/" + ownerName + "/projects/" + projectHash
		default:
			t.Fatalf("unknown global route %q", route)
		}
		out := serve(http.MethodGet, target, "", viewer)
		if out.Code != http.StatusOK {
			t.Fatalf("GET %s answered %d: %s", route, out.Code, out.Body.String())
		}
		var rows []string
		switch route {
		case globalGroupedByOwner, globalGroupedByRepository:
			var list schema.VillageSessionListPayload
			if err := json.Unmarshal(out.Body.Bytes(), &list); err != nil {
				t.Fatal(err)
			}
			rows = groupedRowIDs(list)
		case globalFlatByOwner, globalFlatByRepository:
			var list schema.VillageTranscriptListResponse
			if err := json.Unmarshal(out.Body.Bytes(), &list); err != nil {
				t.Fatal(err)
			}
			for _, row := range list.Transcripts {
				rows = append(rows, row.Transcript.ID.String())
			}
		default:
			var page struct {
				Transcripts []struct {
					ID string `json:"id"`
				} `json:"transcripts"`
			}
			if err := json.Unmarshal(out.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			for _, row := range page.Transcripts {
				rows = append(rows, row.ID)
			}
		}
		requireListedRows(t, string(route), rows, expect.Rows, rowNames)
	}
}

// collectivePageCount is one aggregate row of the collective page.
type collectivePageCount struct {
	TranscriptCount int32 `json:"transcript_count"`
}

func sumCounted(items []collectivePageCount) int32 {
	var total int32
	for _, item := range items {
		total += item.TranscriptCount
	}
	return total
}

// failingMembershipQueries fails the viewer's membership read with a database
// fault and passes every other query through.
type failingMembershipQueries struct{ Querier }

var errMembershipFault = errors.New("membership read fault")

func (failingMembershipQueries) GetGroupMember(context.Context, sqlc.GetGroupMemberParams) (sqlc.GroupMember, error) {
	return sqlc.GroupMember{}, errMembershipFault
}

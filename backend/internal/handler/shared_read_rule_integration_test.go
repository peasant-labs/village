//go:build integration

package handler

import (
	"context"
	_ "embed"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peasant-labs/schema"
	schemaRoute "github.com/peasant-labs/schema/route"
	"github.com/peasant-labs/village/backend/internal/config"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

//go:embed testdata/transcript-list-read-rule.yaml
var transcriptListReadRuleYAML []byte

type listReadRuleCase struct {
	Name           string   `yaml:"name"`
	Visibility     string   `yaml:"visibility"`
	Share          string   `yaml:"share"`
	SubmittedUnder string   `yaml:"submitted_under"`
	DataAccess     []string `yaml:"data_access"`
	Listed         []string `yaml:"listed"`
	PageOnly       []string `yaml:"page_only"`
	CollectivePage []string `yaml:"collective_page"`
	Pulls          []string `yaml:"pulls"`
	Counted        bool     `yaml:"counted"`
}

const listReadRuleSignedOut = "signed_out"

var listReadRuleViewers = []string{
	"author", "collective_owner", "member", "contributor", "join_request", "stranger", listReadRuleSignedOut,
}

var listReadRuleAccess = []string{
	string(schema.VillageCollectiveDataAccessMembersOnly), string(schema.VillageCollectiveDataAccessContributors), string(schema.VillageCollectiveDataAccessPublic),
}

var requiredChangedAccessCases = []string{
	"shared_approved_before_the_public_read", "shared_approved_before_contributors_read",
	"shared_approved_while_the_public_read", "public_approved_before_the_public_read",
}

func loadListReadRuleCases(t *testing.T) []listReadRuleCase {
	t.Helper()
	cases, err := decodeFixtureRows[listReadRuleCase](transcriptListReadRuleYAML)
	if err != nil {
		t.Fatalf("load the list read rule fixture: %v", err)
	}
	covered, changed := map[string]int{}, []string{}
	for _, c := range cases {
		for _, who := range slices.Concat(c.Listed, c.PageOnly, c.CollectivePage, c.Pulls) {
			if !slices.Contains(listReadRuleViewers, who) {
				t.Fatalf("%s names the unknown viewer %q", c.Name, who)
			}
		}
		if c.SubmittedUnder != "" {
			changed = append(changed, c.Name)
			continue
		}
		for _, access := range c.DataAccess {
			covered[c.Visibility+"/"+c.Share+"/"+access]++
		}
	}
	if !slices.Equal(changed, requiredChangedAccessCases) {
		t.Fatalf("the rows where data_access changed are %v, want %v", changed, requiredChangedAccessCases)
	}
	states := 0
	for _, visibility := range shareAttemptVisibilities {
		for _, share := range []string{"not_submitted", "pending", "approved", "rejected"} {
			for _, access := range listReadRuleAccess {
				states++
				if state := visibility + "/" + share + "/" + access; covered[state] != 1 {
					t.Fatalf("the list read rule fixture covers %s %d times, want once", state, covered[state])
				}
			}
		}
	}
	if len(covered) != states {
		t.Fatalf("the list read rule fixture covers a state this test does not know: %v", covered)
	}
	return cases
}

// TestTranscriptListsFollowTheReadRule puts one ordinary session and one helper
// session an agent ran into each state, and asks every list, count and pull
// read for each person, next to the transcript page itself.
func TestTranscriptListsFollowTheReadRule(t *testing.T) {
	ctx := context.Background()
	pool := govTestPool(t)
	defer pool.Close()
	h := New(&config.Config{}, pool, newRecordingTranscriptBlobStore())
	h.RegisterTranscriptBrowseRoutes(chi.NewRouter()) // registers the grouped lists
	if err := h.registerCollectiveGroupedScopes(); err != nil {
		t.Fatal(err)
	}
	path := contractPath(t)

	type state struct {
		listReadRuleCase
		access string
	}
	states := []state{}
	for _, c := range loadListReadRuleCases(t) {
		for _, access := range c.DataAccess {
			states = append(states, state{c, access})
		}
	}
	for _, c := range states {
		t.Run(c.Name+"/"+c.access, func(t *testing.T) {
			w := newShareWorld(t, ctx, pool, "list-rule", "curated")
			defer w.cleanup(t, ctx)
			people := map[string]pgtype.UUID{"author": w.owner, "collective_owner": w.moderator}
			for who, role := range map[string]string{"member": "member", "contributor": "contributor", "join_request": "pending", "stranger": ""} {
				id := shareInsertUser(t, ctx, pool, "list-rule-"+who+"-"+strings.ReplaceAll(uuid.NewString(), "-", "")[:12])
				defer cleanupOwners(t, ctx, pool, id)
				if role != "" {
					shareAddMember(t, ctx, pool, w.group, id, role)
				}
				people[who] = id
			}
			access, org := c.access, "org-"+w.localID
			setAccess := func(access string) {
				t.Helper()
				if _, err := pool.Exec(ctx, `UPDATE groups SET data_access = $2, linked_github_org = $3 WHERE id = $1`, w.group, access, org); err != nil {
					t.Fatal(err)
				}
			}
			if c.SubmittedUnder != "" {
				setAccess(c.SubmittedUnder)
			} else {
				setAccess(access)
			}
			if _, err := pool.Exec(ctx, `UPDATE users SET is_discoverable = true WHERE id = $1`, w.owner); err != nil {
				t.Fatal(err)
			}

			session := w.transcript
			helper := shareInsertTranscript(t, ctx, pool, w.owner, w.localID+"-helper", dbVisibilityShared)
			for _, id := range []pgtype.UUID{session, helper} {
				w.transcript = id
				if c.Share == "not_submitted" {
					continue
				}
				if status := w.submitTo(t, h, w.group); status != http.StatusOK {
					t.Fatalf("submit answered %d", status)
				}
				if c.Share != string(ShareStatusPending) {
					if status := w.decideIn(t, h, w.group, c.Share); status != http.StatusOK {
						t.Fatalf("decide %s answered %d", c.Share, status)
					}
				}
			}
			setAccess(access)
			w.transcript = session
			projectHash := strings.Repeat(strings.ReplaceAll(uuid.NewString(), "-", ""), 2)
			project, remote, tag := "project-"+w.localID, "https://github.com/example/"+w.localID, "tag-"+w.localID
			execAsSystem(t, ctx, pool, `UPDATE transcripts SET visibility = $3, project_hash = $4, project_name = $5, git_remote = $6
				WHERE id = $1 OR id = $2`, session, helper, c.Visibility, projectHash, project, remote)
			execAsSystem(t, ctx, pool, `UPDATE transcripts SET session_origin = 'agent', session_purpose = 'helper_review', parent_session_id = $2 WHERE id = $1`,
				helper, w.localID)
			if _, err := pool.Exec(ctx, `WITH made AS (INSERT INTO tags (name) VALUES ($3) RETURNING id)
				INSERT INTO transcript_tags (transcript_id, tag_id) SELECT x, made.id FROM made, unnest(ARRAY[$1, $2]::uuid[]) x`, session, helper, tag); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := pool.Exec(ctx, `DELETE FROM tags WHERE name = $1`, tag); err != nil {
					t.Errorf("cleanup tag: %v", err)
				}
			}()

			row, err := h.queries.GetTranscriptByID(ctx, session)
			if err != nil {
				t.Fatal(err)
			}
			sessionID, helperID := uuidFromPg(session).String(), uuidFromPg(helper).String()

			for _, who := range listReadRuleViewers {
				t.Run(who, func(t *testing.T) {
					var viewer *AuthUser
					if who != listReadRuleSignedOut {
						viewer = &AuthUser{ID: uuidFromPg(people[who]), Username: who}
					}
					get := func(handle http.HandlerFunc, target string, params map[string]string, into any) {
						t.Helper()
						route := chi.NewRouteContext()
						for key, value := range params {
							route.URLParams.Add(key, value)
						}
						reqCtx := context.WithValue(ctx, chi.RouteCtxKey, route)
						if viewer != nil {
							reqCtx = context.WithValue(reqCtx, UserContextKey, viewer)
						}
						rec := httptest.NewRecorder()
						handle(rec, httptest.NewRequest(http.MethodGet, target, nil).WithContext(reqCtx))
						if rec.Code != http.StatusOK {
							t.Fatalf("GET %s answered %d: %s", target, rec.Code, rec.Body.String())
						}
						if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
							t.Fatalf("GET %s: %v", target, err)
						}
					}
					listed := slices.Contains(c.Listed, who)
					rows := 0
					if listed {
						rows = 1
					}

					opens := listed || slices.Contains(c.PageOnly, who)
					if got := h.canViewTranscript(ctx, viewer, row); got != opens {
						t.Fatalf("the transcript page opens = %t, want %t", got, opens)
					}
					// The production routes answer a transcript the viewer may not
					// read as a missing one. The rows hold no stored content, so a
					// content read that is let through ends in another answer.
					for route, handle := range map[string]http.HandlerFunc{"page": h.GetTranscript, "content": h.GetTranscriptContent} {
						if status := statusFor(ctx, handle, viewer, map[string]string{"id": sessionID}); (status != http.StatusNotFound) != opens {
							t.Errorf("the transcript %s route answered %d, want let through = %t", route, status, opens)
						}
					}

					// The collective's own page, flat and grouped.
					onPage := slices.Contains(c.CollectivePage, who)
					if c.Visibility == dbVisibilityShared && c.Share == string(ShareStatusApproved) && onPage != opens {
						t.Fatalf("the fixture says the collective's page lists it = %t and the transcript page opens = %t; they are one rule", onPage, opens)
					}
					group := uuidFromPg(w.group).String()
					var collective struct {
						Transcripts []struct {
							ID string `json:"id"`
						} `json:"transcripts"`
					}
					get(h.GetGroup, path(schemaRoute.VillageGetGroupPath(group)), map[string]string{"id": group}, &collective)
					onCollective := []string{}
					for _, item := range collective.Transcripts {
						onCollective = append(onCollective, item.ID)
					}
					if slices.Contains(onCollective, sessionID) != onPage || slices.Contains(onCollective, helperID) != onPage {
						t.Errorf("the collective's page lists %v, want both rows = %t", onCollective, onPage)
					}
					var groupedCollective schema.VillageGroupedCollectiveDetailResponse
					get(h.GetGroup, path(schemaRoute.VillageGetGroupPath(group))+"?view=grouped", map[string]string{"id": group}, &groupedCollective)
					if want := map[bool]int{true: 1}[onPage]; len(groupedCollective.TranscriptList.Items) != want {
						t.Errorf("the collective's grouped page lists %d sessions, want %d", len(groupedCollective.TranscriptList.Items), want)
					}

					list := schemaRoute.VillageListTranscripts.Pattern()
					for _, filter := range []url.Values{
						{"q": {w.localID}}, {"q": {w.localID}, "provider": {"claude-code"}}, {"project": {project}},
						{"repo": {remote}}, {"owner": {w.ownerName}}, {"tags": {tag}},
					} {
						var flat struct {
							Transcripts []struct {
								Transcript struct {
									ID string `json:"id"`
								} `json:"transcript"`
							} `json:"transcripts"`
							Total      int `json:"total"`
							AgentTotal int `json:"agent_total"`
						}
						get(h.ListTranscripts, list+"?"+filter.Encode(), nil, &flat)
						if len(flat.Transcripts) != rows || flat.Total != rows || flat.AgentTotal != rows {
							t.Errorf("list %v: %d rows, total %d, agent total %d; want %d of each", filter, len(flat.Transcripts), flat.Total, flat.AgentTotal, rows)
						}
						if listed && len(flat.Transcripts) == 1 && flat.Transcripts[0].Transcript.ID != sessionID {
							t.Errorf("list %v shows %s, want %s", filter, flat.Transcripts[0].Transcript.ID, sessionID)
						}
						filter.Set("view", "grouped")
						var grouped schema.VillageSessionListPayload
						get(h.ListTranscripts, list+"?"+filter.Encode(), nil, &grouped)
						if len(grouped.Items) != rows || grouped.TotalItems != rows || grouped.OrdinarySessionTotal != rows || grouped.HelperThreadTotal != rows {
							t.Errorf("grouped list %v: %d rows, totals %d/%d/%d; want %d of each", filter,
								len(grouped.Items), grouped.TotalItems, grouped.OrdinarySessionTotal, grouped.HelperThreadTotal, rows)
						}
					}

					var page struct {
						Transcripts []struct {
							ID string `json:"id"`
						} `json:"transcripts"`
						Collectives []struct {
							TranscriptCount int `json:"transcript_count"`
						} `json:"collectives"`
					}
					get(h.GetUserProject, path(schemaRoute.VillageGetUserProjectPath(w.ownerName, projectHash)),
						map[string]string{"username": w.ownerName, "projectHash": projectHash}, &page)
					shown := []string{}
					for _, item := range page.Transcripts {
						shown = append(shown, item.ID)
					}
					if slices.Contains(shown, sessionID) != listed || slices.Contains(shown, helperID) != listed || len(shown) != 2*rows {
						t.Errorf("the project page shows %v, want both rows = %t", shown, listed)
					}
					if !c.Counted && len(page.Collectives) != 0 {
						t.Errorf("the project page names a collective for a transcript it does not count: %v", page.Collectives)
					}
					if c.Counted && (who == "author" || who == "member") && (len(page.Collectives) != 1 || page.Collectives[0].TranscriptCount != 2) {
						t.Errorf("the project page's collectives = %v, want one counting 2", page.Collectives)
					}

					if viewer == nil {
						return
					}
					pulls := slices.Contains(c.Pulls, who)
					if got := h.canPullTranscript(ctx, viewer, row); got != pulls {
						t.Errorf("pulls the transcript = %t, want %t", got, pulls)
					}
					byIDs, err := h.queries.ListPullableTranscriptsByIDs(ctx, sqlc.ListPullableTranscriptsByIDsParams{UserID: people[who], TranscriptIds: []pgtype.UUID{session}})
					if err != nil {
						t.Fatal(err)
					}
					pullable, err := h.queries.ListPullableTranscripts(ctx, sqlc.ListPullableTranscriptsParams{UserID: people[who], Limit: 10})
					if err != nil {
						t.Fatal(err)
					}
					total, err := h.queries.CountPullableTranscripts(ctx, people[who])
					if err != nil {
						t.Fatal(err)
					}
					if want := map[bool]int{true: 2}[pulls]; len(byIDs) != want/2 || len(pullable) != want || int(total) != want {
						t.Errorf("pull reads: %d by id, %d listed, total %d; want %d, %d, %d", len(byIDs), len(pullable), total, want/2, want, want)
					}
					// The collective filter leaves out the author's own claim, and a
					// transcript reaches it only through an approved, shared share.
					inCollective, err := h.queries.ListPullableTranscriptsInCollective(ctx, sqlc.ListPullableTranscriptsInCollectiveParams{
						UserID: people[who], Collectives: []pgtype.UUID{w.group}, PageLimit: 10})
					if err != nil {
						t.Fatal(err)
					}
					inTotal, err := h.queries.CountPullableTranscriptsInCollective(ctx, sqlc.CountPullableTranscriptsInCollectiveParams{
						UserID: people[who], Collectives: []pgtype.UUID{w.group}})
					if err != nil {
						t.Fatal(err)
					}
					want := 0
					if pulls && c.Visibility == dbVisibilityShared && c.Share == string(ShareStatusApproved) {
						want = 2
					}
					if len(inCollective) != want || int(inTotal) != want {
						t.Errorf("pull reads in the collective: %d listed, total %d; want %d", len(inCollective), inTotal, want)
					}
				})
			}

			w.assertCollectiveCounts(t, ctx, h, org, map[bool]int32{true: 2}[c.Counted])
			assertTagUsage(t, h, tag, map[bool]int64{true: 2}[c.Visibility == dbVisibilityPublic])
		})
	}
}

// statusFor is what one route answers a viewer, nil for a signed-out one.
func statusFor(ctx context.Context, handle http.HandlerFunc, viewer *AuthUser, params map[string]string) int {
	route := chi.NewRouteContext()
	for key, value := range params {
		route.URLParams.Add(key, value)
	}
	ctx = context.WithValue(ctx, chi.RouteCtxKey, route)
	if viewer != nil {
		ctx = context.WithValue(ctx, UserContextKey, viewer)
	}
	rec := httptest.NewRecorder()
	handle(rec, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
	return rec.Code
}

// TestContributorKeepsTheirOwnInAPublicCollective holds that a contributor's own
// submission stays on the collective's page and in its counts for them when only
// they, the owners and the members can open it.
func TestContributorKeepsTheirOwnInAPublicCollective(t *testing.T) {
	ctx := context.Background()
	pool := govTestPool(t)
	defer pool.Close()
	h := New(&config.Config{}, pool, nil)
	if err := h.registerCollectiveGroupedScopes(); err != nil {
		t.Fatal(err)
	}
	w := newShareWorld(t, ctx, pool, "own-in-public", "open")
	defer w.cleanup(t, ctx)
	other := shareInsertUser(t, ctx, pool, "own-in-public-"+strings.ReplaceAll(uuid.NewString(), "-", "")[:12])
	defer cleanupOwners(t, ctx, pool, other)
	shareAddMember(t, ctx, pool, w.group, other, "contributor")
	if status := w.submitTo(t, h, w.group); status != http.StatusOK {
		t.Fatalf("submit answered %d", status)
	}
	if _, err := pool.Exec(ctx, `UPDATE group_members SET role = 'contributor' WHERE group_id = $1 AND user_id = $2`, w.group, w.owner); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE groups SET data_access = 'public' WHERE id = $1`, w.group); err != nil {
		t.Fatal(err)
	}
	group := uuidFromPg(w.group).String()
	for name, viewer := range map[string]struct {
		id   pgtype.UUID
		want int
	}{"the author": {w.owner, 1}, "another contributor": {other, 0}, "an owner": {w.moderator, 1}} {
		read := func(target string, into any) {
			t.Helper()
			rec := httptest.NewRecorder()
			h.GetGroup(rec, w.request(viewer.id, "viewer", http.MethodGet, target, nil, map[string]string{"id": group}))
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: GET %s answered %d: %s", name, target, rec.Code, rec.Body.String())
			}
			if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
				t.Fatal(err)
			}
		}
		var flat schema.VillageCollectiveDetailResponse
		read("/", &flat)
		var grouped schema.VillageGroupedCollectiveDetailResponse
		read("/?view=grouped", &grouped)
		// What a viewer is counted is what the viewer is listed: the total, the
		// weeks, the harnesses and the people of both forms of the page.
		sum := func(stats schema.VillageCollectiveTranscriptStats, models []schema.VillageCollectiveModelBreakdown, contributors []schema.VillageCollectiveContributor) []int {
			var weeks, byModel, byPerson int32
			for _, week := range stats.WeeklyTranscripts {
				weeks += week.Transcripts
			}
			for _, model := range models {
				byModel += model.TranscriptCount
			}
			for _, person := range contributors {
				byPerson += person.TranscriptCount
			}
			return []int{int(stats.TotalTranscripts), int(stats.ContributorCount), int(weeks), int(byModel), int(byPerson)}
		}
		want := slices.Repeat([]int{viewer.want}, 5)
		if got := sum(flat.Stats, flat.Models, flat.Contributors); len(flat.Transcripts) != viewer.want || !slices.Equal(got, want) {
			t.Errorf("%s is listed %d rows and counted %v (total, contributors, by week, by harness, by person); want %d of each", name, len(flat.Transcripts), got, viewer.want)
		}
		if got := sum(grouped.Stats, grouped.Models, grouped.Contributors); len(grouped.TranscriptList.Items) != viewer.want || !slices.Equal(got, want) {
			t.Errorf("%s is listed %d grouped rows and counted %v (total, contributors, by week, by harness, by person); want %d of each", name, len(grouped.TranscriptList.Items), got, viewer.want)
		}
	}
}

//go:embed testdata/two-collective-readers.yaml
var twoCollectiveReadersYAML []byte

type twoCollectiveMembership struct {
	Role       string `yaml:"role"`
	DataAccess string `yaml:"data_access"`
}

type twoCollectiveReaderCase struct {
	Name   string                  `yaml:"name"`
	First  twoCollectiveMembership `yaml:"first"`
	Second twoCollectiveMembership `yaml:"second"`
	Reads  bool                    `yaml:"reads"`
}

var requiredTwoCollectiveReaders = []string{
	"neither_lets_a_contributor_read", "the_second_lets_contributors_read", "a_member_of_the_second",
	"contributors_read_only_where_they_are_not", "a_waiting_join_request_where_contributors_read",
}

// TestReaderInTwoCollectives holds that each collective's data_access applies to
// its own members: every read agrees when two collectives hold one transcript.
func TestReaderInTwoCollectives(t *testing.T) {
	cases, err := decodeFixtureRows[twoCollectiveReaderCase](twoCollectiveReadersYAML)
	if err != nil {
		t.Fatalf("load the two-collective fixture: %v", err)
	}
	names := []string{}
	for _, c := range cases {
		names = append(names, c.Name)
	}
	if !slices.Equal(names, requiredTwoCollectiveReaders) {
		t.Fatalf("the two-collective fixture holds %v, want %v", names, requiredTwoCollectiveReaders)
	}
	ctx := context.Background()
	pool := govTestPool(t)
	defer pool.Close()
	h := New(&config.Config{}, pool, nil)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			w := newShareWorld(t, ctx, pool, "two-readers", "open")
			defer w.cleanup(t, ctx)
			w.addSecondCollective(t, ctx, "two-readers", "open")
			reader := shareInsertUser(t, ctx, pool, "two-readers-"+strings.ReplaceAll(uuid.NewString(), "-", "")[:12])
			defer cleanupOwners(t, ctx, pool, reader)
			for group, membership := range map[pgtype.UUID]twoCollectiveMembership{w.group: c.First, w.second: c.Second} {
				if status := w.submitTo(t, h, group); status != http.StatusOK {
					t.Fatalf("submit answered %d", status)
				}
				if membership.Role != "" {
					shareAddMember(t, ctx, pool, group, reader, membership.Role)
				}
				if _, err := pool.Exec(ctx, `UPDATE groups SET data_access = $2 WHERE id = $1`, group, membership.DataAccess); err != nil {
					t.Fatal(err)
				}
			}
			row, err := h.queries.GetTranscriptByID(ctx, w.transcript)
			if err != nil {
				t.Fatal(err)
			}
			viewer := &AuthUser{ID: uuidFromPg(reader)}
			readable, err := h.queries.ListReadableTranscriptIDs(ctx, sqlc.ListReadableTranscriptIDsParams{TranscriptIds: []pgtype.UUID{w.transcript}, ViewerID: reader})
			if err != nil {
				t.Fatal(err)
			}
			flat := httptest.NewRecorder()
			h.ListTranscripts(flat, w.request(reader, "reader", http.MethodGet, "/?q="+w.localID, nil, nil))
			var list struct {
				Total int `json:"total"`
			}
			if err := json.Unmarshal(flat.Body.Bytes(), &list); err != nil {
				t.Fatal(err)
			}
			total, err := h.queries.CountPullableTranscripts(ctx, reader)
			if err != nil {
				t.Fatal(err)
			}
			for read, got := range map[string]bool{
				"page": h.canViewTranscript(ctx, viewer, row), "pull": h.canPullTranscript(ctx, viewer, row),
				"batched read": len(readable) == 1, "list": list.Total == 1, "pull list": total == 1,
			} {
				if got != c.Reads {
					t.Errorf("%s reads = %t, want %t", read, got, c.Reads)
				}
			}
		})
	}
}

// assertCollectiveCounts asks every read that says how many transcripts the
// collective holds, and the publisher count, for one answer.
func (w *shareWorld) assertCollectiveCounts(t *testing.T, ctx context.Context, h *Handler, org string, want int32) {
	t.Helper()
	counts := map[string]int32{}
	mine, err := h.queries.ListUserGroups(ctx, w.moderator)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range mine {
		counts["the owner's collectives"] = g.TranscriptCount
	}
	visible, err := h.queries.ListVisibleGroups(ctx, w.moderator)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range visible {
		if g.ID == w.group {
			counts["visible collectives"] = g.TranscriptCount
		}
	}
	all, err := h.queries.ListAllGroups(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range all {
		if g.ID == w.group {
			counts["all collectives"] = g.TranscriptCount
		}
	}
	found, err := h.queries.SearchCollectives(ctx, sqlc.SearchCollectivesParams{Column1: pgtype.Text{String: org, Valid: true}, UserID: w.moderator, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range found {
		counts["collective search"] = g.TranscriptCount
	}
	linked, err := h.queries.ListCollectivesByGitHubOrg(ctx, sqlc.ListCollectivesByGitHubOrgParams{Lower: org, UserID: w.moderator})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range linked {
		counts["organization collectives"] = g.TranscriptCount
	}
	stats, err := h.queries.GetGroupTranscriptStats(ctx, sqlc.GetGroupTranscriptStatsParams{GroupID: w.group})
	if err != nil {
		t.Fatal(err)
	}
	counts["the collective's page"] = stats.TotalTranscripts
	for _, name := range []string{"the owner's collectives", "visible collectives", "all collectives", "collective search", "organization collectives", "the collective's page"} {
		if got, ok := counts[name]; !ok || got != want {
			t.Errorf("%s counts %d transcripts (found = %t), want %d", name, got, ok, want)
		}
	}
	remotes, err := h.queries.ListCollectiveSharedRemotes(ctx, w.group)
	if err != nil {
		t.Fatal(err)
	}
	if (len(remotes) == 1) != (want > 0) {
		t.Errorf("the repository picker sees %d publishers, want one = %t", len(remotes), want > 0)
	}
}

// assertTagUsage asks both tag lists, which anyone may read, how often a tag is
// used; a tag with no public transcript is not named at all.
func assertTagUsage(t *testing.T, h *Handler, tag string, want int64) {
	t.Helper()
	for name, list := range map[string]http.HandlerFunc{"tags": h.ListTags, "popular tags": h.PopularTags} {
		rec := httptest.NewRecorder()
		list(rec, httptest.NewRequest(http.MethodGet, "/?limit=100000", nil))
		var tags []schema.VillageTagUsage
		if err := json.Unmarshal(rec.Body.Bytes(), &tags); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s answered %d: %v", name, rec.Code, err)
		}
		i := slices.IndexFunc(tags, func(u schema.VillageTagUsage) bool { return u.Name == tag })
		if (i >= 0) != (want > 0) || (i >= 0 && tags[i].UsageCount != want) {
			t.Errorf("%s name the tag = %t, want usage %d", name, i >= 0, want)
		}
	}
}

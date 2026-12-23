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
	Name             string   `yaml:"name"`
	Visibility       string   `yaml:"visibility"`
	Share            string   `yaml:"share"`
	PublicCollective bool     `yaml:"public_collective"`
	Listed           []string `yaml:"listed"`
	PageOnly         []string `yaml:"page_only"`
	Pulls            []string `yaml:"pulls"`
	Counted          bool     `yaml:"counted"`
}

const listReadRuleSignedOut = "signed_out"

var listReadRuleViewers = []string{
	"author", "collective_owner", "member", "contributor", "join_request", "stranger", listReadRuleSignedOut,
}

func loadListReadRuleCases(t *testing.T) []listReadRuleCase {
	t.Helper()
	cases, err := decodeFixtureRows[listReadRuleCase](transcriptListReadRuleYAML)
	if err != nil {
		t.Fatalf("load the list read rule fixture: %v", err)
	}
	present := map[string]bool{}
	for _, c := range cases {
		for _, who := range slices.Concat(c.Listed, c.PageOnly, c.Pulls) {
			if !slices.Contains(listReadRuleViewers, who) {
				t.Fatalf("%s names the unknown viewer %q", c.Name, who)
			}
		}
		if !c.PublicCollective {
			present[c.Visibility+"/"+c.Share] = true
		} else {
			present["public_collective/"+c.Visibility+"/"+c.Share] = true
		}
	}
	required := []string{"public_collective/shared/pending", "public_collective/shared/approved", "public_collective/private/approved"}
	for _, visibility := range shareAttemptVisibilities {
		for _, share := range []string{"not_submitted", "pending", "approved", "rejected"} {
			required = append(required, visibility+"/"+share)
		}
	}
	for _, state := range required {
		if !present[state] {
			t.Fatalf("the list read rule fixture no longer covers %s; restore it", state)
		}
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
	h := New(&config.Config{}, pool, nil)
	h.RegisterTranscriptBrowseRoutes(chi.NewRouter()) // registers the grouped lists
	path := contractPath(t)

	for _, c := range loadListReadRuleCases(t) {
		t.Run(c.Name, func(t *testing.T) {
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
			access, org := "members_only", "org-"+w.localID
			if c.PublicCollective {
				access = "public"
			}
			if _, err := pool.Exec(ctx, `UPDATE groups SET data_access = $2, linked_github_org = $3 WHERE id = $1`, w.group, access, org); err != nil {
				t.Fatal(err)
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

					opens := h.canViewTranscript(ctx, viewer, row)
					if want := listed || slices.Contains(c.PageOnly, who); opens != want {
						t.Fatalf("the transcript page opens = %t, want %t", opens, want)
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

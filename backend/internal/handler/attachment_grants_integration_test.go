//go:build integration

package handler

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

//go:embed testdata/attachment-grants.yaml
var attachmentGrantsYAML []byte

type attachmentGrantCase struct {
	Name       string `yaml:"name"`
	Visibility string `yaml:"visibility"`
	Share      string `yaml:"share"`
	Member     string `yaml:"member"`
	Action     string `yaml:"action"`
	Before     string `yaml:"before"`
	After      string `yaml:"after"`
	DuringPost string `yaml:"during_post"`
	// CollectiveAccess is the collective's data_access; empty means members_only.
	// verified_only is a stored value outside the read setting set.
	CollectiveAccess string `yaml:"collective_access"`
	// SubmittedUnder is the collective's data_access while the share attempt
	// is inserted; empty means collective_access. The collective is set to
	// collective_access after the insert.
	SubmittedUnder string `yaml:"submitted_under"`
	// NewAccess is the data_access a change-access action saves.
	NewAccess    string `yaml:"new_access"`
	PostsNothing bool   `yaml:"posts_nothing"`
}

func TestPromptChecksFollowActualTranscriptGrants_RealPostgres(t *testing.T) {
	cases, err := decodeFixtureRows[attachmentGrantCase](attachmentGrantsYAML)
	if err != nil {
		t.Fatal(err)
	}
	present := map[string]struct{}{}
	for _, c := range cases {
		if _, duplicate := present[c.Name]; duplicate || c.Name == "" {
			t.Fatalf("empty or duplicate grant case %q", c.Name)
		}
		present[c.Name] = struct{}{}
		if !containsString([]string{"private", "shared"}, c.Visibility) || !containsString([]string{"", "pending", "approved"}, c.Share) || !containsString([]string{"owner", "member", "contributor", "pending", "absent"}, c.Member) || !containsString([]string{"none", "approve", "batch-approve", "reject", "remove-transcript", "remove-member", "accept-invitation", "promote-member", "join", "change-access", "rename"}, c.Action) || !containsString([]string{"success", "neutral"}, c.Before) || !containsString([]string{"success", "neutral"}, c.After) || !containsString([]string{"", "members_only", "contributors", "public", "verified_only"}, c.CollectiveAccess) || !containsString([]string{"", "members_only", "public"}, c.SubmittedUnder) || (c.Action == "change-access") != (c.NewAccess != "") {
			t.Fatalf("invalid grant fixture %q", c.Name)
		}
	}
	assertExactTitleFixtureNames(t, "attachment-grants", present, []string{
		"shared_without_an_accepted_grant_is_neutral", "a_pending_member_cannot_satisfy_the_check", "an_accepted_member_satisfies_the_check", "a_review_owner_can_read_a_shared_submission", "a_review_owner_cannot_read_a_private_submission", "approval_refreshes_the_check_without_a_visibility_change", "batch_approval_refreshes_the_check_without_a_visibility_change", "rejection_refreshes_the_unaccepted_check", "removing_the_contribution_revokes_the_check", "the_last_member_leaving_revokes_the_check", "shared_to_private_during_post_revokes_check_success", "accepting_an_invitation_refreshes_the_check", "accepting_a_pending_member_refreshes_the_check", "accepting_a_contributor_who_may_not_read_stays_neutral", "an_open_join_refreshes_the_check", "an_open_join_where_contributors_do_not_read_stays_neutral",
		"a_public_collective_satisfies_the_check_without_a_member", "a_pending_share_to_a_public_collective_is_neutral",
		"letting_contributors_read_refreshes_the_check", "ending_contributor_reads_refreshes_the_check", "opening_the_collective_keeps_an_earlier_share_neutral", "closing_a_public_collective_refreshes_the_check", "saving_the_same_access_again_posts_nothing", "renaming_the_collective_posts_nothing",
		"a_member_under_a_stray_read_value_satisfies_the_check", "a_share_from_before_the_switch_does_not_satisfy_the_check",
	})
	for i, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			ctx := context.Background()
			w := newAttachAudienceWorld(t, attachAudienceCase{Repository: "public", Transcript: "private"}, 997500+int64(i)*10)
			if _, err := w.pool.Exec(ctx, `INSERT INTO group_members (group_id,user_id,role,origin) VALUES ($1,$2,'owner','legacy')`, w.groupID, pgtype.UUID{Bytes: w.owner.ID, Valid: true}); err != nil {
				t.Fatal(err)
			}
			collectiveAccess := c.CollectiveAccess
			if collectiveAccess == "" {
				collectiveAccess = "members_only"
			}
			if _, err := w.pool.Exec(ctx, `UPDATE groups SET data_access = $2 WHERE id = $1`, w.groupID, collectiveAccess); err != nil {
				t.Fatal(err)
			}
			execAsSystem(t, ctx, w.pool, `UPDATE transcripts SET visibility = $2 WHERE id = $1`, w.transcriptID, c.Visibility)
			if c.Member != "absent" {
				if _, err := w.pool.Exec(ctx, `UPDATE group_members SET role = $3 WHERE group_id = $1 AND user_id = $2`, w.groupID, pgtype.UUID{Bytes: w.member.ID, Valid: true}, c.Member); err != nil {
					t.Fatal(err)
				}
			}
			if c.Member == "absent" {
				if _, err := w.pool.Exec(ctx, `DELETE FROM group_members WHERE group_id=$1 AND user_id=$2`, w.groupID, w.member.PgID()); err != nil {
					t.Fatal(err)
				}
			}
			if c.Share != "" {
				if c.SubmittedUnder != "" {
					if _, err := w.pool.Exec(ctx, `UPDATE groups SET data_access = $2 WHERE id = $1`, w.groupID, c.SubmittedUnder); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := w.pool.Exec(ctx, `INSERT INTO transcript_share_attempts (transcript_id,group_id,event_num,status) VALUES ($1,$2,1,$3)`, w.transcriptID, w.groupID, c.Share); err != nil {
					t.Fatal(err)
				}
				if _, err := w.pool.Exec(ctx, `UPDATE groups SET data_access = $2 WHERE id = $1`, w.groupID, collectiveAccess); err != nil {
					t.Fatal(err)
				}
			}
			if c.DuringPost != "" {
				if c.DuringPost != "private" {
					t.Fatal("unsupported visibility drift fixture")
				}
				w.fake.mu.Lock()
				w.fake.beforeCommentWrite = func() {
					if postedNow(w.fake).conclusion != "success" {
						t.Error("the accepted shared grant never produced success before its revocation")
					}
					if rec := transcriptVisibilityPatch(t, w.h, w.owner, w.transcriptID, c.DuringPost); rec.Code != http.StatusOK {
						t.Errorf("narrow status %d: %s", rec.Code, rec.Body.String())
					}
				}
				w.fake.mu.Unlock()
			}
			attachmentConfirm(t, w.h, pgtype.UUID{Bytes: w.owner.ID, Valid: true}, "acme", w.repoName, w.number)
			before := postedNow(w.fake)
			if before.conclusion != c.Before {
				t.Fatalf("before conclusion %q, want %q", before.conclusion, c.Before)
			}
			if c.Action == "none" {
				return
			}
			router := chi.NewRouter()
			router.Patch("/groups/{id}/shares/{transcriptID}", w.h.ReviewShare)
			router.Patch("/groups/{id}/shares", w.h.BatchReviewShares)
			router.Delete("/groups/{id}/transcripts/{transcriptID}", w.h.RemoveGroupTranscript)
			router.Delete("/groups/{id}/members/{userID}", w.h.RemoveGroupMember)
			router.Post("/users/me/invitations/{invitationID}/accept", w.h.AcceptMyInvitation)
			router.Post("/groups/{id}/join", w.h.JoinGroup)
			router.Patch("/groups/{id}/members/{userID}/role", w.h.PromoteMember)
			router.Patch("/groups/{id}", w.h.UpdateGroup)
			actor := w.owner
			method, path, body := http.MethodPatch, fmt.Sprintf("/groups/%s/shares/%s", uuidFromPg(w.groupID), uuidFromPg(w.transcriptID)), `{"status":"approved"}`
			switch c.Action {
			case "batch-approve":
				path = fmt.Sprintf("/groups/%s/shares", uuidFromPg(w.groupID))
				body = fmt.Sprintf(`{"status":"approved","transcript_ids":["%s"]}`, uuidFromPg(w.transcriptID))
			case "reject":
				body = `{"status":"rejected"}`
			case "remove-transcript":
				method = http.MethodDelete
				path = fmt.Sprintf("/groups/%s/transcripts/%s", uuidFromPg(w.groupID), uuidFromPg(w.transcriptID))
				body = ""
			case "accept-invitation":
				target, err := w.h.queries.GetUserByID(ctx, w.member.PgID())
				if err != nil {
					t.Fatal(err)
				}
				var invitationID pgtype.UUID
				if err := w.pool.QueryRow(ctx, `INSERT INTO collective_invitations (group_id, invitee_id, invited_username, invited_by, status, expires_at)
					VALUES ($1, $2, lower($3), $4, 'pending', now() + interval '30 days') RETURNING id`,
					w.groupID, w.member.PgID(), target.GithubUsername, pgtype.UUID{Bytes: w.owner.ID, Valid: true}).Scan(&invitationID); err != nil {
					t.Fatal(err)
				}
				method = http.MethodPost
				path = fmt.Sprintf("/users/me/invitations/%s/accept", uuidFromPg(invitationID))
				body = ""
				actor = w.member
			case "promote-member":
				path = fmt.Sprintf("/groups/%s/members/%s/role", uuidFromPg(w.groupID), w.member.ID)
				body = `{"role":"contributor"}`
			case "join":
				if _, err := w.pool.Exec(ctx, `UPDATE groups SET acceptance_mode='open' WHERE id=$1`, w.groupID); err != nil {
					t.Fatal(err)
				}
				method = http.MethodPost
				path = fmt.Sprintf("/groups/%s/join", uuidFromPg(w.groupID))
				body = ""
				actor = w.member
			case "change-access":
				path = fmt.Sprintf("/groups/%s", uuidFromPg(w.groupID))
				body = fmt.Sprintf(`{"data_access":%q}`, c.NewAccess)
			case "rename":
				path = fmt.Sprintf("/groups/%s", uuidFromPg(w.groupID))
				body = `{"name":"renamed collective"}`
			case "remove-member":
				method = http.MethodDelete
				path = fmt.Sprintf("/groups/%s/members/%s", uuidFromPg(w.groupID), w.member.ID)
				body = ""
			}
			req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
			req = req.WithContext(context.WithValue(req.Context(), UserContextKey, actor))
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("grant action status %d: %s", rec.Code, rec.Body.String())
			}
			after := postedNow(w.fake)
			if c.PostsNothing {
				if after != before {
					t.Fatal("a setting that changes no reader reached the pull request")
				}
				return
			}
			if after.edits <= before.edits {
				t.Fatal("the committed grant change never refreshed the posted check")
			}
			if after.conclusion != c.After {
				t.Fatalf("after conclusion %q, want %q", after.conclusion, c.After)
			}
			if got := readTranscriptVisibility(t, ctx, w.pool, w.transcriptID); got != c.Visibility {
				t.Fatalf("grant action moved visibility to %q", got)
			}
		})
	}
}

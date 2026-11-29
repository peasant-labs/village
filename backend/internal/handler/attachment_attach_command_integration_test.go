//go:build integration

package handler

import (
	"context"
	_ "embed"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

// The author's own click, end to end: a `/peasant attach` comment dispatched
// the way the receiver does, so the decode, the authorization table, and the
// lifecycle run together against real PostgreSQL. The waiting rows are why the
// path exists: a click that accepts nothing must say why on the pull request,
// edit that same comment when repeated, and hand it to the publish that
// completes the attachment, while the consented and toggled-off paths stay as
// silent as they have always been.

// attachCommandFixture is the fixture this file embeds; the path is named once
// beside the embed and used everywhere, including errors.
const attachCommandFixture = "testdata/github_webhook/attach-command.yaml"

//go:embed testdata/github_webhook/attach-command.yaml
var attachCommandYAML []byte

type attachCommandCase struct {
	Name                   string `yaml:"name"`
	Ingress                string `yaml:"ingress"`
	TranscriptMatches      bool   `yaml:"transcript_matches"`
	Deliveries             int    `yaml:"deliveries"`
	Sender                 string `yaml:"sender"`
	PostCheck              bool   `yaml:"post_check"`
	ThenPublishesAMatch    bool   `yaml:"then_publishes_a_match"`
	ThenPublishesUnrelated bool   `yaml:"then_publishes_unrelated"`
	ClickState             string `yaml:"click_state"`
	Expect                 struct {
		State             string `yaml:"state"`
		CommentsPosted    int    `yaml:"comments_posted"`
		CommentEdits      int    `yaml:"comment_edits"`
		CommentIDRecorded bool   `yaml:"comment_id_recorded"`
	} `yaml:"expect"`
}

// requiredAttachCommandCases names every row: the waiting click's explanation,
// its repeat, the publish that replaces it, the publish hook's silence, the
// collective's toggle, the member's request, and the check-run button's click.
var requiredAttachCommandCases = []string{
	"attach-waiting-posts-explanation",
	"attach-waiting-repeat-edits-comment",
	"attach-waiting-then-publish-replaces-comment",
	"publish-hook-waiting-stays-silent",
	"toggle-off-waiting-posts-no-comment",
	"member-request-keeps-its-silence",
	"check-run-button-waiting-click-posts-the-same-comment",
}

func loadAttachCommandCases(t *testing.T) []attachCommandCase {
	t.Helper()
	cases, err := decodeFixtureRows[attachCommandCase](attachCommandYAML)
	if err != nil {
		t.Fatalf("load %s: %v", attachCommandFixture, err)
	}
	present := map[string]struct{}{}
	for i := range cases {
		c := cases[i]
		if c.Sender == "" {
			// The author is the default commenter; only a member row says so.
			c.Sender = "author"
		}
		if c.Ingress == "" {
			// The comment is the default ingress; only a button row says so.
			c.Ingress = "comment"
		}
		if !containsString([]string{"comment", "check_run"}, c.Ingress) {
			t.Fatalf("row %q: ingress %q is not comment or check_run", c.Name, c.Ingress)
		}
		if c.Ingress == "check_run" && c.Sender != "author" {
			t.Fatalf("row %q: a check-run button is author-only, so sender must be the author", c.Name)
		}
		if _, repeated := present[c.Name]; c.Name == "" || repeated {
			t.Fatalf("attach-command row name %q is empty or repeated", c.Name)
		}
		present[c.Name] = struct{}{}
		if !containsString([]string{"author", "member"}, c.Sender) {
			t.Fatalf("row %q: sender %q is not author or member", c.Name, c.Sender)
		}
		if !containsString([]string{"attached", "waiting", "preview", "detached", "requested", "none"}, c.Expect.State) {
			t.Fatalf("row %q: state %q is not an attachment state or none", c.Name, c.Expect.State)
		}
		if !containsString([]string{"attached", "waiting", "preview", "detached", "requested"}, c.ClickState) {
			t.Fatalf("row %q: click_state %q is not an attachment state", c.Name, c.ClickState)
		}
		if c.Deliveries < 1 {
			t.Fatalf("row %q: deliveries %d, want at least one", c.Name, c.Deliveries)
		}
		if c.ThenPublishesAMatch && c.ThenPublishesUnrelated {
			t.Fatalf("row %q: cannot publish a match and an unrelated transcript in one row", c.Name)
		}
		cases[i] = c
	}
	assertExactTitleFixtureNames(t, "attach-command", present, requiredAttachCommandCases)
	return cases
}

// TestTheAuthorAttachClickAnswersAndWait_RealPostgres drives every row of
// testdata/github_webhook/attach-command.yaml through the production
// dispatcher over real PostgreSQL, with the fake GitHub standing in for the
// pull request's commits and the posting.
func TestTheAuthorAttachClickAnswersAndWait_RealPostgres(t *testing.T) {
	for i, c := range loadAttachCommandCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			h, pool, blobs, fake := attachmentTestHandler(t)
			h.githubDispatcher = promptCommandDispatcher{h: h}
			ctx := context.Background()
			authorGitHubID := 996700 + int64(i)*10
			owner := attachmentInsertOwner(t, ctx, pool, authorGitHubID)
			defer cleanupOwners(t, ctx, pool, owner)

			repoName := "click-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
			groupID := attachmentLinkCollective(t, ctx, pool, owner, "acme", repoName, true, "informational")
			if !c.PostCheck {
				if _, err := pool.Exec(ctx, `UPDATE groups SET post_prompts_check = false WHERE id = $1`, groupID); err != nil {
					t.Fatalf("turn the collective's prompts toggle off: %v", err)
				}
			}

			sha := fmt.Sprintf("a%039d", authorGitHubID)
			unrelated := fmt.Sprintf("b%039d", authorGitHubID)
			remote := "git@github.com:acme/" + repoName + ".git"
			recorded := unrelated
			if c.TranscriptMatches {
				recorded = sha
			}
			transcriptID := attachmentSeedTranscript(t, ctx, pool, blobs, owner, remote, recorded, "private", "feat/x", time.Now().Add(-time.Hour))

			senderID, association := authorGitHubID, "NONE"
			if c.Sender == "member" {
				member := attachmentInsertOwner(t, ctx, pool, authorGitHubID+1)
				defer cleanupOwners(t, ctx, pool, member)
				senderID, association = authorGitHubID+1, "MEMBER"
			}

			fake.setPullRequest(sha, authorGitHubID)
			fake.setPullCommits(sha)

			const number = 71
			for delivery := 0; delivery < c.Deliveries; delivery++ {
				eventType, event := "issue_comment", issueCommentEvent(repoName, number, senderID, association, "/peasant attach")
				if c.Ingress == "check_run" {
					eventType, event = "check_run", checkRunEvent(repoName, number, senderID, "attach")
				}
				if err := dispatchEvent(t, h, eventType, event); err != nil {
					t.Fatalf("dispatch the attach click, delivery %d: %v", delivery+1, err)
				}
			}

			attachment, err := h.queries.GetPullRequestAttachmentForPull(ctx, sqlc.GetPullRequestAttachmentForPullParams{Lower: "acme", Lower_2: repoName, Number: number})
			if err != nil {
				t.Fatalf("the comment created no attachment: %v", err)
			}
			if attachment.State != c.ClickState {
				t.Fatalf("attachment state after the click = %q, want %q", attachment.State, c.ClickState)
			}
			if attachment.CommentID.Valid != c.Expect.CommentIDRecorded {
				t.Fatalf("comment id recorded = %t, want %t", attachment.CommentID.Valid, c.Expect.CommentIDRecorded)
			}
			if c.Sender == "member" {
				if !attachment.RequesterGithubID.Valid || attachment.RequesterGithubID.Int64 != senderID {
					t.Fatalf("requester = %v, want the member's id %d recorded", attachment.RequesterGithubID, senderID)
				}
			}

			const waitingCopy = "No published transcript of yours has a recorded commit from this pull request yet"
			if c.ThenPublishesAMatch || c.ThenPublishesUnrelated {
				published := sha
				if c.ThenPublishesUnrelated {
					published = unrelated
				}
				if code, pub := attachmentPublish(t, h, owner, "attachment-owner", remote, published); code != http.StatusCreated {
					t.Fatalf("publish a transcript: status = %d (%s), want 201", code, pub)
				}
				after, err := h.queries.GetPullRequestAttachment(ctx, attachment.ID)
				if err != nil {
					t.Fatal(err)
				}
				if after.State != c.Expect.State {
					t.Fatalf("state after the publish = %q, want %q", after.State, c.Expect.State)
				}
				if after.CommentID != attachment.CommentID {
					t.Fatalf("comment id changed from %v to %v: the publish must edit the same comment in place", attachment.CommentID, after.CommentID)
				}
			}

			fake.mu.Lock()
			comments, edits, body := fake.commentCreates, fake.commentEdits, fake.lastCommentBody
			fake.mu.Unlock()
			if comments != c.Expect.CommentsPosted || edits != c.Expect.CommentEdits {
				t.Fatalf("sticky comments created = %d and edited = %d, want %d and %d", comments, edits, c.Expect.CommentsPosted, c.Expect.CommentEdits)
			}
			if comments > 0 && !c.ThenPublishesAMatch {
				if !strings.Contains(body, waitingCopy) {
					t.Fatalf("the waiting comment does not explain why nothing attached: %q", body)
				}
				if strings.Contains(body, "transcripts/") {
					t.Fatalf("the waiting comment names a transcript: %q", body)
				}
			}
			if c.ThenPublishesAMatch {
				if !strings.Contains(body, "peasant / prompts") || strings.Contains(body, waitingCopy) {
					t.Fatalf("the publish did not replace the waiting comment with the digest: %q", body)
				}
			}

			if visibility := readTranscriptVisibility(t, ctx, pool, transcriptID); visibility != dbVisibilityPrivate {
				t.Errorf("visibility = %q, want %s: attaching never changes who can read a transcript", visibility, dbVisibilityPrivate)
			}
		})
	}
}

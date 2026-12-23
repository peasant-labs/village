//go:build integration

package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peasant-labs/schema"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
	"github.com/peasant-labs/village/backend/internal/promptattach"
)

// The publish hook: a stored transcript completes a waiting request or refreshes
// an attached attachment for the same repository, through the same acceptance
// policy a click uses. These tests publish through the real handler, so the hook
// runs exactly where it does in production.

// attachmentPublish stores one transcript carrying a git remote and a recorded
// commit, which is what makes it a candidate for the attachment's repository.
func attachmentPublish(t *testing.T, h *Handler, owner pgtype.UUID, username, remote, commitSHA string) (int, string) {
	t.Helper()
	return attachmentPublishSession(t, h, owner, username, remote, commitSHA, uuid.NewString(), attachmentPublicationContent())
}

// attachmentPublishWithCommitRepository publishes a transcript whose recorded
// commit names the repository it belongs to, the shape a polyrepo host session
// produces: the transcript remote names the host, the commit names the nested
// repository it changed.
func attachmentPublishWithCommitRepository(t *testing.T, h *Handler, owner pgtype.UUID, username, remote, commitSHA, repository string) (int, string) {
	t.Helper()
	return attachmentPublishCommits(t, h, owner, username, remote, []schema.CommitInfo{{
		Hash:        commitSHA,
		Repository:  repository,
		Message:     "m",
		AuthorName:  "A",
		AuthorEmail: "a@x.io",
		CommitTime:  1700000000000,
		AuthorTime:  1700000000000,
	}}, uuid.NewString(), attachmentPublicationContent())
}

// attachmentPublishSession publishes under a chosen session id and body, so a
// test can publish the same session twice and drive the republish path: the
// second publish replaces the content of a transcript that already exists.
func attachmentPublishSession(t *testing.T, h *Handler, owner pgtype.UUID, username, remote, commitSHA, sessionID string, content []byte) (int, string) {
	t.Helper()
	commits := []schema.CommitInfo{{
		Hash:        commitSHA,
		Message:     "m",
		AuthorName:  "A",
		AuthorEmail: "a@x.io",
		CommitTime:  1700000000000,
		AuthorTime:  1700000000000,
	}}
	return attachmentPublishCommits(t, h, owner, username, remote, commits, sessionID, content)
}

func attachmentPublishCommits(t *testing.T, h *Handler, owner pgtype.UUID, username, remote string, commits []schema.CommitInfo, sessionID string, content []byte) (int, string) {
	t.Helper()
	var remotePtr *string
	if remote != "" {
		remoteCopy := remote
		remotePtr = &remoteCopy
	}
	branch := "feat/x"
	metadata := schema.PublishRequest{
		Identity:    schema.SessionIdentity{SessionID: schema.SessionID(sessionID), SchemaVersion: 2},
		Model:       schema.ModelInfo{Harness: schema.HarnessClaudeCode, Model: "attachment-test"},
		Timestamp:   schema.TimestampInfo{Start: 1700000000000, End: 1700000060000},
		Source:      schema.SourceInfo{FilePath: "/fixtures/attachment.jsonl", Format: "jsonl"},
		Git:         schema.GitContext{Remote: remotePtr, Branch: &branch, Commits: commits},
		Project:     schema.ProjectContext{Hash: testProjectHash, Name: "attachment-fixture"},
		Stats:       schema.SessionStats{TurnCount: 2, ToolCallCount: 0, DurationMs: 1000, TokensIn: 60, TokensOut: 40},
		Diagnostics: schema.DiagnosticsInfo{Warnings: []schema.DiagnosticEntry{}},
	}
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		t.Fatalf("marshal attachment publish metadata: %v", err)
	}
	body, boundary := multipartBody(t, map[string]string{"metadata": string(metadataJSON)}, string(content))
	r := httptest.NewRequest(http.MethodPost, "/api/v1/transcripts/publish", body)
	r.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	r = r.WithContext(context.WithValue(context.Background(), UserContextKey, &AuthUser{ID: uuid.UUID(owner.Bytes), Username: username}))
	w := httptest.NewRecorder()
	h.PublishTranscript(w, r)
	if err := h.DrainPublishAttachments(context.Background()); err != nil {
		t.Fatalf("drain publish attachment work: %v", err)
	}
	return w.Code, w.Body.String()
}

func attachmentWaiting(t *testing.T, ctx context.Context, h *Handler, groupID, owner pgtype.UUID, repoName, sha string, number int) sqlc.PullRequestAttachment {
	t.Helper()
	attachment, err := h.queries.CreatePullRequestAttachment(ctx, sqlc.CreatePullRequestAttachmentParams{
		GroupID: groupID, RepoOwner: "acme", RepoName: repoName, GithubRepoID: 4242, Number: int32(number),
		HeadSha: sha, BaseRemote: "acme/" + repoName, HeadRemote: "acme/" + repoName, AuthorID: owner,
	})
	if err != nil {
		t.Fatalf("create waiting attachment: %v", err)
	}
	moved, err := promptattach.Transition(ctx, h.queries, attachment.ID, promptattach.Waiting)
	if err != nil {
		t.Fatalf("move attachment to waiting: %v", err)
	}
	return moved
}

// TestPublishedTranscriptCompletesAWaitingAttachment is the hooked-repository
// case: nobody clicks again, and the publish completes the request the author
// had already consented to.
func TestPublishedTranscriptCompletesAWaitingAttachment(t *testing.T) {
	h, pool, _, fake := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 993006)
	defer cleanupOwners(t, ctx, pool, owner)

	repoName := "publish-wait-" + fmt.Sprintf("%d", time.Now().UnixNano())[:8]
	groupID := attachmentLinkCollective(t, ctx, pool, owner, "acme", repoName, true, "informational")
	sha := "aaa1234000000000000000000000000000000021"
	attachment := attachmentWaiting(t, ctx, h, groupID, owner, repoName, sha, 31)

	fake.setPullRequest(sha, 993006)
	fake.setPullCommits(sha)

	code, body := attachmentPublish(t, h, owner, "attachment-owner", "git@github.com:acme/"+repoName+".git", sha)
	if code != http.StatusCreated {
		t.Fatalf("publish status = %d (%s), want 201", code, body)
	}

	updated, err := h.queries.GetPullRequestAttachment(ctx, attachment.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.State != "attached" {
		t.Fatalf("state = %q after the publish, want attached", updated.State)
	}
	if !updated.CommentID.Valid {
		t.Error("no sticky comment was recorded")
	}
	fake.mu.Lock()
	comments := fake.commentCreates
	fake.mu.Unlock()
	if comments != 1 {
		t.Fatalf("comment creates = %d, want 1", comments)
	}
}

// TestPublishedUnrelatedSessionLeavesTheRequestWaiting is the acceptance the
// hook exists to enforce: a transcript that the policy does not accept completes
// nothing and exposes nothing, even though its remote names the repository.
func TestPublishedUnrelatedSessionLeavesTheRequestWaiting(t *testing.T) {
	h, pool, _, fake := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 993007)
	defer cleanupOwners(t, ctx, pool, owner)

	repoName := "publish-unrelated-" + fmt.Sprintf("%d", time.Now().UnixNano())[:8]
	groupID := attachmentLinkCollective(t, ctx, pool, owner, "acme", repoName, true, "informational")
	sha := "bbb1234000000000000000000000000000000022"
	_ = groupID
	attachment := attachmentWaiting(t, ctx, h, groupID, owner, repoName, sha, 32)

	// The pull request carries a different commit, so the published transcript's
	// recorded commit does not resolve into it. The published transcript also
	// records the pull request's OWN branch name, which is exactly the
	// coincidence the acceptance names: a branch is discovery, never acceptance,
	// so a same-repository session on the same branch still completes nothing.
	fake.setPullRequest(sha, 993007)
	fake.setPullCommits("9991234000000000000000000000000000000023")

	code, body := attachmentPublish(t, h, owner, "attachment-owner", "git@github.com:acme/"+repoName+".git", "8881234000000000000000000000000000000024")
	if code != http.StatusCreated {
		t.Fatalf("publish status = %d (%s), want 201", code, body)
	}

	updated, err := h.queries.GetPullRequestAttachment(ctx, attachment.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.State != "waiting" {
		t.Fatalf("state = %q, want waiting: an unrelated session must not complete the request", updated.State)
	}
	if updated.CommentID.Valid || len(updated.Digest) > 0 {
		t.Fatalf("attachment = %+v, want no digest and no comment", updated)
	}
	var bindings int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM pull_request_attachment_transcripts WHERE attachment_id = $1", attachment.ID).Scan(&bindings); err != nil {
		t.Fatal(err)
	}
	if bindings != 0 {
		t.Fatalf("bindings = %d, want none", bindings)
	}
	fake.mu.Lock()
	comments := fake.commentCreates
	fake.mu.Unlock()
	if comments != 0 {
		t.Fatalf("an unrelated session posted %d comments", comments)
	}
}

// TestPublishedAcceptedSessionRefreshesAnAttachedAttachment proves an attached
// attachment extends when a later publish is accepted: the new transcript is
// bound, keeping its own visibility, and the digest, edited in place, grows to
// include it.
func TestPublishedAcceptedSessionRefreshesAnAttachedAttachment(t *testing.T) {
	h, pool, blobs, fake := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 993008)
	defer cleanupOwners(t, ctx, pool, owner)

	repoName := "publish-refresh-" + fmt.Sprintf("%d", time.Now().UnixNano())[:8]
	attachmentLinkCollective(t, ctx, pool, owner, "acme", repoName, true, "informational")
	first := "ccc1234000000000000000000000000000000025"
	second := "ddd1234000000000000000000000000000000026"
	attachmentSeedTranscript(t, ctx, pool, blobs, owner, "git@github.com:acme/"+repoName+".git", first, "private", "", time.Now().Add(-2*time.Hour))
	secondTranscript := attachmentSeedTranscript(t, ctx, pool, blobs, owner, "git@github.com:acme/"+repoName+".git", second, "private", "", time.Now().Add(-time.Hour))

	// Preview through the author's comment, then confirm: a click asks first.
	fake.setPullRequest(first, 993008)
	fake.setPullCommits(first)
	h.githubDispatcher = promptCommandDispatcher{h: h}
	if err := dispatchEvent(t, h, "issue_comment", issueCommentEvent(repoName, 33, 993008, "NONE", "/peasant attach")); err != nil {
		t.Fatal(err)
	}
	attachmentConfirm(t, h, owner, "acme", repoName, 33)
	attached, err := h.queries.GetPullRequestAttachmentForPull(ctx, sqlc.GetPullRequestAttachmentForPullParams{Lower: "acme", Lower_2: repoName, Number: 33})
	if err != nil {
		t.Fatal(err)
	}
	if attached.State != "attached" {
		t.Fatalf("state = %q before the publish, want attached", attached.State)
	}
	before := attached.Digest
	fake.mu.Lock()
	editsBefore := fake.commentEdits
	fake.mu.Unlock()

	// A later publish on the same repository whose commit IS in the pull request
	// is accepted and extends the digest.
	fake.setPullCommits(first, second)
	code, body := attachmentPublish(t, h, owner, "attachment-owner", "git@github.com:acme/"+repoName+".git", second)
	if code != http.StatusCreated {
		t.Fatalf("publish status = %d (%s), want 201", code, body)
	}

	updated, err := h.queries.GetPullRequestAttachment(ctx, attached.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.State != "attached" {
		t.Fatalf("state = %q, want attached", updated.State)
	}
	if string(updated.Digest) == string(before) {
		t.Fatal("the digest did not change after an accepted publish")
	}
	if !strings.Contains(string(updated.Digest), uuid.UUID(secondTranscript.Bytes).String()) {
		t.Fatalf("the digest does not mention the newly accepted transcript: %s", string(updated.Digest))
	}

	var addedVisibility string
	if err := pool.QueryRow(ctx, "SELECT visibility FROM transcripts WHERE id = $1", secondTranscript).Scan(&addedVisibility); err != nil {
		t.Fatal(err)
	}
	if addedVisibility != "private" {
		t.Fatalf("the newly accepted transcript visibility = %q, want private: binding it changes nothing about who can read it", addedVisibility)
	}
	var bindings int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM pull_request_attachment_transcripts WHERE attachment_id = $1", attached.ID).Scan(&bindings); err != nil {
		t.Fatal(err)
	}
	// Three: the two seeded transcripts and the published one, whose recorded
	// commit is also in the pull request, so the same policy accepts it too.
	if bindings != 3 {
		t.Fatalf("bindings = %d, want the two seeded transcripts and the published one", bindings)
	}
	fake.mu.Lock()
	edits, creates := fake.commentEdits-editsBefore, fake.commentCreates
	fake.mu.Unlock()
	if edits != 1 || creates != 1 {
		t.Fatalf("the publish made %d comment edits over %d comments, want 1 edit of the one comment (edited in place, not reposted)", edits, creates)
	}
}

// TestPublishedUnrelatedSessionDoesNotRepost proves the other half: an unrelated
// publish on an attached pull request does not edit the digest at all.
func TestPublishedUnrelatedSessionDoesNotRepost(t *testing.T) {
	h, pool, blobs, fake := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 993009)
	defer cleanupOwners(t, ctx, pool, owner)

	repoName := "publish-noop-" + fmt.Sprintf("%d", time.Now().UnixNano())[:8]
	attachmentLinkCollective(t, ctx, pool, owner, "acme", repoName, true, "informational")
	sha := "eee1234000000000000000000000000000000027"
	attachmentSeedTranscript(t, ctx, pool, blobs, owner, "git@github.com:acme/"+repoName+".git", sha, "private", "", time.Now().Add(-time.Hour))

	fake.setPullRequest(sha, 993009)
	fake.setPullCommits(sha)
	h.githubDispatcher = promptCommandDispatcher{h: h}
	if err := dispatchEvent(t, h, "issue_comment", issueCommentEvent(repoName, 34, 993009, "NONE", "/peasant attach")); err != nil {
		t.Fatal(err)
	}
	// Attach it before publishing, or the attachment would not be in a state the
	// hook considers and the publish below would never reach the branch this test
	// claims to cover.
	attachmentConfirm(t, h, owner, "acme", repoName, 34)
	attached, err := h.queries.GetPullRequestAttachmentForPull(ctx, sqlc.GetPullRequestAttachmentForPullParams{Lower: "acme", Lower_2: repoName, Number: 34})
	if err != nil {
		t.Fatal(err)
	}
	if attached.State != "attached" {
		t.Fatalf("state = %q before the unrelated publish, want attached: an attachment that never attached cannot prove what a publish does to one", attached.State)
	}
	fake.mu.Lock()
	editsBefore := fake.commentEdits
	fake.mu.Unlock()

	// The published transcript's commit is not in the pull request.
	code, body := attachmentPublish(t, h, owner, "attachment-owner", "git@github.com:acme/"+repoName+".git", "7771234000000000000000000000000000000028")
	if code != http.StatusCreated {
		t.Fatalf("publish status = %d (%s), want 201", code, body)
	}

	updated, err := h.queries.GetPullRequestAttachment(ctx, attached.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(updated.Digest) != string(attached.Digest) {
		t.Fatal("an unrelated publish changed the digest")
	}
	fake.mu.Lock()
	editsAfter := fake.commentEdits
	fake.mu.Unlock()
	if editsAfter != editsBefore {
		t.Fatalf("an unrelated publish edited the comment %d times, want none", editsAfter-editsBefore)
	}
}

// TestRepublishedSessionDedupesTheAttachment is the mounted dedup proof: the
// SAME session published twice through the real PublishTranscript handler over
// real PostgreSQL leaves one transcript row, one attachment row, one
// attachment-transcript binding, and one sticky comment. The attachment starts
// waiting, so the first publish is the one that completes it; the second is a
// republish of the same source identity, which must reuse the row rather than
// append a second one.
//
// A republish of an attached transcript also narrows it and reposts the digest;
// that narrowing is asserted where it belongs
// (TestUnconfirmedRepublishStopsListingTheTranscript_RealPostgres). What this test pins
// is the row identity: no second transcript, attachment, binding, or sticky
// comment appears, and the binding keeps the visibility recorded at the first
// attach.
func TestRepublishedSessionDedupesTheAttachment(t *testing.T) {
	h, pool, _, fake := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 993014)
	defer cleanupOwners(t, ctx, pool, owner)

	repoName := "publish-dedup-" + fmt.Sprintf("%d", time.Now().UnixNano())[:8]
	groupID := attachmentLinkCollective(t, ctx, pool, owner, "acme", repoName, true, "informational")
	sha := "ddd1234000000000000000000000000000000041"
	attachment := attachmentWaiting(t, ctx, h, groupID, owner, repoName, sha, 51)

	fake.setPullRequest(sha, 993014)
	fake.setPullCommits(sha)

	sessionID := uuid.NewString()
	remote := "git@github.com:acme/" + repoName + ".git"

	firstCode, firstBody := attachmentPublishSession(t, h, owner, "attachment-owner", remote, sha, sessionID, attachmentPublicationContent())
	if firstCode != http.StatusCreated {
		t.Fatalf("first publish status = %d (%s), want 201", firstCode, firstBody)
	}
	afterFirst, err := h.queries.GetPullRequestAttachment(ctx, attachment.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterFirst.State != "attached" {
		t.Fatalf("state after the first publish = %q, want attached", afterFirst.State)
	}

	secondCode, secondBody := attachmentPublishSession(t, h, owner, "attachment-owner", remote, sha, sessionID, attachmentPublicationContent())
	if secondCode != http.StatusOK {
		t.Fatalf("republish status = %d (%s), want 200: the source identity is reused, not created", secondCode, secondBody)
	}

	var transcripts int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM transcripts WHERE owner_id = $1 AND local_id = $2", owner, sessionID).Scan(&transcripts); err != nil {
		t.Fatal(err)
	}
	if transcripts != 1 {
		t.Fatalf("transcript rows for the republished session = %d, want 1", transcripts)
	}
	// Counted the way a duplicate would actually appear — this author's
	// attachments for this repository — not by primary key, which is unique by
	// definition and so could only ever be one.
	var attachments int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM pull_request_attachments WHERE author_id = $1 AND lower(repo_name) = lower($2)", owner, repoName).Scan(&attachments); err != nil {
		t.Fatal(err)
	}
	if attachments != 1 {
		t.Fatalf("attachments for the repository after the republish = %d, want 1", attachments)
	}
	var bindings int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM pull_request_attachment_transcripts WHERE attachment_id = $1", attachment.ID).Scan(&bindings); err != nil {
		t.Fatal(err)
	}
	if bindings != 1 {
		t.Fatalf("attachment-transcript bindings = %d, want exactly the one the first publish bound", bindings)
	}
	afterSecond, err := h.queries.GetPullRequestAttachment(ctx, attachment.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterSecond.State != "attached" {
		t.Fatalf("state after the republish = %q, want attached", afterSecond.State)
	}

	// The binding keeps the visibility recorded when it was made, even though the
	// republish rewrote the transcript row.
	var transcriptID pgtype.UUID
	if err := pool.QueryRow(ctx, "SELECT id FROM transcripts WHERE owner_id = $1 AND local_id = $2", owner, sessionID).Scan(&transcriptID); err != nil {
		t.Fatalf("read the republished transcript id: %v", err)
	}
	binding, err := h.queries.GetPullRequestAttachmentTranscript(ctx, sqlc.GetPullRequestAttachmentTranscriptParams{
		AttachmentID: attachment.ID,
		TranscriptID: transcriptID,
	})
	if err != nil {
		t.Fatalf("read the surviving binding: %v", err)
	}
	if binding.PreviousVisibility != "private" {
		t.Fatalf("previous_visibility after the republish = %q, want the value recorded at the first attach", binding.PreviousVisibility)
	}

	fake.mu.Lock()
	creates := fake.commentCreates
	fake.mu.Unlock()
	if creates != 1 {
		t.Fatalf("comment creates = %d, want exactly one sticky comment: a republish must not post a second one", creates)
	}
}

// TestPublishedTranscriptDoesNotAnswerForAPendingPreview pins the other half of
// the waiting carve-out: a publish completes a WAITING request, but it must not
// answer a preview the author has been shown and has not confirmed.
//
// Two independent things stop it: the hook only considers waiting and attached
// attachments, and the direct-attach path requires the waiting state. This pins
// the guarantee they serve — a publish leaves a preview alone.
func TestPublishedTranscriptDoesNotAnswerForAPendingPreview(t *testing.T) {
	h, pool, blobs, fake := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 993013)
	defer cleanupOwners(t, ctx, pool, owner)

	repoName := "publish-preview-" + fmt.Sprintf("%d", time.Now().UnixNano())[:8]
	attachmentLinkCollective(t, ctx, pool, owner, "acme", repoName, true, "informational")
	sha := "eee1234000000000000000000000000000000031"
	attachmentSeedTranscript(t, ctx, pool, blobs, owner, "git@github.com:acme/"+repoName+".git", sha, "private", "", time.Now().Add(-time.Hour))

	// A click previews, because a transcript already matches.
	fake.setPullRequest(sha, 993013)
	fake.setPullCommits(sha)
	h.githubDispatcher = promptCommandDispatcher{h: h}
	if err := dispatchEvent(t, h, "issue_comment", issueCommentEvent(repoName, 41, 993013, "NONE", "/peasant attach")); err != nil {
		t.Fatalf("dispatch the attach comment: %v", err)
	}
	before, err := h.queries.GetPullRequestAttachmentForPull(ctx, sqlc.GetPullRequestAttachmentForPullParams{Lower: "acme", Lower_2: repoName, Number: 41})
	if err != nil {
		t.Fatal(err)
	}
	if before.State != "preview" {
		t.Fatalf("state = %q after the click, want preview", before.State)
	}
	// The click posted the preview comment, and only that.
	fake.mu.Lock()
	previewCreates, previewEdits, previewBody := fake.commentCreates, fake.commentEdits, fake.lastCommentBody
	fake.mu.Unlock()
	if previewCreates != 1 || previewEdits != 0 {
		t.Fatalf("the click made %d comments and %d edits, want the one preview comment", previewCreates, previewEdits)
	}

	code, body := attachmentPublish(t, h, owner, "attachment-owner", "git@github.com:acme/"+repoName+".git", sha)
	if code != http.StatusCreated {
		t.Fatalf("publish status = %d (%s), want 201", code, body)
	}

	after, err := h.queries.GetPullRequestAttachment(ctx, before.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != "preview" {
		t.Fatalf("state = %q after a publish, want preview: the author has been asked and has not answered, so a publish must not answer for them", after.State)
	}
	fake.mu.Lock()
	comments, edits, checks, last := fake.commentCreates, fake.commentEdits, fake.checkCreates, fake.lastCommentBody
	fake.mu.Unlock()
	if comments != previewCreates || edits != previewEdits || checks != 0 || last != previewBody {
		t.Fatalf("a publish over a pending preview made comments %d->%d, edits %d->%d, checks %d, want nothing new: nothing but the preview is posted before the author confirms", previewCreates, comments, previewEdits, edits, checks)
	}
}

// TestPublishedPolyrepoCommitCompletesAttachmentForCommitRepository is the
// polyrepo case: the transcript remote names the host repository, while the
// recorded commit names the nested repository the pull request belongs to. The
// commit repository admits the transcript as a candidate and the commit resolves
// into the pull request, so the waiting attachment completes, and the commit's
// repository is persisted on transcript_commits.
func TestPublishedPolyrepoCommitCompletesAttachmentForCommitRepository(t *testing.T) {
	h, pool, _, fake := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 993015)
	defer cleanupOwners(t, ctx, pool, owner)

	repoName := "publish-commit-repo-" + fmt.Sprintf("%d", time.Now().UnixNano())[:8]
	groupID := attachmentLinkCollective(t, ctx, pool, owner, "acme", repoName, true, "informational")
	sha := "aaa1234000000000000000000000000000051"
	attachment := attachmentWaiting(t, ctx, h, groupID, owner, repoName, sha, 61)
	commitRepository := "git@github.com:acme/" + repoName + ".git"

	fake.setPullRequest(sha, 993015)
	fake.setPullCommits(sha)

	code, body := attachmentPublishWithCommitRepository(t, h, owner, "attachment-owner",
		"git@github.com:peasant-labs/polyrepo.git", sha, commitRepository)
	if code != http.StatusCreated {
		t.Fatalf("publish status = %d (%s), want 201", code, body)
	}

	updated, err := h.queries.GetPullRequestAttachment(ctx, attachment.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.State != string(promptattach.Attached) {
		t.Fatalf("state = %q after the polyrepo publish, want attached", updated.State)
	}
	if !updated.CommentID.Valid {
		t.Error("no sticky comment was recorded")
	}
	var storedRepository *string
	if err := pool.QueryRow(ctx, `
		SELECT tc.repository FROM transcript_commits tc
		JOIN transcripts t ON t.id = tc.transcript_id
		WHERE t.owner_id = $1 AND tc.sha = $2`, owner, sha).Scan(&storedRepository); err != nil {
		t.Fatalf("read the stored commit repository: %v", err)
	}
	if storedRepository == nil || *storedRepository != commitRepository {
		t.Fatalf("stored transcript_commits.repository = %v, want %q", storedRepository, commitRepository)
	}
}

// A commit repository admits the transcript as a candidate, but acceptance is
// unchanged: when the recorded commit does not resolve into the pull request,
// the waiting request completes nothing.
func TestPublishedPolyrepoCommitOutsidePullRequestLeavesRequestWaiting(t *testing.T) {
	h, pool, _, fake := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 993016)
	defer cleanupOwners(t, ctx, pool, owner)

	repoName := "publish-commit-miss-" + fmt.Sprintf("%d", time.Now().UnixNano())[:8]
	groupID := attachmentLinkCollective(t, ctx, pool, owner, "acme", repoName, true, "informational")
	headSHA := "bbb1234000000000000000000000000000052"
	attachment := attachmentWaiting(t, ctx, h, groupID, owner, repoName, headSHA, 62)

	fake.setPullRequest(headSHA, 993016)
	fake.setPullCommits("9991234000000000000000000000000000054")

	code, body := attachmentPublishWithCommitRepository(t, h, owner, "attachment-owner",
		"git@github.com:peasant-labs/polyrepo.git", "8881234000000000000000000000000000053", "git@github.com:acme/"+repoName+".git")
	if code != http.StatusCreated {
		t.Fatalf("publish status = %d (%s), want 201", code, body)
	}

	updated, err := h.queries.GetPullRequestAttachment(ctx, attachment.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.State != string(promptattach.Waiting) {
		t.Fatalf("state = %q, want waiting: a commit outside the pull request must not complete it", updated.State)
	}
	if updated.CommentID.Valid || len(updated.Digest) > 0 {
		t.Fatalf("attachment = %+v, want no digest and no comment", updated)
	}
	fake.mu.Lock()
	comments := fake.commentCreates
	fake.mu.Unlock()
	if comments != 0 {
		t.Fatalf("a commit outside the pull request posted %d comments", comments)
	}
}

// A single publish completes waiting attachments for every repository the
// transcript names: its stored remote and the repository recorded on its commit.
func TestPublishCompletionSweepsRemoteAndCommitRepositories(t *testing.T) {
	h, pool, _, fake := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 993017)
	defer cleanupOwners(t, ctx, pool, owner)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())[:8]
	remoteRepo := "publish-sweep-remote-" + suffix
	commitRepo := "publish-sweep-commit-" + suffix
	remoteGroup := attachmentLinkCollective(t, ctx, pool, owner, "acme", remoteRepo, true, "informational")
	commitGroup := attachmentLinkCollective(t, ctx, pool, owner, "acme", commitRepo, true, "informational")
	sha := "ccc1234000000000000000000000000000055"
	remoteAttachment := attachmentWaiting(t, ctx, h, remoteGroup, owner, remoteRepo, sha, 63)
	commitAttachment := attachmentWaiting(t, ctx, h, commitGroup, owner, commitRepo, sha, 64)

	fake.setPullRequest(sha, 993017)
	fake.setPullCommits(sha)

	code, body := attachmentPublishWithCommitRepository(t, h, owner, "attachment-owner",
		"git@github.com:peasant-labs/"+remoteRepo+".git", sha, "git@github.com:acme/"+commitRepo+".git")
	if code != http.StatusCreated {
		t.Fatalf("publish status = %d (%s), want 201", code, body)
	}

	for name, attachment := range map[string]sqlc.PullRequestAttachment{
		"transcript remote repository": remoteAttachment,
		"commit repository":            commitAttachment,
	} {
		updated, err := h.queries.GetPullRequestAttachment(ctx, attachment.ID)
		if err != nil {
			t.Fatalf("%s: read attachment: %v", name, err)
		}
		if updated.State != string(promptattach.Attached) {
			t.Fatalf("%s: state = %q after the publish, want attached", name, updated.State)
		}
	}
}

// A transcript with no stored remote whose recorded commit names the pull
// request's repository is still a candidate and completes the waiting
// attachment: the candidate pool reads the recorded commit repository too.
func TestPublishedCommitRepositoryWithoutRemoteCompletesAttachment(t *testing.T) {
	h, pool, _, fake := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 993018)
	defer cleanupOwners(t, ctx, pool, owner)

	repoName := "publish-commit-no-remote-" + fmt.Sprintf("%d", time.Now().UnixNano())[:8]
	groupID := attachmentLinkCollective(t, ctx, pool, owner, "acme", repoName, true, "informational")
	sha := "ddd1234000000000000000000000000000056"
	attachment := attachmentWaiting(t, ctx, h, groupID, owner, repoName, sha, 65)
	commitRepository := "git@github.com:acme/" + repoName + ".git"

	fake.setPullRequest(sha, 993018)
	fake.setPullCommits(sha)

	code, body := attachmentPublishWithCommitRepository(t, h, owner, "attachment-owner", "", sha, commitRepository)
	if code != http.StatusCreated {
		t.Fatalf("publish status = %d (%s), want 201", code, body)
	}

	updated, err := h.queries.GetPullRequestAttachment(ctx, attachment.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.State != string(promptattach.Attached) {
		t.Fatalf("state = %q after the remote-less publish, want attached", updated.State)
	}
	var storedRemote, storedRepository *string
	if err := pool.QueryRow(ctx, `
		SELECT t.git_remote, tc.repository FROM transcript_commits tc
		JOIN transcripts t ON t.id = tc.transcript_id
		WHERE t.owner_id = $1 AND tc.sha = $2`, owner, sha).Scan(&storedRemote, &storedRepository); err != nil {
		t.Fatalf("read the remote-less transcript's commit repository: %v", err)
	}
	if storedRemote != nil && *storedRemote != "" {
		t.Fatalf("stored transcript git_remote = %q, want absent", *storedRemote)
	}
	if storedRepository == nil || *storedRepository != commitRepository {
		t.Fatalf("stored transcript_commits.repository = %v, want %q", storedRepository, commitRepository)
	}
}

// A later polyrepo publish whose commit repository names the pull request
// refreshes an already-attached attachment, extending its digest with the new
// transcript and editing the existing sticky comment.
func TestPublishedPolyrepoCommitRefreshesAnAttachedAttachment(t *testing.T) {
	h, pool, _, fake := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 993019)
	defer cleanupOwners(t, ctx, pool, owner)

	repoName := "publish-commit-refresh-" + fmt.Sprintf("%d", time.Now().UnixNano())[:8]
	groupID := attachmentLinkCollective(t, ctx, pool, owner, "acme", repoName, true, "informational")
	firstSHA := "eee1234000000000000000000000000000057"
	secondSHA := "fff1234000000000000000000000000000058"
	attachment := attachmentWaiting(t, ctx, h, groupID, owner, repoName, firstSHA, 66)
	remote := "git@github.com:peasant-labs/polyrepo.git"
	commitRepository := "git@github.com:acme/" + repoName + ".git"

	publishCommit := func(sha, sessionID string) (int, string) {
		t.Helper()
		return attachmentPublishCommits(t, h, owner, "attachment-owner", remote, []schema.CommitInfo{{
			Hash:        sha,
			Repository:  commitRepository,
			Message:     "m",
			AuthorName:  "A",
			AuthorEmail: "a@x.io",
			CommitTime:  1700000000000,
			AuthorTime:  1700000000000,
		}}, sessionID, attachmentPublicationContent())
	}

	fake.setPullRequest(firstSHA, 993019)
	fake.setPullCommits(firstSHA)
	if code, body := publishCommit(firstSHA, uuid.NewString()); code != http.StatusCreated {
		t.Fatalf("first publish status = %d (%s), want 201", code, body)
	}
	attached, err := h.queries.GetPullRequestAttachment(ctx, attachment.ID)
	if err != nil {
		t.Fatal(err)
	}
	if attached.State != string(promptattach.Attached) {
		t.Fatalf("state = %q after the first publish, want attached", attached.State)
	}
	before := attached.Digest
	fake.mu.Lock()
	editsBefore := fake.commentEdits
	fake.mu.Unlock()

	secondSession := uuid.NewString()
	fake.setPullCommits(firstSHA, secondSHA)
	if code, body := publishCommit(secondSHA, secondSession); code != http.StatusCreated {
		t.Fatalf("second publish status = %d (%s), want 201", code, body)
	}

	updated, err := h.queries.GetPullRequestAttachment(ctx, attachment.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.State != string(promptattach.Attached) {
		t.Fatalf("state = %q after the second publish, want attached", updated.State)
	}
	if string(updated.Digest) == string(before) {
		t.Fatal("the digest did not change after an accepted polyrepo publish")
	}
	var secondTranscriptID pgtype.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM transcripts WHERE owner_id = $1 AND local_id = $2`, owner, secondSession).Scan(&secondTranscriptID); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(updated.Digest), uuid.UUID(secondTranscriptID.Bytes).String()) {
		t.Fatalf("the digest does not mention the newly accepted transcript: %s", string(updated.Digest))
	}
	var bindings int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pull_request_attachment_transcripts WHERE attachment_id = $1`, attachment.ID).Scan(&bindings); err != nil {
		t.Fatal(err)
	}
	if bindings != 2 {
		t.Fatalf("bindings = %d, want 2", bindings)
	}
	fake.mu.Lock()
	edits, creates := fake.commentEdits-editsBefore, fake.commentCreates
	fake.mu.Unlock()
	if edits != 1 || creates != 1 {
		t.Fatalf("the refresh made %d comment edits over %d comments, want 1 edit of the one sticky comment", edits, creates)
	}
}

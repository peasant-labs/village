//go:build integration

package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/peasant-labs/redact"

	"github.com/peasant-labs/schema"
	schemaRoute "github.com/peasant-labs/schema/route"

	"github.com/peasant-labs/village/backend/internal/config"
	"github.com/peasant-labs/village/backend/internal/database"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
	gh "github.com/peasant-labs/village/backend/internal/github"
	"github.com/peasant-labs/village/backend/internal/promptattach"
)

// The lifecycle's integration evidence. It runs against real PostgreSQL and the
// real state machine with a fake blob store (so the transcript path is exercised
// without object storage) and a fake GitHub, which is the only way to prove the
// two things unit tests cannot: that the governance writes and the derived
// transcript_shares row come out right, and that a GitHub failure leaves the
// attachment and every transcript exactly as they were.

// attachmentPublicationContent is a minimal but valid stored publication with
// one prompt and one assistant turn, so the digest has something to render.
func attachmentPublicationContent() []byte {
	return []byte(`{"contractVersion":"0.1.0","kind":"session_detail","sessionDetail":{"id":"attachment-session","harness":"claude-code","startTime":"2026-01-01T00:00:00Z","endTime":"2026-01-01T00:05:00Z","durationMins":5,"totalTokens":100,"tokensIn":60,"tokensOut":40,"turnCount":2,"toolCallCount":0,"turns":[{"index":0,"role":"user","content":"please attach my prompts","timestamp":"2026-01-01T00:00:01Z","depth":0},{"index":1,"role":"assistant","content":"done","timestamp":"2026-01-01T00:00:02Z","depth":0}]}}`)
}

// attachmentGitHubFake serves the GitHub surface the lifecycle touches and
// counts the writes, so a test can prove what was posted and, with failWrites,
// that a failure changes nothing.
type attachmentGitHubFake struct {
	srv            *httptest.Server
	private        bool
	pullCommits    []string
	prHeadSHA      string
	prAuthorID     int64
	prHeadFullName string
	prBaseFullName string

	mu                  sync.Mutex
	failWrites          bool
	userLogins          map[string]string
	permissions         map[string]string
	repoReadFailure     bool
	permissionAsks      int
	deleteNotFound      bool
	checkCreates        int
	checkCreateSHAs     []string
	checkHeads          map[int64]string
	checkUpdates        int
	commentCreates      int
	commentEdits        int
	commentDeletes      int
	lastCheckText       string
	lastCheckConclusion string
	lastCheckDetailsURL string
	lastCommentBody     string
	// beforeCommentWrite, when set, runs once as the next comment create or edit
	// arrives, before the fake answers it, so a test can act in the middle of a
	// post.
	beforeCommentWrite func()
}

func newAttachmentGitHubFake(t *testing.T) *attachmentGitHubFake {
	t.Helper()
	fake := &attachmentGitHubFake{}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeFailure := func() bool {
			fake.mu.Lock()
			defer fake.mu.Unlock()
			if fake.failWrites {
				http.Error(w, `{"message":"nope"}`, http.StatusUnprocessableEntity)
				return true
			}
			return false
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/app/installations/"):
			w.WriteHeader(http.StatusCreated)
			fmt.Fprintf(w, `{"token":"ghs_attachment","expires_at":%q}`, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
		case strings.Contains(r.URL.Path, "/pulls/") && !strings.HasSuffix(r.URL.Path, "/commits"):
			fake.mu.Lock()
			headSHA, authorID := fake.prHeadSHA, fake.prAuthorID
			headFull, baseFull := fake.prHeadFullName, fake.prBaseFullName
			fake.mu.Unlock()
			if headFull == "" {
				headFull = "acme/widgets"
			}
			if baseFull == "" {
				baseFull = "acme/widgets"
			}
			headID := int64(4242)
			if headFull != baseFull {
				headID = 55
			}
			w.WriteHeader(http.StatusOK)
			fmt.Fprintf(w, `{"number":7,"title":"Attach the prompts","state":"open","head":{"sha":%q,"ref":"feat/x","repo":{"id":%d,"name":%q,"full_name":%q,"owner":{"login":%q}}},"base":{"repo":{"id":4242,"name":%q,"full_name":%q,"owner":{"login":%q}}},"user":{"id":%d},"merged":false}`,
				headSHA, headID, lastPathSegment(headFull), headFull, firstPathSegment(headFull),
				lastPathSegment(baseFull), baseFull, firstPathSegment(baseFull), authorID)
		case strings.Contains(r.URL.Path, "/pulls/") && strings.HasSuffix(r.URL.Path, "/commits"):
			commits := make([]string, 0)
			fake.mu.Lock()
			commits = append(commits, fake.pullCommits...)
			fake.mu.Unlock()
			parts := make([]string, 0, len(commits))
			for _, sha := range commits {
				parts = append(parts, fmt.Sprintf(`{"sha":%q,"commit":{"message":"m","author":{"name":"A","date":"2026-01-01T00:00:00Z"}}}`, sha))
			}
			w.WriteHeader(http.StatusOK)
			fmt.Fprintf(w, "[%s]", strings.Join(parts, ","))
		case strings.Contains(r.URL.Path, "/check-runs/") && r.Method == http.MethodGet:
			var id int64
			fmt.Sscan(lastPathSegment(r.URL.Path), &id)
			fake.mu.Lock()
			head, exists := fake.checkHeads[id]
			fake.mu.Unlock()
			if !exists {
				http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
				return
			}
			fmt.Fprintf(w, `{"id":%d,"head_sha":%q,"status":"completed","conclusion":"success"}`, id, head)
		case strings.Contains(r.URL.Path, "/check-runs"):
			raw, _ := io.ReadAll(r.Body)
			if writeFailure() {
				return
			}
			fake.mu.Lock()
			id := int64(11)
			var payload struct {
				HeadSHA    string `json:"head_sha"`
				Conclusion string `json:"conclusion"`
				DetailsURL string `json:"details_url"`
				Output     struct {
					Summary string `json:"summary"`
				} `json:"output"`
			}
			_ = json.Unmarshal(raw, &payload)
			if r.Method == http.MethodPatch {
				fmt.Sscan(lastPathSegment(r.URL.Path), &id)
				fake.checkUpdates++
			} else {
				fake.checkCreates++
				id = int64(10 + fake.checkCreates)
				fake.checkCreateSHAs = append(fake.checkCreateSHAs, payload.HeadSHA)
				if fake.checkHeads == nil {
					fake.checkHeads = make(map[int64]string)
				}
				fake.checkHeads[id] = payload.HeadSHA
			}
			if payload.Output.Summary != "" {
				fake.lastCheckText = payload.Output.Summary
			}
			if payload.Conclusion != "" {
				fake.lastCheckConclusion = payload.Conclusion
			}
			if payload.DetailsURL != "" {
				fake.lastCheckDetailsURL = payload.DetailsURL
			}
			fake.mu.Unlock()
			w.WriteHeader(http.StatusOK)
			fmt.Fprintf(w, `{"id":%d,"html_url":"https://example.test/check/%d","status":"completed","conclusion":"success"}`, id, id)
		case strings.HasPrefix(r.URL.Path, "/user/"):
			fake.mu.Lock()
			login, failed := fake.userLogins[strings.TrimPrefix(r.URL.Path, "/user/")], fake.repoReadFailure
			fake.mu.Unlock()
			if failed {
				http.Error(w, `{"message":"boom"}`, http.StatusInternalServerError)
				return
			}
			if login == "" {
				http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			fmt.Fprintf(w, `{"login":%q}`, login)
		case strings.Contains(r.URL.Path, "/collaborators/") && strings.HasSuffix(r.URL.Path, "/permission"):
			// The login is the segment before the trailing /permission.
			parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
			if len(parts) < 2 {
				http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
				return
			}
			fake.mu.Lock()
			permission, failed := fake.permissions[parts[len(parts)-2]], fake.repoReadFailure
			fake.permissionAsks++
			fake.mu.Unlock()
			if failed {
				http.Error(w, `{"message":"boom"}`, http.StatusInternalServerError)
				return
			}
			if permission == "" {
				permission = "none"
			}
			w.WriteHeader(http.StatusOK)
			fmt.Fprintf(w, `{"permission":%q}`, permission)
		case strings.Contains(r.URL.Path, "/issues/") && strings.Contains(r.URL.Path, "/comments"):
			if writeFailure() {
				return
			}
			if r.Method != http.MethodDelete {
				fake.mu.Lock()
				hook := fake.beforeCommentWrite
				fake.beforeCommentWrite = nil
				fake.mu.Unlock()
				if hook != nil {
					hook()
				}
			}
			if raw, err := io.ReadAll(r.Body); err == nil && len(raw) > 0 {
				var payload struct {
					Body string `json:"body"`
				}
				if json.Unmarshal(raw, &payload) == nil && payload.Body != "" {
					fake.mu.Lock()
					fake.lastCommentBody = payload.Body
					fake.mu.Unlock()
				}
			}
			fake.mu.Lock()
			switch r.Method {
			case http.MethodDelete:
				fake.commentDeletes++
			case http.MethodPatch:
				fake.commentEdits++
			default:
				fake.commentCreates++
			}
			fake.mu.Unlock()
			if r.Method == http.MethodDelete {
				fake.mu.Lock()
				notFound := fake.deleteNotFound
				fake.mu.Unlock()
				if notFound {
					http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
					return
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}
			w.WriteHeader(http.StatusOK)
			fmt.Fprint(w, `{"id":22,"html_url":"https://example.test/comment/22","body":"posted"}`)
		default:
			fake.mu.Lock()
			private := fake.private
			fake.mu.Unlock()
			w.WriteHeader(http.StatusOK)
			fmt.Fprintf(w, `{"name":"widgets","owner":{"login":"acme"},"private":%t}`, private)
		}
	})
	fake.srv = httptest.NewServer(mux)
	t.Cleanup(fake.srv.Close)
	return fake
}

func firstPathSegment(full string) string {
	if idx := strings.Index(full, "/"); idx >= 0 {
		return full[:idx]
	}
	return full
}

func lastPathSegment(full string) string {
	if idx := strings.LastIndex(full, "/"); idx >= 0 {
		return full[idx+1:]
	}
	return full
}

// setRepoReader makes the fake answer the two calls the repository-reader
// fallback makes: the login an immutable account id has now, and what that login
// may do in the repository.
func (f *attachmentGitHubFake) setRepoReader(accountID, login, permission string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.userLogins == nil {
		f.userLogins = map[string]string{}
	}
	if f.permissions == nil {
		f.permissions = map[string]string{}
	}
	f.userLogins[accountID] = login
	f.permissions[login] = permission
}

// permissionAskCount reports how many times the fake was asked for a repository
// permission, so a test can prove a refusal was remembered rather than re-asked.
func (f *attachmentGitHubFake) permissionAskCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.permissionAsks
}

// failRepoReads makes the reader lookups fail, which must deny rather than admit.
func (f *attachmentGitHubFake) failRepoReads(fail bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.repoReadFailure = fail
}

func (f *attachmentGitHubFake) setPullRequestDetail(headSHA string, authorID int64, headFullName, baseFullName string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prHeadSHA = headSHA
	f.prAuthorID = authorID
	f.prHeadFullName = headFullName
	f.prBaseFullName = baseFullName
}

func (f *attachmentGitHubFake) setPullRequest(headSHA string, authorID int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prHeadSHA = headSHA
	f.prAuthorID = authorID
}

func (f *attachmentGitHubFake) setPullCommits(shas ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pullCommits = shas
}

// attachmentTestHandler composes the lifecycle over a real pool, a fake blob
// store, and the fake GitHub.
func attachmentTestHandler(t *testing.T) (*Handler, *pgxpool.Pool, *recordingTranscriptBlobStore, *attachmentGitHubFake) {
	t.Helper()
	pool := publishLockPool(t, 8)
	// Closed after the test's own cleanups, which still need it. Each world opens
	// a pool, so one left open holds its connections for the rest of the package
	// run and the suite runs out of them.
	t.Cleanup(pool.Close)
	blobs := newRecordingTranscriptBlobStore()
	titles, err := redact.NewTitlePipeline()
	if err != nil {
		t.Fatalf("construct title pipeline: %v", err)
	}
	fake := newAttachmentGitHubFake(t)
	client, err := gh.NewClient(gh.Config{AppID: "123", PrivateKeyPEM: testAppPEM(t)}, gh.WithBaseURL(fake.srv.URL))
	if err != nil {
		t.Fatalf("compose the GitHub client: %v", err)
	}
	h := &Handler{pool: pool, queries: sqlc.New(pool), blobs: blobs, titles: titles, gh: client, cfg: &config.Config{FrontendURL: "https://village.example"}}
	return h, pool, blobs, fake
}

func attachmentInsertOwner(t *testing.T, ctx context.Context, pool *pgxpool.Pool, githubID int64) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (github_id, github_username, provider_user_id)
		VALUES ($1, $2, $1::bigint::text) RETURNING id
	`, githubID, fmt.Sprintf("attachment-owner-%d", githubID)).Scan(&id); err != nil {
		t.Fatalf("insert attachment owner: %v", err)
	}
	return id
}

// attachmentLinkCollective creates a collective that linked the repository, with
// the prompts check on and a chosen mode, and returns its id.
func attachmentLinkCollective(t *testing.T, ctx context.Context, pool *pgxpool.Pool, owner pgtype.UUID, repoOwner, repoName string, private bool, mode string) pgtype.UUID {
	t.Helper()
	var groupID pgtype.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO groups (name, created_by, linked_github_org, post_prompts_check, prompts_check_mode)
		VALUES ($1, $2, 'acme', true, $3) RETURNING id
	`, "attachment-"+uuid.NewString(), owner, mode).Scan(&groupID); err != nil {
		t.Fatalf("insert attachment collective: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO collective_repositories (group_id, owner, name, installation_id, is_private, linked_by)
		VALUES ($1, $2, $3, 4242, $4, $5)
	`, groupID, repoOwner, repoName, private, owner); err != nil {
		t.Fatalf("link attachment repository: %v", err)
	}
	return groupID
}

// attachmentSeedTranscript writes a decryptable transcript through the fake blob
// store and returns its id.
func attachmentSeedTranscript(t *testing.T, ctx context.Context, pool *pgxpool.Pool, blobs *recordingTranscriptBlobStore, owner pgtype.UUID, remote, sha, visibility, branch string, sessionStart time.Time) pgtype.UUID {
	t.Helper()
	return attachmentSeedTranscriptWith(t, ctx, pool, blobs, owner, remote, sha, visibility, branch, sessionStart, attachmentPublicationContent())
}

// attachmentSeedTranscriptWith is attachmentSeedTranscript with chosen stored
// content, so one test can tell two transcripts' prompts apart.
func attachmentSeedTranscriptWith(t *testing.T, ctx context.Context, pool *pgxpool.Pool, blobs *recordingTranscriptBlobStore, owner pgtype.UUID, remote, sha, visibility, branch string, sessionStart time.Time, contents []byte) pgtype.UUID {
	t.Helper()
	descriptor, identity, err := blobs.Write(ctx, uuid.New(), contents)
	if err != nil {
		t.Fatalf("write transcript blob: %v", err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin transcript seed: %v", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('app.transcript_writer_version','1',true), set_config('app.actor_id',$1,true)", database.SystemActorID); err != nil {
		t.Fatalf("declare actor and writer marker: %v", err)
	}

	var id pgtype.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO transcripts (owner_id, local_id, model_provider, blob_key, blob_size_bytes, schema_version, project_hash,
		                         wrapped_data_key, encryption_algorithm, key_version, content_hash,
		                         git_remote, git_branch, session_start, visibility)
		VALUES ($1, $2, 'claude-code', $3, $4, '2', 'c4e19a2f0b73', $5, $6, $7, $8, $9, $10, $11, $12)
		RETURNING id
	`, owner, uuid.NewString(), string(descriptor.ObjectKey()), identity.PlaintextSize(), descriptor.WrappedDEK(),
		string(descriptor.Algorithm()), int32(descriptor.KeyVersion()), string(identity.Hash()),
		remote, nullableText(branch), pgtype.Timestamptz{Time: sessionStart, Valid: true}, visibility).Scan(&id); err != nil {
		t.Fatalf("insert transcript: %v", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO transcript_commits (transcript_id, commit_order, sha, message, authored_at)
		VALUES ($1, 0, $2, 'seed', $3)
	`, id, sha, pgtype.Timestamptz{Time: sessionStart, Valid: true}); err != nil {
		t.Fatalf("insert transcript commit: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit transcript seed: %v", err)
	}
	return id
}

// attachmentCreatePreview records an attachment and moves it to preview, which
// is the state confirm acts on.
func attachmentCreatePreview(t *testing.T, ctx context.Context, h *Handler, groupID, owner pgtype.UUID, repoOwner, repoName, sha string, number int) sqlc.PullRequestAttachment {
	t.Helper()
	attachment, err := h.queries.CreatePullRequestAttachment(ctx, sqlc.CreatePullRequestAttachmentParams{
		GroupID:      groupID,
		RepoOwner:    repoOwner,
		RepoName:     repoName,
		GithubRepoID: 4242,
		Number:       int32(number),
		HeadSha:      sha,
		BaseRemote:   "acme/" + repoName,
		HeadRemote:   "acme/" + repoName,
		AuthorID:     owner,
	})
	if err != nil {
		t.Fatalf("create attachment: %v", err)
	}
	previewed, err := promptattach.Transition(ctx, h.queries, attachment.ID, promptattach.Preview)
	if err != nil {
		t.Fatalf("move attachment to preview: %v", err)
	}
	return previewed
}

func attachmentRouter(h *Handler) http.Handler {
	r := chi.NewRouter()
	r.Get("/api/v1/pulls/{owner}/{name}/{number}", h.GetPullRequestAttachment)
	r.Post("/api/v1/pulls/{owner}/{name}/{number}/confirm", h.ConfirmPullRequestAttachment)
	r.Delete("/api/v1/pulls/{owner}/{name}/{number}", h.DetachPullRequestAttachment)
	r.Get("/api/v1/users/me/prompt-requests", h.ListMyPromptRequests)
	r.Get("/api/v1/users/me/settings", h.GetUserSettings)
	r.Patch("/api/v1/users/me/settings", h.UpdateUserSettings)
	return r
}

func attachmentServe(t *testing.T, router http.Handler, method, target string, viewer pgtype.UUID) *httptest.ResponseRecorder {
	t.Helper()
	var body *bytes.Reader
	if method == http.MethodPatch {
		body = bytes.NewReader([]byte(`{"preview_before_attach":true}`))
	} else {
		body = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, target, body)
	if method == http.MethodPatch {
		req.Header.Set("Content-Type", "application/json")
	}
	if viewer.Valid {
		req = req.WithContext(context.WithValue(req.Context(), UserContextKey, &AuthUser{ID: uuid.UUID(viewer.Bytes), Username: "attachment"}))
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// attachmentConfirm drives the author's confirm through the mounted route, so a
// test that needs an attached attachment takes the path production takes: a
// click previews, and the author confirms what it says before anything widens.
func attachmentConfirm(t *testing.T, h *Handler, owner pgtype.UUID, repoOwner, repoName string, number int) {
	t.Helper()
	rec := attachmentServe(t, attachmentRouter(h), http.MethodPost,
		fmt.Sprintf("/api/v1/pulls/%s/%s/%d/confirm", repoOwner, repoName, number), owner)
	if rec.Code != http.StatusOK {
		t.Fatalf("confirm the previewed attachment: status = %d (%s), want 200", rec.Code, rec.Body.String())
	}
}

// TestConfirmBindsWithoutChangingTheAudience_RealPostgres is the attached path
// end to end: a preview whose recorded commit is in the pull request is
// confirmed, the transcript is bound with the visibility it holds, the check and
// sticky comment are posted, and nothing about who can read the transcript
// moves. It stays private, no share is opened, and no governance event is
// written; the pull request lists nothing a private transcript's readers alone
// may see.
func TestConfirmBindsWithoutChangingTheAudience_RealPostgres(t *testing.T) {
	h, pool, blobs, fake := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 992001)
	defer cleanupOwners(t, ctx, pool, owner)

	repoName := "widgets-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	groupID := attachmentLinkCollective(t, ctx, pool, owner, "acme", repoName, true, "informational")
	sha := "abc1234000000000000000000000000000000001"
	transcriptID := attachmentSeedTranscript(t, ctx, pool, blobs, owner, "git@github.com:acme/"+repoName+".git", sha, "private", "feat/x", time.Now().Add(-time.Hour))

	attachment := attachmentCreatePreview(t, ctx, h, groupID, owner, "acme", repoName, sha, 7)
	fake.setPullCommits(sha)
	eventsBefore := governanceEventCount(t, ctx, pool, transcriptID)

	rec := attachmentServe(t, attachmentRouter(h), http.MethodPost, "/api/v1/pulls/acme/"+repoName+"/7/confirm", owner)
	if rec.Code != http.StatusOK {
		t.Fatalf("confirm status = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	var response schema.VillagePullRequestAttachmentResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode confirm response: %v", err)
	}
	if response.Attachment.State != schema.VillagePullRequestAttachmentState("attached") {
		t.Fatalf("state = %q, want attached", response.Attachment.State)
	}
	assertAttachmentDescribedByGitHub(t, "confirm", response.Attachment)
	if response.Digest == nil || response.Digest.Header.PromptCount != 1 {
		t.Fatalf("the author's confirmed attachment must carry their own prompt; digest = %+v", response.Digest)
	}
	if !response.Attachment.IsPrivateRepository {
		t.Error("is_private_repository = false, want true for a private repository")
	}
	if len(response.Transcripts) != 1 || response.Transcripts[0].PreviousVisibility != schema.VillageTranscriptVisibilityPrivate {
		t.Fatalf("transcripts = %+v, want one bound at private", response.Transcripts)
	}

	if visibility := readTranscriptVisibility(t, ctx, pool, transcriptID); visibility != "private" {
		t.Fatalf("transcript visibility = %q after attaching, want private: attaching never changes who can read a transcript", visibility)
	}
	var attempts int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM transcript_share_attempts WHERE transcript_id = $1`, transcriptID).Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	if attempts != 0 {
		t.Fatalf("attaching appended %d share attempts, want none: attaching opens no share", attempts)
	}
	if events := governanceEventCount(t, ctx, pool, transcriptID); events != eventsBefore {
		t.Fatalf("attaching appended %d governance events, want none", events-eventsBefore)
	}

	stored, err := h.queries.GetPullRequestAttachment(ctx, attachment.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !stored.CommentID.Valid || !stored.CheckRunID.Valid || len(stored.Digest) == 0 {
		t.Fatalf("stored attachment = %+v, want a comment, a check run, and a digest", stored)
	}
	binding, err := h.queries.GetPullRequestAttachmentTranscript(ctx, sqlc.GetPullRequestAttachmentTranscriptParams{AttachmentID: attachment.ID, TranscriptID: transcriptID})
	if err != nil {
		t.Fatal(err)
	}
	if binding.PreviousVisibility != "private" {
		t.Fatalf("binding = %q, want private", binding.PreviousVisibility)
	}

	fake.mu.Lock()
	creates, comments, body, conclusion := fake.checkCreates, fake.commentCreates, fake.lastCommentBody, fake.lastCheckConclusion
	fake.mu.Unlock()
	if creates != 1 || comments != 1 {
		t.Fatalf("check creates = %d and comment creates = %d, want one each", creates, comments)
	}
	if strings.Contains(body, "please attach my prompts") {
		t.Errorf("the comment carries a private transcript's prompt: %s", body)
	}
	if !strings.Contains(body, unlistedRow) {
		t.Errorf("the comment must send readers to village for a transcript it does not list: %s", body)
	}
	if conclusion != "neutral" {
		t.Errorf("conclusion = %q, want neutral: nobody besides its author can read what is attached", conclusion)
	}

	// Detaching a binding that changed nothing changes nothing either: the
	// comment goes, the transcript stays private, and the binding is kept so
	// the detached pull request still lists it.
	rec = attachmentServe(t, attachmentRouter(h), http.MethodDelete, "/api/v1/pulls/acme/"+repoName+"/7", owner)
	if rec.Code != http.StatusOK {
		t.Fatalf("detach status = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	var detached schema.VillagePullRequestAttachmentResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &detached); err != nil {
		t.Fatalf("decode detach response: %v", err)
	}
	assertAttachmentDescribedByGitHub(t, "detach", detached.Attachment)
	if visibility := readTranscriptVisibility(t, ctx, pool, transcriptID); visibility != "private" {
		t.Fatalf("transcript visibility = %q after detaching, want private", visibility)
	}
	if len(detached.Transcripts) != 1 {
		t.Fatalf("the detached pull request lists %d transcripts, want the one it held", len(detached.Transcripts))
	}
	fake.mu.Lock()
	deletes := fake.commentDeletes
	fake.mu.Unlock()
	if deletes != 1 {
		t.Fatalf("comment deletes = %d, want 1", deletes)
	}
}

// TestConfirmIsConflictOutsidePreview proves the route answers 409 for a state
// that does not allow the action, and that nothing was widened.
func TestConfirmIsConflictOutsidePreview(t *testing.T) {
	h, pool, blobs, _ := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 992003)
	defer cleanupOwners(t, ctx, pool, owner)

	repoName := "conflict-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	groupID := attachmentLinkCollective(t, ctx, pool, owner, "acme", repoName, true, "informational")
	sha := "ddd1234000000000000000000000000000004"
	transcriptID := attachmentSeedTranscript(t, ctx, pool, blobs, owner, "git@github.com:acme/"+repoName+".git", sha, "private", "", time.Now().Add(-time.Hour))

	// Left in 'requested': confirming is not allowed from there.
	if _, err := h.queries.CreatePullRequestAttachment(ctx, sqlc.CreatePullRequestAttachmentParams{
		GroupID: groupID, RepoOwner: "acme", RepoName: repoName, GithubRepoID: 4242, Number: 9,
		HeadSha: sha, BaseRemote: "acme/" + repoName, HeadRemote: "acme/" + repoName, AuthorID: owner,
	}); err != nil {
		t.Fatal(err)
	}

	rec := attachmentServe(t, attachmentRouter(h), http.MethodPost, "/api/v1/pulls/acme/"+repoName+"/9/confirm", owner)
	if rec.Code != http.StatusConflict {
		t.Fatalf("confirm from requested = %d, want 409", rec.Code)
	}
	var visibility string
	if err := pool.QueryRow(ctx, "SELECT visibility FROM transcripts WHERE id = $1", transcriptID).Scan(&visibility); err != nil {
		t.Fatal(err)
	}
	if visibility != "private" {
		t.Fatalf("a refused confirm changed visibility to %q", visibility)
	}
}

// TestGitHubFailureLeavesTheAttachmentUnchanged proves the 502 contract: a
// GitHub failure answers 502, the attachment stays in preview, and every
// transcript keeps its visibility.
func TestGitHubFailureLeavesTheAttachmentUnchanged(t *testing.T) {
	h, pool, blobs, fake := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 992004)
	defer cleanupOwners(t, ctx, pool, owner)

	repoName := "fail-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	groupID := attachmentLinkCollective(t, ctx, pool, owner, "acme", repoName, true, "informational")
	sha := "eee1234000000000000000000000000000005"
	transcriptID := attachmentSeedTranscript(t, ctx, pool, blobs, owner, "git@github.com:acme/"+repoName+".git", sha, "private", "", time.Now().Add(-time.Hour))

	attachment := attachmentCreatePreview(t, ctx, h, groupID, owner, "acme", repoName, sha, 10)
	fake.setPullCommits(sha)
	fake.mu.Lock()
	fake.failWrites = true
	fake.mu.Unlock()

	rec := attachmentServe(t, attachmentRouter(h), http.MethodPost, "/api/v1/pulls/acme/"+repoName+"/10/confirm", owner)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("confirm with GitHub failing = %d (%s), want 502", rec.Code, rec.Body.String())
	}

	stored, err := h.queries.GetPullRequestAttachment(ctx, attachment.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.State != "preview" {
		t.Fatalf("state = %q after a 502, want preview", stored.State)
	}
	var visibility string
	if err := pool.QueryRow(ctx, "SELECT visibility FROM transcripts WHERE id = $1", transcriptID).Scan(&visibility); err != nil {
		t.Fatal(err)
	}
	if visibility != "private" {
		t.Fatalf("visibility = %q after a 502, want private", visibility)
	}
	var bindings int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM pull_request_attachment_transcripts WHERE attachment_id = $1", attachment.ID).Scan(&bindings); err != nil {
		t.Fatal(err)
	}
	if bindings != 0 {
		t.Fatalf("bindings = %d after a 502, want none", bindings)
	}
}

// TestReadRouteIsAuthorOrCollectiveForPrivateRepositories proves the read policy:
// a private repository's attachment is 404 to an anonymous reader and served to
// its author.
func TestReadRouteIsAuthorOrCollectiveForPrivateRepositories(t *testing.T) {
	h, pool, _, _ := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 992005)
	defer cleanupOwners(t, ctx, pool, owner)

	repoName := "read-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	groupID := attachmentLinkCollective(t, ctx, pool, owner, "acme", repoName, true, "informational")
	sha := "fff1234000000000000000000000000000006"
	attachment := attachmentCreatePreview(t, ctx, h, groupID, owner, "acme", repoName, sha, 11)

	anonymous := attachmentServe(t, attachmentRouter(h), http.MethodGet, "/api/v1/pulls/acme/"+repoName+"/11", pgtype.UUID{})
	if anonymous.Code != http.StatusNotFound {
		t.Fatalf("anonymous read of a private attachment = %d, want 404", anonymous.Code)
	}
	author := attachmentServe(t, attachmentRouter(h), http.MethodGet, "/api/v1/pulls/acme/"+repoName+"/11", owner)
	if author.Code != http.StatusOK {
		t.Fatalf("author read = %d (%s), want 200", author.Code, author.Body.String())
	}
	var response schema.VillagePullRequestAttachmentResponse
	if err := json.Unmarshal(author.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Attachment.ID != schema.VillageUUID(uuid.UUID(attachment.ID.Bytes).String()) {
		t.Fatalf("read attachment id = %s, want the stored one", response.Attachment.ID)
	}
	if !response.ViewerIsAuthor {
		t.Error("viewer_is_author = false, want true for the author")
	}
	if response.Transcripts == nil {
		t.Error("transcripts must serialise as an empty array, not null")
	}
	assertAttachmentDescribedByGitHub(t, "the read", response.Attachment)
}

// assertAttachmentDescribedByGitHub checks that an attachment row carries the
// title and head branch GitHub reported for its pull request, which Village
// does not store and reads when it serves the row.
func assertAttachmentDescribedByGitHub(t *testing.T, route string, attachment schema.VillagePullRequestAttachment) {
	t.Helper()
	if attachment.Title == nil || *attachment.Title != "Attach the prompts" || attachment.HeadRef == nil || *attachment.HeadRef != "feat/x" {
		t.Fatalf("%s served title/head_ref %v/%v, want GitHub's %q/%q", route, attachment.Title, attachment.HeadRef, "Attach the prompts", "feat/x")
	}
}

// TestPromptRequestsListWaitingAttachments proves the author's waiting request
// list: the attachment a non-author asked for is returned to the author, keyed
// by the repository it is about.
func TestPromptRequestsListWaitingAttachments(t *testing.T) {
	h, pool, _, _ := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 992006)
	defer cleanupOwners(t, ctx, pool, owner)

	repoName := "requests-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	groupID := attachmentLinkCollective(t, ctx, pool, owner, "acme", repoName, true, "informational")
	attachment, err := h.queries.CreatePullRequestAttachment(ctx, sqlc.CreatePullRequestAttachmentParams{
		GroupID: groupID, RepoOwner: "acme", RepoName: repoName, GithubRepoID: 4242, Number: 12,
		HeadSha: "abc1234", BaseRemote: "acme/" + repoName, HeadRemote: "acme/" + repoName, AuthorID: owner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := promptattach.Transition(ctx, h.queries, attachment.ID, promptattach.Waiting); err != nil {
		t.Fatal(err)
	}

	rec := attachmentServe(t, attachmentRouter(h), http.MethodGet, "/api/v1/users/me/prompt-requests", owner)
	if rec.Code != http.StatusOK {
		t.Fatalf("prompt requests = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	var response schema.VillagePromptRequestsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Requests) != 1 {
		t.Fatalf("requests = %+v, want exactly the waiting attachment", response.Requests)
	}
	got := response.Requests[0]
	if got.Owner != "acme" || got.Name != repoName || got.Number != 12 || got.State != schema.VillagePullRequestAttachmentState("waiting") {
		t.Fatalf("request = %+v, want acme/%s #12 waiting", got, repoName)
	}
	if got.Remote != "acme/"+repoName {
		t.Errorf("remote = %q, want the attachment's remote", got.Remote)
	}
	if got.HeadRemote != "acme/"+repoName {
		t.Errorf("head remote = %q, want the base for a same-repository pull request", got.HeadRemote)
	}
}

// TestPromptRequestsCarryTheForkRemote proves a request names the repository the
// pull request's head came from beside the base. An author who cloned their fork
// pushes a remote naming the fork, so a request carrying only the base matches
// nothing on the machine that has to answer it.
func TestPromptRequestsCarryTheForkRemote(t *testing.T) {
	h, pool, _, _ := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 992013)
	defer cleanupOwners(t, ctx, pool, owner)

	repoName := "forked-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	groupID := attachmentLinkCollective(t, ctx, pool, owner, "acme", repoName, true, "informational")
	attachment, err := h.queries.CreatePullRequestAttachment(ctx, sqlc.CreatePullRequestAttachmentParams{
		GroupID: groupID, RepoOwner: "acme", RepoName: repoName, GithubRepoID: 4243, Number: 13,
		HeadSha: "def5678", BaseRemote: "acme/" + repoName, HeadRemote: "forker/" + repoName, AuthorID: owner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := promptattach.Transition(ctx, h.queries, attachment.ID, promptattach.Waiting); err != nil {
		t.Fatal(err)
	}

	rec := attachmentServe(t, attachmentRouter(h), http.MethodGet, "/api/v1/users/me/prompt-requests", owner)
	if rec.Code != http.StatusOK {
		t.Fatalf("prompt requests = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	var response schema.VillagePromptRequestsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Requests) != 1 {
		t.Fatalf("requests = %+v, want exactly the waiting attachment", response.Requests)
	}
	got := response.Requests[0]
	if got.Remote != "acme/"+repoName {
		t.Errorf("remote = %q, want the repository the pull request was opened against", got.Remote)
	}
	if got.HeadRemote != "forker/"+repoName {
		t.Errorf("head remote = %q, want the fork the head came from", got.HeadRemote)
	}
}

// TestUserSettingsRoundTrip proves both attach choices read back after they are
// written, through the real UPDATE statement: the preview preference, and the
// choice to link transcripts automatically. A PATCH that carries one of them
// leaves the other as it was stored.
func TestUserSettingsRoundTrip(t *testing.T) {
	h, pool, _, _ := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 992007)
	defer cleanupOwners(t, ctx, pool, owner)
	router := attachmentRouter(h)

	read := func(rec *httptest.ResponseRecorder) schema.VillageUserSettings {
		t.Helper()
		if rec.Code != http.StatusOK {
			t.Fatalf("settings status = %d (%s), want 200", rec.Code, rec.Body.String())
		}
		var settings schema.VillageUserSettings
		if err := json.Unmarshal(rec.Body.Bytes(), &settings); err != nil {
			t.Fatal(err)
		}
		return settings
	}
	patch := func(body string) schema.VillageUserSettings {
		t.Helper()
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/users/me/settings", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(context.WithValue(req.Context(), UserContextKey, &AuthUser{ID: uuid.UUID(owner.Bytes), Username: "attachment"}))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return read(rec)
	}
	get := func() schema.VillageUserSettings {
		t.Helper()
		return read(attachmentServe(t, router, http.MethodGet, "/api/v1/users/me/settings", owner))
	}

	if settings := get(); settings.PreviewBeforeAttach || !settings.AutoAttachPullRequests {
		t.Fatalf("settings = %+v before either was set, want the preview off and the product's automatic linking default on", settings)
	}
	if settings := patch(`{"preview_before_attach":true}`); !settings.PreviewBeforeAttach || !settings.AutoAttachPullRequests {
		t.Fatalf("settings = %+v after setting the preview, want both on", settings)
	}
	if settings := patch(`{"auto_attach_pull_requests":false}`); !settings.PreviewBeforeAttach || settings.AutoAttachPullRequests {
		t.Fatalf("settings = %+v after turning automatic linking off, want the preview on and linking off", settings)
	}
	if settings := patch(`{"auto_attach_pull_requests":true}`); !settings.PreviewBeforeAttach || !settings.AutoAttachPullRequests {
		t.Fatalf("settings = %+v after turning automatic linking on, want both on", settings)
	}
	if settings := get(); !settings.PreviewBeforeAttach || !settings.AutoAttachPullRequests {
		t.Fatalf("settings = %+v on a fresh read, want both choices persisted", settings)
	}
	var stored bool
	if err := pool.QueryRow(ctx, `SELECT auto_attach_pull_requests FROM users WHERE id = $1`, owner).Scan(&stored); err != nil || !stored {
		t.Fatalf("users.auto_attach_pull_requests = %t (err %v), want true", stored, err)
	}
	if settings := patch(`{"preview_before_attach":false}`); settings.PreviewBeforeAttach || !settings.AutoAttachPullRequests {
		t.Fatalf("settings = %+v after clearing the preview alone, want automatic linking kept on", settings)
	}
}

// TestUserSettingsDiscoverabilityParity proves PATCH /api/v1/users/me/settings
// and the deprecated PATCH /api/v1/auth/me/settings write the same
// users.is_discoverable column, absent fields keep the stored value, and every
// VillageUserSettings response (get, update, and email removal) includes it.
func TestUserSettingsDiscoverabilityParity(t *testing.T) {
	h, pool, _, _ := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 992008)
	defer cleanupOwners(t, ctx, pool, owner)

	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			next.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), UserContextKey, &AuthUser{
				ID:       uuid.UUID(owner.Bytes),
				Username: "discoverability-parity",
			})))
		})
	})
	r.Get(schemaRoute.VillageGetMySettings.Pattern(), h.GetUserSettings)
	r.Patch(schemaRoute.VillageUpdateMySettings.Pattern(), h.UpdateUserSettings)
	r.Delete(schemaRoute.VillageRemoveMyNotificationEmail.Pattern(), h.RemoveMyNotificationEmail)
	r.Patch(schemaRoute.VillageSetMyDiscoverability.Pattern(), h.UpdateMySettings)

	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		var reader *strings.Reader
		if body != "" {
			reader = strings.NewReader(body)
		} else {
			reader = strings.NewReader("")
		}
		req := httptest.NewRequest(method, path, reader)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	readSettings := func(rec *httptest.ResponseRecorder) schema.VillageUserSettings {
		t.Helper()
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d (%s), want 200", rec.Code, rec.Body.String())
		}
		var s schema.VillageUserSettings
		if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		return s
	}

	if got := readSettings(call(http.MethodGet, schemaRoute.VillageGetMySettings.Pattern(), "")); !got.IsDiscoverable {
		t.Fatalf("initial is_discoverable = %t, want true", got.IsDiscoverable)
	}
	if got := readSettings(call(http.MethodPatch, schemaRoute.VillageUpdateMySettings.Pattern(), `{"is_discoverable":false,"preview_before_attach":true}`)); got.IsDiscoverable || !got.PreviewBeforeAttach {
		t.Fatalf("after PATCH /users/me/settings: %+v, want is_discoverable=false preview=true", got)
	}
	if got := readSettings(call(http.MethodPatch, schemaRoute.VillageUpdateMySettings.Pattern(), `{"preview_before_attach":false}`)); got.IsDiscoverable || got.PreviewBeforeAttach {
		t.Fatalf("absent is_discoverable should keep false: %+v", got)
	}

	var stored bool
	if err := pool.QueryRow(ctx, `SELECT is_discoverable FROM users WHERE id = $1`, owner).Scan(&stored); err != nil || stored {
		t.Fatalf("users.is_discoverable = %t (err %v), want false", stored, err)
	}

	if rec := call(http.MethodPatch, schemaRoute.VillageSetMyDiscoverability.Pattern(), `{"is_discoverable":true}`); rec.Code != http.StatusOK {
		t.Fatalf("PATCH /auth/me/settings = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	if err := pool.QueryRow(ctx, `SELECT is_discoverable FROM users WHERE id = $1`, owner).Scan(&stored); err != nil || !stored {
		t.Fatalf("users.is_discoverable after old route = %t (err %v), want true", stored, err)
	}
	if got := readSettings(call(http.MethodGet, schemaRoute.VillageGetMySettings.Pattern(), "")); !got.IsDiscoverable {
		t.Fatalf("GET /users/me/settings after old route: is_discoverable = %t, want true", got.IsDiscoverable)
	}
	if rec := call(http.MethodPatch, schemaRoute.VillageSetMyDiscoverability.Pattern(), `{"is_discoverable":false}`); rec.Code != http.StatusOK {
		t.Fatalf("PATCH /auth/me/settings (false) = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	if err := pool.QueryRow(ctx, `SELECT is_discoverable FROM users WHERE id = $1`, owner).Scan(&stored); err != nil || stored {
		t.Fatalf("users.is_discoverable after old route false = %t (err %v), want false", stored, err)
	}
	if got := readSettings(call(http.MethodGet, schemaRoute.VillageGetMySettings.Pattern(), "")); got.IsDiscoverable {
		t.Fatalf("GET /users/me/settings after old route false: is_discoverable = %t, want false", got.IsDiscoverable)
	}
	if got := readSettings(call(http.MethodPatch, schemaRoute.VillageUpdateMySettings.Pattern(), `{"is_discoverable":true}`)); !got.IsDiscoverable {
		t.Fatalf("after PATCH /users/me/settings true: %+v, want is_discoverable=true", got)
	}
	if err := pool.QueryRow(ctx, `SELECT is_discoverable FROM users WHERE id = $1`, owner).Scan(&stored); err != nil || !stored {
		t.Fatalf("users.is_discoverable after new route true = %t (err %v), want true", stored, err)
	}
	if got := readSettings(call(http.MethodDelete, schemaRoute.VillageRemoveMyNotificationEmail.Pattern(), "")); !got.IsDiscoverable {
		t.Fatalf("DELETE /users/me/email: is_discoverable = %t, want true", got.IsDiscoverable)
	}
}

// TestDetachIsConflictWhenNothingCanBeDetached proves the other 409: a request
// that was never attached has nothing to detach.
func TestDetachIsConflictWhenNothingCanBeDetached(t *testing.T) {
	h, pool, _, _ := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 992008)
	defer cleanupOwners(t, ctx, pool, owner)

	repoName := "nodetach-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	groupID := attachmentLinkCollective(t, ctx, pool, owner, "acme", repoName, true, "informational")
	if _, err := h.queries.CreatePullRequestAttachment(ctx, sqlc.CreatePullRequestAttachmentParams{
		GroupID: groupID, RepoOwner: "acme", RepoName: repoName, GithubRepoID: 4242, Number: 13,
		HeadSha: "abc1234", BaseRemote: "acme/" + repoName, HeadRemote: "acme/" + repoName, AuthorID: owner,
	}); err != nil {
		t.Fatal(err)
	}

	rec := attachmentServe(t, attachmentRouter(h), http.MethodDelete, "/api/v1/pulls/acme/"+repoName+"/13", owner)
	if rec.Code != http.StatusConflict {
		t.Fatalf("detach from requested = %d (%s), want 409", rec.Code, rec.Body.String())
	}
}

// TestConcurrentConfirmsPostOnce is the serialization rule: two confirms at the
// same time must produce one comment and one state change, not two posts.
func TestConcurrentConfirmsPostOnce(t *testing.T) {
	h, pool, blobs, fake := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 992011)
	defer cleanupOwners(t, ctx, pool, owner)

	repoName := "concurrent-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	groupID := attachmentLinkCollective(t, ctx, pool, owner, "acme", repoName, true, "informational")
	sha := "3331234000000000000000000000000000000033"
	attachmentSeedTranscript(t, ctx, pool, blobs, owner, "git@github.com:acme/"+repoName+".git", sha, "private", "", time.Now().Add(-time.Hour))
	attachmentCreatePreview(t, ctx, h, groupID, owner, "acme", repoName, sha, 43)
	fake.setPullCommits(sha)

	router := attachmentRouter(h)
	codes := make(chan int, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes <- attachmentServe(t, router, http.MethodPost, "/api/v1/pulls/acme/"+repoName+"/43/confirm", owner).Code
		}()
	}
	wg.Wait()
	close(codes)

	ok, conflict := 0, 0
	for code := range codes {
		switch code {
		case http.StatusOK:
			ok++
		case http.StatusConflict:
			conflict++
		default:
			t.Fatalf("concurrent confirm answered %d, want only 200 or 409", code)
		}
	}
	if ok != 1 || conflict != 1 {
		t.Fatalf("confirm outcomes = %d ok and %d conflict, want exactly one of each", ok, conflict)
	}
	fake.mu.Lock()
	comments := fake.commentCreates
	fake.mu.Unlock()
	if comments != 1 {
		t.Fatalf("comment creates = %d, want exactly one sticky comment", comments)
	}
}

// TestDetachToleratesAnAlreadyDeletedComment proves detach is idempotent against
// the comment being gone, which is what a retry or an out-of-band deletion
// leaves behind: it must finish rather than fail forever.
func TestDetachToleratesAnAlreadyDeletedComment(t *testing.T) {
	h, pool, blobs, fake := attachmentTestHandler(t)
	ctx := context.Background()
	owner := attachmentInsertOwner(t, ctx, pool, 992012)
	defer cleanupOwners(t, ctx, pool, owner)

	repoName := "deleted-comment-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	groupID := attachmentLinkCollective(t, ctx, pool, owner, "acme", repoName, true, "informational")
	sha := "4441234000000000000000000000000000000034"
	transcriptID := attachmentSeedTranscript(t, ctx, pool, blobs, owner, "git@github.com:acme/"+repoName+".git", sha, "private", "", time.Now().Add(-time.Hour))
	attachment := attachmentCreatePreview(t, ctx, h, groupID, owner, "acme", repoName, sha, 44)
	fake.setPullCommits(sha)

	router := attachmentRouter(h)
	if rec := attachmentServe(t, router, http.MethodPost, "/api/v1/pulls/acme/"+repoName+"/44/confirm", owner); rec.Code != http.StatusOK {
		t.Fatalf("confirm = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	fake.mu.Lock()
	fake.deleteNotFound = true
	fake.mu.Unlock()

	if rec := attachmentServe(t, router, http.MethodDelete, "/api/v1/pulls/acme/"+repoName+"/44", owner); rec.Code != http.StatusOK {
		t.Fatalf("detach with the comment already gone = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	updated, err := h.queries.GetPullRequestAttachment(ctx, attachment.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.State != "detached" {
		t.Fatalf("state = %q, want detached", updated.State)
	}
	var visibility string
	if err := pool.QueryRow(ctx, "SELECT visibility FROM transcripts WHERE id = $1", transcriptID).Scan(&visibility); err != nil {
		t.Fatal(err)
	}
	if visibility != "private" {
		t.Fatalf("visibility = %q, want private: the detach leaves the transcript as it was", visibility)
	}
}

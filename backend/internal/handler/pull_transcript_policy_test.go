package handler

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/peasant-labs/schema"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

const pullTranscriptPolicyFile = "testdata/pull-transcript-policy.yaml"

//go:embed testdata/pull-transcript-policy.yaml
var pullTranscriptPolicyYAML []byte

var requiredPullTranscriptPolicyCases = []string{
	"no-row-cannot-pull",
	"no-row-public-setting-admits-nobody",
	"join-request-pulls-nothing",
	"join-request-public-setting-pulls-nothing",
	"self-joiner-of-a-members-only-collective-pulls-nothing",
	"invited-member-of-a-members-only-collective-pulls",
	"stored-contributors-collective-is-unchanged",
	"member-of-a-public-collective-pulls",
	"contributor-of-a-public-collective-pulls-a-share-that-opens",
	"contributor-of-a-public-collective-pulls-no-share-that-does-not-open",
	"stray-read-value-admits-a-member",
	"stray-read-value-refuses-a-self-joiner",
	"stray-read-value-admits-the-owner",
	"stray-read-value-refuses-a-non-member",
	"stray-read-value-refuses-a-signed-out-caller",
	"signed-out-caller-of-a-public-collective-pulls-nothing",
	"collective-row-missing-fails-closed",
	"collective-row-error-fails-closed",
	"membership-row-error-fails-closed",
	"member-with-a-pending-share-pulls-nothing",
}

// repositoryAnswer is the closed set of answers of the repository gate.
type repositoryAnswer string

const (
	repositoryAllowed                repositoryAnswer = "allowed"
	repositoryMembershipRequired     repositoryAnswer = "membership_required"
	repositoryAuthenticationRequired repositoryAnswer = "authentication_required"
	repositoryServerError            repositoryAnswer = "server_error"
)

func (a repositoryAnswer) known() bool {
	switch a {
	case repositoryAllowed, repositoryMembershipRequired,
		repositoryAuthenticationRequired, repositoryServerError:
		return true
	}
	return false
}

// readFault is the closed set of failed reads a case can inject.
type readFault string

const (
	faultNone                 readFault = ""
	faultCollectiveRowMissing readFault = "collective_row_missing"
	faultCollectiveRowError   readFault = "collective_row_error"
	faultMembershipRowError   readFault = "membership_row_error"
)

func (f readFault) known() bool {
	switch f {
	case faultNone, faultCollectiveRowMissing, faultCollectiveRowError, faultMembershipRowError:
		return true
	}
	return false
}

// errInjectedFactRead stands for a database fault that is not a missing row.
var errInjectedFactRead = errors.New("injected read fault: connection reset")

type pullTranscriptPolicyCase struct {
	Name        string    `yaml:"name"`
	SignedOut   bool      `yaml:"signed_out"`
	Role        *string   `yaml:"role"`
	ReadSetting string    `yaml:"read_setting"`
	Fault       readFault `yaml:"fault"`
	// ShareStatus is the status of the share of the transcript; empty is
	// approved.
	ShareStatus ShareStatus `yaml:"share_status"`
	// SubmittedUnder is the stored read setting at the moment of the share;
	// empty is ReadSetting. The share opens to every reader when both it and
	// ReadSetting are public.
	SubmittedUnder string           `yaml:"submitted_under"`
	Pull           bool             `yaml:"pull"`
	Repositories   repositoryAnswer `yaml:"repositories"`
}

// submittedUnder is the stored read setting at the moment of the share.
func (c pullTranscriptPolicyCase) submittedUnder() string {
	if c.SubmittedUnder == "" {
		return c.ReadSetting
	}
	return c.SubmittedUnder
}

// shareOpens is the answer of share_opens_to_every_reader for the seeded
// share: submitted while the collective was public, and public now.
func (c pullTranscriptPolicyCase) shareOpens() bool {
	public := string(schema.VillageCollectiveDataAccessPublic)
	return c.submittedUnder() == public && c.ReadSetting == public
}

// shareStatus is the status the case seeds for the share of the transcript.
func (c pullTranscriptPolicyCase) shareStatus() ShareStatus {
	if c.ShareStatus == "" {
		return ShareStatusApproved
	}
	return c.ShareStatus
}

func loadPullTranscriptPolicyCases(t *testing.T) []pullTranscriptPolicyCase {
	t.Helper()
	doc, err := decodeFixtureDocument[struct {
		Cases []pullTranscriptPolicyCase `yaml:"cases"`
	}](pullTranscriptPolicyYAML)
	if err != nil {
		t.Fatalf("parse %s: %v", pullTranscriptPolicyFile, err)
	}
	names := make([]string, 0, len(doc.Cases))
	for _, c := range doc.Cases {
		if slices.Contains(names, c.Name) {
			t.Fatalf("%s repeats case %q; give each case its own name", pullTranscriptPolicyFile, c.Name)
		}
		names = append(names, c.Name)
		if !c.Repositories.known() {
			t.Fatalf("%s case %q has repositories %q; use a value named in the fixture header", pullTranscriptPolicyFile, c.Name, c.Repositories)
		}
		if c.shareStatus() != ShareStatusApproved && c.shareStatus() != ShareStatusPending {
			t.Fatalf("%s case %q has share_status %q; use approved or pending", pullTranscriptPolicyFile, c.Name, c.ShareStatus)
		}
		if !c.Fault.known() {
			t.Fatalf("%s case %q has fault %q; use a value named in the fixture header", pullTranscriptPolicyFile, c.Name, c.Fault)
		}
	}
	want := slices.Clone(requiredPullTranscriptPolicyCases)
	slices.Sort(names)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("%s cases %v differ from requiredPullTranscriptPolicyCases %v; add or remove a case in both places on purpose", pullTranscriptPolicyFile, names, want)
	}
	return doc.Cases
}

// groupWithReadSetting stubs the collective read with a stored read setting.
func groupWithReadSetting(setting schema.VillageCollectiveDataAccess) func(context.Context, pgtype.UUID) (sqlc.Group, error) {
	return func(_ context.Context, id pgtype.UUID) (sqlc.Group, error) {
		return sqlc.Group{ID: id, DataAccess: string(setting)}, nil
	}
}

// shareReadFacts stubs the pull read facts: one approved share into a
// collective with the given read setting, where the viewer has the given role.
func shareReadFacts(setting schema.VillageCollectiveDataAccess, role schema.VillageCollectiveRole) func(context.Context, sqlc.ListApprovedShareReadFactsForViewerParams) ([]sqlc.ListApprovedShareReadFactsForViewerRow, error) {
	return func(context.Context, sqlc.ListApprovedShareReadFactsForViewerParams) ([]sqlc.ListApprovedShareReadFactsForViewerRow, error) {
		return []sqlc.ListApprovedShareReadFactsForViewerRow{{DataAccess: string(setting), Role: string(role)}}, nil
	}
}

// pullFactsFor stubs the pull read facts for one case.
func pullFactsFor(c pullTranscriptPolicyCase) func(context.Context, sqlc.ListApprovedShareReadFactsForViewerParams) ([]sqlc.ListApprovedShareReadFactsForViewerRow, error) {
	return func(context.Context, sqlc.ListApprovedShareReadFactsForViewerParams) ([]sqlc.ListApprovedShareReadFactsForViewerRow, error) {
		switch c.Fault {
		case faultCollectiveRowMissing:
			return nil, nil // the join to groups drops the share
		case faultCollectiveRowError, faultMembershipRowError:
			return nil, errInjectedFactRead
		}
		if c.Role == nil || c.shareStatus() != ShareStatusApproved {
			return nil, nil // the statement reads approved shares only
		}
		return []sqlc.ListApprovedShareReadFactsForViewerRow{{DataAccess: c.ReadSetting, Role: *c.Role, ShareHasPublicReadingConsent: c.shareOpens()}}, nil
	}
}

// repositoryStubsFor stubs the two rows the repository gate reads.
func repositoryStubsFor(c pullTranscriptPolicyCase, q *mockQuerier) {
	q.getGroupMember = func(_ context.Context, arg sqlc.GetGroupMemberParams) (sqlc.GroupMember, error) {
		if c.Fault == faultMembershipRowError {
			return sqlc.GroupMember{}, errInjectedFactRead
		}
		if c.Role == nil {
			return sqlc.GroupMember{}, pgx.ErrNoRows
		}
		return sqlc.GroupMember{GroupID: arg.GroupID, UserID: arg.UserID, Role: *c.Role}, nil
	}
	q.getGroupByID = func(_ context.Context, id pgtype.UUID) (sqlc.Group, error) {
		switch c.Fault {
		case faultCollectiveRowMissing:
			return sqlc.Group{}, pgx.ErrNoRows
		case faultCollectiveRowError:
			return sqlc.Group{}, errInjectedFactRead
		}
		return sqlc.Group{ID: id, DataAccess: c.ReadSetting}, nil
	}
}

// captureDefaultLog routes the default logger to a buffer for one test.
func captureDefaultLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	prior := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prior) })
	return &logs
}

// TestPullTranscriptPolicy_OneTranscriptRoutes drives the meta, content and
// annotation routes of one transcript. A refusal must answer exactly as a
// missing id, for the same caller.
func TestPullTranscriptPolicy_OneTranscriptRoutes(t *testing.T) {
	owner := uuid.New()
	puller := uuid.New()
	tid := uuid.New()
	// A readable stored session, so the content route reaches its answer.
	blob := string(contentWithRepositoryJSON())

	routes := map[string]func(*Handler, http.ResponseWriter, *http.Request){
		"meta":        (*Handler).GetPullTranscript,
		"content":     (*Handler).GetPullTranscriptContent,
		"annotations": (*Handler).GetPullTranscriptAnnotations,
	}

	for _, c := range loadPullTranscriptPolicyCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			logs := captureDefaultLog(t)
			serve := func(q *mockQuerier, handle func(*Handler, http.ResponseWriter, *http.Request)) *httptest.ResponseRecorder {
				h := newTestHandler(q, &fixedTranscriptBlobStore{body: blob})
				// The handler is called directly; it reads the id from the
				// route parameter, so the request path carries no meaning here.
				r := httptest.NewRequest(http.MethodGet, "/", nil)
				if !c.SignedOut {
					r = r.WithContext(withUserID(r.Context(), puller))
				}
				r = withChiURLParam(r, "id", tid.String())
				w := httptest.NewRecorder()
				handle(h, w, r)
				return w
			}
			for route, handle := range routes {
				missing := serve(&mockQuerier{
					getTranscriptByID: func(context.Context, pgtype.UUID) (sqlc.Transcript, error) {
						return sqlc.Transcript{}, pgx.ErrNoRows
					},
				}, handle)
				q := &mockQuerier{
					getTranscriptByID: func(context.Context, pgtype.UUID) (sqlc.Transcript, error) {
						return pullTestTranscript(tid, owner, dbVisibilityShared), nil
					},
					listApprovedShareReadFacts: pullFactsFor(c),
					getUserByID: func(context.Context, pgtype.UUID) (sqlc.User, error) {
						return sqlc.User{GithubUsername: "owner-handle", IsDiscoverable: true}, nil
					},
					listAnnotationsByTranscriptID: func(context.Context, pgtype.UUID) ([]sqlc.Annotation, error) {
						return nil, nil
					},
				}
				got := serve(q, handle)
				if c.Pull {
					if got.Code != http.StatusOK {
						t.Fatalf("route %s: status %d, want 200 (body: %s)", route, got.Code, got.Body.String())
					}
					continue
				}
				if got.Code != missing.Code || got.Body.String() != missing.Body.String() {
					t.Fatalf("route %s: got %d %q, want the missing-id answer %d %q", route, got.Code, got.Body.String(), missing.Code, missing.Body.String())
				}
			}
			faulted := c.Fault == faultCollectiveRowError || c.Fault == faultMembershipRowError
			logged := strings.Contains(logs.String(), "pull authorization could not read the collective read facts")
			if faulted != logged {
				t.Errorf("fault log written = %v, want %v (log: %s)", logged, faulted, logs.String())
			}
			if logged && strings.Contains(logs.String(), puller.String()) {
				t.Errorf("the fault log names the caller; it must not carry identity data (log: %s)", logs.String())
			}
		})
	}
}

// TestReadRepositoriesPolicy drives the repository list and the
// repository commits through the router.
func TestReadRepositoriesPolicy(t *testing.T) {
	for _, c := range loadPullTranscriptPolicyCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			mq := &mockQuerier{
				listCollectiveRepositories: func(context.Context, pgtype.UUID) ([]sqlc.CollectiveRepository, error) {
					return nil, nil
				},
				getUserByID: githubLogin("acme-member"),
				// The commits route reads the link after the gate; "not linked"
				// proves the gate admitted the caller.
				getCollectiveRepository: func(context.Context, sqlc.GetCollectiveRepositoryParams) (sqlc.CollectiveRepository, error) {
					return sqlc.CollectiveRepository{}, pgx.ErrNoRows
				},
			}
			repositoryStubsFor(c, mq)
			h := newRepoHandler(t, mq, nil)
			serve := func(target string) *httptest.ResponseRecorder {
				if c.SignedOut {
					return routeRequestSignedOut(h, target)
				}
				return routeRequest(h, http.MethodGet, target, "")
			}
			list := serve("/groups/" + testGroupID + "/repositories")
			commits := serve("/groups/" + testGroupID + "/repositories/acme/repo/commits")
			assertRepositoryAnswer(t, c.Repositories, list, commits)
		})
	}
}

// routeRequestSignedOut dispatches a GET through the repository routes with
// no session.
func routeRequestSignedOut(h *Handler, target string) *httptest.ResponseRecorder {
	r := chi.NewRouter()
	r.Get("/groups/{id}/repositories", h.ListRepositories)
	r.Get("/groups/{id}/repositories/{owner}/{name}/commits", h.ListRepositoryCommits)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
	return w
}

func assertRepositoryAnswer(t *testing.T, want repositoryAnswer, list, commits *httptest.ResponseRecorder) {
	t.Helper()
	if want == repositoryAllowed {
		if list.Code != http.StatusOK {
			t.Errorf("repository list: status %d, want 200 (body: %s)", list.Code, list.Body.String())
		}
		if commits.Code != http.StatusNotFound {
			t.Errorf("repository commits: status %d, want 404 for an unlinked repository past the gate (body: %s)", commits.Code, commits.Body.String())
		}
		return
	}
	status, msg := http.StatusForbidden, "Collective membership required"
	switch want {
	case repositoryAuthenticationRequired:
		status, msg = http.StatusUnauthorized, "Authentication required"
	case repositoryServerError:
		status, msg = http.StatusInternalServerError, ""
	}
	for name, w := range map[string]*httptest.ResponseRecorder{"repository list": list, "repository commits": commits} {
		if want == repositoryServerError {
			if w.Code != status || !strings.Contains(w.Body.String(), "Retry the request") {
				t.Errorf("%s: got %d %s, want 500 with an error that says to retry", name, w.Code, w.Body.String())
			}
			continue
		}
		if w.Code != status || !bodyHasError(w.Body.String(), msg) {
			t.Errorf("%s: got %d %s, want %d %q", name, w.Code, w.Body.String(), status, msg)
		}
	}
}

// bodyHasError reports whether a JSON error body carries exactly msg.
func bodyHasError(body, msg string) bool {
	var got struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		return false
	}
	return got.Error == msg
}

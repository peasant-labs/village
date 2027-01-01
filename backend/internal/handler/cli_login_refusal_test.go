package handler

import (
	"context"
	_ "embed"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	schemaRoute "github.com/peasant-labs/schema/route"
	"golang.org/x/oauth2"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

type cliLoginRefusalCase struct {
	Name     string   `yaml:"name"`
	Login    string   `yaml:"login"`
	Fails    string   `yaml:"fails"`
	Query    string   `yaml:"query"`
	Status   int      `yaml:"status"`
	Location string   `yaml:"location"`
	HTML     []string `yaml:"html"`
}

//go:embed testdata/cli-login-refusals.yaml
var cliLoginRefusalsFixture []byte

var cliLoginRefusalRequiredCases = []string{
	"refused-on-github-goes-back-to-the-terminal",
	"another-github-error-is-a-server-error",
	"a-code-github-will-not-exchange-is-a-server-error",
	"a-code-that-cannot-be-stored-is-a-server-error",
	"the-address-never-comes-from-the-request",
	"an-expired-login-keeps-the-page",
	"a-web-login-keeps-the-page",
}

// refusingGitHub exchanges no code, as GitHub answers a stale or missing one.
type refusingGitHub struct{}

func (refusingGitHub) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"error":"bad_verification_code"}`)),
		Request:    r,
	}, nil
}

// TestCLILoginRefusal drives a GitHub login that does not finish through the
// production callback, with GitHub faked at the transport.
func TestCLILoginRefusal(t *testing.T) {
	cases, err := decodeFixtureRows[cliLoginRefusalCase](cliLoginRefusalsFixture)
	if err != nil {
		t.Fatalf("load cli-login-refusals fixture: %v", err)
	}
	names := make([]string, len(cases))
	for i, c := range cases {
		names[i] = c.Name
	}
	for _, required := range cliLoginRefusalRequiredCases {
		if !slices.Contains(names, required) {
			t.Fatalf("cli-login-refusals fixture lost required case %q", required)
		}
	}

	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			const (
				state           = "oauth-state"
				githubID  int64 = 4242
				cliState        = "cli state&x"
				localPort int32 = 51234
			)
			started := time.Now()
			var pending *sqlc.CliAuthSession
			switch c.Login {
			case "web":
			case "cli-expired":
				started = started.Add(-cliLoginLifetime - time.Second)
				fallthrough
			case "cli":
				pending = &sqlc.CliAuthSession{
					ID: pgUUIDFrom(uuid.New()), OauthState: state, CliPort: localPort, CliState: cliState,
					CreatedAt: pgtype.Timestamptz{Time: started, Valid: true},
				}
			default:
				t.Fatalf("fixture names unknown login %q", c.Login)
			}

			users := &signInUsers{others: map[string]bool{}}
			q := users.querier(t, githubID)
			stubCLISessions(t, q, pending)
			var github http.RoundTripper
			switch c.Fails {
			case "exchange":
				github = refusingGitHub{}
			case "hand-back":
				github = fakeGitHubOAuth{id: githubID, login: "ada"}
				q.updateCLISessionWithCode = func(context.Context, sqlc.UpdateCLISessionWithCodeParams) error {
					return errors.New("connection reset")
				}
			default:
				t.Fatalf("fixture names unknown failure %q", c.Fails)
			}

			req := httptest.NewRequest(http.MethodGet, schemaRoute.VillageCompleteGitHubSignIn.Pattern()+"?state="+state+"&"+c.Query, nil)
			req.Header.Set("Accept", "text/html")
			req.AddCookie(&http.Cookie{Name: "oauth_state", Value: state})
			req = req.WithContext(context.WithValue(req.Context(), oauth2.HTTPClient, &http.Client{Transport: github}))
			rec := httptest.NewRecorder()
			newTestHandler(q, nil).GitHubCallback(rec, req)

			if rec.Code != c.Status {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, c.Status, rec.Body.String())
			}
			if got := rec.Header().Get("Location"); got != c.Location {
				t.Fatalf("Location = %q, want %q", got, c.Location)
			}
			for _, fragment := range c.HTML {
				if !strings.Contains(rec.Body.String(), fragment) {
					t.Errorf("page is missing %q:\n%s", fragment, rec.Body.String())
				}
			}
		})
	}
}

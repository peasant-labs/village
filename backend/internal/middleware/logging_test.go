package middleware

import (
	"bytes"
	_ "embed"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/peasant-labs/schema/route"
	"gopkg.in/yaml.v3"
)

//go:embed testdata/request_log.yaml
var requestLogYAML []byte

type requestLogFixture struct {
	Routes []string `yaml:"routes"`
	Cases  []struct {
		Name          string `yaml:"name"`
		Method        string `yaml:"method"`
		Target        string `yaml:"target"`
		Body          string `yaml:"body"`
		Authorization string `yaml:"authorization"`
		Want          string `yaml:"want"`
		// OutsideRouter serves the request through the logger with no chi
		// router around it, so the request carries no route context.
		OutsideRouter bool `yaml:"outside_router"`
	} `yaml:"cases"`
	Forbidden []string `yaml:"forbidden"`
}

var requiredRequestLogCases = []string{
	"log-template-transcript-id",
	"log-template-segment-id-and-ordinal",
	"log-template-window-query-values",
	"log-template-username-and-hash",
	"log-template-locator-body-and-credential",
	"log-template-unmatched-root",
	"log-template-unknown-method",
	"log-template-health",
	"log-outside-router-no-route-context",
}

// TestRequestLoggerRecordsRouteTemplates mounts the production request logger
// on a chi router shaped like the API's (a root route plus an /api/v1
// subrouter) and sends requests carrying synthetic identifiers. The line must
// be exactly method, template and status, and must hold no request value.
func TestRequestLoggerRecordsRouteTemplates(t *testing.T) {
	var fixture requestLogFixture
	decoder := yaml.NewDecoder(bytes.NewReader(requestLogYAML))
	decoder.KnownFields(true)
	if err := decoder.Decode(&fixture); err != nil {
		t.Fatalf("decode request log fixture: %v", err)
	}
	seen := map[string]bool{}
	for _, c := range fixture.Cases {
		if seen[c.Name] {
			t.Fatalf("case %q repeats", c.Name)
		}
		seen[c.Name] = true
	}
	for _, name := range requiredRequestLogCases {
		if !seen[name] {
			t.Fatalf("required case %q is missing from request log fixture", name)
		}
		delete(seen, name)
	}
	if len(seen) != 0 {
		t.Fatalf("cases outside the required-name manifest: %v", seen)
	}

	var out bytes.Buffer
	logger := log.New(&out, "", 0)
	root := chi.NewRouter()
	root.Use(RequestLogger(logger))
	ok := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }
	api := chi.NewRouter()
	apiPrefix := strings.SplitN(route.VillageGetTranscriptSegments.Pattern(), "/transcripts/", 2)[0]
	for _, pattern := range fixture.Routes {
		switch {
		case !strings.HasPrefix(pattern, apiPrefix):
			root.Get(pattern, ok)
		case strings.HasSuffix(pattern, "/locate"):
			api.Post(strings.TrimPrefix(pattern, apiPrefix), ok)
		default:
			api.Get(strings.TrimPrefix(pattern, apiPrefix), ok)
		}
	}
	root.Mount(apiPrefix, api)

	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			out.Reset()
			r := httptest.NewRequest(http.MethodGet, c.Target, strings.NewReader(c.Body))
			r.Method = c.Method
			if c.Authorization != "" {
				r.Header.Set("Authorization", c.Authorization)
			}
			if c.OutsideRouter {
				RequestLogger(logger)(http.HandlerFunc(ok)).ServeHTTP(httptest.NewRecorder(), r)
			} else {
				root.ServeHTTP(httptest.NewRecorder(), r)
			}
			line := strings.TrimSpace(out.String())
			if strings.Count(line, "\n") != 0 {
				t.Fatalf("one request wrote several lines: %q", line)
			}
			fields := strings.Fields(line)
			if len(fields) != 4 || strings.Join(fields[:3], " ") != c.Want {
				t.Fatalf("logged %q, want %q followed by a duration", line, c.Want)
			}
			for _, value := range fixture.Forbidden {
				if strings.Contains(strings.Join(fields[:3], " "), value) {
					t.Fatalf("logged line %q holds the request value %q", line, value)
				}
			}
		})
	}
}

// TestRequestLoggerAllowsResponseControllerDeadlines proves the logging
// response writer wrapper unwraps to the connection so http.ResponseController
// can set read and write deadlines through the production middleware chain.
func TestRequestLoggerAllowsResponseControllerDeadlines(t *testing.T) {
	logger := log.New(io.Discard, "", 0)
	handler := RequestLogger(logger)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		rc := http.NewResponseController(w)
		if err := rc.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Errorf("SetReadDeadline through RequestLogger: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if err := rc.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Errorf("SetWriteDeadline through RequestLogger: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	srv := httptest.NewServer(handler)
	defer srv.Close()

	resp, err := srv.Client().Get(srv.URL)
	if err != nil {
		t.Fatalf("request through RequestLogger failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", resp.StatusCode)
	}
}

package browserpage

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// installedTokensPath is where the frontend's pinned fairtrade package puts
// its tokens once installed, relative to this package.
const installedTokensPath = "../../../frontend/node_modules/@peasant-labs/fairtrade/dist/lib/tokens.json"

var (
	customProp = regexp.MustCompile(`--([a-z0-9-]+):(#[0-9a-f]{6})`)
	anyColor   = regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b|\brgba?\(|\bhsla?\(`)
)

// TestStylesheetColorsComeFromTheTokens proves every color the page paints
// with is a fairtrade token: each custom property carries exactly the token's
// value in its theme, and no color appears outside them.
func TestStylesheetColorsComeFromTheTokens(t *testing.T) {
	var doc struct {
		Color map[string]colorToken `json:"color"`
	}
	if err := json.Unmarshal(tokensJSON, &doc); err != nil {
		t.Fatalf("parse snapshot: %v", err)
	}
	lightMedia := "@media (prefers-color-scheme:light){"
	lightAt := strings.Index(stylesheet, lightMedia)
	if lightAt < 0 {
		t.Fatalf("stylesheet has no light block:\n%s", stylesheet)
	}
	dark := stylesheet[:strings.Index(stylesheet, "}")]
	light := stylesheet[lightAt+len(lightMedia):]
	light = light[:strings.Index(light, "}")]
	check := func(scheme, block string, want func(colorToken) string) {
		t.Helper()
		props := customProp.FindAllStringSubmatch(block, -1)
		if len(props) != len(paletteTokens) {
			t.Fatalf("%s block declares %d colors, want one per palette token (%d)", scheme, len(props), len(paletteTokens))
		}
		for _, p := range props {
			if got, want := p[2], strings.ToLower(want(doc.Color[p[1]])); got != want {
				t.Errorf("%s --%s = %s, want the token's %s", scheme, p[1], got, want)
			}
		}
	}
	check("dark", dark, func(c colorToken) string { return c.Value })
	check("light", light, func(c colorToken) string { return c.Extensions.Theme.Light })
	if colors, props := len(anyColor.FindAllString(stylesheet, -1)), len(customProp.FindAllString(stylesheet, -1)); colors != props {
		t.Errorf("stylesheet carries %d colors but %d token properties; every color must come from a token", colors, props)
	}
	if strings.Contains(stylesheet, "@import") {
		t.Errorf("stylesheet uses @import; fonts load through a <link>")
	}
}

// requireInstalledFairtradeEnv names the variable that turns a missing installed
// fairtrade package into a failure. CI's frontend job installs the frontend's
// dependencies and sets it, so a fairtrade bump that leaves the embedded copy
// stale fails there. Without it the check skips, as it does in the backend job
// and in a local run with no frontend install.
const requireInstalledFairtradeEnv = "VILLAGE_REQUIRE_INSTALLED_FAIRTRADE"

// tokensSnapshotVerdict decides the snapshot check: a reason to skip, a
// failure, or neither when the embedded copy equals the installed tokens.
func tokensSnapshotVerdict(installed []byte, readErr error, embedded []byte, required bool) (skip, failure string) {
	if os.IsNotExist(readErr) {
		if required {
			return "", fmt.Sprintf("%s is set but the frontend dependencies are not installed (%s); run pnpm install --frozen-lockfile before this test", requireInstalledFairtradeEnv, installedTokensPath)
		}
		return fmt.Sprintf("frontend dependencies are not installed (%s); run pnpm install in frontend/ to check the tokens snapshot", installedTokensPath), ""
	}
	if readErr != nil {
		return "", fmt.Sprintf("read installed tokens: %v", readErr)
	}
	if !bytes.Equal(installed, embedded) {
		return "", fmt.Sprintf("internal/browserpage/fairtrade-tokens.json differs from the installed @peasant-labs/fairtrade tokens.json; copy %s over it", installedTokensPath)
	}
	return "", ""
}

// TestTokensSnapshotMatchesInstalledFairtrade keeps the embedded copy equal
// to the tokens.json of the fairtrade version the frontend pins. It skips,
// saying so, when the frontend's dependencies are not installed, unless
// requireInstalledFairtradeEnv is "1".
func TestTokensSnapshotMatchesInstalledFairtrade(t *testing.T) {
	installed, err := os.ReadFile(filepath.FromSlash(installedTokensPath))
	skip, failure := tokensSnapshotVerdict(installed, err, tokensJSON, os.Getenv(requireInstalledFairtradeEnv) == "1")
	if skip != "" {
		t.Skip(skip)
	}
	if failure != "" {
		t.Fatal(failure)
	}
}

type tokensSnapshotCase struct {
	Name      string `yaml:"name"`
	Installed bool   `yaml:"installed"`
	Stale     bool   `yaml:"stale"`
	Required  bool   `yaml:"required"`
	Expect    string `yaml:"expect"`
}

//go:embed testdata/tokens-snapshot.yaml
var tokensSnapshotFixture []byte

// TestTokensSnapshotVerdict proves the check fails a stale copy and a missing
// install when required, and skips only a missing install that is not.
func TestTokensSnapshotVerdict(t *testing.T) {
	var cases []tokensSnapshotCase
	decoder := yaml.NewDecoder(bytes.NewReader(tokensSnapshotFixture))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cases); err != nil {
		t.Fatalf("load tokens-snapshot fixture: %v", err)
	}
	required := map[string]bool{"matches": false, "stale-copy": false, "not-installed": false, "not-installed-in-ci": false, "stale-copy-in-ci": false}
	embedded := []byte(`{"color":{"ink":{"$value":"#ece8df"}}}`)
	for _, c := range cases {
		if _, ok := required[c.Name]; ok {
			required[c.Name] = true
		}
		t.Run(c.Name, func(t *testing.T) {
			installed, readErr := embedded, error(nil)
			if c.Stale {
				installed = bytes.Replace(embedded, []byte("#ece8df"), []byte("#ffffff"), 1)
			}
			if !c.Installed {
				installed, readErr = nil, os.ErrNotExist
			}
			skip, failure := tokensSnapshotVerdict(installed, readErr, embedded, c.Required)
			got := "pass"
			if skip != "" {
				got = "skip"
			}
			if failure != "" {
				got = "fail"
			}
			if got != c.Expect {
				t.Fatalf("verdict %s, want %s (skip %q, failure %q)", got, c.Expect, skip, failure)
			}
		})
	}
	for name, seen := range required {
		if !seen {
			t.Errorf("tokens-snapshot fixture is missing the required case %q", name)
		}
	}
}

// TestRenderEscapesAndLocksDown proves the page text is escaped and the page
// is served with a policy that allows no script.
func TestRenderEscapesAndLocksDown(t *testing.T) {
	const hostile = `<script>alert("x")</script>`
	rec := httptest.NewRecorder()
	if err := Render(rec, http.StatusBadRequest, Page{
		Title: hostile, Heading: hostile, Detail: hostile, Status: hostile,
		Action: hostile, Href: "javascript:alert(1)", Hint: hostile,
	}); err != nil {
		t.Fatalf("render: %v", err)
	}
	body := rec.Body.String()
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if strings.Contains(body, "<script") || strings.Contains(body, "javascript:") {
		t.Fatalf("page carries unescaped markup or a script URL:\n%s", body)
	}
	if got := strings.Count(body, "&lt;script&gt;"); got != 6 {
		t.Errorf("escaped markup appears %d times, want once per text field (6)", got)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "script-src") {
		t.Errorf("Content-Security-Policy = %q, want default-src 'none' and no script source", csp)
	}
}

type prefersHTMLCase struct {
	Name   string `yaml:"name"`
	Accept string `yaml:"accept"`
	HTML   bool   `yaml:"html"`
}

//go:embed testdata/prefers-html.yaml
var prefersHTMLFixture []byte

func TestPrefersHTML(t *testing.T) {
	var cases []prefersHTMLCase
	decoder := yaml.NewDecoder(bytes.NewReader(prefersHTMLFixture))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cases); err != nil {
		t.Fatalf("load prefers-html fixture: %v", err)
	}
	required := map[string]bool{"browser-navigation": false, "json-first": false, "fetch-default": false, "no-accept": false}
	for _, c := range cases {
		if _, ok := required[c.Name]; ok {
			required[c.Name] = true
		}
		t.Run(c.Name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if c.Accept != "" {
				req.Header.Set("Accept", c.Accept)
			}
			if got := PrefersHTML(req); got != c.HTML {
				t.Fatalf("PrefersHTML(%q) = %v, want %v", c.Accept, got, c.HTML)
			}
		})
	}
	for name, present := range required {
		if !present {
			t.Errorf("prefers-html fixture lost required case %q", name)
		}
	}
}

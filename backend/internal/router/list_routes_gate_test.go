package router

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/peasant-labs/schema"
)

//go:embed testdata/list_route_exceptions.yaml
var listRouteExceptionsYAML []byte

type listRouteException struct {
	Method string `yaml:"method"`
	Path   string `yaml:"path"`
	Reason string `yaml:"reason"`
}

// requiredListRouteExceptions names the array-response operations intentionally
// lacking an empty-list golden in route_bytes.yaml. Living here prevents
// silent removal of a fixture row.
var requiredListRouteExceptions = []string{
	"POST /api/v1/transcripts/{id}/share",
	"GET /api/v1/users/me/collectives/{groupId}/submissions",
	"GET /api/v1/collectives/public",
	"GET /api/v1/groups/public",
	"GET /api/v1/collectives/visible",
	"GET /api/v1/groups/visible",
	"GET /api/v1/tags",
	"GET /api/v1/tags/popular",
}

func loadListRouteExceptions(t *testing.T) []listRouteException {
	t.Helper()
	rows, err := decodeSingleYAMLDocument[[]listRouteException](listRouteExceptionsYAML)
	if err != nil {
		t.Fatalf("load list route exceptions: %v", err)
	}
	present := map[string]bool{}
	for _, r := range rows {
		if r.Method == "" || r.Path == "" || strings.TrimSpace(r.Reason) == "" {
			t.Fatalf("list route exception %+v must name method, path, and reason", r)
		}
		key := routeKey(r.Method, r.Path)
		if present[key] {
			t.Fatalf("duplicate list route exception %q", key)
		}
		present[key] = true
	}
	required := map[string]bool{}
	for _, r := range requiredListRouteExceptions {
		method, path, ok := strings.Cut(r, " ")
		if !ok {
			t.Fatalf("invalid required list route exception %q", r)
		}
		required[routeKey(method, path)] = true
	}
	if !reflect.DeepEqual(present, required) {
		t.Fatalf("list route exceptions = %v, want %v", present, required)
	}
	return rows
}

func derivedArrayResponseRoutes(t *testing.T) []route {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(schema.VillageAPISpecJSON(), &doc); err != nil {
		t.Fatalf("parse served contract: %v", err)
	}
	paths, _ := doc["paths"].(map[string]any)
	var out []route
	for path, rawOps := range paths {
		ops, _ := rawOps.(map[string]any)
		for method, rawOp := range ops {
			upper := strings.ToUpper(method)
			switch upper {
			case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead, http.MethodOptions, http.MethodTrace:
			default:
				continue
			}
			op, _ := rawOp.(map[string]any)
			if op == nil {
				continue
			}
			responses, _ := op["responses"].(map[string]any)
			isArray := false
			for status, rawResp := range responses {
				if !strings.HasPrefix(status, "2") {
					continue
				}
				resp := resolveOpenAPIRef(doc, rawResp)
				content, _ := resp["content"].(map[string]any)
				for _, rawMedia := range content {
					media, _ := rawMedia.(map[string]any)
					if media == nil || media["schema"] == nil {
						continue
					}
					sch := resolveOpenAPIRef(doc, media["schema"])
					if typ, _ := sch["type"].(string); typ == "array" {
						isArray = true
						break
					}
				}
				if isArray {
					break
				}
			}
			if isArray {
				out = append(out, route{Method: upper, Path: path})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return routeKey(out[i].Method, out[i].Path) < routeKey(out[j].Method, out[j].Path)
	})
	return out
}

func matchContractPath(contractPaths map[string]string, method, requestPath string) string {
	requestPath, _, _ = strings.Cut(requestPath, "?")
	upper := strings.ToUpper(method)
	if _, ok := contractPaths[upper+" "+requestPath]; ok {
		return routeKey(upper, requestPath)
	}
	paramRe := regexp.MustCompile(`\\\{[^/]+\\\}`)
	for key, contractPath := range contractPaths {
		m, p, _ := strings.Cut(key, " ")
		if m != upper {
			continue
		}
		pattern := paramRe.ReplaceAllString(regexp.QuoteMeta(p), `[^/]+`)
		if regexp.MustCompile("^" + pattern + "$").MatchString(requestPath) {
			return contractPath
		}
	}
	return ""
}

// TestListRoutes_MatchServedDocument derives every 2xx success response whose
// top-level schema is an array from the served contract and asserts each has
// an empty-list golden in route_bytes.yaml or a recorded exception.
func TestListRoutes_MatchServedDocument(t *testing.T) {
	derived := map[string]string{}
	contractPaths := map[string]string{}
	for _, r := range derivedArrayResponseRoutes(t) {
		key := routeKey(r.Method, r.Path)
		derived[key] = r.Method + " " + r.Path
		contractPaths[r.Method+" "+r.Path] = key
	}

	goldens := map[string]string{}
	for _, c := range routeByteCases(t) {
		if c.Status < 200 || c.Status >= 300 || c.SharedRows || strings.TrimSpace(c.Body) != "[]" {
			continue
		}
		if key := matchContractPath(contractPaths, c.Method, c.Path); key != "" {
			goldens[key] = c.Name
		}
	}

	exceptions := map[string]string{}
	for _, ex := range loadListRouteExceptions(t) {
		key := routeKey(ex.Method, ex.Path)
		exceptions[key] = ex.Method + " " + ex.Path
	}

	for key, name := range exceptions {
		if _, ok := derived[key]; !ok {
			t.Errorf("list route exception %s does not have a 2xx array response in the served contract", name)
		}
		if golden, dup := goldens[key]; dup {
			t.Errorf("list route %s has both empty-list golden %q and a recorded exception", name, golden)
		}
	}
	for key, name := range derived {
		_, hasGolden := goldens[key]
		_, hasException := exceptions[key]
		if !hasGolden && !hasException {
			t.Errorf("served array-response operation %s has no empty-list golden in route_bytes.yaml and no row in list_route_exceptions.yaml", name)
		}
	}
}

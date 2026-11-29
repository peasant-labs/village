package router

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/peasant-labs/schema"
	"github.com/peasant-labs/village/backend/internal/handler"
)

//go:embed testdata/contract_body_exclusions.yaml
var contractBodyExclusionsYAML []byte

type contractBodyExclusion struct {
	Method string `yaml:"method"`
	Path   string `yaml:"path"`
	Reason string `yaml:"reason"`
}

// requiredContractBodyExclusions names the closed-body operations intentionally
// outside handler.ContractEnforcedOperations(). Living here prevents silent
// removal of a fixture row.
var requiredContractBodyExclusions = []string{
	"POST /api/v1/collectives/{id}/shares/selection",
	"POST /api/v1/groups/{id}/shares/selection",
	"PATCH /api/v1/transcripts/{id}",
}

func loadContractBodyExclusions(t *testing.T) []contractBodyExclusion {
	t.Helper()
	rows, err := decodeSingleYAMLDocument[[]contractBodyExclusion](contractBodyExclusionsYAML)
	if err != nil {
		t.Fatalf("load contract body exclusions: %v", err)
	}
	present := map[string]bool{}
	for _, r := range rows {
		if r.Method == "" || r.Path == "" || strings.TrimSpace(r.Reason) == "" {
			t.Fatalf("exclusion row %+v must name method, path, and reason", r)
		}
		key := routeKey(r.Method, r.Path)
		if present[key] {
			t.Fatalf("duplicate exclusion row %q", key)
		}
		present[key] = true
	}
	required := map[string]bool{}
	for _, r := range requiredContractBodyExclusions {
		method, path, ok := strings.Cut(r, " ")
		if !ok {
			t.Fatalf("invalid required exclusion %q", r)
		}
		required[routeKey(method, path)] = true
	}
	if !reflect.DeepEqual(present, required) {
		t.Fatalf("contract body exclusions = %v, want %v", present, required)
	}
	return rows
}

func resolveOpenAPIRef(doc map[string]any, node any) map[string]any {
	cur, ok := node.(map[string]any)
	for ok {
		ref, hasRef := cur["$ref"].(string)
		if !hasRef {
			return cur
		}
		if !strings.HasPrefix(ref, "#/") {
			return cur
		}
		var next any = doc
		for _, part := range strings.Split(ref[2:], "/") {
			part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
			m, isMap := next.(map[string]any)
			if !isMap {
				return cur
			}
			next = m[part]
		}
		cur, ok = next.(map[string]any)
	}
	return nil
}

func derivedClosedRequestBodyRoutes(t *testing.T) []route {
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
			if op == nil || op["requestBody"] == nil {
				continue
			}
			rb := resolveOpenAPIRef(doc, op["requestBody"])
			content, _ := rb["content"].(map[string]any)
			closed := false
			for _, rawMedia := range content {
				media, _ := rawMedia.(map[string]any)
				if media == nil || media["schema"] == nil {
					continue
				}
				sch := resolveOpenAPIRef(doc, media["schema"])
				if sch == nil {
					continue
				}
				if addProps, ok := sch["additionalProperties"].(bool); ok && !addProps {
					closed = true
					break
				}
			}
			if closed {
				out = append(out, route{Method: upper, Path: path})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return routeKey(out[i].Method, out[i].Path) < routeKey(out[j].Method, out[j].Path)
	})
	return out
}

// TestContractEnforcedOperations_MatchServedClosedBodies derives every
// operation whose served OpenAPI request body is a closed object
// (additionalProperties: false) and asserts exact membership against
// handler.ContractEnforcedOperations() plus the recorded exclusions.
func TestContractEnforcedOperations_MatchServedClosedBodies(t *testing.T) {
	mounted := map[string]bool{}
	for _, r := range enumerateRoutes(t, productionRouter(t)) {
		mounted[routeKey(r.Method, r.Path)] = true
	}

	derived := map[string]string{}
	for _, r := range derivedClosedRequestBodyRoutes(t) {
		derived[routeKey(r.Method, r.Path)] = r.Method + " " + r.Path
	}

	enforced := map[string]string{}
	for _, op := range handler.ContractEnforcedOperations() {
		key := routeKey(op.Method, op.Path)
		if !mounted[key] {
			t.Errorf("enforced operation %s is not mounted on the production router", op)
		}
		enforced[key] = op.String()
	}

	excluded := map[string]string{}
	for _, ex := range loadContractBodyExclusions(t) {
		key := routeKey(ex.Method, ex.Path)
		excluded[key] = ex.Method + " " + ex.Path
	}

	for key, name := range enforced {
		if _, dup := excluded[key]; dup {
			t.Errorf("operation %s is in both ContractEnforcedOperations and contract_body_exclusions.yaml", name)
		}
		if _, ok := derived[key]; !ok {
			t.Errorf("enforced operation %s does not have a closed request body in the served contract", name)
		}
	}
	for key, name := range excluded {
		if _, ok := derived[key]; !ok {
			t.Errorf("excluded operation %s does not have a closed request body in the served contract", name)
		}
	}
	for key, name := range derived {
		_, inEnforced := enforced[key]
		_, inExcluded := excluded[key]
		if !inEnforced && !inExcluded {
			t.Errorf("served closed-body operation %s is missing from handler.ContractEnforcedOperations() and contract_body_exclusions.yaml", name)
		}
	}
}

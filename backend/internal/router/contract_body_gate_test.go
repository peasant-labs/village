package router

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/peasant-labs/schema"
	schemaRoute "github.com/peasant-labs/schema/route"
	"github.com/peasant-labs/village/backend/internal/handler"
)

//go:embed testdata/contract_body_exclusions.yaml
var contractBodyExclusionsYAML []byte

type contractGateException struct {
	Method string `yaml:"method"`
	Path   string `yaml:"path"`
	Reason string `yaml:"reason"`
}

func routeSpec(r schemaRoute.Route) string {
	return string(r.Method()) + " " + r.Pattern()
}

// requiredContractBodyExclusions names the closed-body operations intentionally
// outside handler.ContractEnforcedOperations(). Living here prevents silent
// removal of a fixture row.
var requiredContractBodyExclusions = []string{
	routeSpec(schemaRoute.VillageBatchShareSelection),
	routeSpec(schemaRoute.VillageBatchShareSelectionDeprecated),
	routeSpec(schemaRoute.VillageUpdateTranscript),
}

type openAPIDocument struct {
	Paths      map[string]map[string]json.RawMessage `json:"paths"`
	Components struct {
		RequestBodies map[string]json.RawMessage `json:"requestBodies"`
		Responses     map[string]json.RawMessage `json:"responses"`
		Schemas       map[string]json.RawMessage `json:"schemas"`
	} `json:"components"`
}

type openAPIOperation struct {
	RequestBody json.RawMessage            `json:"requestBody"`
	Responses   map[string]json.RawMessage `json:"responses"`
}

type openAPIRequestBody struct {
	Ref     string                       `json:"$ref"`
	Content map[string]openAPIMediaEntry `json:"content"`
}

type openAPIResponse struct {
	Ref     string                       `json:"$ref"`
	Content map[string]openAPIMediaEntry `json:"content"`
}

type openAPIMediaEntry struct {
	Schema json.RawMessage `json:"schema"`
}

type openAPISchema struct {
	Ref                  string            `json:"$ref"`
	Type                 string            `json:"type"`
	AdditionalProperties *bool             `json:"additionalProperties"`
	AllOf                []json.RawMessage `json:"allOf"`
	AnyOf                []json.RawMessage `json:"anyOf"`
	OneOf                []json.RawMessage `json:"oneOf"`
}

func parseServedOpenAPIDocument(t *testing.T) openAPIDocument {
	t.Helper()
	var doc openAPIDocument
	if err := json.Unmarshal(schema.VillageAPISpecJSON(), &doc); err != nil {
		t.Fatalf("parse served contract: %v", err)
	}
	return doc
}

func isHTTPMethod(method string) bool {
	switch strings.ToUpper(method) {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return true
	default:
		return false
	}
}

func resolveOpenAPIComponentRef(doc openAPIDocument, raw json.RawMessage) json.RawMessage {
	for len(raw) > 0 {
		var refHolder struct {
			Ref string `json:"$ref"`
		}
		if err := json.Unmarshal(raw, &refHolder); err != nil || refHolder.Ref == "" {
			return raw
		}
		switch {
		case strings.HasPrefix(refHolder.Ref, "#/components/schemas/"):
			raw = doc.Components.Schemas[strings.TrimPrefix(refHolder.Ref, "#/components/schemas/")]
		case strings.HasPrefix(refHolder.Ref, "#/components/requestBodies/"):
			raw = doc.Components.RequestBodies[strings.TrimPrefix(refHolder.Ref, "#/components/requestBodies/")]
		case strings.HasPrefix(refHolder.Ref, "#/components/responses/"):
			raw = doc.Components.Responses[strings.TrimPrefix(refHolder.Ref, "#/components/responses/")]
		default:
			return raw
		}
	}
	return raw
}

func schemaMatchesAnyBranch(doc openAPIDocument, raw json.RawMessage, pred func(openAPISchema) bool, seen map[string]bool) bool {
	for len(raw) > 0 {
		var refHolder struct {
			Ref string `json:"$ref"`
		}
		if err := json.Unmarshal(raw, &refHolder); err != nil || refHolder.Ref == "" {
			break
		}
		if seen[refHolder.Ref] {
			return false
		}
		seen[refHolder.Ref] = true
		defer delete(seen, refHolder.Ref)
		raw = resolveOpenAPIComponentRef(doc, raw)
	}
	if len(raw) == 0 {
		return false
	}
	var sch openAPISchema
	if err := json.Unmarshal(raw, &sch); err != nil {
		return false
	}
	if pred(sch) {
		return true
	}
	for _, branch := range sch.AllOf {
		if schemaMatchesAnyBranch(doc, branch, pred, seen) {
			return true
		}
	}
	for _, branch := range sch.AnyOf {
		if schemaMatchesAnyBranch(doc, branch, pred, seen) {
			return true
		}
	}
	for _, branch := range sch.OneOf {
		if schemaMatchesAnyBranch(doc, branch, pred, seen) {
			return true
		}
	}
	return false
}

func compactJSON(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		t.Fatalf("compact schema json: %v", err)
	}
	return buf.String()
}

func loadContractGateExceptions(t *testing.T, label string, yamlBytes []byte, requiredSpecs []string) []contractGateException {
	t.Helper()
	rows, err := decodeSingleYAMLDocument[[]contractGateException](yamlBytes)
	if err != nil {
		t.Fatalf("load %s: %v", label, err)
	}
	present := map[string]bool{}
	for _, r := range rows {
		if r.Method == "" || r.Path == "" || strings.TrimSpace(r.Reason) == "" {
			t.Fatalf("%s row %+v must name method, path, and reason", label, r)
		}
		key := routeKey(r.Method, r.Path)
		if present[key] {
			t.Fatalf("duplicate %s row %q", label, key)
		}
		present[key] = true
	}
	required := map[string]bool{}
	for _, r := range requiredSpecs {
		method, path, ok := strings.Cut(r, " ")
		if !ok {
			t.Fatalf("invalid required %s %q", label, r)
		}
		required[routeKey(method, path)] = true
	}
	if !reflect.DeepEqual(present, required) {
		t.Fatalf("%s = %v, want %v", label, present, required)
	}
	return rows
}

func derivedClosedRequestBodyRoutes(t *testing.T) []route {
	t.Helper()
	doc := parseServedOpenAPIDocument(t)
	isClosed := func(sch openAPISchema) bool {
		return sch.AdditionalProperties != nil && !*sch.AdditionalProperties
	}
	var out []route
	for path, ops := range doc.Paths {
		for method, rawOp := range ops {
			if !isHTTPMethod(method) {
				continue
			}
			var op openAPIOperation
			if err := json.Unmarshal(rawOp, &op); err != nil || len(op.RequestBody) == 0 {
				continue
			}
			var rb openAPIRequestBody
			if err := json.Unmarshal(resolveOpenAPIComponentRef(doc, op.RequestBody), &rb); err != nil {
				continue
			}
			closed := false
			for _, media := range rb.Content {
				if schemaMatchesAnyBranch(doc, media.Schema, isClosed, map[string]bool{}) {
					closed = true
					break
				}
			}
			if closed {
				out = append(out, route{Method: strings.ToUpper(method), Path: path})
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
// (additionalProperties: false, directly or on an allOf/anyOf/oneOf branch)
// and asserts exact membership against handler.ContractEnforcedOperations()
// plus the recorded exclusions.
func TestContractEnforcedOperations_MatchServedClosedBodies(t *testing.T) {
	mounted := map[string]bool{}
	for _, r := range mountedRoutes(t) {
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
	for _, ex := range loadContractGateExceptions(t, "contract body exclusions", contractBodyExclusionsYAML, requiredContractBodyExclusions) {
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

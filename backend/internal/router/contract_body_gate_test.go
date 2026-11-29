package router

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/peasant-labs/schema"
	schemaRoute "github.com/peasant-labs/schema/route"
	"github.com/peasant-labs/village/backend/internal/handler"
)

//go:embed testdata/contract_body_exclusions.yaml
var contractBodyExclusionsYAML []byte

//go:embed testdata/schema_walker_cases.yaml
var schemaWalkerCasesYAML []byte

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

type openAPISchemaTypes []string

func (t *openAPISchemaTypes) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return fmt.Errorf("schema type must be a string or array of strings, got %s", string(trimmed))
	}
	if trimmed[0] == '"' {
		var single string
		if err := json.Unmarshal(trimmed, &single); err != nil {
			return fmt.Errorf("decode schema type: %w", err)
		}
		*t = openAPISchemaTypes{single}
		return nil
	}
	if trimmed[0] == '[' {
		var rawItems []json.RawMessage
		if err := json.Unmarshal(trimmed, &rawItems); err != nil {
			return fmt.Errorf("decode schema type array: %w", err)
		}
		out := make(openAPISchemaTypes, 0, len(rawItems))
		for _, item := range rawItems {
			itemTrimmed := bytes.TrimSpace(item)
			if len(itemTrimmed) == 0 || itemTrimmed[0] != '"' {
				return fmt.Errorf("schema type array elements must be strings, got %s", string(itemTrimmed))
			}
			var s string
			if err := json.Unmarshal(itemTrimmed, &s); err != nil {
				return fmt.Errorf("decode schema type array element: %w", err)
			}
			out = append(out, s)
		}
		*t = out
		return nil
	}
	return fmt.Errorf("schema type must be a string or array of strings, got %s", string(trimmed))
}

type openAPISchema struct {
	Ref                  string             `json:"$ref"`
	Type                 openAPISchemaTypes `json:"type"`
	AdditionalProperties *bool              `json:"additionalProperties"`
	AllOf                []json.RawMessage  `json:"allOf"`
	AnyOf                []json.RawMessage  `json:"anyOf"`
	OneOf                []json.RawMessage  `json:"oneOf"`
}

func (s openAPISchema) hasType(target string) bool {
	return slices.Contains(s.Type, target)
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

// resolveOpenAPIComponentRef resolves at most one local component $ref hop.
func resolveOpenAPIComponentRef(doc openAPIDocument, raw json.RawMessage) (ref string, target json.RawMessage, isRef bool, err error) {
	if len(raw) == 0 {
		return "", nil, false, nil
	}
	var refHolder struct {
		Ref string `json:"$ref"`
	}
	if err := json.Unmarshal(raw, &refHolder); err != nil {
		return "", nil, false, fmt.Errorf("decode $ref: %w", err)
	}
	if refHolder.Ref == "" {
		return "", raw, false, nil
	}
	switch {
	case strings.HasPrefix(refHolder.Ref, "#/components/schemas/"):
		name := strings.TrimPrefix(refHolder.Ref, "#/components/schemas/")
		target, ok := doc.Components.Schemas[name]
		if !ok {
			return "", nil, false, fmt.Errorf("unresolved $ref %q", refHolder.Ref)
		}
		return refHolder.Ref, target, true, nil
	case strings.HasPrefix(refHolder.Ref, "#/components/requestBodies/"):
		name := strings.TrimPrefix(refHolder.Ref, "#/components/requestBodies/")
		target, ok := doc.Components.RequestBodies[name]
		if !ok {
			return "", nil, false, fmt.Errorf("unresolved $ref %q", refHolder.Ref)
		}
		return refHolder.Ref, target, true, nil
	case strings.HasPrefix(refHolder.Ref, "#/components/responses/"):
		name := strings.TrimPrefix(refHolder.Ref, "#/components/responses/")
		target, ok := doc.Components.Responses[name]
		if !ok {
			return "", nil, false, fmt.Errorf("unresolved $ref %q", refHolder.Ref)
		}
		return refHolder.Ref, target, true, nil
	default:
		return "", nil, false, fmt.Errorf("unsupported $ref %q", refHolder.Ref)
	}
}

func resolveOpenAPIComponentRefChain(doc openAPIDocument, raw json.RawMessage) (json.RawMessage, error) {
	seen := map[string]bool{}
	for len(raw) > 0 {
		ref, target, isRef, err := resolveOpenAPIComponentRef(doc, raw)
		if err != nil {
			return nil, err
		}
		if !isRef {
			return target, nil
		}
		if seen[ref] {
			return nil, fmt.Errorf("$ref cycle at %s", ref)
		}
		seen[ref] = true
		raw = target
	}
	return raw, nil
}

func schemaMatchesAnyBranch(doc openAPIDocument, raw json.RawMessage, pred func(openAPISchema) bool, seen map[string]bool) (bool, error) {
	if len(raw) == 0 {
		return false, nil
	}
	ref, target, isRef, err := resolveOpenAPIComponentRef(doc, raw)
	if err != nil {
		return false, err
	}
	if isRef {
		if seen[ref] {
			return false, fmt.Errorf("schema $ref cycle at %s", ref)
		}
		seen[ref] = true
		defer delete(seen, ref)
		return schemaMatchesAnyBranch(doc, target, pred, seen)
	}
	var sch openAPISchema
	if err := json.Unmarshal(raw, &sch); err != nil {
		return false, fmt.Errorf("decode schema: %w", err)
	}
	if pred(sch) {
		return true, nil
	}
	for _, branch := range sch.AllOf {
		matched, err := schemaMatchesAnyBranch(doc, branch, pred, seen)
		if err != nil {
			return false, err
		}
		if matched {
			return true, nil
		}
	}
	for _, branch := range sch.AnyOf {
		matched, err := schemaMatchesAnyBranch(doc, branch, pred, seen)
		if err != nil {
			return false, err
		}
		if matched {
			return true, nil
		}
	}
	for _, branch := range sch.OneOf {
		matched, err := schemaMatchesAnyBranch(doc, branch, pred, seen)
		if err != nil {
			return false, err
		}
		if matched {
			return true, nil
		}
	}
	return false, nil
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

func derivedClosedRequestBodyRoutesFrom(doc openAPIDocument) ([]route, error) {
	isClosed := func(sch openAPISchema) bool {
		if len(sch.Type) > 0 && !sch.hasType("object") {
			return false
		}
		return sch.AdditionalProperties != nil && !*sch.AdditionalProperties
	}
	var out []route
	for path, ops := range doc.Paths {
		for method, rawOp := range ops {
			if !isHTTPMethod(method) {
				continue
			}
			var op openAPIOperation
			if err := json.Unmarshal(rawOp, &op); err != nil {
				return nil, fmt.Errorf("%s %s: decode operation: %w", strings.ToUpper(method), path, err)
			}
			if len(op.RequestBody) == 0 {
				continue
			}
			resolvedRB, err := resolveOpenAPIComponentRefChain(doc, op.RequestBody)
			if err != nil {
				return nil, fmt.Errorf("%s %s: resolve requestBody: %w", strings.ToUpper(method), path, err)
			}
			var rb openAPIRequestBody
			if err := json.Unmarshal(resolvedRB, &rb); err != nil {
				return nil, fmt.Errorf("%s %s: decode requestBody: %w", strings.ToUpper(method), path, err)
			}
			closed := false
			for mediaType, media := range rb.Content {
				matched, err := schemaMatchesAnyBranch(doc, media.Schema, isClosed, map[string]bool{})
				if err != nil {
					return nil, fmt.Errorf("%s %s [%s]: %w", strings.ToUpper(method), path, mediaType, err)
				}
				if matched {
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
	return out, nil
}

func derivedClosedRequestBodyRoutes(t *testing.T) []route {
	t.Helper()
	out, err := derivedClosedRequestBodyRoutesFrom(parseServedOpenAPIDocument(t))
	if err != nil {
		t.Fatal(err)
	}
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

type schemaWalkerCase struct {
	Name       string   `yaml:"name"`
	Why        string   `yaml:"why"`
	Mode       string   `yaml:"mode"`
	Document   string   `yaml:"document"`
	WantRoutes []route  `yaml:"want_routes"`
	WantError  []string `yaml:"want_error"`
}

var requiredSchemaWalkerCases = []string{
	"nullable array response is derived as a list route",
	"nullable closed object request body is derived as closed",
	"two-hop ref cycle is reported",
	"invalid schema type is reported",
}

func loadSchemaWalkerCases(t *testing.T) []schemaWalkerCase {
	t.Helper()
	cases, err := decodeSingleYAMLDocument[[]schemaWalkerCase](schemaWalkerCasesYAML)
	if err != nil {
		t.Fatalf("load schema walker fixture: %v", err)
	}
	present := map[string]bool{}
	for _, c := range cases {
		if c.Name == "" || strings.TrimSpace(c.Why) == "" {
			t.Fatalf("schema walker case %+v must name both case and why", c)
		}
		if present[c.Name] {
			t.Fatalf("duplicate schema walker case %q", c.Name)
		}
		present[c.Name] = true
	}
	for _, required := range requiredSchemaWalkerCases {
		if !present[required] {
			t.Fatalf("schema walker fixture omits required case %q", required)
		}
	}
	return cases
}

func TestSchemaWalker_Fixture(t *testing.T) {
	for _, c := range loadSchemaWalkerCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			var doc openAPIDocument
			if err := json.Unmarshal([]byte(c.Document), &doc); err != nil {
				t.Fatalf("parse synthetic document: %v", err)
			}
			var got []route
			var err error
			switch c.Mode {
			case "list_routes":
				got, err = derivedArrayResponseRoutesFrom(doc)
			case "closed_bodies":
				got, err = derivedClosedRequestBodyRoutesFrom(doc)
			default:
				t.Fatalf("unknown mode %q", c.Mode)
			}
			if len(c.WantError) > 0 {
				if err == nil {
					t.Fatalf("expected error containing %v, got nil (routes=%v)", c.WantError, got)
				}
				for _, substr := range c.WantError {
					if !strings.Contains(err.Error(), substr) {
						t.Fatalf("error %q does not contain %q", err.Error(), substr)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, c.WantRoutes) {
				t.Fatalf("routes = %v, want %v", got, c.WantRoutes)
			}
		})
	}
}

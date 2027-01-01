package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/go-chi/chi/v5"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v5"

	"github.com/peasant-labs/schema"
	schemaRoute "github.com/peasant-labs/schema/route"
)

// maxContractBodyBytes caps a JSON request body on the enforced operations.
// A batch of transcript ids is a few dozen bytes per id; a megabyte is far
// beyond any real selection and stops a client from streaming an unbounded
// body into the validator.
const maxContractBodyBytes = 1 << 20

// contractBody is a request body the served contract has accepted.
type contractBody struct {
	// Declared is the body re-encoded with only the fields the served contract
	// declares, so a decoder that matches keys without regard to case cannot
	// bind anything the validator did not see.
	Declared []byte
	// Undeclared lists the keys the body carried that the contract does not
	// declare, as JSON pointers in sorted depth-first order (array elements in
	// index order), for handlers that refuse them rather than ignore them.
	Undeclared []string
}

// readContractBody reads the JSON body under the size cap and validates it
// against the served contract's schema for op. On any refusal it has already
// written the response and returns false. Invalid JSON keeps the existing
// "Invalid request body" answer (json.Valid also refuses trailing bytes after
// the value, which the streaming decoder used to ignore); a contract
// violation answers 400 with the rendered violation; an operation the contract
// gives no body answers 500 because that is a wiring error, not a client
// error; a validator that cannot compile the served contract answers 503, the
// same fail-closed answer as a missing validator, so no internal text reaches
// a client.
func (h *Handler) readContractBody(w http.ResponseWriter, r *http.Request, op ContractOperation) (contractBody, bool) {
	op = requestContractOperation(r, op)
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxContractBodyBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("request body exceeds the %d byte limit", maxContractBodyBytes))
			return contractBody{}, false
		}
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return contractBody{}, false
	}
	// A body the served document leaves optional may be absent; it is read as
	// an empty object, the same as before the operation was validated.
	if len(bytes.TrimSpace(raw)) == 0 {
		if optional, err := contractBodyOptional(op.Method, op.Path); err == nil && optional {
			raw = []byte("{}")
		}
	}
	if !json.Valid(raw) {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return contractBody{}, false
	}
	v := payloadValidator()
	if v == nil {
		writeError(w, http.StatusServiceUnavailable, "request validation unavailable")
		return contractBody{}, false
	}
	if err := v.ValidateBody(op.Method, op.Path, raw); err != nil {
		switch {
		case errors.Is(err, ErrContractBodyUndeclared):
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("contract wiring error: the served contract declares no request body for %s", op))
		case errors.Is(err, ErrSchemaInvalid):
			writeError(w, http.StatusBadRequest, "request body failed contract validation: "+strings.TrimPrefix(err.Error(), ErrSchemaInvalid.Error()+": "))
		default:
			writeError(w, http.StatusServiceUnavailable, "request validation unavailable")
		}
		return contractBody{}, false
	}
	body, err := declaredContractBody(op, raw)
	if err != nil {
		if errors.Is(err, ErrContractBodyUndeclared) {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("contract wiring error: the served contract declares no request body for %s", op))
		} else {
			writeError(w, http.StatusServiceUnavailable, "request validation unavailable")
		}
		return contractBody{}, false
	}
	return body, true
}

// decodeContractBody is readContractBody followed by a decode of the declared
// fields into dst.
func (h *Handler) decodeContractBody(w http.ResponseWriter, r *http.Request, op ContractOperation, dst any) bool {
	body, ok := h.readContractBody(w, r, op)
	if !ok {
		return false
	}
	if err := json.Unmarshal(body.Declared, dst); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return false
	}
	return true
}

// ContractOperation names one operation of the served Village API by method
// and path exactly as the contract spells them. Handlers pass their operation
// explicitly rather than reading a route pattern from the request, because
// the integration suite invokes handlers directly and those requests carry no
// chi route pattern.
type ContractOperation struct {
	Method string
	Path   string
}

func (op ContractOperation) String() string { return op.Method + " " + op.Path }

var (
	opCreateGroup             = contractOperation(schemaRoute.VillageCreateGroupDeprecated)
	opUpdateGroup             = contractOperation(schemaRoute.VillageUpdateGroupDeprecated)
	opCreateGroupInvitation   = contractOperation(schemaRoute.VillageCreateGroupInvitationDeprecated)
	opUpdateGroupMemberRole   = contractOperation(schemaRoute.VillageUpdateGroupMemberRoleDeprecated)
	opLinkGroupRepository     = contractOperation(schemaRoute.VillageLinkGroupRepositoryDeprecated)
	opBatchShareProject       = contractOperation(schemaRoute.VillageBatchShareProjectDeprecated)
	opBatchShareSelection     = contractOperation(schemaRoute.VillageBatchShareSelectionDeprecated)
	opBatchReviewShares       = contractOperation(schemaRoute.VillageBatchReviewSharesDeprecated)
	opReviewShare             = contractOperation(schemaRoute.VillageReviewShareDeprecated)
	opShareTranscript         = contractOperation(schemaRoute.VillageShareTranscriptWithGroups)
	opLocateTranscriptEntry   = contractOperation(schemaRoute.VillageLocateTranscriptEntry)
	opUpdateUserSettings      = contractOperation(schemaRoute.VillageUpdateMySettings)
	opSetNotificationEmail    = contractOperation(schemaRoute.VillageSetMyNotificationEmail)
	opVerifyNotificationEmail = contractOperation(schemaRoute.VillageVerifyMyNotificationEmail)

	opCreateAPIKey               = contractOperation(schemaRoute.VillageCreateMyAPIKey)
	opCLIExchange                = contractOperation(schemaRoute.VillageCliExchangeCode)
	opSetMyDiscoverability       = contractOperation(schemaRoute.VillageSetMyDiscoverability)
	opSetMyUsername              = contractOperation(schemaRoute.VillageSetMyUsername)
	opSetOrgVisibility           = contractOperation(schemaRoute.VillageSetMyOrganizationVisibility)
	opCreateTranscriptAnnotation = contractOperation(schemaRoute.VillageCreateTranscriptAnnotation)
	opCreateAttestation          = contractOperation(schemaRoute.VillageCreateTranscriptAttestation)
	opSetProjectDisplayName      = contractOperation(schemaRoute.VillageSetMyProjectDisplayName)
	opStartTranscriptUpload      = contractOperation(schemaRoute.VillageStartTranscriptUpload)
)

// contractOperation reads an operation's method and path from the contract's
// route table, so the handler names the operation the served document declares.
func contractOperation(route schemaRoute.Route) ContractOperation {
	return ContractOperation{Method: route.Method().String(), Path: route.Pattern()}
}

// ContractEnforcedOperations lists every operation whose request body the
// handlers validate against the served contract. The router drift gate
// asserts each is mounted at exactly this method and path; the handler tests
// assert each has a compiled body schema and a fixture row.
func ContractEnforcedOperations() []ContractOperation {
	operations := []ContractOperation{
		opCreateGroup,
		opUpdateGroup,
		opCreateGroupInvitation,
		opUpdateGroupMemberRole,
		opLinkGroupRepository,
		opBatchShareProject,
		opBatchShareSelection,
		opBatchReviewShares,
		opReviewShare,
		opShareTranscript,
		opLocateTranscriptEntry,
		opUpdateUserSettings,
		opSetNotificationEmail,
		opVerifyNotificationEmail,
		opCreateAPIKey,
		opCLIExchange,
		opSetMyDiscoverability,
		opSetMyUsername,
		opSetOrgVisibility,
		opCreateTranscriptAnnotation,
		opCreateAttestation,
		opSetProjectDisplayName,
		opStartTranscriptUpload,
	}
	for _, op := range operations {
		if strings.HasPrefix(op.Path, "/api/v1/groups") {
			operations = append(operations, canonicalCollectiveOperation(op))
		}
	}
	return operations
}

func canonicalCollectiveOperation(op ContractOperation) ContractOperation {
	op.Path = "/api/v1/collectives" + strings.TrimPrefix(op.Path, "/api/v1/groups")
	return op
}

// Direct handler callers retain their explicit operation. On a mounted canonical
// resource request, enforce that resource's OWN declared request schema from the
// same module whose bytes are served, not the deprecated operation's body.
func requestContractOperation(r *http.Request, op ContractOperation) ContractOperation {
	if strings.HasPrefix(op.Path, "/api/v1/groups") && canonicalCollectiveResource(r) {
		return canonicalCollectiveOperation(op)
	}
	return op
}

// Mounted resource identity selects its declared wire contract. A query value,
// collective name or UUID containing similar text never selects another family.
// Direct handler callers without a completed route pattern use the same exact
// root-segment boundary on their request path.
func canonicalCollectiveResource(r *http.Request) bool {
	path := r.URL.Path
	if route := chi.RouteContext(r.Context()); route != nil && route.RoutePattern() != "" {
		path = route.RoutePattern()
	}
	return path == "/api/v1/collectives" || strings.HasPrefix(path, "/api/v1/collectives/") || path == "/collectives" || strings.HasPrefix(path, "/collectives/")
}

// ErrContractBodyUndeclared reports a lookup for an operation the served
// contract gives no JSON request body. Reaching it from a handler is a wiring
// error, never a client error.
var ErrContractBodyUndeclared = errors.New("the served contract declares no JSON request body for this operation")

// contractSpecURL is the resource name the compiler files the served document
// under. It is not a file URL, so no local path can appear in a violation.
const contractSpecURL = "contract://village-api/openapi.json"

var contractPathParameter = regexp.MustCompile(`\{[^}]*\}`)

// contractOperationKey identifies an operation by method and by path with
// parameter names erased, so a handler's {id} and the contract's {groupId}
// meet.
func contractOperationKey(method, path string) string {
	return strings.ToUpper(method) + " " + contractPathParameter.ReplaceAllString(path, "{}")
}

type contractBodySchemas struct {
	byOperation map[string]*jsonschema.Schema
	// optional holds the operations whose request body the served document
	// does not mark required.
	optional map[string]bool
	err      error
}

var (
	contractBodiesOnce sync.Once
	contractBodies     contractBodySchemas
)

// loadContractBodySchemas parses the served document once and compiles the
// JSON request-body schema of every operation that declares one, through the
// contract module's canonical compiler. Served and enforced are one byte
// source. Multipart bodies (publish) have no JSON schema here.
func loadContractBodySchemas() contractBodySchemas {
	return parseContractBodySchemas(schema.VillageAPISpecJSON())
}

// parseContractBodySchemas ignores Path Item metadata before decoding operations.
func parseContractBodySchemas(raw []byte) contractBodySchemas {
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return contractBodySchemas{err: fmt.Errorf("parse the served contract: %w", err)}
	}
	compiler := schema.NewJSONSchemaCompiler()
	if err := compiler.AddResource(contractSpecURL, bytes.NewReader(raw)); err != nil {
		return contractBodySchemas{err: fmt.Errorf("register the served contract with the compiler: %w", err)}
	}
	table := map[string]*jsonschema.Schema{}
	optional := map[string]bool{}
	for path, operations := range doc.Paths {
		for method, rawOperation := range operations {
			switch strings.ToUpper(method) {
			case http.MethodGet, http.MethodPut, http.MethodPost, http.MethodDelete, http.MethodOptions, http.MethodHead, http.MethodPatch, http.MethodTrace:
			default:
				continue
			}
			var operation struct {
				RequestBody *struct {
					Required bool `json:"required"`
					Content  map[string]struct {
						Schema json.RawMessage `json:"schema"`
					} `json:"content"`
				} `json:"requestBody"`
			}
			if err := json.Unmarshal(rawOperation, &operation); err != nil {
				return contractBodySchemas{err: fmt.Errorf("parse the %s %s operation: %w", strings.ToUpper(method), path, err)}
			}
			if operation.RequestBody == nil {
				continue
			}
			content, ok := operation.RequestBody.Content["application/json"]
			if !ok || len(content.Schema) == 0 {
				continue
			}
			// Compile the schema at its own location in the document, so a
			// bare $ref and an inline schema (and any keyword beside a $ref)
			// are all honoured exactly as the served document states them.
			location := "#/paths/" + jsonPointerEscape(path) + "/" + method + "/requestBody/content/application~1json/schema"
			compiled, err := compiler.Compile(contractSpecURL + location)
			if err != nil {
				return contractBodySchemas{err: fmt.Errorf("compile the %s %s request body schema: %w", strings.ToUpper(method), path, err)}
			}
			table[contractOperationKey(method, path)] = compiled
			if !operation.RequestBody.Required {
				optional[contractOperationKey(method, path)] = true
			}
		}
	}
	return contractBodySchemas{byOperation: table, optional: optional}
}

func jsonPointerEscape(segment string) string {
	return strings.ReplaceAll(strings.ReplaceAll(segment, "~", "~0"), "/", "~1")
}

// compiledContractBody returns the compiled request-body schema for an
// operation, loading the table on first use.
func compiledContractBody(method, path string) (*jsonschema.Schema, error) {
	contractBodiesOnce.Do(func() { contractBodies = loadContractBodySchemas() })
	if contractBodies.err != nil {
		return nil, contractBodies.err
	}
	compiled, ok := contractBodies.byOperation[contractOperationKey(method, path)]
	if !ok {
		return nil, fmt.Errorf("%w: %s %s", ErrContractBodyUndeclared, strings.ToUpper(method), path)
	}
	return compiled, nil
}

// contractBodyOptional reports whether the served document leaves the
// operation's request body optional.
func contractBodyOptional(method, path string) (bool, error) {
	contractBodiesOnce.Do(func() { contractBodies = loadContractBodySchemas() })
	if contractBodies.err != nil {
		return false, contractBodies.err
	}
	return contractBodies.optional[contractOperationKey(method, path)], nil
}

// parseContractJSON parses one JSON value the way the validator and the
// declared-field walk both see it: numbers stay json.Number so an int64
// survives the round trip exactly, and bytes after the value are refused.
func parseContractJSON(raw []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errors.New("bytes follow the JSON value")
	}
	return value, nil
}

// ValidateBody implements PayloadValidator over the served document's
// request-body schemas. After the schema accepts the body, a key that differs
// from a declared field only in case is refused too: Go's JSON decoder would
// bind it to the declared field, so the decoded object could differ from the
// validated one.
func (moduleValidator) ValidateBody(method, path string, raw []byte) error {
	compiled, err := compiledContractBody(method, path)
	if err != nil {
		return err
	}
	value, err := parseContractJSON(raw)
	if err != nil {
		return fmt.Errorf("%w: the body is not valid JSON", ErrSchemaInvalid)
	}
	if err := compiled.Validate(value); err != nil {
		return fmt.Errorf("%w: %s", ErrSchemaInvalid, renderContractViolation(err))
	}
	if alias := findCaseVariantKey(value, compiled, ""); alias != "" {
		return fmt.Errorf("%w: %s", ErrSchemaInvalid, alias)
	}
	return nil
}

// declaredContractBody re-encodes an already validated body with only the
// fields the served contract declares, and lists the keys it dropped.
func declaredContractBody(op ContractOperation, raw []byte) (contractBody, error) {
	compiled, err := compiledContractBody(op.Method, op.Path)
	if err != nil {
		return contractBody{}, err
	}
	value, err := parseContractJSON(raw)
	if err != nil {
		return contractBody{}, err
	}
	var undeclared []string
	filtered := filterDeclared(value, compiled, "", &undeclared)
	declared, err := json.Marshal(filtered)
	if err != nil {
		return contractBody{}, err
	}
	return contractBody{Declared: declared, Undeclared: undeclared}, nil
}

// schemaProperties resolves the object properties a compiled schema declares,
// following references and composition keywords, so the declared-field walk
// sees the same fields the validator enforced.
func schemaProperties(s *jsonschema.Schema) map[string]*jsonschema.Schema {
	props := map[string]*jsonschema.Schema{}
	var collect func(s *jsonschema.Schema, depth int)
	collect = func(s *jsonschema.Schema, depth int) {
		if s == nil || depth > 8 {
			return
		}
		for name, ps := range s.Properties {
			if _, seen := props[name]; !seen {
				props[name] = ps
			}
		}
		collect(s.Ref, depth+1)
		for _, group := range [][]*jsonschema.Schema{s.AllOf, s.AnyOf, s.OneOf} {
			for _, sub := range group {
				collect(sub, depth+1)
			}
		}
	}
	collect(s, 0)
	return props
}

// schemaItems resolves the schema an array's elements are validated against,
// or nil when the compiled schema declares none.
func schemaItems(s *jsonschema.Schema) *jsonschema.Schema {
	var find func(s *jsonschema.Schema, depth int) *jsonschema.Schema
	find = func(s *jsonschema.Schema, depth int) *jsonschema.Schema {
		if s == nil || depth > 8 {
			return nil
		}
		if s.Items2020 != nil {
			return s.Items2020
		}
		if item, ok := s.Items.(*jsonschema.Schema); ok {
			return item
		}
		if item := find(s.Ref, depth+1); item != nil {
			return item
		}
		for _, group := range [][]*jsonschema.Schema{s.AllOf, s.AnyOf, s.OneOf} {
			for _, sub := range group {
				if item := find(sub, depth+1); item != nil {
					return item
				}
			}
		}
		return nil
	}
	return find(s, 0)
}

func sortedObjectKeys(object map[string]any) []string {
	keys := make([]string, 0, len(object))
	for k := range object {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// findCaseVariantKey reports the first key that differs from a declared field
// only in case, as the sentence the client should read, or "" when there is
// none. Nested objects and array elements are walked the same way.
func findCaseVariantKey(value any, s *jsonschema.Schema, at string) string {
	switch v := value.(type) {
	case map[string]any:
		props := schemaProperties(s)
		declared := make([]string, 0, len(props))
		for name := range props {
			declared = append(declared, name)
		}
		sort.Strings(declared)
		for _, k := range sortedObjectKeys(v) {
			if _, ok := props[k]; ok {
				continue
			}
			for _, name := range declared {
				if strings.EqualFold(k, name) {
					where := ""
					if at != "" {
						where = at + ": "
					}
					return fmt.Sprintf("%skey %q differs only in case from the declared field %q; use the declared spelling", where, k, name)
				}
			}
		}
		for _, k := range sortedObjectKeys(v) {
			if ps, ok := props[k]; ok {
				if msg := findCaseVariantKey(v[k], ps, at+"/"+jsonPointerEscape(k)); msg != "" {
					return msg
				}
			}
		}
	case []any:
		item := schemaItems(s)
		if item == nil {
			return ""
		}
		for i, elem := range v {
			if msg := findCaseVariantKey(elem, item, fmt.Sprintf("%s/%d", at, i)); msg != "" {
				return msg
			}
		}
	}
	return ""
}

// filterDeclared returns value with every object key the schema does not
// declare removed, recording each removed key as a JSON pointer. An object the
// schema declares no properties for is kept whole: there is nothing to bind
// and nothing to strip.
func filterDeclared(value any, s *jsonschema.Schema, at string, undeclared *[]string) any {
	switch v := value.(type) {
	case map[string]any:
		props := schemaProperties(s)
		if len(props) == 0 {
			return v
		}
		out := make(map[string]any, len(v))
		for _, k := range sortedObjectKeys(v) {
			ps, ok := props[k]
			if !ok {
				*undeclared = append(*undeclared, at+"/"+jsonPointerEscape(k))
				continue
			}
			out[k] = filterDeclared(v[k], ps, at+"/"+jsonPointerEscape(k), undeclared)
		}
		return out
	case []any:
		item := schemaItems(s)
		if item == nil {
			return v
		}
		for i := range v {
			v[i] = filterDeclared(v[i], item, fmt.Sprintf("%s/%d", at, i), undeclared)
		}
		return v
	}
	return value
}

// renderContractViolation turns the compiler's error tree into
// "<instance pointer>: <message>" per failing leaf, joined by "; ", with the
// root pointer rendered as "/". Schema locations and resource URLs are left
// out so the text names the client's field, never the server's files.
func renderContractViolation(err error) string {
	var violation *jsonschema.ValidationError
	if !errors.As(err, &violation) {
		return err.Error()
	}
	seen := map[string]bool{}
	var leaves []string
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) == 0 {
			where := e.InstanceLocation
			if where == "" {
				where = "/"
			}
			line := where + ": " + e.Message
			if !seen[line] {
				seen[line] = true
				leaves = append(leaves, line)
			}
			return
		}
		for _, cause := range e.Causes {
			walk(cause)
		}
	}
	walk(violation)
	sort.Strings(leaves)
	return strings.Join(leaves, "; ")
}

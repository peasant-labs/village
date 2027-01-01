package handler

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/peasant-labs/schema"
	schemaRoute "github.com/peasant-labs/schema/route"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
	"github.com/peasant-labs/village/backend/internal/storage"
)

//go:embed testdata/contract_body_operations.yaml
var contractBodyOperationsYAML []byte

type contractBodyMalformed struct {
	Name   string `yaml:"name"`
	Body   string `yaml:"body"`
	Expect string `yaml:"expect"`
}

type contractBodyOperationCase struct {
	Name        string                  `yaml:"name"`
	Method      string                  `yaml:"method"`
	Path        string                  `yaml:"path"`
	Conforming  string                  `yaml:"conforming"`
	Malformed   []contractBodyMalformed `yaml:"malformed"`
	AccessFirst bool                    `yaml:"access_first"`
}

// requiredContractBodyOperations names the operations the fixture must cover,
// keyed by method and path as the contract's route table spells them. It lives
// here so deleting fixture rows cannot delete the manifest that protects them.
var requiredContractBodyOperations = []string{
	schemaRoute.VillageCreateGroup.MuxPattern(),
	schemaRoute.VillageUpdateGroup.MuxPattern(),
	schemaRoute.VillageCreateGroupInvitation.MuxPattern(),
	schemaRoute.VillageUpdateGroupMemberRole.MuxPattern(),
	schemaRoute.VillageLinkGroupRepository.MuxPattern(),
	schemaRoute.VillageBatchShareProject.MuxPattern(),
	schemaRoute.VillageBatchReviewShares.MuxPattern(),
	schemaRoute.VillageReviewShare.MuxPattern(),
	schemaRoute.VillageBatchShareSelection.MuxPattern(),
	schemaRoute.VillageCreateGroupDeprecated.MuxPattern(),
	schemaRoute.VillageUpdateGroupDeprecated.MuxPattern(),
	schemaRoute.VillageCreateGroupInvitationDeprecated.MuxPattern(),
	schemaRoute.VillageUpdateGroupMemberRoleDeprecated.MuxPattern(),
	schemaRoute.VillageLinkGroupRepositoryDeprecated.MuxPattern(),
	schemaRoute.VillageBatchShareProjectDeprecated.MuxPattern(),
	schemaRoute.VillageBatchReviewSharesDeprecated.MuxPattern(),
	schemaRoute.VillageReviewShareDeprecated.MuxPattern(),
	schemaRoute.VillageBatchShareSelectionDeprecated.MuxPattern(),
	schemaRoute.VillageShareTranscriptWithGroups.MuxPattern(),
	schemaRoute.VillageLocateTranscriptEntry.MuxPattern(),
	schemaRoute.VillageUpdateMySettings.MuxPattern(),
	schemaRoute.VillageSetMyNotificationEmail.MuxPattern(),
	schemaRoute.VillageVerifyMyNotificationEmail.MuxPattern(),
	schemaRoute.VillageCreateMyAPIKey.MuxPattern(),
	schemaRoute.VillageCliExchangeCode.MuxPattern(),
	schemaRoute.VillageSetMyDiscoverability.MuxPattern(),
	schemaRoute.VillageSetMyUsername.MuxPattern(),
	schemaRoute.VillageSetMyOrganizationVisibility.MuxPattern(),
	schemaRoute.VillageCreateTranscriptAnnotation.MuxPattern(),
	schemaRoute.VillageCreateTranscriptAttestation.MuxPattern(),
	schemaRoute.VillageSetMyProjectDisplayName.MuxPattern(),
}

func loadContractBodyOperations(t *testing.T) []contractBodyOperationCase {
	t.Helper()
	cases, err := decodeFixtureRows[contractBodyOperationCase](contractBodyOperationsYAML)
	if err != nil {
		t.Fatalf("load the contract body fixture: %v", err)
	}
	present := map[string]bool{}
	for _, c := range cases {
		key := c.Method + " " + c.Path
		if c.AccessFirst != (key == opLocateTranscriptEntry.String()) {
			t.Fatalf("operation %q has incorrect access-first ordering", key)
		}
		if present[key] {
			t.Fatalf("the contract body fixture repeats operation %q", key)
		}
		if len(c.Malformed) == 0 {
			t.Fatalf("operation %q has no malformed body; every enforced operation needs at least one", key)
		}
		if strings.TrimSpace(c.Conforming) == "" {
			t.Fatalf("operation %q has no conforming body", key)
		}
		for _, m := range c.Malformed {
			if strings.TrimSpace(m.Expect) == "" {
				t.Fatalf("operation %q malformed case %q expects nothing; name the violation substring", key, m.Name)
			}
		}
		present[key] = true
	}
	for _, required := range requiredContractBodyOperations {
		if !present[required] {
			t.Fatalf("the contract body fixture omits required operation %q; restore it rather than removing it from the manifest", required)
		}
	}
	return cases
}

func TestContractBody_FixtureMatchesEnforcedOperations(t *testing.T) {
	inFixture := map[string]bool{}
	for _, c := range loadContractBodyOperations(t) {
		inFixture[c.Method+" "+c.Path] = true
	}
	for _, op := range ContractEnforcedOperations() {
		if !inFixture[op.String()] {
			t.Errorf("enforced operation %s has no fixture row", op)
		}
	}
	if got, want := len(ContractEnforcedOperations()), len(inFixture); got != want {
		t.Errorf("enforced operations = %d, fixture rows = %d; the two lists must name the same operations", got, want)
	}
}

func TestContractBody_ValidatorRejectsMalformedAndAcceptsConforming(t *testing.T) {
	v := moduleValidator{}
	for _, c := range loadContractBodyOperations(t) {
		t.Run(c.Name, func(t *testing.T) {
			if err := v.ValidateBody(c.Method, c.Path, []byte(c.Conforming)); err != nil {
				t.Fatalf("conforming body rejected: %v", err)
			}
			for _, m := range c.Malformed {
				err := v.ValidateBody(c.Method, c.Path, []byte(m.Body))
				if err == nil {
					t.Errorf("%s: malformed body accepted", m.Name)
					continue
				}
				if !errors.Is(err, ErrSchemaInvalid) {
					t.Errorf("%s: error is not ErrSchemaInvalid: %v", m.Name, err)
				}
				if !strings.Contains(err.Error(), m.Expect) {
					t.Errorf("%s: violation %q does not contain %q", m.Name, err.Error(), m.Expect)
				}
				for _, forbidden := range []string{"file://", "contract://", "village-api", "/Users/", "\\"} {
					if strings.Contains(err.Error(), forbidden) {
						t.Errorf("%s: violation leaks a location: %q", m.Name, err.Error())
					}
				}
			}
		})
	}
}

func TestContractBody_UndeclaredOperationFailsClosed(t *testing.T) {
	v := moduleValidator{}
	err := v.ValidateBody(http.MethodPost, "/api/v1/groups/{id}/join", []byte(`{}`))
	if !errors.Is(err, ErrContractBodyUndeclared) {
		t.Fatalf("expected ErrContractBodyUndeclared, got %v", err)
	}
	err = v.ValidateBody(http.MethodGet, "/api/v1/groups", []byte(`{}`))
	if !errors.Is(err, ErrContractBodyUndeclared) {
		t.Fatalf("expected ErrContractBodyUndeclared for an operation without a body, got %v", err)
	}
}

func TestContractBody_InvalidJSONIsSchemaInvalid(t *testing.T) {
	v := moduleValidator{}
	err := v.ValidateBody(http.MethodPost, "/api/v1/groups", []byte(`{"name":`))
	if !errors.Is(err, ErrSchemaInvalid) {
		t.Fatalf("expected ErrSchemaInvalid for invalid JSON, got %v", err)
	}
}

//go:embed testdata/contract_body_aliases.yaml
var contractBodyAliasesYAML []byte

type contractBodyAliasCase struct {
	Name   string `yaml:"name"`
	Method string `yaml:"method"`
	Path   string `yaml:"path"`
	Body   string `yaml:"body"`
	Expect string `yaml:"expect"`
}

func loadContractBodyAliases(t *testing.T) []contractBodyAliasCase {
	t.Helper()
	cases, err := decodeFixtureRows[contractBodyAliasCase](contractBodyAliasesYAML)
	if err != nil {
		t.Fatalf("load the contract body alias fixture: %v", err)
	}
	present := map[string]bool{}
	for _, c := range cases {
		key := c.Method + " " + c.Path
		if present[key] {
			t.Fatalf("the contract body alias fixture repeats operation %q", key)
		}
		if strings.TrimSpace(c.Expect) == "" {
			t.Fatalf("alias case %q expects nothing; name the refused alias", c.Name)
		}
		present[key] = true
	}
	for _, required := range requiredContractBodyOperations {
		if !present[required] {
			t.Fatalf("the contract body alias fixture omits required operation %q; every enforced operation needs an alias case", required)
		}
	}
	return cases
}

// TestContractBody_ValidatorRefusesCaseVariantKeys: a key that differs from a
// declared field only in case is refused by the validator itself, so the
// decoded object can never differ from the validated one.
func TestContractBody_ValidatorRefusesCaseVariantKeys(t *testing.T) {
	v := moduleValidator{}
	for _, c := range loadContractBodyAliases(t) {
		t.Run(c.Name, func(t *testing.T) {
			err := v.ValidateBody(c.Method, c.Path, []byte(c.Body))
			if err == nil {
				t.Fatalf("alias body accepted")
			}
			if !errors.Is(err, ErrSchemaInvalid) {
				t.Fatalf("error is not ErrSchemaInvalid: %v", err)
			}
			if !strings.Contains(err.Error(), c.Expect) {
				t.Fatalf("violation %q does not contain %q", err.Error(), c.Expect)
			}
		})
	}
}

// contractBodyTestUser is the signed-in caller every handler-level case uses.
var contractBodyTestUser = uuid.MustParse("7d5c2a10-9b3e-4c8f-a1d2-3e4f5a6b7c8d")

// contractBodyRouter mounts every enforced handler at their production
// patterns under /api/v1 so chi.URLParam works as in production. The lookups
// that gate every request are stubbed to succeed. The tests below assert the
// refusal status and the message: if a refused body were accepted, the request
// would continue into the handler and answer differently. Some post-decode
// lookups are unstubbed and would fail the request too, but that is a
// secondary signal, not the guarantee.
func contractBodyRouter(t *testing.T) http.Handler {
	t.Helper()
	q := &mockQuerier{
		getGroupMember: memberStub("owner"),
		getTranscriptByID: func(ctx context.Context, id pgtype.UUID) (sqlc.Transcript, error) {
			return sqlc.Transcript{ID: id, OwnerID: pgtype.UUID{Bytes: contractBodyTestUser, Valid: true}, LocalID: "local"}, nil
		},
	}
	fake := &fakeGitHub{}
	newFakeGitHub(t, fake)
	h := newRepoHandler(t, q, fake)
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			next.ServeHTTP(w, req.WithContext(withUserID(req.Context(), contractBodyTestUser)))
		})
	})
	r.Route("/api/v1", func(r chi.Router) {
		for _, prefix := range []string{"/groups", "/collectives"} {
			r.Post(prefix, h.CreateGroup)
			r.Patch(prefix+"/{id}", h.UpdateGroup)
			r.Post(prefix+"/{id}/invitations", h.CreateGroupInvitation)
			r.Patch(prefix+"/{id}/members/{userID}/role", h.PromoteMember)
			r.Post(prefix+"/{id}/repositories", h.LinkRepository)
			r.Post(prefix+"/{id}/shares", h.BatchShareProject)
			r.Post(prefix+"/{id}/shares/selection", h.BatchShareSelection)
			r.Patch(prefix+"/{id}/shares", h.BatchReviewShares)
			r.Patch(prefix+"/{id}/shares/{transcriptID}", h.ReviewShare)
		}
		r.Post("/transcripts/{id}/share", h.ShareTranscript)
		r.Post("/transcripts/{id}/segments/locate", h.LocateTranscriptEntry)
		r.Patch("/users/me/settings", h.UpdateUserSettings)
		r.Put("/users/me/email", h.SetMyNotificationEmail)
		r.Post("/users/me/email/verify", h.VerifyMyNotificationEmail)
		r.Post("/auth/api-keys", h.CreateAPIKey)
		r.Post("/auth/cli/exchange", h.CLIExchange)
		r.Patch("/auth/me/settings", h.UpdateMySettings)
		r.Patch("/auth/me/username", h.SetMyUsername)
		r.Patch("/auth/orgs/{orgLogin}/visibility", h.SetOrgVisibility)
		r.Post("/transcripts/{id}/annotations", h.CreateTranscriptAnnotation)
		r.Post("/transcripts/{id}/attestations", h.CreateAttestation)
		r.Patch("/users/me/projects/{projectHash}", h.SetProjectDisplayName)
		r.Post(MountPattern(schemaRoute.VillageStartTranscriptUpload), h.StartTranscriptUpload)
	})
	return r
}

// contractBodyTarget turns a contract path into a concrete request target.
func contractBodyTarget(path string) string {
	replacer := strings.NewReplacer(
		"{id}", testGroupID,
		"{userID}", "5a6b7c8d-9e0f-4a1b-8c2d-3e4f5a6b7c8d",
		"{transcriptID}", "3f0d8b1e-2c4a-4f6e-9a1b-7c2d3e4f5a6b",
		"{orgLogin}", "acme",
		"{projectHash}", strings.Repeat("a", 64),
	)
	return replacer.Replace(path)
}

// The locator is the only contract-body operation that must look up the row
// and check access first: an absent or invisible id must stay a 404 even when
// the body is malformed. Model a readable cached generation or a missing row
// while exercising the same mounted production handler and decoder.
func contractBodyLocatorRouter(t *testing.T, readable bool) (http.Handler, *int) {
	t.Helper()
	calls := 0
	id := uuid.MustParse(testGroupID)
	row := sqlc.Transcript{
		ID:                  pgtype.UUID{Bytes: id, Valid: true},
		OwnerID:             pgtype.UUID{Bytes: contractBodyTestUser, Valid: true},
		ModelProvider:       string(schema.HarnessPi),
		ContentRevision:     1,
		BlobKey:             "transcripts/" + contractBodyTestUser.String() + ".bin",
		WrappedDataKey:      []byte("test-wrapped-key"),
		EncryptionAlgorithm: string(storage.EncryptionAES256GCMRandomNonceV1),
		KeyVersion:          1,
	}
	q := &mockQuerier{getTranscriptByID: func(context.Context, pgtype.UUID) (sqlc.Transcript, error) {
		calls++
		if !readable {
			return sqlc.Transcript{}, pgx.ErrNoRows
		}
		return row, nil
	}}
	h := newTestHandler(q, nil)
	if readable {
		h.contentCache = newTranscriptContentCache(transcriptContentCacheConfig{})
		key := transcriptCacheKeyForRow(row)
		opened := cacheTestOpened(t, key, 512, 0)
		opened.SourceRow = row
		_, err := h.contentCache.Acquire(context.Background(), key, transcriptCacheLoad{Owner: contractBodyTestUser, Weight: 512}, func(context.Context) (*openedTranscript, error) {
			return opened, nil
		})
		if err != nil {
			t.Fatalf("prepare readable transcript: %v", err)
		}
	}
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			next.ServeHTTP(w, req.WithContext(withUserID(req.Context(), contractBodyTestUser)))
		})
	})
	r.Post(opLocateTranscriptEntry.Path, h.LocateTranscriptEntry)
	return r, &calls
}

func TestContractBody_HandlersAnswer400BeforeTouchingTheDatabase(t *testing.T) {
	router := contractBodyRouter(t)
	for _, c := range loadContractBodyOperations(t) {
		for _, m := range c.Malformed {
			t.Run(c.Name+"/"+m.Name, func(t *testing.T) {
				req := httptest.NewRequest(c.Method, contractBodyTarget(c.Path), strings.NewReader(m.Body))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				selected := router
				if c.AccessFirst {
					missing, calls := contractBodyLocatorRouter(t, false)
					absent := httptest.NewRecorder()
					missingRequest := httptest.NewRequest(c.Method, contractBodyTarget(c.Path), strings.NewReader(m.Body))
					missing.ServeHTTP(absent, missingRequest)
					if absent.Code != http.StatusNotFound || *calls != 1 {
						t.Fatalf("missing locator: status = %d, row lookups = %d; want 404 after one lookup", absent.Code, *calls)
					}
					selected, _ = contractBodyLocatorRouter(t, true)
				}
				selected.ServeHTTP(rec, req)
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
				}
				body := rec.Body.String()
				if !strings.Contains(body, "request body failed contract validation: ") {
					t.Fatalf("body lacks the contract prefix: %s", body)
				}
				if !strings.Contains(body, strings.ReplaceAll(m.Expect, `"`, `\"`)) && !strings.Contains(body, m.Expect) {
					t.Fatalf("body %q does not name the violation %q", body, m.Expect)
				}
			})
		}
	}
}

// TestContractBody_HandlersRefuseCaseVariantKeysBeforeDecode drives each alias
// body through the production handler. The 400 and the named alias are the
// assertion; a regression that accepted the alias would let the request
// continue into the handler and fail here with a different status or body.
// This proves the refusal, not lock acquisition: with no pool the lock helper
// calls its callback directly, so no advisory lock is taken in this test.
func TestContractBody_HandlersRefuseCaseVariantKeysBeforeDecode(t *testing.T) {
	router := contractBodyRouter(t)
	for _, c := range loadContractBodyAliases(t) {
		t.Run(c.Name, func(t *testing.T) {
			req := httptest.NewRequest(c.Method, contractBodyTarget(c.Path), strings.NewReader(c.Body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			selected := router
			if c.Method+" "+c.Path == opLocateTranscriptEntry.String() {
				selected, _ = contractBodyLocatorRouter(t, true)
			}
			selected.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
			}
			body := rec.Body.String()
			if !strings.Contains(body, strings.ReplaceAll(c.Expect, `"`, `\"`)) {
				t.Fatalf("body %q does not name the alias %q", body, c.Expect)
			}
		})
	}
}

//go:embed testdata/contract_body_undeclared.yaml
var contractBodyUndeclaredYAML []byte

type contractBodyUndeclaredCase struct {
	Name   string `yaml:"name"`
	Body   string `yaml:"body"`
	Expect string `yaml:"expect"`
}

// requiredContractBodyUndeclaredCases names the pointer cases the fixture must
// keep. It lives here so deleting a row cannot delete the check silently.
var requiredContractBodyUndeclaredCases = []string{
	"a slash in an undeclared key",
	"a tilde in an undeclared key",
	"a slash and a tilde in one undeclared key",
}

func loadContractBodyUndeclared(t *testing.T) []contractBodyUndeclaredCase {
	t.Helper()
	cases, err := decodeFixtureRows[contractBodyUndeclaredCase](contractBodyUndeclaredYAML)
	if err != nil {
		t.Fatalf("load the undeclared-keys fixture: %v", err)
	}
	present := map[string]bool{}
	for _, c := range cases {
		if present[c.Name] {
			t.Fatalf("the undeclared-keys fixture repeats case %q", c.Name)
		}
		if strings.TrimSpace(c.Expect) == "" {
			t.Fatalf("undeclared-keys case %q expects nothing; name the escaped pointer", c.Name)
		}
		present[c.Name] = true
	}
	for _, required := range requiredContractBodyUndeclaredCases {
		if !present[required] {
			t.Fatalf("the undeclared-keys fixture omits required case %q; restore it", required)
		}
	}
	return cases
}

// TestContractBody_UndeclaredKeysAreReportedAsJSONPointers drives the batch
// share handler with unknown keys that carry JSON pointer metacharacters, and
// checks that declaredContractBody escapes them in RFC 6901 JSON-pointer form.
func TestContractBody_UndeclaredKeysAreReportedAsJSONPointers(t *testing.T) {
	router := contractBodyRouter(t)
	for _, c := range loadContractBodyUndeclared(t) {
		t.Run(c.Name, func(t *testing.T) {
			body, err := declaredContractBody(opBatchShareProject, []byte(c.Body))
			if err != nil {
				t.Fatalf("declaredContractBody: %v", err)
			}
			if len(body.Undeclared) != 1 || body.Undeclared[0] != c.Expect {
				t.Fatalf("Undeclared = %v, want [%q]", body.Undeclared, c.Expect)
			}
			req := httptest.NewRequest(http.MethodPost, contractBodyTarget("/api/v1/groups/{id}/shares"), strings.NewReader(c.Body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
			}
			if resp := rec.Body.String(); !strings.Contains(resp, "additionalProperties") {
				t.Fatalf("body %q does not report additionalProperties refusal", resp)
			}
		})
	}
}

// TestContractBody_EveryClosedOperationRefusesUnknownField sends one undeclared
// field to every closed operation in the fixture through the mounted handler
// router and expects 400 naming the field.
func TestContractBody_EveryClosedOperationRefusesUnknownField(t *testing.T) {
	const extraField = "undeclared_extra_field"
	router := contractBodyRouter(t)
	for _, c := range loadContractBodyOperations(t) {
		t.Run(c.Name, func(t *testing.T) {
			var payload map[string]any
			if err := json.Unmarshal([]byte(c.Conforming), &payload); err != nil {
				t.Fatalf("unmarshal conforming body: %v", err)
			}
			payload[extraField] = "unexpected"
			raw, err := json.Marshal(payload)
			if err != nil {
				t.Fatalf("marshal payload: %v", err)
			}
			req := httptest.NewRequest(c.Method, contractBodyTarget(c.Path), strings.NewReader(string(raw)))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			selected := router
			if c.AccessFirst {
				selected, _ = contractBodyLocatorRouter(t, true)
			}
			selected.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), extraField) {
				t.Fatalf("body %q does not name undeclared field %q", rec.Body.String(), extraField)
			}
		})
	}
}

func TestContractBody_TrailingBytesAnswer400(t *testing.T) {
	router := contractBodyRouter(t)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/groups", strings.NewReader(`{"name":"x"} trailing`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Invalid request body") {
		t.Fatalf("status = %d body = %s; want 400 Invalid request body", rec.Code, rec.Body.String())
	}
}

// TestContractBody_UndeclaredOperationAnswers500 mounts a handler that names
// an operation the served contract gives no body, the wiring mistake the 500
// exists for, and proves the answer through the HTTP boundary.
func TestContractBody_UndeclaredOperationAnswers500(t *testing.T) {
	h := newTestHandler(&mockQuerier{}, nil)
	r := chi.NewRouter()
	r.Post("/api/v1/groups/{id}/join", func(w http.ResponseWriter, req *http.Request) {
		var body struct{}
		if !h.decodeContractBody(w, req, ContractOperation{Method: "POST", Path: "/api/v1/groups/{id}/join"}, &body) {
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/groups/"+testGroupID+"/join", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "contract wiring error") {
		t.Fatalf("status = %d body = %s; want 500 contract wiring error", rec.Code, rec.Body.String())
	}
}

func TestContractBody_HandlersKeepInvalidJSONWording(t *testing.T) {
	router := contractBodyRouter(t)
	for _, c := range loadContractBodyOperations(t) {
		t.Run(c.Name, func(t *testing.T) {
			req := httptest.NewRequest(c.Method, contractBodyTarget(c.Path), strings.NewReader(`{"name":`))
			rec := httptest.NewRecorder()
			selected := router
			if c.AccessFirst {
				selected, _ = contractBodyLocatorRouter(t, true)
			}
			selected.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Invalid request body") {
				t.Fatalf("status = %d body = %s; want 400 Invalid request body", rec.Code, rec.Body.String())
			}
			if c.AccessFirst && (rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Vary") != "Authorization, Cookie") {
				t.Fatalf("locator refusal headers = %v; want no-store and Vary: Authorization, Cookie", rec.Header())
			}
		})
	}
}

func TestContractBody_OversizedBodyAnswers413(t *testing.T) {
	router := contractBodyRouter(t)
	huge := `{"name":"` + strings.Repeat("x", maxContractBodyBytes) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/groups", strings.NewReader(huge))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body: %s)", rec.Code, rec.Body.String())
	}
}

// brokenValidator stands in for a validator whose served contract failed to
// compile: every call reports the compile error rather than a body verdict.
type brokenValidator struct{ err error }

type observedContractValidator struct {
	PayloadValidator
	operation *ContractOperation
}

func (v observedContractValidator) ValidateBody(method, path string, body []byte) error {
	*v.operation = ContractOperation{Method: method, Path: path}
	return v.PayloadValidator.ValidateBody(method, path, body)
}

// Both resources currently declare equal bodies. Observe the real validation
// boundary so a regression that silently enforces only the deprecated operation
// still fails even before those body schemas diverge in a later contract.
func TestContractBodyCanonicalRequestUsesOwnDeclaredOperation(t *testing.T) {
	original := payloadValidator
	t.Cleanup(func() { payloadValidator = original })
	var observed ContractOperation
	payloadValidator = func() PayloadValidator {
		return observedContractValidator{PayloadValidator: moduleValidator{}, operation: &observed}
	}
	h := &Handler{}
	for _, c := range loadContractBodyOperations(t) {
		if !strings.HasPrefix(c.Path, "/api/v1/collectives") {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			req := httptest.NewRequest(c.Method, contractBodyTarget(c.Path), strings.NewReader(c.Conforming))
			rec := httptest.NewRecorder()
			legacy := ContractOperation{Method: c.Method, Path: strings.Replace(c.Path, "/api/v1/collectives", "/api/v1/groups", 1)}
			if _, ok := h.readContractBody(rec, req, legacy); !ok {
				t.Fatalf("canonical body rejected: %s", rec.Body.String())
			}
			if observed.Method != c.Method || observed.Path != c.Path {
				t.Fatalf("canonical request enforced %s instead of %s %s", observed, c.Method, c.Path)
			}
		})
	}
}

func (b brokenValidator) ValidatePublish([]byte) error              { return b.err }
func (b brokenValidator) ValidateAnnotation([]byte) error           { return b.err }
func (b brokenValidator) ValidateBody(string, string, []byte) error { return b.err }

func TestContractBody_ValidatorFailureFailsClosedWithoutInternalText(t *testing.T) {
	orig := payloadValidator
	internal := errors.New("compile the POST /api/v1/groups request body schema: contract://village-api/openapi.json#/paths: boom")
	payloadValidator = func() PayloadValidator { return brokenValidator{err: internal} }
	t.Cleanup(func() { payloadValidator = orig })
	router := contractBodyRouter(t)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/groups", strings.NewReader(`{"name":"x"}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body: %s)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "contract://") || strings.Contains(rec.Body.String(), "boom") {
		t.Fatalf("body leaks internal text: %s", rec.Body.String())
	}
}

func TestContractBody_NilValidatorFailsClosed(t *testing.T) {
	orig := payloadValidator
	payloadValidator = func() PayloadValidator { return nil }
	t.Cleanup(func() { payloadValidator = orig })
	router := contractBodyRouter(t)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/groups", strings.NewReader(`{"name":"x"}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body: %s)", rec.Code, rec.Body.String())
	}
}

// TestCreateGroupAcceptsANullOrganization drives the production create handler
// with the null organization the contract now allows on create, as on update:
// the served document must accept the body and the handler must create a
// collective linked to no organization.
func TestCreateGroupAcceptsANullOrganization(t *testing.T) {
	var created sqlc.CreateGroupParams
	q := &mockQuerier{
		createGroup: func(_ context.Context, arg sqlc.CreateGroupParams) (sqlc.Group, error) {
			created = arg
			return sqlc.Group{ID: pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, Name: arg.Name}, nil
		},
		addGroupCreator: func(context.Context, sqlc.AddGroupCreatorParams) error { return nil },
	}
	h := newTestHandler(q, nil)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/groups", strings.NewReader(`{"name":"Night Shift","linked_github_org":null}`))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(withUserID(req.Context(), contractBodyTestUser))
	rec := httptest.NewRecorder()
	h.CreateGroup(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create with a null organization = %d (%s), want 201", rec.Code, rec.Body.String())
	}
	if created.Name != "Night Shift" || created.LinkedGithubOrg.Valid {
		t.Fatalf("created %+v, want the named collective linked to no organization", created)
	}
}

//go:embed testdata/contract_path_items.yaml
var contractPathItemsYAML []byte

type contractPathItemCase struct {
	Name     string `yaml:"name"`
	Document string `yaml:"document"`
	Method   string `yaml:"method"`
	Path     string `yaml:"path"`
	Valid    string `yaml:"valid"`
	Invalid  string `yaml:"invalid"`
}

func TestContractBody_PathItemMetadata(t *testing.T) {
	cases, err := decodeFixtureRows[contractPathItemCase](contractPathItemsYAML)
	if err != nil {
		t.Fatal(err)
	}
	required := map[string]bool{"path metadata does not hide operation schemas": false}
	for _, c := range cases {
		if _, ok := required[c.Name]; !ok || required[c.Name] {
			t.Fatalf("unexpected or repeated case %q", c.Name)
		}
		required[c.Name] = true
		t.Run(c.Name, func(t *testing.T) {
			result := parseContractBodySchemas([]byte(c.Document))
			if result.err != nil {
				t.Fatalf("parse contract path item: %v", result.err)
			}
			compiled := result.byOperation[contractOperationKey(c.Method, c.Path)]
			if compiled == nil {
				t.Fatal("operation schema was not compiled")
			}
			valid, err := parseContractJSON([]byte(c.Valid))
			if err != nil {
				t.Fatal(err)
			}
			if err := compiled.Validate(valid); err != nil {
				t.Fatalf("valid body rejected: %v", err)
			}
			invalid, err := parseContractJSON([]byte(c.Invalid))
			if err != nil {
				t.Fatal(err)
			}
			if err := compiled.Validate(invalid); err == nil {
				t.Fatal("invalid body accepted")
			}
		})
	}
	for name, present := range required {
		if !present {
			t.Fatalf("missing case %q", name)
		}
	}
}

func TestContractBody_RealValidatorToleratesPathItemMetadata(t *testing.T) {
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(schema.VillageAPISpecJSON(), &doc); err != nil {
		t.Fatalf("parse served contract: %v", err)
	}
	healthPath := schemaRoute.VillageGetHealth.Pattern()
	if len(doc.Paths[healthPath]["servers"]) == 0 {
		t.Fatalf("served contract %s path item lacks non-method servers metadata", healthPath)
	}
	v := moduleValidator{}
	settingsPath := schemaRoute.VillageUpdateMySettings.Pattern()
	if err := v.ValidateBody(http.MethodPatch, settingsPath, []byte(`{"preview_before_attach":true}`)); err != nil {
		t.Fatalf("valid body rejected: %v", err)
	}
	if err := v.ValidateBody(http.MethodPatch, settingsPath, []byte(`{"preview_before_attach":"yes"}`)); !errors.Is(err, ErrSchemaInvalid) {
		t.Fatalf("invalid body error = %v, want ErrSchemaInvalid", err)
	}
}

// An operation whose body the served document leaves optional accepts an
// absent body as an empty object; an operation whose body is required still
// refuses it.
func TestContractBody_AbsentBodyFollowsTheContractsRequiredFlag(t *testing.T) {
	h := &Handler{}

	t.Run("optional-body-reads-an-empty-object", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(opCreateAPIKey.Method, opCreateAPIKey.Path, http.NoBody)
		body, ok := h.readContractBody(rec, req, opCreateAPIKey)
		if !ok {
			t.Fatalf("absent optional body refused: %d %s", rec.Code, rec.Body.String())
		}
		if string(body.Declared) != "{}" {
			t.Fatalf("declared body = %q, want {}", body.Declared)
		}
	})

	t.Run("required-body-is-still-refused", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(opSetMyUsername.Method, opSetMyUsername.Path, http.NoBody)
		if _, ok := h.readContractBody(rec, req, opSetMyUsername); ok {
			t.Fatal("absent required body was accepted")
		}
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Invalid request body") {
			t.Fatalf("absent required body = %d %s, want 400 Invalid request body", rec.Code, rec.Body.String())
		}
	})

	t.Run("create-api-key-empty-body-answers-201", func(t *testing.T) {
		q := &mockQuerier{
			createAPIKey: func(_ context.Context, arg sqlc.CreateAPIKeyParams) (sqlc.ApiKey, error) {
				if arg.Label.Valid && arg.Label.String != "" {
					t.Fatalf("unexpected label %q for empty body", arg.Label.String)
				}
				key := validAPIKey(contractBodyTestUser)
				key.CreatedAt = pgtype.Timestamptz{Valid: true}
				return key, nil
			},
		}
		handler := newTestHandler(q, nil)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(opCreateAPIKey.Method, opCreateAPIKey.Path, http.NoBody)
		req = req.WithContext(withUserID(req.Context(), contractBodyTestUser))
		handler.CreateAPIKey(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("CreateAPIKey with empty body = %d (%s), want 201", rec.Code, rec.Body.String())
		}
		var created schema.VillageCreatedAPIKey
		if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
			t.Fatalf("decode created API key: %v", err)
		}
		if created.Key == "" || created.Prefix == "" {
			t.Fatalf("created API key missing key or prefix: %+v", created)
		}
	})
}

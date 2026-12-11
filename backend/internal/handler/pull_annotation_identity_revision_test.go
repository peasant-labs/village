package handler

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"gopkg.in/yaml.v3"

	"github.com/peasant-labs/schema/route"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

//go:embed testdata/pull-annotation-identity-revision.yaml
var pullAnnotationIdentityRevisionYAML []byte

type pullAnnotationIdentityRevisionCase struct {
	Name     string `yaml:"name"`
	Surface  string `yaml:"surface"`
	Contract string `yaml:"contract"`
	Revision int64  `yaml:"revision"`
	Present  bool   `yaml:"present"`
}

var requiredPullAnnotationIdentityRevisionCases = []string{
	"list_current_envelope_serves_revision",
	"list_current_envelope_serves_zero_revision",
	"single_current_envelope_serves_nonzero_revision",
	"list_legacy_envelope_omits_revision",
	"single_current_envelope_serves_zero_revision",
	"single_legacy_envelope_omits_revision",
}

func loadPullAnnotationIdentityRevisionCases(t *testing.T) []pullAnnotationIdentityRevisionCase {
	t.Helper()
	var fixture struct {
		Cases []pullAnnotationIdentityRevisionCase `yaml:"cases"`
	}
	decoder := yaml.NewDecoder(bytes.NewReader(pullAnnotationIdentityRevisionYAML))
	decoder.KnownFields(true)
	if err := decoder.Decode(&fixture); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range fixture.Cases {
		if c.Name == "" || seen[c.Name] {
			t.Fatalf("invalid or repeated pull annotation identity case %q", c.Name)
		}
		seen[c.Name] = true
		if c.Surface != "list" && c.Surface != "single" {
			t.Fatalf("case %q has surface %q, want list or single", c.Name, c.Surface)
		}
	}
	for _, name := range requiredPullAnnotationIdentityRevisionCases {
		if !seen[name] {
			t.Fatalf("pull annotation identity case %q is missing", name)
		}
	}
	return fixture.Cases
}

// TestPullAnnotationIdentityRevisionServesAndLegacyOmits drives the real
// pull handlers (mocked querier only) and asserts the current envelope
// serves annotationIdentityRevision - including a legitimate zero, which a
// non-pointer field would silently drop - while the legacy envelope omits
// the key entirely.
func TestPullAnnotationIdentityRevisionServesAndLegacyOmits(t *testing.T) {
	owner := uuid.New()
	tid := uuid.New()
	for _, tc := range loadPullAnnotationIdentityRevisionCases(t) {
		t.Run(tc.Name, func(t *testing.T) {
			q := &mockQuerier{
				listPullableTranscripts: func(_ context.Context, _ sqlc.ListPullableTranscriptsParams) ([]sqlc.ListPullableTranscriptsRow, error) {
					return []sqlc.ListPullableTranscriptsRow{{
						ID: pgUUIDFrom(tid), OwnerID: pgUUIDFrom(owner), Visibility: "private",
						AnnotationIdentityRevision: tc.Revision,
					}}, nil
				},
				countPullableTranscripts: func(_ context.Context, _ pgtype.UUID) (int64, error) {
					return 1, nil
				},
				getTranscriptByID: func(_ context.Context, _ pgtype.UUID) (sqlc.Transcript, error) {
					return sqlc.Transcript{
						ID: pgUUIDFrom(tid), OwnerID: pgUUIDFrom(owner), Visibility: "private",
						AnnotationIdentityRevision: tc.Revision,
					}, nil
				},
				countTranscriptAnnotations: func(_ context.Context, _ pgtype.UUID) (int64, error) {
					return 0, nil
				},
			}
			h := newTestHandler(q, nil)

			var r *http.Request
			if tc.Surface == "list" {
				r = httptest.NewRequest(http.MethodGet, route.VillageListPullableTranscripts.Pattern(), nil)
			} else {
				path, err := route.VillageGetPullTranscriptPath(tid.String())
				if err != nil {
					t.Fatal(err)
				}
				r = httptest.NewRequest(http.MethodGet, path, nil)
				r = withChiURLParam(r, "id", tid.String())
			}
			if tc.Contract != "" {
				r.Header.Set("Peasant-Pull-Contract", tc.Contract)
			}
			r = r.WithContext(withUserID(r.Context(), owner))
			w := httptest.NewRecorder()
			if tc.Surface == "list" {
				h.ListPullableTranscripts(w, r)
			} else {
				h.GetPullTranscript(w, r)
			}
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
			}
			body := w.Body.String()
			wantKey := fmt.Sprintf(`"annotationIdentityRevision":%d`, tc.Revision)
			if tc.Present {
				if !strings.Contains(body, wantKey) {
					t.Fatalf("body does not carry %s: %s", wantKey, body)
				}
			} else if strings.Contains(body, "annotationIdentityRevision") {
				t.Fatalf("body carries annotationIdentityRevision the legacy envelope must omit: %s", body)
			}
		})
	}
}

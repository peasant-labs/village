package handler

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/peasant-labs/schema"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

//go:embed testdata/retained_unknown_size_limit.yaml
var retainedSizeLimitYAML []byte

type retainedSizeLimitPlace string

// retainedPlaceText quotes the member inside a turn's text instead of adding it.
const retainedPlaceText retainedSizeLimitPlace = "text"

var retainedSizeLimitPlaces = []retainedSizeLimitPlace{"envelope", "detail", "turn", "tool_call", "earlier_turn", "other_object", retainedPlaceText}

type retainedSizeLimitCase struct {
	Name    string                 `yaml:"name"`
	Partial bool                   `yaml:"partial"`
	Place   retainedSizeLimitPlace `yaml:"place"`
	Member  string                 `yaml:"member"`
	Bytes   int                    `yaml:"bytes"`
	Limit   int                    `yaml:"limit"`
	Publish bool                   `yaml:"publish"`
	// Message and MessageInParts are the whole publish answer of a refused case.
	Message        string `yaml:"message"`
	MessageInParts string `yaml:"message_in_parts"`
	content        string
}

func decodeRetainedSizeLimitCases(raw []byte) ([]retainedSizeLimitCase, error) {
	fixture, err := decodeFixtureDocument[struct {
		RequiredNames []string                `yaml:"required_names"`
		Content       string                  `yaml:"content"`
		Cases         []retainedSizeLimitCase `yaml:"cases"`
	}](raw)
	if err != nil {
		return nil, fmt.Errorf("decode the retained size limit fixture: %w", err)
	}
	if len(fixture.RequiredNames) == 0 {
		return nil, errors.New("retained size limit fixture has no required-name manifest")
	}
	for _, marker := range append([]retainedSizeLimitPlace{"partial", "padding"}, retainedSizeLimitPlaces...) {
		if strings.Count(fixture.Content, "@"+string(marker)+"@") != 1 {
			return nil, fmt.Errorf("retained size limit content must hold the marker %q once", marker)
		}
	}
	seen := map[string]bool{}
	for i := range fixture.Cases {
		c := &fixture.Cases[i]
		if seen[c.Name] || !slices.Contains(fixture.RequiredNames, c.Name) {
			return nil, fmt.Errorf("retained size limit case %q is repeated or missing from required_names", c.Name)
		}
		seen[c.Name] = true
		if (c.Place == "") != (c.Member == "") || c.Place != "" && !slices.Contains(retainedSizeLimitPlaces, c.Place) {
			return nil, fmt.Errorf("retained size limit case %q needs both a known place and a member, or neither", c.Name)
		}
		if c.Bytes <= 0 || c.Limit != 0 && c.Bytes <= c.Limit {
			return nil, fmt.Errorf("retained size limit case %q has byte counts that cannot show its limit", c.Name)
		}
		if refused := c.Publish && c.Limit != 0; (c.Message != "") != refused || (c.MessageInParts != "") != refused {
			return nil, fmt.Errorf("retained size limit case %q must state both publish answers exactly when its publish is refused", c.Name)
		}
		c.content = fixture.Content
	}
	for _, name := range fixture.RequiredNames {
		if !seen[name] {
			return nil, fmt.Errorf("required retained size limit case %q is missing", name)
		}
	}
	return fixture.Cases, nil
}

func loadRetainedSizeLimitCases(t *testing.T) []retainedSizeLimitCase {
	t.Helper()
	cases, err := decodeRetainedSizeLimitCases(retainedSizeLimitYAML)
	if err != nil {
		t.Fatal(err)
	}
	return cases
}

// build returns the case's envelope at exactly its byte count.
func (c retainedSizeLimitCase) build(t *testing.T) []byte {
	t.Helper()
	partial := ""
	if c.Partial {
		partial = `,"diagnostics":{"partial":true}`
	}
	replacements := []string{"@partial@", partial}
	for _, place := range retainedSizeLimitPlaces {
		value := ""
		switch {
		case place != c.Place:
		case place == retainedPlaceText:
			quoted, err := json.Marshal(c.Member)
			if err != nil {
				t.Fatal(err)
			}
			value = string(quoted[1 : len(quoted)-1])
		default:
			value = "," + c.Member
		}
		replacements = append(replacements, "@"+string(place)+"@", value)
	}
	content := strings.NewReplacer(replacements...).Replace(c.content)
	padding := c.Bytes - len(content) + len("@padding@")
	if padding < 0 {
		t.Fatalf("case %q is longer than its %d bytes before padding", c.Name, c.Bytes)
	}
	built := []byte(strings.Replace(content, "@padding@", strings.Repeat("x", padding), 1))
	if len(built) != c.Bytes {
		t.Fatalf("case %q built %d bytes, want %d", c.Name, len(built), c.Bytes)
	}
	return built
}

func (c retainedSizeLimitCase) refusal() string {
	return fmt.Sprintf("document exceeds %d bytes", c.Limit)
}

// TestRetainedUnknownSizeLimitFollowsTheParts checks the publish boundary and
// the stored-read boundary on the same bytes, so what one side accepts the
// other serves.
func TestRetainedUnknownSizeLimitFollowsTheParts(t *testing.T) {
	for _, c := range loadRetainedSizeLimitCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			content := c.build(t)
			if streamed, err := streamCarriesRetainedUnknown(bytes.NewReader(content)); err != nil || streamed != carriesRetainedUnknown(content) {
				t.Fatalf("the streamed scan answers %t (%v), the scan of the whole document %t", streamed, err, !streamed)
			}
			for name, mode := range map[string]contentBoundaryMode{"publish": contentPublication, "stored read": contentStoredRead} {
				boundary, err := validateContentBoundary(content, "claude-code", mode)
				if c.Limit != 0 {
					if err == nil || !strings.Contains(err.Error(), c.refusal()) {
						t.Fatalf("%s error = %v, want %q", name, err, c.refusal())
					}
					continue
				}
				if err != nil || boundary.canonical == nil {
					t.Fatalf("%s refused content within its limit: %v", name, err)
				}
			}
		})
	}
}

// TestRetainedUnknownSizeLimitOnPublish drives the cases marked publish through
// the real publish handler. Only those: the whole-upload secret scan makes each
// one several seconds long under the race detector.
func TestRetainedUnknownSizeLimitOnPublish(t *testing.T) {
	var accepted, refused bool
	for _, c := range loadRetainedSizeLimitCases(t) {
		if !c.Publish {
			continue
		}
		accepted, refused = accepted || c.Limit == 0, refused || c.Limit != 0
		t.Run(c.Name, func(t *testing.T) {
			content := c.build(t)
			owner := pgtype.UUID{Bytes: uuid.MustParse("00000000-0000-4000-8000-000000000165"), Valid: true}
			writes := 0
			h := newTestHandler(retainedSizeLimitQuerier(owner, &writes), &mockTranscriptBlobStore{})
			w := publishPiParts(t, h, &AuthUser{ID: uuid.UUID(owner.Bytes), Username: "fixture-owner"}, c.metadata(t, content), content)
			if c.Limit != 0 {
				requirePublishRefusal(t, w, c.Message)
				inParts := httptest.NewRecorder()
				r := httptest.NewRequest(http.MethodPost, "/", nil)
				r = r.WithContext(context.WithValue(r.Context(), UserContextKey, &AuthUser{ID: uuid.UUID(owner.Bytes), Username: "fixture-owner"}))
				h.publishDocuments(inParts, r, c.metadata(t, content), func() (sentTranscript, error) {
					return sentTranscript{content: content, size: int64(len(content))}, nil
				}, func(context.Context, Querier) error {
					t.Error("a refused publish ended its upload")
					return nil
				})
				requirePublishRefusal(t, inParts, c.MessageInParts)
				if writes != 0 {
					t.Fatalf("a refused publish wrote %d rows", writes)
				}
				return
			}
			if w.Code != http.StatusCreated || writes != 1 {
				t.Fatalf("publish = %d with %d rows written, want 201 and one row; body = %q", w.Code, writes, w.Body.String())
			}
			prepared, err := contentResponseBody(context.Background(), content)
			if err != nil || !bytes.Equal(prepared.body, content) {
				t.Fatalf("content too large for a canonical rewrite was not served as it was published: %v", err)
			}
		})
	}
	if !accepted || !refused {
		t.Fatal("the fixture must publish one accepted and one refused case")
	}
}

// requirePublishRefusal checks the whole answer: the status, the one error
// member and its text.
func requirePublishRefusal(t *testing.T, w *httptest.ResponseRecorder, message string) {
	t.Helper()
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("publish answer is not an object of strings: %v; body = %q", err, w.Body.String())
	}
	if want := map[string]string{"error": message}; w.Code != http.StatusConflict || !maps.Equal(body, want) {
		t.Fatalf("publish = %d %v, want 409 %v", w.Code, body, want)
	}
}

// metadata returns publish metadata that agrees with the case's content.
func (c retainedSizeLimitCase) metadata(t *testing.T, content []byte) []byte {
	t.Helper()
	var req schema.AuthoritativePublishRequest
	if err := json.Unmarshal(retainedUnknownMetadata(t, content), &req); err != nil {
		t.Fatal(err)
	}
	req.Diagnostics.Partial = &c.Partial
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func retainedSizeLimitQuerier(owner pgtype.UUID, writes *int) *mockQuerier {
	id := pgtype.UUID{Bytes: uuid.MustParse("00000000-0000-4000-8000-000000000166"), Valid: true}
	now := pgtype.Timestamptz{Time: time.Unix(1700000000, 0), Valid: true}
	return &mockQuerier{
		getTranscriptIDByOwnerAndLocalID: func(context.Context, sqlc.GetTranscriptIDByOwnerAndLocalIDParams) (pgtype.UUID, error) {
			return pgtype.UUID{}, pgx.ErrNoRows
		},
		listTranscriptAssociationsByOwnerAndIDs: func(context.Context, sqlc.ListTranscriptAssociationsByOwnerAndIDsParams) ([]sqlc.TranscriptAssociation, error) {
			return nil, nil
		},
		createTranscript: func(_ context.Context, arg sqlc.CreateTranscriptParams) (sqlc.Transcript, error) {
			*writes++
			return sqlc.Transcript{ID: id, OwnerID: owner, LocalID: arg.LocalID, Title: arg.Title, Visibility: "private", ModelProvider: arg.ModelProvider, BlobKey: arg.BlobKey, BlobSizeBytes: arg.BlobSizeBytes, SchemaVersion: arg.SchemaVersion, PublishedAt: now, UpdatedAt: now, LicenseID: arg.LicenseID}, nil
		},
		insertTranscriptAssociations: func(context.Context, sqlc.InsertTranscriptAssociationsParams) error { return nil },
		setTranscriptContentHash:     func(context.Context, sqlc.SetTranscriptContentHashParams) error { return nil },
		setAcceptedRequestOperationFingerprint: func(context.Context, sqlc.SetAcceptedRequestOperationFingerprintParams) error {
			return nil
		},
		deleteTranscriptCommits: func(context.Context, pgtype.UUID) error { return nil },
		listTranscriptAssociationsByTranscript: func(context.Context, pgtype.UUID) ([]sqlc.TranscriptAssociation, error) {
			return nil, nil
		},
	}
}

func TestRetainedUnknownSizeLimitInventory(t *testing.T) {
	for _, c := range loadRetainedSizeLimitCases(t) {
		removed := bytes.Replace(retainedSizeLimitYAML, []byte("  - name: "+c.Name+"\n"), []byte("  - name: removed_case\n"), 1)
		if _, err := decodeRetainedSizeLimitCases(removed); err == nil {
			t.Fatalf("a fixture without %s was accepted", c.Name)
		}
	}
}

package handler

import (
	"context"
	_ "embed"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	schemaRoute "github.com/peasant-labs/schema/route"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

//go:embed testdata/empty_lists.yaml
var emptyListsYAML []byte

type emptyListCase struct {
	Name string `yaml:"name"`
	Auth bool   `yaml:"auth"`
}

var requiredEmptyListCases = map[string]bool{
	"ListTags":          true,
	"PopularTags":       true,
	"ListPublicGroups":  true,
	"ListVisibleGroups": true,
}

func loadEmptyListCases(t *testing.T) []emptyListCase {
	t.Helper()
	cases, err := decodeFixtureRows[emptyListCase](emptyListsYAML)
	if err != nil {
		t.Fatalf("load empty list fixture: %v", err)
	}
	present := map[string]bool{}
	for _, c := range cases {
		if c.Name == "" || present[c.Name] {
			t.Fatalf("empty or duplicate empty-list case %q", c.Name)
		}
		present[c.Name] = true
	}
	if !reflect.DeepEqual(present, requiredEmptyListCases) {
		t.Fatalf("empty-list cases = %v, want %v", present, requiredEmptyListCases)
	}
	return cases
}

func TestBareListHandlersNeverEmitNull(t *testing.T) {
	userID := uuid.MustParse("7d5c2a10-9b3e-4c8f-a1d2-3e4f5a6b7c8d")
	q := &mockQuerier{
		listTags: func(context.Context) ([]sqlc.ListTagsRow, error) {
			return nil, nil
		},
		listPopularTags: func(context.Context, int32) ([]sqlc.ListPopularTagsRow, error) {
			return nil, nil
		},
		listAllGroups: func(context.Context) ([]sqlc.ListAllGroupsRow, error) {
			return nil, nil
		},
		listVisibleGroups: func(context.Context, pgtype.UUID) ([]sqlc.ListVisibleGroupsRow, error) {
			return nil, nil
		},
	}
	h := newTestHandler(q, nil)

	targets := map[string]struct {
		handler http.HandlerFunc
		path    string
	}{
		"ListTags":          {handler: h.ListTags, path: schemaRoute.VillageListTags.Pattern()},
		"PopularTags":       {handler: h.PopularTags, path: schemaRoute.VillageListPopularTags.Pattern()},
		"ListPublicGroups":  {handler: h.ListPublicGroups, path: schemaRoute.VillageListPublicGroups.Pattern()},
		"ListVisibleGroups": {handler: h.ListVisibleGroups, path: schemaRoute.VillageListVisibleGroups.Pattern()},
	}

	for _, c := range loadEmptyListCases(t) {
		target, ok := targets[c.Name]
		if !ok {
			t.Fatalf("no handler mapping for empty-list case %q", c.Name)
		}
		t.Run(c.Name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, target.path, nil)
			if c.Auth {
				req = req.WithContext(withUserID(req.Context(), userID))
			}
			rec := httptest.NewRecorder()
			target.handler(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
			}
			if got := rec.Body.String(); got != "[]\n" {
				t.Fatalf("body = %q, want %q", got, "[]\n")
			}
		})
	}
}

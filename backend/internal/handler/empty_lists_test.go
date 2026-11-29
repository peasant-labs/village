package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	schemaRoute "github.com/peasant-labs/schema/route"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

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

	cases := []struct {
		name    string
		handler http.HandlerFunc
		path    string
		auth    bool
	}{
		{name: "ListTags", handler: h.ListTags, path: schemaRoute.VillageListTags.Pattern()},
		{name: "PopularTags", handler: h.PopularTags, path: schemaRoute.VillageListPopularTags.Pattern()},
		{name: "ListPublicGroups", handler: h.ListPublicGroups, path: schemaRoute.VillageListPublicGroups.Pattern()},
		{name: "ListVisibleGroups", handler: h.ListVisibleGroups, path: schemaRoute.VillageListVisibleGroups.Pattern(), auth: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, c.path, nil)
			if c.auth {
				req = req.WithContext(withUserID(req.Context(), userID))
			}
			rec := httptest.NewRecorder()
			c.handler(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
			}
			if got := rec.Body.String(); got != "[]\n" {
				t.Fatalf("body = %q, want %q", got, "[]\n")
			}
		})
	}
}

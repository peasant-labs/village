package handler

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	schemaRoute "github.com/peasant-labs/schema/route"
	"github.com/peasant-labs/village/backend/internal/auth"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

func TestDeprecatedDiscoverabilityRoute_HeadersAndAuditLog(t *testing.T) {
	userID := uuid.MustParse("7d5c2a10-9b3e-4c8f-a1d2-3e4f5a6b7c8d")
	const secret = "test-jwt-secret-unused-in-these-tests"
	token, err := auth.CreateToken(secret, userID, "secret-handle")
	if err != nil {
		t.Fatal(err)
	}

	var logBuf bytes.Buffer
	origLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(origLogger) })

	cases := []struct {
		name       string
		authHeader string
		body       string
		getUserErr error
		updateErr  error
		wantStatus int
	}{
		{
			name:       "401 anonymous",
			body:       `{"is_discoverable":false}`,
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "503 session unconfirmed",
			authHeader: "Bearer " + token,
			body:       `{"is_discoverable":false}`,
			getUserErr: errors.New("db down"),
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name:       "400 null is_discoverable",
			authHeader: "Bearer " + token,
			body:       `{"is_discoverable":null}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "500 update failure",
			authHeader: "Bearer " + token,
			body:       `{"is_discoverable":false}`,
			updateErr:  errors.New("write failed"),
			wantStatus: http.StatusInternalServerError,
		},
		{
			name:       "200 success",
			authHeader: "Bearer " + token,
			body:       `{"is_discoverable":false}`,
			wantStatus: http.StatusOK,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			logBuf.Reset()
			q := &mockQuerier{
				getUserByID: func(_ context.Context, id pgtype.UUID) (sqlc.User, error) {
					if c.getUserErr != nil {
						return sqlc.User{}, c.getUserErr
					}
					return sqlc.User{ID: id, GithubUsername: "secret-handle", IsDiscoverable: true}, nil
				},
				updateUserDiscoverable: func(_ context.Context, arg sqlc.UpdateUserDiscoverableParams) (sqlc.User, error) {
					if c.updateErr != nil {
						return sqlc.User{}, c.updateErr
					}
					now := time.Now().UTC()
					return sqlc.User{
						ID:                     arg.ID,
						GithubID:               123,
						GithubUsername:         "secret-handle",
						Provider:               "github",
						ProviderUserID:         "123",
						IsDiscoverable:         arg.IsDiscoverable,
						AutoAttachPullRequests: true,
						CreatedAt:              pgtype.Timestamptz{Time: now, Valid: true},
						UpdatedAt:              pgtype.Timestamptz{Time: now, Valid: true},
					}, nil
				},
			}
			h := newTestHandler(q, nil)
			r := chi.NewRouter()
			r.With(h.DeprecateDiscoverabilityRoute, h.AuthRequired).Patch(schemaRoute.VillageSetMyDiscoverability.Pattern(), h.UpdateMySettings)

			req := httptest.NewRequest(http.MethodPatch, schemaRoute.VillageSetMyDiscoverability.Pattern(), strings.NewReader(c.body))
			req.Header.Set("Content-Type", "application/json")
			if c.authHeader != "" {
				req.Header.Set("Authorization", c.authHeader)
			}
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != c.wantStatus {
				t.Fatalf("status = %d (%s), want %d", rec.Code, rec.Body.String(), c.wantStatus)
			}
			if got := rec.Header().Get("Deprecation"); got != "@1796083200" {
				t.Errorf("Deprecation = %q, want @1796083200", got)
			}
			if got := rec.Header().Get("Sunset"); got != "Thu, 31 Dec 2026 00:00:00 GMT" {
				t.Errorf("Sunset = %q, want Thu, 31 Dec 2026 00:00:00 GMT", got)
			}

			logged := logBuf.String()
			if count := strings.Count(logged, "deprecated endpoint called"); count != 1 {
				t.Fatalf("expected 1 deprecated endpoint log line, got %d in %q", count, logged)
			}
			for _, want := range []string{"route=/api/v1/auth/me/settings", "operation_id=setMyDiscoverability"} {
				if !strings.Contains(logged, want) {
					t.Errorf("log %q missing %q", logged, want)
				}
			}
			for _, forbidden := range []string{userID.String(), "secret-handle", "is_discoverable"} {
				if strings.Contains(logged, forbidden) {
					t.Errorf("log %q leaked %q", logged, forbidden)
				}
			}
		})
	}
}

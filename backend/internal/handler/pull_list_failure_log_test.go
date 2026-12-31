package handler

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

//go:embed testdata/pull_list_failure_log.yaml
var pullListFailureLogYAML []byte

type pullListFailureLogCase struct {
	Name       string               `yaml:"name"`
	Query      string               `yaml:"query"`
	Fails      pullListStage        `yaml:"fails"`
	SQLState   string               `yaml:"sqlstate"`
	CallerGone bool                 `yaml:"caller_gone"`
	Response   string               `yaml:"response"`
	Want       pullListFailureScope `yaml:"want"`
}

// pullListFailureScope is the request the log line describes.
type pullListFailureScope struct {
	Page                  int `yaml:"page" json:"page"`
	Limit                 int `yaml:"limit" json:"limit"`
	CollectiveFilterCount int `yaml:"collective_filter_count" json:"collective_filter_count"`
}

type pullListFailureLine struct {
	pullListFailureScope
	Stage        pullListStage `json:"stage"`
	SQLState     *string       `json:"sqlstate"`
	RequestEnded *bool         `json:"request_ended"`
	ElapsedMS    *int64        `json:"elapsed_ms"`
	Error        string        `json:"error"`
}

func loadPullListFailureLogCases(t *testing.T) []pullListFailureLogCase {
	t.Helper()
	fixture, err := decodeFixtureDocument[struct {
		RequiredNames []string                 `yaml:"required_names"`
		Cases         []pullListFailureLogCase `yaml:"cases"`
	}](pullListFailureLogYAML)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range fixture.Cases {
		if seen[c.Name] || !slices.Contains(fixture.RequiredNames, c.Name) {
			t.Fatalf("case %q is repeated or missing from required_names", c.Name)
		}
		seen[c.Name] = true
		if !slices.Contains([]pullListStage{pullListStageRows, pullListStageCount, pullListStageOwners}, c.Fails) || c.Response == "" || c.Want == (pullListFailureScope{}) {
			t.Fatalf("case %q needs a known failing read, a response and the wanted numbers", c.Name)
		}
	}
	for _, name := range fixture.RequiredNames {
		if !seen[name] {
			t.Fatalf("required case %q is missing", name)
		}
	}
	return fixture.Cases
}

func TestPullListFailureNamesItsCauseInTheLog(t *testing.T) {
	caller := &AuthUser{ID: uuid.MustParse("00000000-0000-4000-8000-000000000199"), Username: "fixture-caller"}
	row := sqlc.ListPullableTranscriptsRow{
		ID:      pgtype.UUID{Bytes: uuid.MustParse("00000000-0000-4000-8000-000000000198"), Valid: true},
		OwnerID: pgtype.UUID{Bytes: uuid.MustParse("00000000-0000-4000-8000-000000000197"), Valid: true},
		Title:   pgtype.Text{String: "fixture title", Valid: true},
	}
	for _, c := range loadPullListFailureLogCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			cause := errors.New("fixture connection lost")
			if c.SQLState != "" {
				cause = &pgconn.PgError{Severity: "ERROR", Code: c.SQLState, Message: "fixture database error"}
			}
			fail := func(stage pullListStage) error {
				if stage == c.Fails {
					return cause
				}
				return nil
			}
			h := newTestHandler(&mockQuerier{
				listPullableTranscripts: func(context.Context, sqlc.ListPullableTranscriptsParams) ([]sqlc.ListPullableTranscriptsRow, error) {
					return []sqlc.ListPullableTranscriptsRow{row}, fail(pullListStageRows)
				},
				countPullableTranscripts: func(context.Context, pgtype.UUID) (int64, error) { return 1, fail(pullListStageCount) },
				listPullableTranscriptsInCollective: func(context.Context, sqlc.ListPullableTranscriptsInCollectiveParams) ([]sqlc.ListPullableTranscriptsInCollectiveRow, error) {
					return []sqlc.ListPullableTranscriptsInCollectiveRow{sqlc.ListPullableTranscriptsInCollectiveRow(row)}, fail(pullListStageRows)
				},
				countPullableTranscriptsInCollective: func(context.Context, sqlc.CountPullableTranscriptsInCollectiveParams) (int64, error) {
					return 1, fail(pullListStageCount)
				},
				listPublicOwnersForViewer: func(context.Context, sqlc.ListPublicOwnersForViewerParams) ([]sqlc.ListPublicOwnersForViewerRow, error) {
					return nil, fail(pullListStageOwners)
				},
			}, nil)

			var output bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
			defer slog.SetDefault(previous)

			ctx, cancel := context.WithCancel(context.WithValue(context.Background(), UserContextKey, caller))
			defer cancel()
			if c.CallerGone {
				cancel()
			}
			w := httptest.NewRecorder()
			h.ListPullableTranscripts(w, httptest.NewRequest(http.MethodGet, "/?"+c.Query, nil).WithContext(ctx))

			if w.Code != http.StatusInternalServerError || decodeError(t, w.Body.Bytes()) != c.Response {
				t.Fatalf("response = %d %q, want 500 %q", w.Code, w.Body.String(), c.Response)
			}
			var line pullListFailureLine
			if err := json.Unmarshal(output.Bytes(), &line); err != nil {
				t.Fatalf("want exactly one log line, got %q: %v", output.String(), err)
			}
			if line.SQLState == nil || line.RequestEnded == nil || line.ElapsedMS == nil {
				t.Fatalf("log line lacks a field: %s", output.String())
			}
			if line.Stage != c.Fails || *line.SQLState != c.SQLState || *line.RequestEnded != c.CallerGone || !strings.Contains(line.Error, cause.Error()) {
				t.Fatalf("log line does not name the cause: %s", output.String())
			}
			if line.pullListFailureScope != c.Want {
				t.Fatalf("log line describes %+v, want %+v", line.pullListFailureScope, c.Want)
			}
			for _, private := range []string{caller.Username, caller.ID.String(), uuidFromPg(row.ID).String(), uuidFromPg(row.OwnerID).String(), row.Title.String} {
				if strings.Contains(output.String(), private) {
					t.Fatalf("log line names %q", private)
				}
			}
		})
	}
}

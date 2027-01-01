//go:build integration

package handler

// The order of a collective's transcript list, read through the real
// ListGroupTranscripts statement and, for one case, through GET
// /collectives/{id}. Rows are newest submission to the collective first
// (transcript_shares.shared_at, served as contributed_at), with the transcript
// id as the tie-break. Every row here is a root session; the paging of
// families is testdata/collective-root-paging.yaml's.
//
// Submissions are seeded as share attempts with explicit recorded_at values.
// transcript_shares is never written: the derivation trigger maintains it from
// the attempts, exactly as in production.

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/peasant-labs/village/backend/internal/config"
	"github.com/peasant-labs/village/backend/internal/database"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

//go:embed testdata/collective-transcript-order.yaml
var collectiveTranscriptOrderYAML []byte

// collectiveTranscriptOrderFixture names the embedded fixture in error messages.
const collectiveTranscriptOrderFixture = "testdata/collective-transcript-order.yaml"

type collectiveOrderAttempt struct {
	Status  string `yaml:"status"`
	DaysAgo int    `yaml:"daysAgo"`
}

type collectiveOrderTranscript struct {
	Name             string                   `yaml:"name"`
	IDRank           int                      `yaml:"idRank"`
	PublishedDaysAgo int                      `yaml:"publishedDaysAgo"`
	Attempts         []collectiveOrderAttempt `yaml:"attempts"`
}

type collectiveOrderCase struct {
	Name          string                      `yaml:"name"`
	Why           string                      `yaml:"why"`
	PageSize      int32                       `yaml:"pageSize"`
	CheckGetGroup bool                        `yaml:"checkGetGroup"`
	Transcripts   []collectiveOrderTranscript `yaml:"transcripts"`
	ExpectedOrder []string                    `yaml:"expectedOrder"`
}

// requiredCollectiveOrderCases names every case the fixture must keep.
var requiredCollectiveOrderCases = []string{
	"shared-late-outranks-published-late",
	"equal-shared-at-orders-by-id-desc-across-pages",
	"only-approved-rows-are-listed",
	"latest-event-time-ranks-a-reapproval",
}

var collectiveOrderAttemptStatuses = map[string]bool{
	"pending": true, "approved": true, "rejected": true, "retracted": true, "revoked": true,
}

func loadCollectiveOrderCases(t *testing.T) []collectiveOrderCase {
	t.Helper()
	cases, err := decodeFixtureRows[collectiveOrderCase](collectiveTranscriptOrderYAML)
	if err != nil {
		t.Fatalf("load %s: %v", collectiveTranscriptOrderFixture, err)
	}
	present := map[string]bool{}
	for _, c := range cases {
		if c.Name == "" || c.Why == "" || len(c.Transcripts) == 0 || present[c.Name] {
			t.Fatalf("collective order case %q must carry a unique name, a why and transcripts", c.Name)
		}
		if len(c.ExpectedOrder) == 0 {
			t.Fatalf("collective order case %q must state its expectedOrder", c.Name)
		}
		for _, tr := range c.Transcripts {
			for _, a := range tr.Attempts {
				if !collectiveOrderAttemptStatuses[a.Status] {
					t.Fatalf("case %q transcript %q names attempt status %q; the statuses are pending, approved, rejected, retracted, revoked",
						c.Name, tr.Name, a.Status)
				}
			}
		}
		present[c.Name] = true
	}
	for _, name := range requiredCollectiveOrderCases {
		if !present[name] {
			t.Fatalf("%s no longer contains case %q; restore it", collectiveTranscriptOrderFixture, name)
		}
	}
	return cases
}

func TestCollectiveTranscriptOrder(t *testing.T) {
	cases := loadCollectiveOrderCases(t)
	ctx := context.Background()
	pool := govTestPool(t)
	defer pool.Close()
	h := New(&config.Config{}, pool, nil)
	queries := sqlc.New(pool)
	now := time.Now().UTC().Truncate(time.Second)

	for _, testCase := range cases {
		t.Run(testCase.Name, func(t *testing.T) {
			suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
			owner := shareInsertUser(t, ctx, pool, "order-owner-"+suffix)
			moderator := shareInsertUser(t, ctx, pool, "order-mod-"+suffix)
			var group pgtype.UUID
			if err := pool.QueryRow(ctx, `
				INSERT INTO groups (name, created_by, acceptance_mode) VALUES ($1, $2, 'curated') RETURNING id
			`, "order-"+suffix, moderator).Scan(&group); err != nil {
				t.Fatalf("create the collective: %v", err)
			}
			defer func() {
				if _, err := pool.Exec(ctx, "DELETE FROM groups WHERE id = $1", group); err != nil {
					t.Errorf("cleanup collective: %v", err)
				}
				cleanupOwners(t, ctx, pool, owner, moderator)
			}()
			shareAddMember(t, ctx, pool, group, moderator, "owner")
			shareAddMember(t, ctx, pool, group, owner, "member")

			nameOf := map[string]string{}
			prefix := uuid.New()
			for _, tr := range testCase.Transcripts {
				var id pgtype.UUID
				if tr.IDRank > 0 {
					id = shareInsertTranscriptWithID(t, ctx, pool, collectiveOrderRankedID(prefix, tr.IDRank), owner, tr.Name+"-"+suffix, dbVisibilityShared)
				} else {
					id = shareInsertTranscript(t, ctx, pool, owner, tr.Name+"-"+suffix, dbVisibilityShared)
				}
				setCollectiveOrderPublishedAt(t, ctx, pool, id, now.AddDate(0, 0, -tr.PublishedDaysAgo))
				for i, a := range tr.Attempts {
					if _, err := pool.Exec(ctx, `
						INSERT INTO transcript_share_attempts (transcript_id, group_id, event_num, status, recorded_at)
						VALUES ($1, $2, $3, $4, $5)
					`, id, group, i+1, a.Status, now.AddDate(0, 0, -a.DaysAgo)); err != nil {
						t.Fatalf("append attempt %d (%s) of %q: %v", i+1, a.Status, tr.Name, err)
					}
				}
				nameOf[uuid.UUID(id.Bytes).String()] = tr.Name
			}

			expected := testCase.ExpectedOrder

			got := readCollectiveOrder(t, ctx, queries, group, moderator, testCase.PageSize, nameOf)
			if !reflect.DeepEqual(got, expected) {
				t.Fatalf("ListGroupTranscripts order = %v, want %v (%s)", got, expected, testCase.Why)
			}

			if testCase.CheckGetGroup {
				served := getGroupTranscriptOrder(t, h, group, moderator, nameOf)
				if !reflect.DeepEqual(served, expected) {
					t.Fatalf("GET /collectives/{id} transcripts order = %v, want %v (%s)", served, expected, testCase.Why)
				}
			}
		})
	}
}

// setCollectiveOrderPublishedAt moves a fixture transcript's publish time, as
// the governed writer, so a case can make publish time and submission time
// disagree.
func setCollectiveOrderPublishedAt(t *testing.T, ctx context.Context, pool *pgxpool.Pool, id pgtype.UUID, at time.Time) {
	t.Helper()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('app.actor_id', $1, true), set_config('app.transcript_writer_version', '1', true)", database.SystemActorID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "UPDATE transcripts SET published_at = $2 WHERE id = $1", id, at); err != nil {
		t.Fatalf("set published_at: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

// collectiveOrderRankedID is a per-run id whose order among its siblings is
// its rank: the shared random prefix, with the rank in the last byte.
func collectiveOrderRankedID(prefix uuid.UUID, rank int) pgtype.UUID {
	id := prefix
	id[15] = byte(rank)
	return toPgUUID(id)
}

// readCollectiveOrder reads the whole list, page by page when pageSize is set,
// and fails if a row appears on two pages.
func readCollectiveOrder(t *testing.T, ctx context.Context, queries *sqlc.Queries, group, viewer pgtype.UUID, pageSize int32, nameOf map[string]string) []string {
	t.Helper()
	limit := pageSize
	if limit == 0 {
		limit = 1000
	}
	seen := map[string]bool{}
	names := []string{}
	for offset := int32(0); ; offset += limit {
		rows, err := queries.ListGroupTranscripts(ctx, sqlc.ListGroupTranscriptsParams{GroupID: group, ViewerID: viewer, Limit: limit, Offset: offset})
		if err != nil {
			t.Fatalf("ListGroupTranscripts offset %d: %v", offset, err)
		}
		for _, row := range rows {
			name := nameOf[uuid.UUID(row.ID.Bytes).String()]
			if seen[name] {
				t.Fatalf("transcript %q appears on two pages (offset %d, page size %d); the order is not total", name, offset, limit)
			}
			seen[name] = true
			names = append(names, name)
		}
		if int32(len(rows)) < limit {
			return names
		}
	}
}

// getGroupTranscriptOrder reads GET /collectives/{id} as a collective owner
// and returns the served transcripts by fixture name, in order.
func getGroupTranscriptOrder(t *testing.T, h *Handler, group, viewer pgtype.UUID, nameOf map[string]string) []string {
	t.Helper()
	r := chi.NewRouter()
	r.Get("/collectives/{id}", h.GetGroup)
	actor := &AuthUser{ID: uuid.UUID(viewer.Bytes), Username: "order-mod"}
	target := fmt.Sprintf("/collectives/%s", uuid.UUID(group.Bytes).String())
	req := httptest.NewRequest(http.MethodGet, target, nil).WithContext(context.WithValue(context.Background(), UserContextKey, actor))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s answered %d: %s", target, rec.Code, rec.Body.String())
	}
	var body struct {
		Transcripts []struct {
			ID            string    `json:"id"`
			ContributedAt time.Time `json:"contributed_at"`
		} `json:"transcripts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode GET %s: %v", target, err)
	}
	names := make([]string, 0, len(body.Transcripts))
	for i, tr := range body.Transcripts {
		// Every row here is a root, so the served contribution times are the
		// order itself: never missing, and newest first.
		if tr.ContributedAt.IsZero() {
			t.Fatalf("GET %s: %q has no contributed_at", target, nameOf[tr.ID])
		}
		if i > 0 && tr.ContributedAt.After(body.Transcripts[i-1].ContributedAt) {
			t.Fatalf("GET %s: %q was contributed after the row above it", target, nameOf[tr.ID])
		}
		names = append(names, nameOf[tr.ID])
	}
	return names
}

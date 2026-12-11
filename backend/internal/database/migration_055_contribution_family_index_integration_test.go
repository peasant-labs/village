//go:build integration

package database

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

// TestMigration055ContributionFamilyIndexLifecycle proves the index exists after
// the migrations with its columns in order, goes away with the down migration,
// is created again by re-running the up migration, and is chosen by the planner
// for the family expansion of the generated paged contribution query.
func TestMigration055ContributionFamilyIndexLifecycle(t *testing.T) {
	ctx := context.Background()
	pool := newMigrationScratchDatabase(t)
	mustRunMigrations(t, pool)

	indexCount := func() int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_indexes WHERE tablename = $1 AND indexname = $2`, transcriptsTable, contributionFamilyIndexName).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", contributionFamilyIndexName, err)
		}
		return n
	}

	var definition string
	if err := pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE tablename = $1 AND indexname = $2`, transcriptsTable, contributionFamilyIndexName).Scan(&definition); err != nil {
		t.Fatalf("the index must exist after the migrations: %v", err)
	}
	// The column list in its order: the owner leads so the pair is one range.
	if !strings.Contains(definition, "USING btree (owner_id, parent_session_id)") {
		t.Fatalf("index definition = %q, want a btree on (owner_id, parent_session_id)", definition)
	}

	up, err := migrationsFS.ReadFile(contributionFamilyIndexUpFile)
	if err != nil {
		t.Fatal(err)
	}
	down, err := migrationsFS.ReadFile(contributionFamilyIndexDownFile)
	if err != nil {
		t.Fatal(err)
	}

	params := sqlc.ListContributionPageParams{
		GroupID:          pgtype.UUID{Bytes: [16]byte{0x05, 0x05, 0x01}, Valid: true},
		OwnerID:          pgtype.UUID{Bytes: [16]byte{0x05, 0x05}, Valid: true},
		MatchingProjects: []string{},
		RootLimit:        500,
	}

	// The planner question: with sequential scans off, the family expansion of
	// the generated page query must plan onto the index. The query is the one
	// the application sends, so a rewrite of its family descent that stops
	// using the index fails here.
	plan := func() string {
		t.Helper()
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatalf("begin explain: %v", err)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, "SET LOCAL enable_seqscan = off"); err != nil {
			t.Fatalf("disable sequential scans for the explain: %v", err)
		}
		db := &explainDBTX{tx: tx}
		if _, err := sqlc.New(db).ListContributionPage(ctx, params); !errors.Is(err, errPlanCaptured) {
			t.Fatalf("plan the paged contribution query: %v", err)
		}
		return db.plan.String()
	}
	if p := plan(); !strings.Contains(p, contributionFamilyIndexName) {
		t.Fatalf("the family expansion does not plan onto the index; plan=%s", p)
	}

	if _, err := pool.Exec(ctx, string(down)); err != nil {
		t.Fatalf("reverse migration %d: %v", contributionFamilyIndexVersion, err)
	}
	if n := indexCount(); n != 0 {
		t.Fatalf("after the down migration the index count = %d, want 0", n)
	}

	if _, err := pool.Exec(ctx, string(up)); err != nil {
		t.Fatalf("re-run migration %d up after down: %v", contributionFamilyIndexVersion, err)
	}
	if n := indexCount(); n != 1 {
		t.Fatalf("after re-running the up migration the index count = %d, want 1", n)
	}
	if p := plan(); !strings.Contains(p, contributionFamilyIndexName) {
		t.Fatalf("after re-running the up migration the family expansion does not plan onto the index; plan=%s", p)
	}
}

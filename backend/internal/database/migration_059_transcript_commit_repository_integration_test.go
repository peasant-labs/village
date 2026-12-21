//go:build integration

package database

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

// TestMigration059TranscriptCommitRepository proves, against real PostgreSQL,
// that the repository column is nullable with no backfill, round-trips through
// the generated batched insert and its conflict update, preserves an explicit
// NULL, and is removed by the down migration and re-created by the up.
func TestMigration059TranscriptCommitRepository(t *testing.T) {
	ctx := context.Background()
	pool := newMigrationScratchDatabase(t)
	migrateTestDatabaseThrough(t, pool, 58)

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	owner := insertFenceOwner(t, ctx, tx)
	if _, err := tx.Exec(ctx, "SELECT set_config('app.transcript_writer_version','1',true), set_config('app.actor_id',$1,true)", SystemActorID); err != nil {
		t.Fatal(err)
	}
	transcriptID, err := insertFenceTranscript(ctx, tx, owner)
	if err != nil {
		t.Fatal(err)
	}
	// A commit recorded before the migration carries no repository at all.
	if _, err := tx.Exec(ctx, `INSERT INTO transcript_commits (transcript_id, commit_order, sha) VALUES ($1::uuid, 0, 'pre59sha')`, transcriptID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	if err := runMigration(pool, requireMigrationVersion(t, 59)); err != nil {
		t.Fatalf("run migration 059: %v", err)
	}

	var dataType, isNullable string
	if err := pool.QueryRow(ctx, `SELECT data_type, is_nullable FROM information_schema.columns
		WHERE table_name = 'transcript_commits' AND column_name = 'repository'`).Scan(&dataType, &isNullable); err != nil {
		t.Fatalf("read migration 059 column: %v", err)
	}
	if dataType != "text" || isNullable != "YES" {
		t.Fatalf("transcript_commits.repository = %s nullable=%s, want nullable text", dataType, isNullable)
	}

	var existing *string
	if err := pool.QueryRow(ctx, `SELECT repository FROM transcript_commits WHERE transcript_id = $1::uuid AND sha = 'pre59sha'`, transcriptID).Scan(&existing); err != nil {
		t.Fatal(err)
	}
	if existing != nil {
		t.Fatalf("a commit recorded before migration 059 has repository %q, want NULL", *existing)
	}

	var transcriptUUID pgtype.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM transcripts WHERE id = $1::uuid`, transcriptID).Scan(&transcriptUUID); err != nil {
		t.Fatal(err)
	}
	queries := sqlc.New(pool)
	type record struct {
		CommitOrder int     `json:"commit_order"`
		Sha         string  `json:"sha"`
		Repository  *string `json:"repository"`
	}
	insertCommits := func(records ...record) {
		t.Helper()
		payload, err := json.Marshal(records)
		if err != nil {
			t.Fatal(err)
		}
		if err := queries.InsertTranscriptCommits(ctx, sqlc.InsertTranscriptCommitsParams{
			TranscriptID: transcriptUUID,
			Commits:      payload,
		}); err != nil {
			t.Fatalf("insert transcript commits: %v", err)
		}
	}
	repositoryOf := func(sha string) *string {
		t.Helper()
		var value *string
		if err := pool.QueryRow(ctx, `SELECT repository FROM transcript_commits WHERE transcript_id = $1::uuid AND sha = $2`, transcriptID, sha).Scan(&value); err != nil {
			t.Fatalf("read repository for %s: %v", sha, err)
		}
		return value
	}

	peasantRepo := "git@github.com:peasant-labs/peasant.git"
	insertCommits(record{CommitOrder: 1, Sha: "repo-sha", Repository: &peasantRepo})
	if got := repositoryOf("repo-sha"); got == nil || *got != peasantRepo {
		t.Fatalf("stored repository = %v, want %q", got, peasantRepo)
	}

	schemaRepo := "git@github.com:peasant-labs/schema.git"
	insertCommits(record{CommitOrder: 1, Sha: "repo-sha", Repository: &schemaRepo})
	if got := repositoryOf("repo-sha"); got == nil || *got != schemaRepo {
		t.Fatalf("repository after conflict update = %v, want %q", got, schemaRepo)
	}

	insertCommits(record{CommitOrder: 1, Sha: "repo-sha", Repository: nil})
	if got := repositoryOf("repo-sha"); got != nil {
		t.Fatalf("repository after an explicit NULL update = %q, want NULL", *got)
	}

	down, err := migrationsFS.ReadFile("migrations/059_transcript_commit_repository.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(down)); err != nil {
		t.Fatalf("run migration 059 down: %v", err)
	}
	var columns int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'transcript_commits' AND column_name = 'repository'`).Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if columns != 0 {
		t.Fatalf("transcript_commits.repository columns after down migration = %d, want 0", columns)
	}

	up, err := migrationsFS.ReadFile("migrations/059_transcript_commit_repository.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(up)); err != nil {
		t.Fatalf("re-apply migration 059 up: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'transcript_commits' AND column_name = 'repository'`).Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if columns != 1 {
		t.Fatalf("transcript_commits.repository columns after re-applying up = %d, want 1", columns)
	}
}

//go:build integration

package database

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// migration061Row is a valid row as column and SQL value, in insert order.
type migration061Row [][2]string

func (r migration061Row) with(column, value string) migration061Row {
	out := slices.Clone(r)
	for i := range out {
		if out[i][0] == column {
			out[i][1] = value
			return out
		}
	}
	return append(out, [2]string{column, value})
}

func (r migration061Row) insert(table string) string {
	columns, values := make([]string, len(r)), make([]string, len(r))
	for i, pair := range r {
		columns[i], values[i] = pair[0], pair[1]
	}
	return "INSERT INTO " + table + " (" + strings.Join(columns, ", ") + ") VALUES (" + strings.Join(values, ", ") + ")"
}

func violatedConstraint(t *testing.T, err error) string {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("err = %v, want a PostgreSQL error", err)
	}
	return pgErr.ConstraintName
}

// TestMigration061TranscriptUploads proves on real PostgreSQL that the tables
// refuse the rows the fixture names, that deleting an account keeps the record
// of its stored objects, that an upload cannot be dropped before its parts, and
// that the down migration refuses to forget an object.
func TestMigration061TranscriptUploads(t *testing.T) {
	ctx := context.Background()
	fixture := loadMigration061Fixture(t)
	pool := newMigrationScratchDatabase(t)
	mustRunMigrations(t, pool)
	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	var owner string
	if err := pool.QueryRow(ctx, `INSERT INTO users (github_id, github_username, provider_user_id) VALUES (61, 'mig061', '61') RETURNING id::text`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	const upload = "'00000000-0000-4000-8000-000000000061'"
	uploads := migration061Row{{"id", upload}, {"owner_id", "'" + owner + "'"}, {"metadata_bytes", "10"}, {"transcript_bytes", "20"}, {"part_bytes", "8"}}
	parts := migration061Row{
		{"object_key", "'transcripts/first.bin'"}, {"upload_id", upload}, {"number", "1"}, {"wrapped_data_key", `'\x01'::bytea`},
		{"encryption_algorithm", "'aes-256-gcm-random-nonce-v1'"}, {"key_version", "1"}, {"content_hash", "'" + strings.Repeat("a", 64) + "'"}, {"stored", "true"},
	}
	mustExec(uploads.insert("transcript_uploads"))
	mustExec(parts.insert("transcript_upload_parts"))

	for _, c := range fixture.RefusedUploads {
		row := uploads.with("id", "gen_random_uuid()").with(c.Column, c.Value)
		_, err := pool.Exec(ctx, row.insert("transcript_uploads"))
		if got := violatedConstraint(t, err); got != c.Violates {
			t.Errorf("%s violates %q, want %q", c.Name, got, c.Violates)
		}
	}
	for _, c := range fixture.RefusedParts {
		row := parts
		if c.Column != "object_key" {
			row = row.with("object_key", "'transcripts/other.bin'").with("stored", "false")
		}
		_, err := pool.Exec(ctx, row.with(c.Column, c.Value).insert("transcript_upload_parts"))
		if got := violatedConstraint(t, err); got != c.Violates {
			t.Errorf("%s violates %q, want %q", c.Name, got, c.Violates)
		}
	}

	_, err := pool.Exec(ctx, `DELETE FROM transcript_uploads WHERE id = `+upload)
	if got := violatedConstraint(t, err); got != "transcript_upload_parts_upload_id_fkey" {
		t.Fatalf("deleting an upload that has parts violates %q, want the parts' foreign key", got)
	}
	mustExec(`DELETE FROM users WHERE id = $1`, owner)
	var ownerless, named int
	if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE owner_id IS NULL), (SELECT count(*) FROM transcript_upload_parts) FROM transcript_uploads`).Scan(&ownerless, &named); err != nil {
		t.Fatal(err)
	}
	if ownerless != 1 || named != 1 {
		t.Fatalf("after the account is deleted: %d uploads without an owner and %d parts, want 1 and 1", ownerless, named)
	}

	down, err := migrationsFS.ReadFile("migrations/061_transcript_uploads.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(down)); err == nil || !strings.Contains(err.Error(), "while they name stored objects") {
		t.Fatalf("the down migration = %v, want a refusal while a part exists", err)
	}
	mustExec(`DELETE FROM transcript_upload_parts`)
	mustExec(string(down))
	if tables := countMigration061Tables(t, pool, fixture.Tables); tables != 0 {
		t.Fatalf("%d upload tables are left after the down migration", tables)
	}
}

func countMigration061Tables(t *testing.T, pool *pgxpool.Pool, names []string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public' AND table_name = ANY($1)`, names).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

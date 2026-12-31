//go:build integration

package main

import (
	"bytes"
	"context"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/peasant-labs/village/backend/internal/database"
)

// TestRunSessionScopeCleanup runs the command the way an operator does, through
// run() and DATABASE_URL.
func TestRunSessionScopeCleanup(t *testing.T) {
	const (
		dryRun = "-delete-session-scope-annotations=dry-run"
		apply  = "-delete-session-scope-annotations=apply"
	)
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Fatal("TEST_DATABASE_URL is required; refusing to skip the session scope command proof")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")
	name, role, password := "village_scope_"+suffix, "scope_role_"+suffix, "scope-password-"+suffix
	exec := func(pool *pgxpool.Pool, sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec(admin, "CREATE ROLE "+role+" LOGIN PASSWORD '"+password+"'")
	defer exec(admin, "DROP ROLE "+role)
	exec(admin, "CREATE DATABASE "+name+" OWNER "+role)
	defer exec(admin, "DROP DATABASE "+name+" WITH (FORCE)")

	target, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	target.User, target.Path = url.UserPassword(role, password), "/"+name
	pool, err := pgxpool.New(ctx, target.String())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	command := func(databaseURL, arg string) (string, error) {
		t.Helper()
		t.Setenv("DATABASE_URL", databaseURL)
		var logs bytes.Buffer
		previous := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
		defer slog.SetDefault(previous)
		err := run(ctx, []string{arg})
		out := logs.String()
		if err != nil {
			out += err.Error()
		}
		for _, secret := range []string{role, password} {
			if strings.Contains(out, secret) {
				t.Errorf("%s names the user or the password: %s", arg, out)
			}
		}
		if !strings.Contains(out, "host="+target.Hostname()) {
			t.Errorf("%s does not name the host: %s", arg, out)
		}
		return out, err
	}
	requireIncomplete := func(what, out string, err error) {
		t.Helper()
		if err == nil || strings.Contains(out, "cleanup_complete") || !strings.Contains(out, "cleanup_incomplete") || strings.Contains(out, "found=") {
			t.Errorf("%s = %v: %s", what, err, out)
		}
	}

	out, err := command(target.String(), dryRun)
	requireIncomplete("a database without the table", out, err)
	missing := *target
	missing.Path = "/" + name + "_missing"
	out, err = command(missing.String(), dryRun)
	requireIncomplete("a missing database", out, err)
	if !strings.Contains(out, "database="+name+"_missing") {
		t.Errorf("a missing database is not named: %s", out)
	}
	var tables int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname = 'public'`).Scan(&tables); err != nil || tables != 0 {
		t.Fatalf("the command created %d tables (%v), want no migration", tables, err)
	}

	if err := database.RunMigrations(pool); err != nil {
		t.Fatal(err)
	}
	requireComplete := func(arg string, want ...string) {
		t.Helper()
		out, err := command(target.String(), arg)
		if err != nil || strings.Contains(out, "incomplete") {
			t.Fatalf("%s = %v: %s", arg, err, out)
		}
		for _, part := range append(want, "session_scope_cleanup_complete", "database="+name) {
			if !strings.Contains(out, part) {
				t.Errorf("%s does not log %s: %s", arg, part, out)
			}
		}
	}
	stored := func(want int) {
		t.Helper()
		var got int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM annotations`).Scan(&got); err != nil || got != want {
			t.Fatalf("stored annotations = %d (%v), want %d", got, err, want)
		}
	}
	requireComplete(dryRun, "all_annotations=0", "found=0")
	exec(pool, `INSERT INTO users (id, github_id, github_username, provider_user_id) VALUES ('00000000-0000-4000-8000-000000000600', 600, 'scope-command', '600')`)
	exec(pool, `INSERT INTO annotations (content_hash, owner_id, target_kind, session_id, type_id, value)
		SELECT kind || n, '00000000-0000-4000-8000-000000000600', 'session', 'synthetic', kind, 'synthetic'
		FROM generate_series(1, 3) n, unnest(ARRAY['metadata.session_scope', 'quality.session_outcome']) kind`)
	requireComplete(dryRun, "all_annotations=6", "found=3", "accounts=1", "deleted=0", "remaining=3")
	stored(6)
	requireComplete(apply, "found=3", "deleted=3", "remaining=0")
	stored(3)
}

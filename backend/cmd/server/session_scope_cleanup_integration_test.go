//go:build integration

package main

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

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

	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	host, port, err := net.SplitHostPort(conn.Conn().PgConn().Conn().RemoteAddr().String())
	conn.Release()
	if err != nil {
		t.Fatal(err)
	}
	connected := func(database string) []string {
		return []string{"host=" + host + " ", "port=" + port + " ", "database=" + database + " "}
	}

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
		return out, err
	}
	requireIncomplete := func(what, out string, err error) {
		t.Helper()
		if err == nil || strings.Contains(out, "cleanup_complete") || !strings.Contains(out, "cleanup_incomplete") || strings.Contains(out, "found=") {
			t.Errorf("%s = %v: %s", what, err, out)
		}
	}
	requireParts := func(what, out string, parts ...string) {
		t.Helper()
		for _, part := range parts {
			if !strings.Contains(out, part) {
				t.Errorf("%s does not say %q: %s", what, part, out)
			}
		}
	}

	out, err := command(target.String(), dryRun)
	requireIncomplete("a database without the table", out, err)
	requireParts("a database without the table", out, connected(name)...)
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
		requireParts(arg, out, append(append(want, "session_scope_cleanup_complete"), connected(name)...)...)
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

	// Two hosts of which the first is dead: the line names the one that answered.
	twoHosts := *target
	twoHosts.Host = "scope-dead.invalid"
	twoHosts.RawQuery = url.Values{"sslmode": {"disable"}, "host": {"scope-dead.invalid," + target.Hostname()}, "port": {"1," + port}}.Encode()
	out, err = command(twoHosts.String(), dryRun)
	if err != nil {
		t.Errorf("two hosts = %v: %s", err, out)
	}
	requireParts("two hosts", out, connected(name)...)

	// No database in the URL: PostgreSQL picks the one named like the user.
	exec(admin, "CREATE DATABASE "+role+" OWNER "+role)
	defer exec(admin, "DROP DATABASE "+role+" WITH (FORCE)")
	noName := *target
	noName.Path = ""
	out, err = command(noName.String(), dryRun)
	requireIncomplete("a URL without a database", out, err)
	requireParts("a URL without a database", out, connected(role)...)

	// Nothing of a URL that does not work reaches a line or an error.
	address := target.Hostname() + ":" + port
	for what, bad := range map[string]string{
		"a missing database":            "postgres://" + role + ":" + password + "@" + address + "/missing_" + suffix,
		"a wrong password":              "postgres://" + role + ":wrong-" + password + "@" + address + "/" + name,
		"a slash in the password":       "postgres://" + role + ":12/" + password + "@" + address + "/" + name,
		"a bad sslmode":                 "postgres://" + role + ":" + password + "@" + address + "/" + name + "?sslmode=" + suffix,
		"a bad pool size":               "postgres://" + role + ":" + password + "@" + address + "/" + name + "?pool_max_conns=" + suffix,
		"a host that does not exist":    "postgres://" + role + ":" + password + "@" + suffix + ".invalid/" + name,
		"a host that refuses":           "postgres://" + role + ":" + password + "@127.0.0.1:1/" + name,
		"a password that is not a port": "postgres://" + role + ":" + password + "/x@" + address + "/" + name,
	} {
		for _, arg := range []string{dryRun, "-migrate-only"} {
			out, err := command(bad, arg)
			if err == nil || strings.Contains(out, "cleanup_complete") {
				t.Errorf("%s with %s = %v: %s", what, arg, err, out)
			}
			// Every name above ends in the suffix.
			if strings.Contains(out, suffix) || strings.Contains(out, "scope-password") || strings.Contains(out, "scope_role") {
				t.Errorf("%s with %s quotes DATABASE_URL: %s", what, arg, out)
			}
		}
	}
}

// TestSessionScopeCleanupLeavesASilentServer connects to a server that accepts
// and never answers.
func TestSessionScopeCleanupLeavesASilentServer(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			if _, err := listener.Accept(); err != nil {
				return
			}
		}
	}()
	t.Setenv("DATABASE_URL", "postgres://silent@"+listener.Addr().String()+"/silent")
	start := time.Now()
	err = run(context.Background(), []string{"-delete-session-scope-annotations=dry-run"})
	if took := time.Since(start); err == nil || took > databaseConnectTimeout+5*time.Second {
		t.Fatalf("a silent server ended the run after %s with %v, want an error after %s", took, err, databaseConnectTimeout)
	}
}

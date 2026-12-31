//go:build integration

package backfill

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"io"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"gopkg.in/yaml.v3"

	"github.com/peasant-labs/village/backend/internal/database"
)

//go:embed testdata/session_scope_cleanup.yaml
var sessionScopeCleanupYAML []byte

type sessionScopeCleanupFixture struct {
	Required    []string `yaml:"required"`
	Annotations []struct {
		Name           string `yaml:"name"`
		TypeID         string `yaml:"type_id"`
		TargetKind     string `yaml:"target_kind"`
		SessionID      string `yaml:"session_id"`
		EntrySessionID string `yaml:"entry_session_id"`
		AssociationID  string `yaml:"association_id"`
		ProjectHash    string `yaml:"project_hash"`
		AnnotationID   string `yaml:"annotation_id"`
		OnTranscript   bool   `yaml:"on_transcript"`
		Removed        bool   `yaml:"removed"`
		Advances       bool   `yaml:"advances"`
	} `yaml:"annotations"`
}

// sessionScopeDatabase is a database of its own, because the cleanup works on
// every account.
func sessionScopeDatabase(t *testing.T) (pool *pgxpool.Pool, owner, transcript uuid.UUID) {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Fatal("TEST_DATABASE_URL is required; refusing to skip the session scope cleanup proof")
	}
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgxpool.NewWithConfig(ctx, cfg.Copy())
	if err != nil {
		t.Fatal(err)
	}
	name := "village_scope_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = name
	if pool, err = pgxpool.NewWithConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		if _, err := admin.Exec(ctx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
		admin.Close()
	})
	if err := database.RunMigrations(pool); err != nil {
		t.Fatal(err)
	}
	transcript, owner, _ = insertMaintenanceRow(t, ctx, pool, false, 1)
	markedExec(t, ctx, pool, "UPDATE transcripts SET local_id = 'cleanup-session' WHERE id = $1", transcript)
	return pool, owner, transcript
}

func insertSessionScopeRows(t *testing.T, pool *pgxpool.Pool, owner uuid.UUID, prefix string, n int) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO annotations (content_hash, owner_id, target_kind, session_id, type_id, value)
		SELECT $2 || kind || n, $1, 'session', 'many-' || n, kind, 'synthetic'
		FROM generate_series(1, $3::int) n, unnest(ARRAY['metadata.session_scope', 'quality.session_outcome']) kind`, owner, prefix, n); err != nil {
		t.Fatal(err)
	}
}

func sessionScopeRows(t *testing.T, pool *pgxpool.Pool, query string) map[string]string {
	t.Helper()
	rows, err := pool.Query(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var key, row string
		if err := rows.Scan(&key, &row); err != nil {
			t.Fatal(err)
		}
		out[key] = row
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

var quietLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

// TestSessionScopeCleanupDeletesOnlyTheType: a dry run changes nothing, apply
// removes the type whatever its target is and leaves every other row byte for
// byte, a rerun finds nothing, and rows that an older server stored afterwards
// go with the next run.
func TestSessionScopeCleanupDeletesOnlyTheType(t *testing.T) {
	ctx := context.Background()
	var fixture sessionScopeCleanupFixture
	decoder := yaml.NewDecoder(bytes.NewReader(sessionScopeCleanupYAML))
	decoder.KnownFields(true)
	if err := decoder.Decode(&fixture); err != nil {
		t.Fatal(err)
	}
	pool, owner, transcript := sessionScopeDatabase(t)
	if got, err := SessionScopeCleanup(ctx, pool, true, quietLogger); err != nil || *got.AllAnnotations != 0 || *got.Found != 0 || *got.Remaining != 0 || got.Deleted != 0 {
		t.Fatalf("empty table: %+v, %v", got, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO transcript_associations (owner_id, association_id, transcript_id, observed_commit_sha) VALUES ($1,'cleanup-association',$2,'commit-one')`, owner, transcript); err != nil {
		t.Fatal(err)
	}
	var names, kept []string
	var removed, advances int64
	for _, a := range fixture.Annotations {
		if _, err := pool.Exec(ctx, `
			INSERT INTO annotations (content_hash, owner_id, target_kind, session_id, entry_session_id, target_association_id, project_hash, annotation_id, target_transcript_id, type_id, value, reason, provenance)
			VALUES ($1,$2,$3,NULLIF($4,''),NULLIF($5,''),NULLIF($6,''),NULLIF($7,''),NULLIF($8,''),CASE WHEN $9::boolean THEN $10::uuid END,$11,'/home/sample-user/projects/demo','synthetic reason','{"method":"heuristic"}')`,
			a.Name, owner, a.TargetKind, a.SessionID, a.EntrySessionID, a.AssociationID, a.ProjectHash, a.AnnotationID, a.OnTranscript, transcript, a.TypeID); err != nil {
			t.Fatalf("%s: %v", a.Name, err)
		}
		names = append(names, a.Name)
		if a.Removed {
			removed++
		} else {
			kept = append(kept, a.Name)
		}
		if a.Advances {
			advances++
		}
	}
	for _, name := range fixture.Required {
		if !slices.Contains(names, name) {
			t.Fatalf("fixture lost the annotation %q", name)
		}
	}

	const annotations = `SELECT content_hash, a::text FROM annotations a`
	others := []string{
		`SELECT id::text, (to_jsonb(t) - 'annotation_identity_revision')::text FROM transcripts t`,
		`SELECT association_id, a::text FROM transcript_associations a`,
		`SELECT id::text, u::text FROM users u`,
		`SELECT row_number() OVER (ORDER BY a::text)::text, a::text FROM transcript_governance_events_audit a`,
	}
	readOthers := func() (out []map[string]string) {
		for _, query := range others {
			out = append(out, sessionScopeRows(t, pool, query))
		}
		return out
	}
	revision := func() (got int64) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT annotation_identity_revision FROM transcripts WHERE id = $1`, transcript).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	before, beforeOthers, beforeRevision := sessionScopeRows(t, pool, annotations), readOthers(), revision()

	dry, err := SessionScopeCleanup(ctx, pool, false, quietLogger)
	if err != nil || *dry.AllAnnotations != int64(len(names)) || *dry.Found != removed || *dry.Accounts != 1 || *dry.Remaining != removed || dry.Deleted != 0 || dry.NewestWrite == "" {
		t.Fatalf("dry run = %+v, %v, want %d found", dry, err, removed)
	}
	if after := sessionScopeRows(t, pool, annotations); !maps.Equal(after, before) || revision() != beforeRevision {
		t.Fatal("the dry run changed something")
	}

	want := maps.Clone(before)
	maps.DeleteFunc(want, func(name, _ string) bool { return !slices.Contains(kept, name) })
	check := func(step string, wantDeleted int64) {
		t.Helper()
		got, err := SessionScopeCleanup(ctx, pool, true, quietLogger)
		if err != nil || got.Deleted != wantDeleted || *got.Remaining != 0 {
			t.Fatalf("%s = %+v, %v, want %d deleted", step, got, err, wantDeleted)
		}
		if after := sessionScopeRows(t, pool, annotations); !maps.Equal(after, want) {
			t.Fatalf("%s left %v, want %v", step, after, want)
		}
		if after := readOthers(); !slices.EqualFunc(after, beforeOthers, maps.Equal[map[string]string]) {
			t.Fatalf("%s changed another table", step)
		}
		if got := revision(); got != beforeRevision+advances {
			t.Fatalf("%s: revision = %d, want %d", step, got, beforeRevision+advances)
		}
	}
	check("first run", removed)
	check("second run", 0)
	if _, err := pool.Exec(ctx, `INSERT INTO annotations (content_hash, owner_id, target_kind, session_id, type_id, value) VALUES ('came back', $1, 'session', 'elsewhere', 'metadata.session_scope', 'synthetic')`, owner); err != nil {
		t.Fatal(err)
	}
	check("run after a row came back", 1)
}

// TestSessionScopeCleanupStopsAndSharesTheWork stops a run after its first
// batch, then lets two runs finish together.
func TestSessionScopeCleanupStopsAndSharesTheWork(t *testing.T) {
	pool, owner, _ := sessionScopeDatabase(t)
	const rows = 7*sessionScopeBatchSize + 30
	insertSessionScopeRows(t, pool, owner, "first-", rows)

	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go func() {
		defer stop()
		for n := rows; n == rows; time.Sleep(5 * time.Millisecond) {
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM annotations WHERE type_id = 'metadata.session_scope'`).Scan(&n); err != nil {
				return
			}
		}
	}()
	stopped, err := SessionScopeCleanup(ctx, pool, true, quietLogger)
	if !errors.Is(err, context.Canceled) || stopped.Deleted == 0 || stopped.Deleted%sessionScopeBatchSize != 0 || stopped.Deleted == rows || *stopped.Remaining != rows-stopped.Deleted {
		t.Fatalf("stopped run = %+v, %v", stopped, err)
	}
	left, err := SessionScopeCleanup(context.Background(), pool, false, quietLogger)
	if err != nil || *left.Found != rows-stopped.Deleted {
		t.Fatalf("after the stop %+v, %v, want %d left", left, err, rows-stopped.Deleted)
	}

	var wg sync.WaitGroup
	var results [2]SessionScopeCleanupResult
	var errs [2]error
	for i := range results {
		wg.Go(func() { results[i], errs[i] = SessionScopeCleanup(context.Background(), pool, true, quietLogger) })
	}
	wg.Wait()
	if got := results[0].Deleted + results[1].Deleted; got != *left.Found || errors.Join(errs[:]...) != nil {
		t.Fatalf("two runs deleted %+v (%v), want %d together", results, errs, *left.Found)
	}
	for _, r := range results {
		if r.Batches < (r.Deleted+sessionScopeBatchSize-1)/sessionScopeBatchSize {
			t.Errorf("%d rows in %d batches: a batch was larger than %d", r.Deleted, r.Batches, sessionScopeBatchSize)
		}
	}
	if got := sessionScopeRows(t, pool, `SELECT type_id, count(*)::text FROM annotations GROUP BY type_id`); !maps.Equal(got, map[string]string{"quality.session_outcome": "730"}) {
		t.Fatalf("rows left = %v", got)
	}
}

// holdTranscript locks a transcript the way a request does and returns the
// request, which the caller ends.
func holdTranscript(t *testing.T, pool *pgxpool.Pool, transcript uuid.UUID) pgx.Tx {
	t.Helper()
	request, err := pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = request.Rollback(context.Background()) })
	if _, err := request.Exec(context.Background(), `SELECT 1 FROM transcripts WHERE id = $1 FOR UPDATE`, transcript); err != nil {
		t.Fatal(err)
	}
	return request
}

// seedHeldRows stores rows of which held target the seeded transcript, one of
// them by an entry, so they are spread over the id order.
func seedHeldRows(t *testing.T, pool *pgxpool.Pool, owner uuid.UUID, rows, held int) {
	t.Helper()
	insertSessionScopeRows(t, pool, owner, "held-", rows)
	if _, err := pool.Exec(context.Background(), `
		UPDATE annotations SET session_id = CASE WHEN n = 1 THEN NULL ELSE 'cleanup-session' END, entry_session_id = CASE WHEN n = 1 THEN 'cleanup-session' END
		FROM (SELECT id AS row_id, row_number() OVER (ORDER BY id) AS n FROM annotations WHERE type_id = 'metadata.session_scope') picked
		WHERE id = row_id AND n <= $1`, held); err != nil {
		t.Fatal(err)
	}
}

// TestSessionScopeCleanupLeavesHeldRowsForLater holds one transcript for the
// whole run. Every other row still goes, the run then gives up, and it says how
// many are left. The held rows go once the transcript is free.
func TestSessionScopeCleanupLeavesHeldRowsForLater(t *testing.T) {
	ctx := context.Background()
	pool, owner, transcript := sessionScopeDatabase(t)
	const rows, held = 3*sessionScopeBatchSize + 20, 3
	seedHeldRows(t, pool, owner, rows, held)
	request := holdTranscript(t, pool, transcript)

	got, err := SessionScopeCleanup(ctx, pool, true, quietLogger)
	if err == nil || got.Deleted != rows-held || *got.Remaining != held || !strings.Contains(err.Error(), "deleted 317 annotations and 3 are left") {
		t.Fatalf("run beside a held transcript = %+v (%d left), %v", got, *got.Remaining, err)
	}
	// The request never waited for the cleanup and can still change the row.
	if _, err := request.Exec(ctx, `UPDATE annotations SET updated_at = now() WHERE type_id = 'metadata.session_scope'`); err != nil {
		t.Fatalf("the request lost to the cleanup: %v", err)
	}
	if err := request.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := SessionScopeCleanup(ctx, pool, true, quietLogger); err != nil || got.Deleted != held || *got.Remaining != 0 {
		t.Fatalf("run after the request = %+v, %v", got, err)
	}
}

// TestSessionScopeCleanupWaitsForAShortRequest finishes by itself when the
// transcript becomes free during the run.
func TestSessionScopeCleanupWaitsForAShortRequest(t *testing.T) {
	ctx := context.Background()
	pool, owner, transcript := sessionScopeDatabase(t)
	seedHeldRows(t, pool, owner, 5, 2)
	request := holdTranscript(t, pool, transcript)
	released := make(chan error, 1)
	go func() {
		time.Sleep(3 * sessionScopePassPause)
		released <- request.Commit(ctx)
	}()
	if got, err := SessionScopeCleanup(ctx, pool, true, quietLogger); err != nil || got.Deleted != 5 || *got.Remaining != 0 {
		t.Fatalf("cleanup = %+v, %v", got, err)
	}
	if err := <-released; err != nil {
		t.Fatal(err)
	}
}

// TestSessionScopeCleanupReportsAfterALostConnection cuts every connection
// after the first batch. The run ends with an error and the right totals.
func TestSessionScopeCleanupReportsAfterALostConnection(t *testing.T) {
	ctx := context.Background()
	pool, owner, _ := sessionScopeDatabase(t)
	const rows = 5 * sessionScopeBatchSize
	insertSessionScopeRows(t, pool, owner, "cut-", rows)
	// The job's own pool has one connection, so the cut always hits it.
	cfg := pool.Config()
	cfg.MaxConns = 1
	cfg.ConnConfig.RuntimeParams["application_name"] = "session-scope-cleanup"
	job, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer job.Close()
	cut := make(chan error, 1)
	go func() {
		for n := rows; n == rows; time.Sleep(5 * time.Millisecond) {
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM annotations WHERE type_id = 'metadata.session_scope'`).Scan(&n); err != nil {
				cut <- err
				return
			}
		}
		_, err := pool.Exec(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE application_name = 'session-scope-cleanup'`)
		cut <- err
	}()
	got, err := SessionScopeCleanup(ctx, job, true, quietLogger)
	if cutErr := <-cut; cutErr != nil {
		t.Fatal(cutErr)
	}
	if err == nil || got.Deleted == 0 || got.Remaining == nil || got.Deleted+*got.Remaining != rows {
		t.Fatalf("run with a cut connection = %+v, %v", got, err)
	}
}

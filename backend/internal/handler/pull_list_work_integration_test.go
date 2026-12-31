//go:build integration

package handler

import (
	"context"
	_ "embed"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

//go:embed testdata/pull_list_work.yaml
var pullListWorkYAML []byte

type pullListWorkRead string

const (
	pullWorkList  pullListWorkRead = "list"
	pullWorkTotal pullListWorkRead = "total"
	pullWorkByIDs pullListWorkRead = "by_ids"
)

type pullListWorkFixture struct {
	Library struct {
		Shared      int    `yaml:"transcripts_shared"`
		Own         int    `yaml:"transcripts_own"`
		Collectives int    `yaml:"collectives"`
		Annotations int    `yaml:"annotations_each"`
		WorkMem     string `yaml:"work_mem"`
	} `yaml:"library"`
	RequiredNames []string `yaml:"required_names"`
	Cases         []struct {
		Name        string           `yaml:"name"`
		Read        pullListWorkRead `yaml:"read"`
		Collectives bool             `yaml:"collectives"`
		Limit       int32            `yaml:"limit"`
		Offset      int32            `yaml:"offset"`
		Returns     int64            `yaml:"returns"`
		RowsAtMost  float64          `yaml:"rows_at_most"`
	} `yaml:"cases"`
}

func loadPullListWorkFixture(t *testing.T) pullListWorkFixture {
	t.Helper()
	f, err := decodeFixtureDocument[pullListWorkFixture](pullListWorkYAML)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, c := range f.Cases {
		names = append(names, c.Name)
	}
	if len(names) == 0 || !slices.Equal(names, f.RequiredNames) {
		t.Fatalf("the fixture holds the cases %v, want %v", names, f.RequiredNames)
	}
	return f
}

// planStep is the part of an EXPLAIN (ANALYZE, FORMAT JSON) step that says how
// much it did. PostgreSQL gives the rows as an average per loop.
type planStep struct {
	Rows            float64    `json:"Actual Rows"`
	Loops           float64    `json:"Actual Loops"`
	RemovedByFilter float64    `json:"Rows Removed by Filter"`
	RemovedByJoin   float64    `json:"Rows Removed by Join Filter"`
	RemovedByCheck  float64    `json:"Rows Removed by Index Recheck"`
	Steps           []planStep `json:"Plans"`
}

// handled is every row the step and the steps below it produced or threw away,
// and one for each time a step ran, so a step repeated for nothing counts too.
func (s planStep) handled() float64 {
	total := s.Loops * (1 + s.Rows + s.RemovedByFilter + s.RemovedByJoin + s.RemovedByCheck)
	for _, step := range s.Steps {
		total += step.handled()
	}
	return total
}

// explainedReads runs each generated statement after asking PostgreSQL how it
// carried the same statement out, so the plan measured is the plan served.
type explainedReads struct {
	pgx.Tx
	t       *testing.T
	handled float64
}

func (e *explainedReads) explain(ctx context.Context, sql string, args []any) {
	e.t.Helper()
	var plans []struct {
		Plan planStep `json:"Plan"`
	}
	var raw []byte
	if err := e.Tx.QueryRow(ctx, "EXPLAIN (ANALYZE, TIMING OFF, FORMAT JSON) "+sql, args...).Scan(&raw); err != nil {
		e.t.Fatalf("explain: %v", err)
	}
	if err := json.Unmarshal(raw, &plans); err != nil || len(plans) != 1 || plans[0].Plan.Loops == 0 {
		e.t.Fatalf("the plan does not say what it did: %v\n%s", err, raw)
	}
	e.handled = plans[0].Plan.handled()
}

func (e *explainedReads) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	e.explain(ctx, sql, args)
	return e.Tx.Query(ctx, sql, args...)
}

func (e *explainedReads) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	e.explain(ctx, sql, args)
	return e.Tx.QueryRow(ctx, sql, args...)
}

// TestPullListsHandleABoundedNumberOfRows seeds a library with many shares and
// bounds the rows each pull read handles, not the time it takes. The bounds fail
// when a page counts annotations for rows it does not return, when the shares are
// searched again for each transcript, and when a few ids read every share.
func TestPullListsHandleABoundedNumberOfRows(t *testing.T) {
	ctx := context.Background()
	pool := govTestPool(t)
	t.Cleanup(pool.Close)
	f := loadPullListWorkFixture(t)

	// Everything happens in one transaction that is rolled back.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(ctx) })
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	id := func(sql string, args ...any) (out pgtype.UUID) {
		t.Helper()
		if err := tx.QueryRow(ctx, sql, args...).Scan(&out); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return out
	}

	run := "pull-work-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	person := `INSERT INTO users (github_id, github_username, provider_user_id) VALUES ($1, $2::text, $2::text) RETURNING id`
	reader, author := id(person, 982101, run+"-reader"), id(person, 982102, run+"-author")
	exec(`SET LOCAL session_replication_role = replica`)
	exec(`INSERT INTO groups (name, created_by, data_access, acceptance_mode, linked_github_org)
		SELECT $1::text || n, $2, 'contributors', 'curated', $1::text || n FROM generate_series(1, $3::int) n`, run+"-", author, f.Library.Collectives)
	exec(`INSERT INTO group_members (group_id, user_id, role, origin) SELECT id, $1, 'contributor', 'legacy' FROM groups WHERE created_by = $2`, reader, author)
	for _, part := range []struct {
		owner      pgtype.UUID
		visibility string
		count      int
	}{{author, "shared", f.Library.Shared}, {reader, "private", f.Library.Own}} {
		exec(`INSERT INTO transcripts (owner_id, local_id, title, visibility, model_provider, model_name, blob_key, blob_size_bytes, schema_version, content_hash, wrapped_data_key, encryption_algorithm, key_version, project_hash, published_at)
			SELECT $1, $2::text || n, 'title', $3::text, 'claude-code', 'm', 'blob/' || $2::text || $3::text || n, 1, '0.1.0', 'hash', 'fixture-wrapped-data-key', 'aes-256-gcm-random-nonce-v1', 1, $4, now() - n * interval '1 minute'
			FROM generate_series(1, $5::int) n`, part.owner, run+"-", part.visibility, fixtureProjectHash(run), part.count)
	}
	// The planner weighs how the rows lie on disk, so they are written in one
	// fixed order: without it a second run in the same database can pick a plan
	// that hides the mistake.
	exec(`INSERT INTO transcript_shares (transcript_id, group_id, status) SELECT t.id, g.id, 'approved' FROM transcripts t, groups g WHERE t.owner_id = $1 AND g.created_by = $1 ORDER BY t.id, g.id`, author)
	exec(`INSERT INTO annotations (content_hash, owner_id, target_kind, entry_session_id, entry_index, type_id, value, annotator_kind)
		SELECT t.id::text || n, t.owner_id, 'entry', t.local_id, n, 'quality', 'x', 'agent' FROM transcripts t, generate_series(1, $3::int) n WHERE t.owner_id IN ($1, $2)`, author, reader, f.Library.Annotations)
	exec(`SET LOCAL session_replication_role = origin`)
	for _, table := range []string{"transcripts", "groups", "group_members", "transcript_shares", "annotations"} {
		exec(`ANALYZE ` + table)
	}
	exec(`SET LOCAL hash_mem_multiplier = 1`)
	exec(`SET LOCAL max_parallel_workers_per_gather = 0`)
	exec(`SELECT set_config('work_mem', $1, true)`, f.Library.WorkMem)

	ids := func(sql string, args ...any) []pgtype.UUID {
		t.Helper()
		rows, err := tx.Query(ctx, sql, args...)
		if err != nil {
			t.Fatal(err)
		}
		out, err := pgx.CollectRows(rows, pgx.RowTo[pgtype.UUID])
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	collectives := ids(`SELECT id FROM groups WHERE created_by = $1`, author)

	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			reads := &explainedReads{Tx: tx, t: t}
			queries := sqlc.New(reads)
			var returned int64
			counted := int64(f.Library.Annotations)
			var err error
			switch {
			case c.Read == pullWorkList && c.Collectives:
				var rows []sqlc.ListPullableTranscriptsInCollectiveRow
				rows, err = queries.ListPullableTranscriptsInCollective(ctx, sqlc.ListPullableTranscriptsInCollectiveParams{UserID: reader, Collectives: collectives, PageLimit: c.Limit, PageOffset: c.Offset})
				returned = int64(len(rows))
				for _, row := range rows {
					counted = min(counted, row.AnnotationCount)
				}
			case c.Read == pullWorkList:
				var rows []sqlc.ListPullableTranscriptsRow
				rows, err = queries.ListPullableTranscripts(ctx, sqlc.ListPullableTranscriptsParams{UserID: reader, Limit: c.Limit, Offset: c.Offset})
				returned = int64(len(rows))
				for _, row := range rows {
					counted = min(counted, row.AnnotationCount)
				}
			case c.Read == pullWorkTotal && c.Collectives:
				returned, err = queries.CountPullableTranscriptsInCollective(ctx, sqlc.CountPullableTranscriptsInCollectiveParams{UserID: reader, Collectives: collectives})
			case c.Read == pullWorkTotal:
				returned, err = queries.CountPullableTranscripts(ctx, reader)
			case c.Read == pullWorkByIDs && !c.Collectives:
				var rows []sqlc.ListPullableTranscriptsByIDsRow
				asked := ids(`SELECT id FROM transcripts WHERE owner_id = $1 ORDER BY published_at LIMIT $2`, author, c.Limit)
				rows, err = queries.ListPullableTranscriptsByIDs(ctx, sqlc.ListPullableTranscriptsByIDsParams{UserID: reader, TranscriptIds: asked})
				returned = int64(len(rows))
			default:
				t.Fatalf("unknown read %q", c.Read)
			}
			if err != nil {
				t.Fatal(err)
			}
			if returned != c.Returns || counted != int64(f.Library.Annotations) {
				t.Fatalf("the read answered %d with %d annotations on a row, want %d with %d", returned, counted, c.Returns, f.Library.Annotations)
			}
			if reads.handled > c.RowsAtMost {
				t.Fatalf("PostgreSQL handled %.0f rows, want at most %.0f", reads.handled, c.RowsAtMost)
			}
		})
	}
}

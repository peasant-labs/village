//go:build integration

package handler

// Deterministic discovery pagination against real PostgreSQL. These pin the two
// guarantees the ordering + snapshot change exists to provide on
// GET /api/v1/transcripts:
//
//  1. Rows that tie on the user-selected primary sort column take a stable,
//     unique position across repeated reads and adjacent offset pages, because
//     every ORDER BY ends with the unique primary key (t.id). Ambiguous SQL order
//     could otherwise duplicate, omit, or reorder a tied row between pages.
//  2. The total and the returned page describe ONE database snapshot: the count
//     and the page read run in one read-only REPEATABLE READ transaction, so a
//     publish committed by another connection between the two reads cannot make
//     the count disagree with the page.
//
//	TEST_DATABASE_URL="postgres://test:test@localhost:5432/village_test?sslmode=disable" \
//	  go test -tags=integration -race ./internal/handler/...

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/peasant-labs/schema"
	"github.com/peasant-labs/village/backend/internal/database"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

// discoveryRow is one controllable transcript in the shared discovery dataset.
// Optional metric pointers are nil to insert SQL NULL and exercise NULLS LAST.
type discoveryRow struct {
	Name          string `yaml:"name"`
	ID            string `yaml:"id"`
	Visibility    string `yaml:"visibility"`
	PublishedAtMs int64  `yaml:"publishedAtMs"`
	TurnCount     *int32 `yaml:"turnCount"`
	TokenCount    *int32 `yaml:"tokenCount"`
	TokensIn      *int64 `yaml:"tokensIn"`
	TokensOut     *int64 `yaml:"tokensOut"`
	DurationMs    *int64 `yaml:"durationMs"`
}

// discoveryCase is one anonymous read of the shared dataset with an exact
// expectation: the ordered ids for the requested page plus the wire metadata the
// response must preserve — total, the echoed page, and the echoed per_page.
type discoveryCase struct {
	Name            string   `yaml:"name"`
	Sort            string   `yaml:"sort"`
	Page            int      `yaml:"page"`
	PerPage         int      `yaml:"per_page"`
	ExpectedTotal   int64    `yaml:"expectedTotal"`
	ExpectedPage    int      `yaml:"expectedPage"`
	ExpectedPerPage int      `yaml:"expectedPerPage"`
	ExpectedIDs     []string `yaml:"expectedIds"`
}

// discoveryResponse is the decoded discovery wire under assertion: the ordered
// ids plus the total/page/per_page metadata the endpoint must preserve, and the
// following page's ids carried as next_items.
type discoveryResponse struct {
	IDs     []string
	NextIDs []string
	Total   int64
	Page    int
	PerPage int
}

//go:embed testdata/discovery_pagination/inventory.yaml
var discoveryInventoryYAML []byte

//go:embed testdata/discovery_pagination/cases.yaml
var discoveryCasesYAML []byte

//go:embed testdata/discovery_pagination/snapshot_seed.yaml
var discoverySnapshotSeedYAML []byte

//go:embed testdata/discovery_pagination/token_order.yaml
var discoveryTokenOrderYAML []byte

// discoveryTokenOrderFixture is the token-total ordering corpus: rows that each
// exercise one arm of discoveryTokenTotalSQL, and the order sort=tokens must
// return them in.
type discoveryTokenOrderFixture struct {
	Rows []struct {
		Arm          string `yaml:"arm"`
		discoveryRow `yaml:",inline"`
	} `yaml:"rows"`
	ExpectedOrder []string `yaml:"expectedOrder"`
}

// requiredTokenOrderArms is the deletion guard: every arm of the token total
// must keep a row. A named set, never a count.
var requiredTokenOrderArms = []string{
	"split-both",
	"split-input-only",
	"split-output-only",
	"explicit-zero",
	"legacy-token-count",
	"legacy-wins-over-split",
	"all-absent",
	"tie-published-at",
	"sum-beyond-bigint",
}

// discoveryInsertRow inserts one fully-controlled transcript (explicit id,
// published_at, and optional metrics) attributed to the SYSTEM actor, satisfying
// the migration-026 fail-closed publish trigger. It is the discovery analogue of
// pullInsertTranscript, extended with the columns discovery orders on.
func discoveryInsertRow(t *testing.T, ctx context.Context, pool *pgxpool.Pool, owner pgtype.UUID, row discoveryRow) {
	t.Helper()
	id, err := uuid.Parse(row.ID)
	if err != nil {
		t.Fatalf("discoveryInsertRow %q: parse id %q: %v", row.Name, row.ID, err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("discoveryInsertRow %q: begin: %v", row.Name, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SELECT set_config('app.actor_id', $1, true), set_config('app.transcript_writer_version', '1', true)", database.SystemActorID); err != nil {
		t.Fatalf("discoveryInsertRow %q: declare system actor: %v", row.Name, err)
	}
	hash := schema.ComputeTranscriptHash([]byte(row.Name))
	if _, err := tx.Exec(ctx, `
		INSERT INTO transcripts (
			id, owner_id, local_id, title, visibility, model_provider, model_name,
			blob_key, blob_size_bytes, schema_version, content_hash, wrapped_data_key,
			encryption_algorithm, key_version, published_at, turn_count, token_count, duration_ms,
			project_hash, tokens_in, tokens_out
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21)
	`,
		toPgUUID(id), owner, row.Name, "t-"+row.Name, row.Visibility, "claude-code", "m-"+row.Name,
		"blob/"+row.Name, int64(len(row.Name)), "0.1.0", hash, []byte("fixture-wrapped-data-key"),
		"aes-256-gcm-random-nonce-v1", 1, time.UnixMilli(row.PublishedAtMs), row.TurnCount, row.TokenCount, row.DurationMs,
		fixtureProjectHash(row.Name), row.TokensIn, row.TokensOut,
	); err != nil {
		t.Fatalf("discoveryInsertRow %q: insert: %v", row.Name, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("discoveryInsertRow %q: commit: %v", row.Name, err)
	}
}

// discoveryList runs the REAL ListTranscripts handler as an anonymous caller
// scoped to one owner, returning the ordered transcript ids, the following
// page's ids, and the wire total/page/per_page metadata the endpoint reports.
func discoveryList(t *testing.T, h *Handler, ownerUsername, sort string, page, perPage int) discoveryResponse {
	t.Helper()
	target := fmt.Sprintf("/api/v1/transcripts?owner=%s&page=%d&per_page=%d", ownerUsername, page, perPage)
	if sort != "" {
		target += "&sort=" + sort
	}
	r := httptest.NewRequest(http.MethodGet, target, nil)
	w := httptest.NewRecorder()
	h.ListTranscripts(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("ListTranscripts(%s) status = %d, want 200 (body: %s)", target, w.Code, w.Body.String())
	}
	// Decode the REAL response into the contract's own type and run its
	// validation: every case below therefore also proves the served envelope is
	// exactly schema.VillageTranscriptListResponse, not a lookalike.
	var resp schema.VillageTranscriptListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode list response for %s into schema.VillageTranscriptListResponse: %v\nbody: %s", target, err, w.Body.String())
	}
	if err := resp.Validate(); err != nil {
		t.Fatalf("list response for %s does not satisfy schema.VillageTranscriptListResponse.Validate: %v", target, err)
	}
	ids := make([]string, 0, len(resp.Transcripts))
	for _, row := range resp.Transcripts {
		ids = append(ids, row.Transcript.ID.String())
	}
	nextIDs := make([]string, 0, len(resp.NextItems))
	for _, row := range resp.NextItems {
		nextIDs = append(nextIDs, row.Transcript.ID.String())
	}
	return discoveryResponse{IDs: ids, NextIDs: nextIDs, Total: int64(resp.Total), Page: resp.Page, PerPage: resp.PerPage}
}

func equalIDs(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// TestListTranscripts_DeterministicPagination_RealPostgres proves stable unique
// ordering and membership for every sort mode and page against a dataset built
// entirely from primary-sort ties, and that the private row is filtered.
func TestListTranscripts_DeterministicPagination_RealPostgres(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in -short mode")
	}
	ctx := context.Background()
	pool := govTestPool(t)
	defer pool.Close()

	owner := pullInsertUser(t, ctx, pool, 980801, "discovery-order-owner")
	defer cleanupOwners(t, ctx, pool, owner)

	inventory := loadFixtureRows[discoveryRow](t, discoveryInventoryYAML, 30)
	names := make(map[string]bool, len(inventory))
	ids := make(map[string]bool, len(inventory))
	publicRows := 0
	for _, row := range inventory {
		if row.Visibility == "public" {
			publicRows++
		}
		if row.Name == "" || row.ID == "" {
			t.Fatalf("inventory row missing name/id: %+v", row)
		}
		if names[row.Name] {
			t.Fatalf("duplicate inventory row name %q", row.Name)
		}
		if ids[row.ID] {
			t.Fatalf("duplicate inventory row id %q", row.ID)
		}
		names[row.Name] = true
		ids[row.ID] = true
		discoveryInsertRow(t, ctx, pool, owner, row)
	}

	// Every row (including the private one) is really stored; the anonymous
	// listing below must still exclude the private row (total == publicRows, never
	// present). Derived from the fixture so the expectation moves with it.
	var stored int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM transcripts WHERE owner_id = $1", owner).Scan(&stored); err != nil {
		t.Fatalf("count stored transcripts: %v", err)
	}
	if stored != len(inventory) {
		t.Fatalf("stored transcripts = %d, want %d (fixture insert incomplete)", stored, len(inventory))
	}
	if publicRows >= len(inventory) {
		t.Fatalf("fixture public rows = %d of %d; the visibility-filter assertion needs a private row", publicRows, len(inventory))
	}

	h := &Handler{pool: pool, queries: sqlc.New(pool)}

	cases := loadFixtureRows[discoveryCase](t, discoveryCasesYAML, 11)
	caseNames := make(map[string]bool, len(cases))
	for _, c := range cases {
		if c.Name == "" {
			t.Fatalf("case missing name: %+v", c)
		}
		if caseNames[c.Name] {
			t.Fatalf("duplicate case name %q", c.Name)
		}
		caseNames[c.Name] = true

		got := discoveryList(t, h, "discovery-order-owner", c.Sort, c.Page, c.PerPage)
		if got.Total != c.ExpectedTotal {
			t.Errorf("case %q: total = %d, want %d", c.Name, got.Total, c.ExpectedTotal)
		}
		if got.Page != c.ExpectedPage {
			t.Errorf("case %q: wire page = %d, want %d (the response must echo the requested page)", c.Name, got.Page, c.ExpectedPage)
		}
		if got.PerPage != c.ExpectedPerPage {
			t.Errorf("case %q: wire per_page = %d, want %d (the response must echo the requested page size)", c.Name, got.PerPage, c.ExpectedPerPage)
		}
		if !equalIDs(got.IDs, c.ExpectedIDs) {
			t.Errorf("case %q: ordered ids = %v, want %v", c.Name, got.IDs, c.ExpectedIDs)
		}
		for _, id := range append(append([]string{}, got.IDs...), got.NextIDs...) {
			if id == "00000000-0000-4000-8000-000000000030" {
				t.Errorf("case %q: private row leaked into anonymous listing", c.Name)
			}
		}
	}

	// Adjacent pages of the default sort must partition the full public ordering
	// with no duplicate, omission, or leak, and the first page's next_items must
	// be exactly the second page's rows. Read page 1..2 at the fixture's 25-row
	// page size live and assert the union is every public id exactly once.
	pageOne := discoveryList(t, h, "discovery-order-owner", "", 1, 25)
	pageTwo := discoveryList(t, h, "discovery-order-owner", "", 2, 25)
	union := make(map[string]int)
	for _, id := range append(append([]string{}, pageOne.IDs...), pageTwo.IDs...) {
		union[id]++
	}
	publicTotal := publicRows
	if len(union) != publicTotal {
		t.Errorf("union of adjacent pages had %d distinct ids, want %d (rows duplicated or omitted across pages): %v", len(union), publicTotal, union)
	}
	for id, n := range union {
		if n != 1 {
			t.Errorf("id %s appeared %d times across adjacent pages, want exactly once", id, n)
		}
	}
	if !equalIDs(pageOne.NextIDs, pageTwo.IDs) {
		t.Errorf("page 1 next_items = %v, want page 2 ids %v", pageOne.NextIDs, pageTwo.IDs)
	}
	if len(pageOne.NextIDs) > 25 {
		t.Errorf("page 1 next_items carries %d rows, want at most the page size 25", len(pageOne.NextIDs))
	}
}

// TestListTranscripts_CountPageSnapshot_RealPostgres proves the total and the
// page come from one snapshot. A competing public publish is committed on
// another connection BETWEEN the count and the page read (via the discovery read
// barrier). Under the read-only REPEATABLE READ transaction the page read cannot
// see that late row, so the returned total equals the returned row count and the
// late row is absent. The final stored-count assertion proves the competing
// write really committed mid-flight, so the test is not vacuous: under READ
// COMMITTED the page read would include the late row and the count/page equality
// would fail.
func TestListTranscripts_CountPageSnapshot_RealPostgres(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in -short mode")
	}
	ctx := context.Background()
	pool := govTestPool(t)
	defer pool.Close()

	owner := pullInsertUser(t, ctx, pool, 981001, "discovery-snapshot-owner")
	defer cleanupOwners(t, ctx, pool, owner)

	seed := loadFixtureRows[discoveryRow](t, discoverySnapshotSeedYAML, 3)
	seedNames := make(map[string]bool, len(seed))
	seedIDs := make(map[string]bool, len(seed))
	for _, row := range seed {
		if row.Name == "" || row.ID == "" {
			t.Fatalf("snapshot seed row missing name/id: %+v", row)
		}
		if seedNames[row.Name] {
			t.Fatalf("duplicate snapshot seed row name %q", row.Name)
		}
		if seedIDs[row.ID] {
			t.Fatalf("duplicate snapshot seed row id %q", row.ID)
		}
		seedNames[row.Name] = true
		seedIDs[row.ID] = true
		discoveryInsertRow(t, ctx, pool, owner, row)
	}

	h := &Handler{pool: pool, queries: sqlc.New(pool)}

	lateID := "aaaaaaaa-0000-0000-0000-00000000ffff"
	var once sync.Once
	h.discoveryReadBarrier = func() {
		once.Do(func() {
			discoveryInsertRow(t, ctx, pool, owner, discoveryRow{
				Name: "late", ID: lateID, Visibility: "public", PublishedAtMs: 1700000003000,
			})
		})
	}

	got := discoveryList(t, h, "discovery-snapshot-owner", "", 1, 50)

	if int64(len(got.IDs)) != got.Total {
		t.Errorf("returned %d rows but total = %d; count and page are not one snapshot", len(got.IDs), got.Total)
	}
	if got.Total != 3 {
		t.Errorf("total = %d, want 3 (the count was taken before the competing publish committed)", got.Total)
	}
	for _, id := range got.IDs {
		if id == lateID {
			t.Errorf("late row committed mid-transaction leaked into the REPEATABLE READ page snapshot")
		}
	}

	var stored int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM transcripts WHERE owner_id = $1", owner).Scan(&stored); err != nil {
		t.Fatalf("count stored transcripts: %v", err)
	}
	if stored != 4 {
		t.Fatalf("stored transcripts = %d, want 4; the barrier's competing publish did not commit, so the snapshot test is vacuous", stored)
	}
}

// TestListTranscripts_TokenTotalOrder_RealPostgres proves sort=tokens orders by
// the stored token total (token_count, else tokens_in plus tokens_out) rather
// than by token_count alone, which a publish leaves NULL. Every arm of the
// total has a row, and the exact order is stated in the fixture.
func TestListTranscripts_TokenTotalOrder_RealPostgres(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in -short mode")
	}
	ctx := context.Background()
	pool := govTestPool(t)
	defer pool.Close()

	owner := pullInsertUser(t, ctx, pool, 980803, "discovery-token-order-owner")
	defer cleanupOwners(t, ctx, pool, owner)

	fixture, err := decodeFixtureDocument[discoveryTokenOrderFixture](discoveryTokenOrderYAML)
	if err != nil {
		t.Fatalf("load the token order fixture: %v", err)
	}
	arms, idOf := map[string]bool{}, map[string]string{}
	for _, row := range fixture.Rows {
		if row.Name == "" || idOf[row.Name] != "" {
			t.Fatalf("token order row has an empty or repeated name %q", row.Name)
		}
		arms[row.Arm], idOf[row.Name] = true, row.ID
		discoveryInsertRow(t, ctx, pool, owner, row.discoveryRow)
	}
	for _, arm := range requiredTokenOrderArms {
		if !arms[arm] {
			t.Fatalf("token order fixture omits required arm %q", arm)
		}
	}
	want := make([]string, 0, len(fixture.ExpectedOrder))
	for _, name := range fixture.ExpectedOrder {
		id, ok := idOf[name]
		if !ok {
			t.Fatalf("expectedOrder names %q, which is not a row", name)
		}
		want = append(want, id)
	}
	if len(want) != len(fixture.Rows) {
		t.Fatalf("expectedOrder lists %d rows of %d; every row must have a stated position", len(want), len(fixture.Rows))
	}

	h := &Handler{pool: pool, queries: sqlc.New(pool)}
	got := discoveryList(t, h, "discovery-token-order-owner", "tokens", 1, 25)
	if !equalIDs(got.IDs, want) {
		t.Fatalf("sort=tokens order = %v, want %v", got.IDs, want)
	}
}

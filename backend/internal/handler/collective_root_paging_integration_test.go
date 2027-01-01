//go:build integration

package handler

// Root-session paging of a collective's transcripts, through the real
// ListGroupTranscripts and GetGroupTranscriptStats statements and through
// GET /collectives/{id}, flat and grouped. The cases live in
// testdata/collective-root-paging.yaml, which the frontend fold test reads too.
//
// Submissions are seeded as share attempts with explicit recorded_at values;
// transcript_shares is never written, the derivation trigger maintains it.
// No write runs between the reads of one check, so the list and the stats see
// the same rows. A concurrent write between the two statements of one request
// is the residual risk this test does not cover.

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/peasant-labs/schema"

	"github.com/peasant-labs/village/backend/internal/config"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

//go:embed testdata/collective-root-paging.yaml
var collectiveRootPagingYAML []byte

const collectiveRootPagingFixture = "testdata/collective-root-paging.yaml"

type rootPagingRow struct {
	Name                  string  `yaml:"name"`
	Owner                 string  `yaml:"owner"`
	LocalID               string  `yaml:"localId"`
	Parent                *string `yaml:"parent"`
	Visibility            string  `yaml:"visibility"`
	ContributedMinutesAgo int     `yaml:"contributedMinutesAgo"`
	OpensToPublic         bool    `yaml:"opensToPublic"`
}

// rootPagingViewer is a reader of the collective in a case.
type rootPagingViewer string

const (
	rootPagingMember rootPagingViewer = "member"
	rootPagingPublic rootPagingViewer = "public"
)

var rootPagingViewers = []rootPagingViewer{rootPagingMember, rootPagingPublic}

type rootPagingCase struct {
	Name          string                        `yaml:"name"`
	Why           string                        `yaml:"why"`
	Rows          []rootPagingRow               `yaml:"rows"`
	ExpectedOrder map[rootPagingViewer][]string `yaml:"expectedOrder"`
	ExpectedRoots map[rootPagingViewer][]string `yaml:"expectedRoots"`
	// PageFold is read by the client fold test only; it is declared so the
	// strict decoder accepts it.
	PageFold map[rootPagingViewer]map[string][][]string `yaml:"expectedPageFold"`
}

type rootPagingFixture struct {
	RequiredNames []string `yaml:"requiredNames"`
	Cost          struct {
		Families                int   `yaml:"families"`
		Depth                   int   `yaml:"depth"`
		PageSize                int32 `yaml:"pageSize"`
		StatementTimeoutSeconds int   `yaml:"statementTimeoutSeconds"`
	} `yaml:"cost"`
	Cases []rootPagingCase `yaml:"cases"`
}

func loadRootPagingFixture(t *testing.T) rootPagingFixture {
	t.Helper()
	fixture, err := decodeFixtureDocument[rootPagingFixture](collectiveRootPagingYAML)
	if err != nil {
		t.Fatalf("load %s: %v", collectiveRootPagingFixture, err)
	}
	names := make([]string, 0, len(fixture.Cases))
	for _, c := range fixture.Cases {
		if c.Why == "" {
			t.Fatalf("%s case %q has no why", collectiveRootPagingFixture, c.Name)
		}
		for _, viewer := range rootPagingViewers {
			if _, ok := c.ExpectedOrder[viewer]; !ok {
				t.Fatalf("%s case %q states no expectedOrder for viewer %s", collectiveRootPagingFixture, c.Name, viewer)
			}
			if _, ok := c.ExpectedRoots[viewer]; !ok {
				t.Fatalf("%s case %q states no expectedRoots for viewer %s", collectiveRootPagingFixture, c.Name, viewer)
			}
		}
		names = append(names, c.Name)
	}
	required := slices.Clone(fixture.RequiredNames)
	slices.Sort(required)
	slices.Sort(names)
	if !slices.Equal(required, names) {
		t.Fatalf("%s case names differ from requiredNames; restore a missing case or name a new one:\nrequired %v\nactual   %v", collectiveRootPagingFixture, required, names)
	}
	if fixture.Cost.Families <= 0 || fixture.Cost.Depth <= 0 || fixture.Cost.PageSize <= 0 || fixture.Cost.StatementTimeoutSeconds <= 0 {
		t.Fatalf("%s cost parameters must all be positive", collectiveRootPagingFixture)
	}
	return fixture
}

// rootPagingWorld is one seeded case: the collective, the readers, and the
// names of the seeded transcripts by id.
type rootPagingWorld struct {
	group  pgtype.UUID
	member pgtype.UUID
	nameOf map[string]string
}

func seedRootPagingCase(t *testing.T, ctx context.Context, pool *pgxpool.Pool, c rootPagingCase, now time.Time) rootPagingWorld {
	t.Helper()
	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	owners := map[string]pgtype.UUID{
		"a": shareInsertUser(t, ctx, pool, "paging-a-"+suffix),
		"b": shareInsertUser(t, ctx, pool, "paging-b-"+suffix),
	}
	member := shareInsertUser(t, ctx, pool, "paging-member-"+suffix)
	var group pgtype.UUID
	// The collective starts members-only, so the attempts seeded before it
	// turns public record that the public grant does not open them.
	if err := pool.QueryRow(ctx, `
		INSERT INTO groups (name, created_by, acceptance_mode, data_access) VALUES ($1, $2, 'curated', 'members_only') RETURNING id
	`, "paging-"+suffix, member).Scan(&group); err != nil {
		t.Fatalf("create the collective: %v", err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(ctx, "DELETE FROM groups WHERE id = $1", group); err != nil {
			t.Errorf("cleanup collective: %v", err)
		}
		cleanupOwners(t, ctx, pool, owners["a"], owners["b"], member)
	})
	shareAddMember(t, ctx, pool, group, member, "owner")
	shareAddMember(t, ctx, pool, group, owners["a"], "member")
	shareAddMember(t, ctx, pool, group, owners["b"], "member")

	world := rootPagingWorld{group: group, member: member, nameOf: map[string]string{}}
	prefix := uuid.New()
	ids := map[string]pgtype.UUID{}
	for i, row := range c.Rows {
		owner, ok := owners[row.Owner]
		if !ok {
			t.Fatalf("case %q row %q names owner %q; the owners are a and b", c.Name, row.Name, row.Owner)
		}
		if row.Visibility != dbVisibilityShared && row.Visibility != dbVisibilityPublic && row.Visibility != dbVisibilityPrivate {
			t.Fatalf("case %q row %q names visibility %q; the visibilities are public, shared and private", c.Name, row.Name, row.Visibility)
		}
		// Session ids carry the run's suffix, so runs never share a storage key.
		id := shareInsertTranscriptWithID(t, ctx, pool, collectiveOrderRankedID(prefix, i+1), owner, row.LocalID+"-"+suffix, row.Visibility)
		if row.Parent != nil {
			execAsSystem(t, ctx, pool, "UPDATE transcripts SET parent_session_id = $2 WHERE id = $1", id, *row.Parent+"-"+suffix)
		}
		ids[row.Name] = id
		world.nameOf[uuid.UUID(id.Bytes).String()] = row.Name
	}
	submit := func(row rootPagingRow) {
		if _, err := pool.Exec(ctx, `
			INSERT INTO transcript_share_attempts (transcript_id, group_id, event_num, status, recorded_at)
			VALUES ($1, $2, 1, 'approved', $3)
		`, ids[row.Name], group, now.Add(-time.Duration(row.ContributedMinutesAgo)*time.Minute)); err != nil {
			t.Fatalf("submit %q: %v", row.Name, err)
		}
	}
	for _, row := range c.Rows {
		if !row.OpensToPublic {
			submit(row)
		}
	}
	if _, err := pool.Exec(ctx, "UPDATE groups SET data_access = 'public' WHERE id = $1", group); err != nil {
		t.Fatalf("make the collective public: %v", err)
	}
	for _, row := range c.Rows {
		if row.OpensToPublic {
			submit(row)
		}
	}
	return world
}

// rootPagingPages cuts the expected order into pages of pageSize roots.
func rootPagingPages(order, roots []string, pageSize int) [][]string {
	isRoot := map[string]bool{}
	for _, name := range roots {
		isRoot[name] = true
	}
	pages := [][]string{}
	seen := 0
	for _, name := range order {
		if isRoot[name] {
			if seen%pageSize == 0 {
				pages = append(pages, []string{})
			}
			seen++
		}
		pages[len(pages)-1] = append(pages[len(pages)-1], name)
	}
	return pages
}

func rootPagingSizes(roots int) []int {
	sizes := []int{1, 2}
	if roots > 2 {
		sizes = append(sizes, roots)
	}
	return sizes
}

func TestCollectiveRootPaging(t *testing.T) {
	fixture := loadRootPagingFixture(t)
	ctx := context.Background()
	pool := govTestPool(t)
	t.Cleanup(pool.Close)
	h := New(&config.Config{}, pool, nil)
	// The grouped read is served only once its scopes are registered, as the
	// server does at start-up.
	if err := h.registerCollectiveGroupedScopes(); err != nil {
		t.Fatal(err)
	}
	queries := sqlc.New(pool)
	now := time.Now().UTC().Truncate(time.Second)

	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			world := seedRootPagingCase(t, ctx, pool, c, now)
			for _, viewer := range rootPagingViewers {
				t.Run(string(viewer), func(t *testing.T) {
					checkRootPagingViewer(t, ctx, h, queries, world, c, viewer)
				})
			}
		})
	}
}

func checkRootPagingViewer(t *testing.T, ctx context.Context, h *Handler, queries *sqlc.Queries, world rootPagingWorld, c rootPagingCase, viewer rootPagingViewer) {
	order, roots := c.ExpectedOrder[viewer], c.ExpectedRoots[viewer]
	onlyThroughCollectiveIsPublic := viewer == rootPagingPublic
	var viewerID pgtype.UUID
	if viewer == rootPagingMember {
		viewerID = world.member
	}

	stats, err := queries.GetGroupTranscriptStats(ctx, sqlc.GetGroupTranscriptStatsParams{GroupID: world.group, OnlyThroughCollectiveIsPublic: onlyThroughCollectiveIsPublic, ViewerID: viewerID})
	if err != nil {
		t.Fatalf("GetGroupTranscriptStats: %v", err)
	}
	if int(stats.TotalTranscripts) != len(order) || int(stats.TotalRootTranscripts) != len(roots) {
		t.Fatalf("stats = %d transcripts, %d roots; want %d, %d (%s)", stats.TotalTranscripts, stats.TotalRootTranscripts, len(order), len(roots), c.Why)
	}

	var userID *pgtype.UUID
	if viewer == rootPagingMember {
		userID = &world.member
	}
	sizes := rootPagingSizes(len(roots))
	for _, size := range sizes {
		want := rootPagingPages(order, roots, size)
		// One page past the last root answers an empty page with no error.
		want = append(want, []string{})
		seen := map[string]bool{}
		for page, wantRows := range want {
			offset := int32(page * size)
			rows, err := queries.ListGroupTranscripts(ctx, sqlc.ListGroupTranscriptsParams{GroupID: world.group, Limit: int32(size), Offset: offset, ViewerID: viewerID})
			if err != nil {
				t.Fatalf("ListGroupTranscripts size %d offset %d: %v", size, offset, err)
			}
			got := make([]string, 0, len(rows))
			for _, row := range rows {
				name := world.nameOf[uuid.UUID(row.ID.Bytes).String()]
				if seen[name] {
					t.Fatalf("size %d: %q is served on two pages", size, name)
				}
				seen[name] = true
				got = append(got, name)
			}
			if !reflect.DeepEqual(got, wantRows) {
				t.Fatalf("SQL page size %d offset %d = %v; want %v (%s)", size, offset, got, wantRows, c.Why)
			}
			checkRootPagingHTTPPage(t, h, world, userID, size, offset, wantRows, roots, int32(len(roots)), expectedParents(c, order))
		}
		if len(seen) != len(order) {
			t.Fatalf("size %d: the pages served %d rows; the collective lists %d", size, len(seen), len(order))
		}
	}

	// The grouped read states the same root count over the same listed rows.
	grouped := getRootPagingDetail[schema.VillageGroupedCollectiveDetailResponse](t, h, world, userID, "?view=grouped")
	if grouped.Stats.TotalRootTranscripts != stats.TotalRootTranscripts || grouped.Stats.TotalTranscripts != stats.TotalTranscripts {
		t.Fatalf("grouped stats = %d transcripts, %d roots; the flat read states %d, %d", grouped.Stats.TotalTranscripts, grouped.Stats.TotalRootTranscripts, stats.TotalTranscripts, stats.TotalRootTranscripts)
	}
}

// expectedParents maps each listed row to the name of the row its
// parent_transcript_id must name: the listed row of the same owner whose
// localId the row names as its parent, or "" (null on the wire) when there is
// none. A seed root therefore expects null, and so does a row naming itself
// (the server never names a row its own parent); a row in a longer cycle names
// its listed cycle neighbour, because the server resolves every readable parent.
func expectedParents(c rootPagingCase, listed []string) map[string]string {
	isListed := map[string]bool{}
	for _, name := range listed {
		isListed[name] = true
	}
	parents := map[string]string{}
	for _, row := range c.Rows {
		if !isListed[row.Name] {
			continue
		}
		parents[row.Name] = ""
		if row.Parent == nil {
			continue
		}
		for _, p := range c.Rows {
			if p.Name != row.Name && p.Owner == row.Owner && p.LocalID == *row.Parent && isListed[p.Name] {
				parents[row.Name] = p.Name
			}
		}
	}
	return parents
}

// checkRootPagingHTTPPage reads one page through GET /collectives/{id} and
// checks only what the wire states: the rows and their order, the root count,
// each row's parent_transcript_id against the parent the case's rows name, and
// that every non-root row's parent is on the page. The fold itself is the
// frontend test's; it is not restated here.
func checkRootPagingHTTPPage(t *testing.T, h *Handler, world rootPagingWorld, userID *pgtype.UUID, size int, offset int32, wantRows, roots []string, totalRoots int32, parents map[string]string) {
	t.Helper()
	detail := getRootPagingDetail[schema.VillageCollectiveDetailResponse](t, h, world, userID, fmt.Sprintf("?limit=%d&offset=%d", size, offset))
	if detail.Stats.TotalRootTranscripts != totalRoots {
		t.Fatalf("GET offset %d: total_root_transcripts = %d; want %d", offset, detail.Stats.TotalRootTranscripts, totalRoots)
	}
	isRoot := map[string]bool{}
	for _, name := range roots {
		isRoot[name] = true
	}
	onPage := map[schema.TranscriptID]bool{}
	got := make([]string, 0, len(detail.Transcripts))
	rootsOnPage := int32(0)
	for _, row := range detail.Transcripts {
		onPage[row.ID] = true
		name := world.nameOf[string(row.ID)]
		got = append(got, name)
		if isRoot[name] {
			rootsOnPage++
		}
		if row.ContributedAt.IsZero() {
			t.Fatalf("GET offset %d: %q has no contributed_at", offset, name)
		}
	}
	if !reflect.DeepEqual(got, wantRows) {
		t.Fatalf("GET size %d offset %d = %v; want %v", size, offset, got, wantRows)
	}
	for _, row := range detail.Transcripts {
		name := world.nameOf[string(row.ID)]
		gotParent := ""
		if row.ParentTranscriptID != nil {
			gotParent = world.nameOf[string(*row.ParentTranscriptID)]
			if gotParent == "" {
				gotParent = "unknown id " + string(*row.ParentTranscriptID)
			}
		}
		if gotParent != parents[name] {
			t.Fatalf("GET offset %d: %q names parent_transcript_id %q; want %q (empty is null)", offset, name, gotParent, parents[name])
		}
		if isRoot[name] {
			continue
		}
		if row.ParentTranscriptID == nil || !onPage[*row.ParentTranscriptID] {
			t.Fatalf("GET offset %d: child %q names parent %v, which is not on its page", offset, name, row.ParentTranscriptID)
		}
	}
	if len(wantRows) > 0 && offset+rootsOnPage > totalRoots {
		t.Fatalf("GET offset %d: %d roots on the page run past the %d roots", offset, rootsOnPage, totalRoots)
	}
	if rootsOnPage < int32(size) && len(wantRows) > 0 && offset+rootsOnPage != totalRoots {
		t.Fatalf("GET offset %d: the last page ends at root %d; the collective has %d", offset, offset+rootsOnPage, totalRoots)
	}
}

// getRootPagingDetail reads GET /collectives/{id} as the case's reader (a
// member, or nobody signed in) and decodes it into the contract type, which
// must validate.
func getRootPagingDetail[T interface{ Validate() error }](t *testing.T, h *Handler, world rootPagingWorld, userID *pgtype.UUID, query string) T {
	t.Helper()
	r := chi.NewRouter()
	r.Get("/collectives/{id}", h.GetGroup)
	target := fmt.Sprintf("/collectives/%s%s", uuid.UUID(world.group.Bytes).String(), query)
	ctx := context.Background()
	if userID != nil {
		ctx = context.WithValue(ctx, UserContextKey, &AuthUser{ID: uuid.UUID(userID.Bytes), Username: "paging-member"})
	}
	req := httptest.NewRequest(http.MethodGet, target, nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s answered %d: %s", target, rec.Code, rec.Body.String())
	}
	var body T
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode GET %s: %v", target, err)
	}
	if err := body.Validate(); err != nil {
		t.Fatalf("GET %s does not validate against the contract: %v", target, err)
	}
	return body
}

// TestCollectiveRootPagingCost seeds the fixture's chains in one collective and
// reads the first page and the stats under a statement timeout. It fails when
// a read does not finish in time (a runaway recursion), not on a wall-clock
// bound; the query plans are recorded separately as evidence.
func TestCollectiveRootPagingCost(t *testing.T) {
	fixture := loadRootPagingFixture(t)
	ctx := context.Background()
	pool := govTestPool(t)
	// Closed after the row cleanup below, which t.Cleanup runs last-in first-out.
	t.Cleanup(pool.Close)
	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	owner := shareInsertUser(t, ctx, pool, "paging-cost-"+suffix)
	var group pgtype.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO groups (name, created_by, acceptance_mode) VALUES ($1, $2, 'curated') RETURNING id
	`, "paging-cost-"+suffix, owner).Scan(&group); err != nil {
		t.Fatalf("create the collective: %v", err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(ctx, "DELETE FROM groups WHERE id = $1", group); err != nil {
			t.Errorf("cleanup collective: %v", err)
		}
		cleanupOwners(t, ctx, pool, owner)
	})
	shareAddMember(t, ctx, pool, group, owner, "owner")

	families, depth := fixture.Cost.Families, fixture.Cost.Depth
	// One generated statement: family f, level d has local id "f-d" and names
	// "f-(d-1)" as its parent; level 0 is the family's root.
	execAsSystem(t, ctx, pool, `
		INSERT INTO transcripts (owner_id, local_id, title, visibility, model_provider, model_name, blob_key,
		                         blob_size_bytes, schema_version, content_hash, wrapped_data_key, encryption_algorithm,
		                         key_version, project_hash, parent_session_id)
		SELECT $1, f || '-' || d, 'cost', 'shared', 'claude-code', 'm', 'blob/cost/' || $5::text || '/' || f || '-' || d,
		       1, '0.1.0', md5($5::text || f || '-' || d), 'fixture-wrapped-data-key'::bytea, 'aes-256-gcm-random-nonce-v1',
		       1, $4, CASE WHEN d = 0 THEN NULL ELSE f || '-' || (d - 1) END
		FROM generate_series(1, $2::int) AS f, generate_series(0, $3::int - 1) AS d
	`, owner, families, depth, fixtureProjectHash("cost-"+suffix), suffix)
	if _, err := pool.Exec(ctx, `
		INSERT INTO transcript_share_attempts (transcript_id, group_id, event_num, status, recorded_at)
		SELECT t.id, $2, 1, 'approved', now() - (row_number() OVER (ORDER BY t.local_id)) * interval '1 second'
		FROM transcripts t WHERE t.owner_id = $1
	`, owner, group); err != nil {
		t.Fatalf("submit the generated rows: %v", err)
	}

	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, fmt.Sprintf("SET statement_timeout = '%ds'", fixture.Cost.StatementTimeoutSeconds)); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = conn.Exec(ctx, "RESET statement_timeout") }()
	q := sqlc.New(conn)
	stats, err := q.GetGroupTranscriptStats(ctx, sqlc.GetGroupTranscriptStatsParams{GroupID: group})
	if err != nil {
		t.Fatalf("GetGroupTranscriptStats over %d rows: %v", families*depth, err)
	}
	if int(stats.TotalTranscripts) != families*depth || int(stats.TotalRootTranscripts) != families {
		t.Fatalf("stats = %d transcripts, %d roots; want %d, %d", stats.TotalTranscripts, stats.TotalRootTranscripts, families*depth, families)
	}
	rows, err := q.ListGroupTranscripts(ctx, sqlc.ListGroupTranscriptsParams{GroupID: group, Limit: fixture.Cost.PageSize, Offset: 0, ViewerID: owner})
	if err != nil {
		t.Fatalf("ListGroupTranscripts over %d rows: %v", families*depth, err)
	}
	if want := int(fixture.Cost.PageSize) * depth; len(rows) != want {
		t.Fatalf("first page holds %d rows; want %d roots with %d rows each", len(rows), fixture.Cost.PageSize, depth)
	}
}

//go:build integration

package database

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/peasant-labs/schema"
	"gopkg.in/yaml.v3"

	"github.com/peasant-labs/village/backend/internal/database/queryplan"
)

// Guards for the functions of the collective policy (migration 059): seven
// facts, three row functions and the wrapper that reads the consent record.
// The comparison of each with the Go policy lives in
// internal/collectiveaccess (sql_policy_integration_test.go), next to the shared
// fixtures.

const (
	migrationBoundary058 migrationTestBoundary = 58
	migrationBoundary059 migrationTestBoundary = 59
)

const (
	collectiveAccessPolicyUpFile   = "migrations/059_collective_access_policy.up.sql"
	collectiveAccessPolicyDownFile = "migrations/059_collective_access_policy.down.sql"
)

// collectiveAccessPolicyFunctions is each function of migration 059, by its
// catalog signature.
var collectiveAccessPolicyFunctions = []string{
	"public.principal_owns_collective(text)",
	"public.principal_is_member(text)",
	"public.collective_read_setting_is_known(text)",
	"public.collective_is_public(text)",
	"public.transcript_is_shared(text)",
	"public.transcript_is_public(text)",
	"public.transcript_is_shared_or_public(text)",
	"public.collective_allows_read_transcript_from_facts(text, text, text, boolean)",
	"public.collective_allows_pull_transcript(text, text, text)",
	"public.collective_allows_list_transcript_globally(text, text, text)",
	"public.collective_allows_read_transcript(text, text, text, uuid, uuid)",
}

// collectiveAccessPolicyFunctionNames is the name of each function of migration
// 059, as a plan shows a call of it.
func collectiveAccessPolicyFunctionNames() []string {
	var names []string
	for _, signature := range collectiveAccessPolicyFunctions {
		name := strings.TrimPrefix(signature, "public.")
		names = append(names, name[:strings.Index(name, "(")])
	}
	return names
}

//go:embed testdata/migration-059-collective-access-policy.yaml
var migration059YAML []byte

const migration059File = "testdata/migration-059-collective-access-policy.yaml"

var requiredMigration059Pairs = []string{"consented", "submitted-before-switch", "before-consent-record"}

type migration059Pair struct {
	Name   string `yaml:"name"`
	NoRole bool   `yaml:"no_role"`
	Member bool   `yaml:"member"`
}

//go:embed testdata/collective-access-policy-inlining.yaml
var inliningPredicatesYAML []byte

const inliningPredicatesFile = "testdata/collective-access-policy-inlining.yaml"

var requiredInliningPredicates = []string{"read-transcript-with-a-fact", "read-transcript-from-the-consent-record", "pull-transcript", "list-transcript-globally"}

type inliningPredicate struct {
	Name        string `yaml:"name"`
	Predicate   string `yaml:"predicate"`
	ConsentCall bool   `yaml:"consent_call"`
}

func loadInliningPredicates(t *testing.T) []inliningPredicate {
	t.Helper()
	var doc struct {
		Predicates []inliningPredicate `yaml:"predicates"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(inliningPredicatesYAML))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("decode %s (an unknown key fails on purpose): %v", inliningPredicatesFile, err)
	}
	var names []string
	for _, p := range doc.Predicates {
		names = append(names, p.Name)
	}
	want := slices.Clone(requiredInliningPredicates)
	slices.Sort(names)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("%s has predicates %v, requiredInliningPredicates requires exactly %v", inliningPredicatesFile, names, want)
	}
	return doc.Predicates
}

func loadMigration059Pairs(t *testing.T) []migration059Pair {
	t.Helper()
	var doc struct {
		Pairs []migration059Pair `yaml:"pairs"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(migration059YAML))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("decode %s (an unknown key fails on purpose): %v", migration059File, err)
	}
	var names []string
	for _, p := range doc.Pairs {
		names = append(names, p.Name)
	}
	want := slices.Clone(requiredMigration059Pairs)
	slices.Sort(names)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("%s has pairs %v, requiredMigration059Pairs requires exactly %v; the seed of the lifecycle case makes those pairs", migration059File, names, want)
	}
	return doc.Pairs
}

// policySeed writes rows through plain SQL, with the triggers on, so each
// share gets its consent from the read setting at the moment of its insert.
type policySeed struct {
	t     *testing.T
	ctx   context.Context
	pool  *pgxpool.Pool
	owner string
}

func newPolicySeed(t *testing.T, pool *pgxpool.Pool) *policySeed {
	t.Helper()
	ctx := context.Background()
	seed := time.Now().UnixNano()
	var owner string
	if err := pool.QueryRow(ctx,
		`INSERT INTO users (github_id, github_username, provider_user_id) VALUES ($1,$2,$3) RETURNING id::text`,
		seed, fmt.Sprintf("policy-owner-%d", seed), fmt.Sprint(seed)).Scan(&owner); err != nil {
		t.Fatalf("seed the transcript owner: %v", err)
	}
	return &policySeed{t: t, ctx: ctx, pool: pool, owner: owner}
}

func (s *policySeed) transcript(localID string) string {
	s.t.Helper()
	tx, err := s.pool.Begin(s.ctx)
	if err != nil {
		s.t.Fatal(err)
	}
	defer tx.Rollback(s.ctx)
	if _, err := tx.Exec(s.ctx, "SELECT set_config('app.transcript_writer_version','1',true), set_config('app.actor_id',$1,true)", SystemActorID); err != nil {
		s.t.Fatal(err)
	}
	var id string
	if err := tx.QueryRow(s.ctx, `
		INSERT INTO transcripts (owner_id, local_id, title, visibility, model_provider, blob_key, schema_version, project_hash, wrapped_data_key, encryption_algorithm, key_version)
		VALUES ($1,$2,'seed','shared','claude-code',$3,'1','c4e19a2f0b73',decode('01','hex'),'aes-256-gcm-random-nonce-v1',1)
		RETURNING id::text`, s.owner, localID, "transcripts/"+uuid.NewString()+".bin").Scan(&id); err != nil {
		s.t.Fatalf("seed transcript %s: %v", localID, err)
	}
	if err := tx.Commit(s.ctx); err != nil {
		s.t.Fatal(err)
	}
	return id
}

func (s *policySeed) collective(name, dataAccess string) string {
	s.t.Helper()
	var id string
	if err := s.pool.QueryRow(s.ctx, `INSERT INTO groups (name, created_by, data_access) VALUES ($1,$2,$3) RETURNING id::text`,
		name, s.owner, dataAccess).Scan(&id); err != nil {
		s.t.Fatalf("seed collective %s: %v", name, err)
	}
	return id
}

func (s *policySeed) setReadSetting(group, dataAccess string) {
	s.t.Helper()
	if _, err := s.pool.Exec(s.ctx, `UPDATE groups SET data_access=$2 WHERE id=$1`, group, dataAccess); err != nil {
		s.t.Fatalf("set the read setting of %s to %s: %v", group, dataAccess, err)
	}
}

// submit inserts the next attempt of the pair. It never names the consent
// column: the trigger of migration 058 sets it.
func (s *policySeed) submit(transcript, group, status string) {
	s.t.Helper()
	if _, err := s.pool.Exec(s.ctx, `
		INSERT INTO transcript_share_attempts (transcript_id, group_id, event_num, status)
		SELECT $1, $2, COALESCE(MAX(event_num), 0) + 1, $3
		FROM transcript_share_attempts WHERE transcript_id=$1 AND group_id=$2`, transcript, group, status); err != nil {
		s.t.Fatalf("submit %s for %s in %s: %v", status, transcript, group, err)
	}
}

// submitBeforeConsentRecord inserts an approved attempt with the trigger of
// migration 058 off, in one transaction, as a row from before 058: the column
// takes its default.
func (s *policySeed) submitBeforeConsentRecord(transcript, group string) {
	s.t.Helper()
	tx, err := s.pool.Begin(s.ctx)
	if err != nil {
		s.t.Fatal(err)
	}
	defer tx.Rollback(s.ctx)
	for _, stmt := range []string{
		`ALTER TABLE transcript_share_attempts DISABLE TRIGGER trg_share_attempt_public_policy`,
		fmt.Sprintf(`INSERT INTO transcript_share_attempts (transcript_id, group_id, event_num, status) VALUES ('%s', '%s', 1, 'approved')`,
			uuid.MustParse(transcript), uuid.MustParse(group)),
		`ALTER TABLE transcript_share_attempts ENABLE TRIGGER trg_share_attempt_public_policy`,
	} {
		if _, err := tx.Exec(s.ctx, stmt); err != nil {
			s.t.Fatalf("seed a share from before the consent record (%s): %v", stmt, err)
		}
	}
	if err := tx.Commit(s.ctx); err != nil {
		s.t.Fatal(err)
	}
}

// seedLifecyclePairs makes the three pairs of the lifecycle fixture in one
// collective that ends public.
func seedLifecyclePairs(t *testing.T, pool *pgxpool.Pool) (group string, transcripts map[string]string) {
	t.Helper()
	s := newPolicySeed(t, pool)
	group = s.collective("policy-lifecycle", "members_only")
	transcripts = map[string]string{
		"submitted-before-switch": s.transcript("policy-before-switch"),
		"consented":               s.transcript("policy-consented"),
		"before-consent-record":   s.transcript("policy-before-record"),
	}
	s.submit(transcripts["submitted-before-switch"], group, "approved")
	s.setReadSetting(group, "public")
	s.submit(transcripts["consented"], group, "approved")
	s.submitBeforeConsentRecord(transcripts["before-consent-record"], group)
	return group, transcripts
}

func policyFunctionExists(t *testing.T, pool *pgxpool.Pool, signature string) bool {
	t.Helper()
	var exists bool
	if err := pool.QueryRow(context.Background(),
		`SELECT pg_catalog.to_regprocedure($1) IS NOT NULL`, signature).Scan(&exists); err != nil {
		t.Fatalf("look up %s in the catalog: %v", signature, err)
	}
	return exists
}

func requirePolicyFunctionsReturnBoolean(t *testing.T, pool *pgxpool.Pool, step string) {
	t.Helper()
	for _, signature := range collectiveAccessPolicyFunctions {
		var returnsBoolean bool
		err := pool.QueryRow(context.Background(),
			`SELECT p.prorettype = 'pg_catalog.bool'::pg_catalog.regtype FROM pg_catalog.pg_proc p WHERE p.oid = $1::pg_catalog.regprocedure`,
			signature).Scan(&returnsBoolean)
		if err != nil {
			t.Fatalf("%s: %s is missing; each query that calls it fails at run time (sqlc does not check it): %v", step, signature, err)
		}
		if !returnsBoolean {
			t.Fatalf("%s: %s does not return boolean; a WHERE clause that calls it fails; restore RETURNS boolean in migration 059", step, signature)
		}
	}
}

func shareReadsAnswer(t *testing.T, pool *pgxpool.Pool, group, transcript string, role *string) bool {
	t.Helper()
	var allowed bool
	if err := pool.QueryRow(context.Background(),
		`SELECT collective_allows_read_transcript(g.data_access, $3::text, t.visibility, t.id, g.id)
		   FROM groups g, transcripts t WHERE g.id = $1 AND t.id = $2`,
		group, transcript, role).Scan(&allowed); err != nil {
		t.Fatalf("ask collective_allows_read_transcript for %s in %s: %v", transcript, group, err)
	}
	return allowed
}

func checkLifecycleAnswers(t *testing.T, pool *pgxpool.Pool, step, group string, transcripts map[string]string, pairs []migration059Pair) {
	t.Helper()
	member := "member"
	for _, p := range pairs {
		if got := shareReadsAnswer(t, pool, group, transcripts[p.Name], nil); got != p.NoRole {
			t.Errorf("%s: pair %q, reader with no role: collective_allows_read_transcript = %v, %s wants %v", step, p.Name, got, migration059File, p.NoRole)
		}
		if got := shareReadsAnswer(t, pool, group, transcripts[p.Name], &member); got != p.Member {
			t.Errorf("%s: pair %q, member: collective_allows_read_transcript = %v, %s wants %v", step, p.Name, got, migration059File, p.Member)
		}
	}
}

// migration058State is what migration 059 must leave unchanged: the
// definition of 058's function as the catalog gives it, every attempt row,
// and the answer of 058's function for each pair.
type migration058State struct {
	definition string
	attempts   string
	opens      map[string]bool
}

func readMigration058State(t *testing.T, pool *pgxpool.Pool, group string, transcripts map[string]string) migration058State {
	t.Helper()
	ctx := context.Background()
	st := migration058State{opens: map[string]bool{}}
	if err := pool.QueryRow(ctx,
		`SELECT pg_catalog.pg_get_functiondef('public.share_opens_to_every_reader(uuid, uuid)'::pg_catalog.regprocedure)`).Scan(&st.definition); err != nil {
		t.Fatalf("read the definition of share_opens_to_every_reader: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`SELECT COALESCE(string_agg(row_to_json(a)::text, E'\n' ORDER BY a.transcript_id, a.group_id, a.event_num), '')
		   FROM transcript_share_attempts a`).Scan(&st.attempts); err != nil {
		t.Fatalf("read the attempt rows: %v", err)
	}
	for name, transcript := range transcripts {
		var open bool
		if err := pool.QueryRow(ctx, `SELECT share_opens_to_every_reader($1, $2)`, transcript, group).Scan(&open); err != nil {
			t.Fatalf("ask share_opens_to_every_reader for pair %q: %v", name, err)
		}
		st.opens[name] = open
	}
	return st
}

func execMigrationFile(t *testing.T, pool *pgxpool.Pool, file string) {
	t.Helper()
	body, err := migrationsFS.ReadFile(file)
	if err != nil {
		t.Fatalf("read the embedded %s: %v", file, err)
	}
	if _, err := pool.Exec(context.Background(), string(body)); err != nil {
		t.Fatalf("run %s: %v", file, err)
	}
}

// TestMigration059CollectiveAccessPolicyLifecycle migrates to 058 and seeds three
// shares, one in each consent state; applies 059; reverses it; and applies it
// again. It compares the catalog with itself across the steps and holds no
// copy of the text of migration 058.
func TestMigration059CollectiveAccessPolicyLifecycle(t *testing.T) {
	pairs := loadMigration059Pairs(t)
	pool := newMigrationScratchDatabase(t)

	// 1. Migrate to 058. Seed. Record what 059 must not change.
	migrateTestDatabaseThrough(t, pool, migrationBoundary058)
	group, transcripts := seedLifecyclePairs(t, pool)
	before := readMigration058State(t, pool, group, transcripts)

	// 2. Up to 059.
	migrateTestDatabaseThrough(t, pool, migrationBoundary059)
	requirePolicyFunctionsReturnBoolean(t, pool, "after the up step")
	checkLifecycleAnswers(t, pool, "after the up step", group, transcripts, pairs)

	// 3. Down to 058.
	execMigrationFile(t, pool, collectiveAccessPolicyDownFile)
	for _, signature := range collectiveAccessPolicyFunctions {
		if policyFunctionExists(t, pool, signature) {
			t.Fatalf("after the down step %s still exists", signature)
		}
	}
	var columns int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM information_schema.columns
		WHERE table_name='transcript_share_attempts' AND column_name='submitted_while_public'`).Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if columns != 1 {
		t.Fatalf("after the down step of 059 the consent column of 058 count = %d, want 1; the down step must drop only the functions of 059", columns)
	}
	after := readMigration058State(t, pool, group, transcripts)
	if after.definition != before.definition {
		t.Fatalf("the down step of 059 changed share_opens_to_every_reader:\nbefore:\n%s\nafter:\n%s", before.definition, after.definition)
	}
	if after.attempts != before.attempts {
		t.Fatalf("the down step of 059 changed the attempt rows:\nbefore:\n%s\nafter:\n%s", before.attempts, after.attempts)
	}
	for name, open := range before.opens {
		if after.opens[name] != open {
			t.Fatalf("after the down step share_opens_to_every_reader for pair %q = %v, want %v as before 059", name, after.opens[name], open)
		}
	}

	// 4. Up to 059 again.
	execMigrationFile(t, pool, collectiveAccessPolicyUpFile)
	requirePolicyFunctionsReturnBoolean(t, pool, "after the second up step")
	checkLifecycleAnswers(t, pool, "after the second up step", group, transcripts, pairs)
}

// TestReadTranscriptTakesTheConsentFromTheRecord seeds one pair in each
// consent state and asks, for each role and each visibility, that
// collective_allows_read_transcript with the real ids equals
// collective_allows_read_transcript_from_facts with the answer of
// share_opens_to_every_reader.
func TestReadTranscriptTakesTheConsentFromTheRecord(t *testing.T) {
	ctx := context.Background()
	pool := newMigrationScratchDatabase(t)
	mustRunMigrations(t, pool)
	s := newPolicySeed(t, pool)

	group := s.collective("policy-consent-states", "members_only")
	pairs := map[string]string{}
	pairs["submitted-before-switch"] = s.transcript("states-before-switch")
	s.submit(pairs["submitted-before-switch"], group, "approved")
	s.setReadSetting(group, "public")
	pairs["consented"] = s.transcript("states-consented")
	s.submit(pairs["consented"], group, "approved")
	pairs["pending-while-public"] = s.transcript("states-pending")
	s.submit(pairs["pending-while-public"], group, "pending")
	pairs["withdrawn-after-consent"] = s.transcript("states-withdrawn")
	s.submit(pairs["withdrawn-after-consent"], group, "approved")
	s.submit(pairs["withdrawn-after-consent"], group, "retracted")
	pairs["before-consent-record"] = s.transcript("states-before-record")
	s.submitBeforeConsentRecord(pairs["before-consent-record"], group)

	member, joinRequest := "member", "pending"
	roles := map[string]*string{"no role": nil, "member": &member, "join request": &joinRequest}
	opened := 0
	for name, transcript := range pairs {
		for label, role := range roles {
			for _, visibility := range schema.AllVillageTranscriptVisibilities {
				var viaIDs, viaFact bool
				if err := pool.QueryRow(ctx, `
					SELECT collective_allows_read_transcript(g.data_access, $3::text, $4::text, $1::uuid, $2::uuid),
					       collective_allows_read_transcript_from_facts(g.data_access, $3::text, $4::text, share_opens_to_every_reader($1::uuid, $2::uuid))
					  FROM groups g WHERE g.id = $2::uuid`, transcript, group, role, visibility).Scan(&viaIDs, &viaFact); err != nil {
					t.Fatalf("pair %q, %s, %s: %v", name, label, visibility, err)
				}
				if viaIDs != viaFact {
					t.Errorf("pair %q, %s, visibility %s: collective_allows_read_transcript = %v, collective_allows_read_transcript_from_facts with the consent record = %v; collective_allows_read_transcript must pass the transcript and the collective to share_opens_to_every_reader in that order",
						name, label, visibility, viaIDs, viaFact)
				}
				if viaIDs && role == nil && visibility == schema.VillageTranscriptVisibilityShared {
					opened++
				}
			}
		}
	}
	// Without one consented pair the comparison above could hold for a row
	// that never allows a share; require exactly the consented pair to allow.
	if opened != 1 {
		t.Fatalf("a reader with no role is allowed %d shared pairs, want 1 (the consented pair); the seed or the row is wrong", opened)
	}
}

// TestCollectiveAccessPolicyIsInlined fails when the plan of a query shows a call
// of one of the functions of migration 059: it is then opaque to the planner.
// Each row function calls fact functions, so the plan proves that the nested
// calls inline too. The usual cause is a SET clause, or a volatility or strictness
// change. A probe function with a SET clause, made and dropped in one
// transaction that rolls back, proves that the check can fail.
func TestCollectiveAccessPolicyIsInlined(t *testing.T) {
	ctx := context.Background()
	pool := newMigrationScratchDatabase(t)
	mustRunMigrations(t, pool)

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)

	plan := func(predicate string) string {
		t.Helper()
		got, err := queryplan.Explain(ctx, tx, `
			SELECT t.id FROM transcripts t
			  JOIN transcript_share_attempts a ON a.transcript_id = t.id
			  JOIN groups g ON g.id = a.group_id
			  LEFT JOIN group_members gm ON gm.group_id = g.id AND gm.user_id = '00000000-0000-0000-0000-000000000001'
			 WHERE `+predicate)
		if err != nil {
			t.Fatalf("plan a query with %s: %v", predicate, err)
		}
		return got
	}

	for _, c := range loadInliningPredicates(t) {
		got := plan(c.Predicate)
		t.Logf("plan of %s:\n%s", c.Name, got)
		for _, name := range collectiveAccessPolicyFunctionNames() {
			if fn := name + "("; strings.Contains(got, fn) {
				t.Fatalf("the plan of %s calls %s instead of inlining it; remove any SET clause and keep the functions of migration 059 LANGUAGE sql, not STRICT, with schema-qualified operators:\n%s", c.Predicate, fn, got)
			}
		}
		if has := strings.Contains(got, "share_opens_to_every_reader("); has != c.ConsentCall {
			t.Fatalf("the plan of %s shows share_opens_to_every_reader = %v, want %v:\n%s", c.Predicate, has, c.ConsentCall, got)
		}
	}

	if _, err := tx.Exec(ctx, `CREATE FUNCTION pinned_policy_probe(read_setting text, member_role text, visibility text)
		RETURNS boolean LANGUAGE sql IMMUTABLE PARALLEL SAFE SET search_path = pg_catalog, public
		AS $$ SELECT collective_allows_read_transcript_from_facts(read_setting, member_role, visibility, true) $$`); err != nil {
		t.Fatalf("create the pinned probe function: %v", err)
	}
	if pinned := plan("pinned_policy_probe(g.data_access, gm.role, t.visibility)"); !strings.Contains(pinned, "pinned_policy_probe(") {
		t.Fatalf("the plan inlined a function with a SET clause, so this guard cannot detect a pinned function:\n%s", pinned)
	}
}

//go:build integration

package collectiveaccess

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/peasant-labs/schema"
	"github.com/peasant-labs/village/backend/internal/database"
)

// The SQL half of the collective policy, defined by migration 059: each fact
// function must give the same yes or no as its Go fact, and each row function
// the same yes or no as Allows for its action. The SQL driver asks with
// values; it seeds nothing.

const defaultTestDatabaseURL = "postgres://test:test@localhost:5432/village_test?sslmode=disable"

// Values outside each contract set that the loop below also asks about.
const (
	strayRole        = "steward"
	strayReadSetting = "owners_only"
	strayVisibility  = "unlisted"
)

// shareVisibilities is every visibility of the contract and one value outside
// the set.
func shareVisibilities() []string {
	out := []string{strayVisibility}
	for _, v := range schema.AllVillageTranscriptVisibilities {
		out = append(out, string(v))
	}
	return out
}

// newMigratedScratchDatabase creates a private database next to
// TEST_DATABASE_URL, applies every registered migration, and drops it when
// the test ends. It skips when PostgreSQL is unreachable, like the other
// integration tests of this repository.
func newMigratedScratchDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		url = defaultTestDatabaseURL
	}
	base, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL for the policy proof: %v", err)
	}
	adminCfg := base.Copy()
	adminCfg.ConnConfig.Database = "postgres"
	admin, err := pgxpool.NewWithConfig(ctx, adminCfg)
	if err != nil {
		t.Skipf("real PostgreSQL unavailable for the policy proof: %v", err)
	}
	if err := admin.Ping(ctx); err != nil {
		admin.Close()
		t.Skipf("real PostgreSQL unavailable for the policy proof; preflight TEST_DATABASE_URL before trusting this skip: %v", err)
	}
	name := "village_policy_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		admin.Close()
		t.Fatalf("create an isolated database for the policy proof (the TEST_DATABASE_URL user needs CREATEDB): %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		_, _ = admin.Exec(cleanupCtx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
		admin.Close()
	})
	cfg := base.Copy()
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("open the policy proof database %s: %v", name, err)
	}
	t.Cleanup(pool.Close)
	if err := database.RunMigrations(pool); err != nil {
		t.Fatalf("apply every registered migration to %s: %v", name, err)
	}
	return pool
}

// sqlFactArgument names the one stored value that the SQL function of a fact
// reads. A fact with no entry has no SQL function.
type sqlFactArgument uint8

const (
	sqlFactRole sqlFactArgument = iota + 1
	sqlFactReadSetting
	sqlFactVisibility
)

// sqlFacts is each fact that SQL reads, with the value its function takes.
// The name of the function is the String of the fact.
var sqlFacts = map[Fact]sqlFactArgument{
	FactPrincipalIsMember:            sqlFactRole,
	FactPrincipalOwnsCollective:      sqlFactRole,
	FactCollectiveReadSettingIsKnown: sqlFactReadSetting,
	FactCollectiveIsPublic:           sqlFactReadSetting,
	FactTranscriptIsShared:           sqlFactVisibility,
	FactTranscriptIsPublic:           sqlFactVisibility,
	FactTranscriptIsSharedOrPublic:   sqlFactVisibility,
}

// sqlRowFunctions is the row function of each action that a statement asks,
// with its consent argument when it reads one. The name is
// collective_allows_<action>, and _from_facts for the read_transcript row,
// whose statements call the wrapper that reads the consent record of 058.
var sqlRowFunctions = map[Action]string{
	ActionReadTranscript:         "collective_allows_" + ActionReadTranscript.String() + "_from_facts",
	ActionPullTranscript:         "collective_allows_" + ActionPullTranscript.String(),
	ActionListTranscriptGlobally: "collective_allows_" + ActionListTranscriptGlobally.String(),
}

// sqlFact asks PostgreSQL for one fact function. role is nil for a NULL role.
func sqlFact(t *testing.T, pool *pgxpool.Pool, f Fact, role *string, readSetting, visibility string) bool {
	t.Helper()
	var arg any
	switch sqlFacts[f] {
	case sqlFactRole:
		arg = role
	case sqlFactReadSetting:
		arg = readSetting
	case sqlFactVisibility:
		arg = visibility
	default:
		t.Fatalf("fact %s has no SQL function", f)
	}
	var held bool
	if err := pool.QueryRow(context.Background(), `SELECT public.`+f.String()+`($1::text)`, arg).Scan(&held); err != nil {
		t.Fatalf("evaluate %s(%v): %v", f, arg, err)
	}
	return held
}

// The drivers here cast each argument to text. The proof for the column types
// of the production statements (varchar columns, untyped parameters) is the
// plan tests, which PREPARE each real statement: TestPolicyStatementsInlineTheirRows
// and TestGoBuiltPolicyStatementsInlineTheirRows.

// sqlRow asks PostgreSQL for the row function of one action. consent is read
// only for read_transcript; nil passes NULL.
func sqlRow(t *testing.T, pool *pgxpool.Pool, a Action, readSetting string, role *string, visibility string, consent *bool) bool {
	t.Helper()
	fn, ok := sqlRowFunctions[a]
	if !ok {
		t.Fatalf("action %s has no SQL row function", a)
	}
	var allowed bool
	var err error
	if a == ActionReadTranscript {
		err = pool.QueryRow(context.Background(), `SELECT public.`+fn+`($1::text, $2::text, $3::text, $4::boolean)`,
			readSetting, role, visibility, consent).Scan(&allowed)
	} else {
		err = pool.QueryRow(context.Background(), `SELECT public.`+fn+`($1::text, $2::text, $3::text)`,
			readSetting, role, visibility).Scan(&allowed)
	}
	if err != nil {
		t.Fatalf("evaluate %s(%q, %v, %q, %v): %v", fn, readSetting, role, visibility, consent, err)
	}
	return allowed
}

// sqlRole is the role SQL sees: a signed-out principal has no row.
func sqlRole(signedIn bool, role *string) *string {
	if !signedIn {
		return nil
	}
	return role
}

// TestFactsSQLAgreeWithFixture evaluates the fact function of each case of
// the fact fixture that SQL reads.
func TestFactsSQLAgreeWithFixture(t *testing.T) {
	pool := newMigratedScratchDatabase(t)
	asked := FactSet(0)
	for _, c := range loadFactCases(t) {
		f := Fact(c.Fact)
		if _, ok := sqlFacts[f]; !ok {
			continue
		}
		asked |= Facts(f)
		t.Run(c.Name, func(t *testing.T) {
			if got := sqlFact(t, pool, f, sqlRole(c.SignedIn, c.Role), c.ReadSetting, c.Visibility); got != c.Holds {
				t.Errorf("case %q: SQL %s = %v, %s wants %v", c.Name, f, got, factsFile, c.Holds)
			}
		})
	}
	for f := range sqlFacts {
		if !asked.Has(f) {
			t.Errorf("%s has no case of the SQL fact %s", factsFile, f)
		}
	}
}

// TestShareMatrixSQLAgreesWithFixture evaluates the read_transcript row
// function for every share cell, the null cells included. A signed-out
// principal and a principal with no row both pass a NULL role.
func TestShareMatrixSQLAgreesWithFixture(t *testing.T) {
	pool := newMigratedScratchDatabase(t)
	for _, c := range loadReadMatrix(t).ShareCells {
		t.Run(c.Name, func(t *testing.T) {
			if got := sqlRow(t, pool, ActionReadTranscript, c.ReadSetting, sqlRole(c.SignedIn, c.Role), c.Visibility, c.Fact.sqlArg()); got != c.ReadTranscript.Allowed {
				t.Errorf("share cell %q: %s = %v, fixture wants %v", c.Name, sqlRowFunctions[ActionReadTranscript], got, c.ReadTranscript.Allowed)
			}
		})
	}
}

// TestTranscriptMatrixSQLAgreesWithFixture evaluates the pull_transcript and
// list_transcript_globally row functions for every transcript cell.
func TestTranscriptMatrixSQLAgreesWithFixture(t *testing.T) {
	pool := newMigratedScratchDatabase(t)
	for _, c := range loadReadMatrix(t).TranscriptCells {
		t.Run(c.Name, func(t *testing.T) {
			role := sqlRole(c.SignedIn, c.Role)
			for a, want := range map[Action]matrixAnswer{ActionPullTranscript: c.PullTranscript, ActionListTranscriptGlobally: c.ListTranscriptGlobally} {
				if got := sqlRow(t, pool, a, c.ReadSetting, role, c.Visibility, nil); got != want.Allowed {
					t.Errorf("transcript cell %q: %s = %v, fixture wants %v", c.Name, sqlRowFunctions[a], got, want.Allowed)
				}
			}
		})
	}
}

// TestSQLPolicyAgreesWithAllowsOverTheContractSets loops over every read value
// x every role of the contract, plus a NULL role and one value outside each
// set, x every visibility and one outside the set, x both consent values. It
// compares each SQL fact function with its Go fact and each SQL row function
// with Allows. It holds no expected values of its own: a value added to the
// contract fails here until the SQL literal sets and the Go facts handle it
// the same way.
func TestSQLPolicyAgreesWithAllowsOverTheContractSets(t *testing.T) {
	pool := newMigratedScratchDatabase(t)
	reads := []string{strayReadSetting}
	for _, r := range schema.AllVillageCollectiveDataAccessPolicies {
		reads = append(reads, string(r))
	}
	roles := []*string{nil}
	for _, r := range schema.AllVillageCollectiveRoles {
		value := string(r)
		roles = append(roles, &value)
	}
	stray := strayRole
	roles = append(roles, &stray)

	for _, readSetting := range reads {
		for _, role := range roles {
			label := "no row"
			if role != nil {
				label = "role " + *role
			}
			principal := principalOf(true, role)
			collective := collectiveOf(readSetting)
			for _, visibility := range shareVisibilities() {
				transcript := transcriptOf(visibility)
				for _, consent := range []bool{false, true} {
					req := ReadTranscript(principal, collective, transcript, Share{HasPublicReadingConsent: consent})
					held := heldFacts(req)
					for f := range sqlFacts {
						if got := sqlFact(t, pool, f, role, readSetting, visibility); got != held.Has(f) {
							t.Errorf("%s, read setting %q, visibility %q: fact %s differs: Go %v, SQL %v; make the fact function in migration 059 follow the contract sets", label, readSetting, visibility, f, held.Has(f), got)
						}
					}
					if goRead, sqlRead := Allows(req).Allowed, sqlRow(t, pool, ActionReadTranscript, readSetting, role, visibility, &consent); goRead != sqlRead {
						t.Errorf("%s, read setting %q, visibility %q, consent %v: read_transcript differs: Go %v, SQL %v", label, readSetting, visibility, consent, goRead, sqlRead)
					}
				}
				for a, req := range map[Action]Request{
					ActionPullTranscript:         PullTranscript(principal, collective, transcript),
					ActionListTranscriptGlobally: ListTranscriptGlobally(principal, collective, transcript),
				} {
					if goAnswer, sqlAnswer := Allows(req).Allowed, sqlRow(t, pool, a, readSetting, role, visibility, nil); goAnswer != sqlAnswer {
						t.Errorf("%s, read setting %q, visibility %q: %s differs: Go %v, SQL %v", label, readSetting, visibility, a, goAnswer, sqlAnswer)
					}
				}
			}
		}
	}
}

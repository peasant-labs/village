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

// The SQL half of the collective read rules, defined by migration 059:
// collective_member_reads and collective_share_rule must give the same yes or
// no as Allows. The SQL driver asks with values; it seeds nothing.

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
		t.Fatalf("parse TEST_DATABASE_URL for the read-rule proof: %v", err)
	}
	adminCfg := base.Copy()
	adminCfg.ConnConfig.Database = "postgres"
	admin, err := pgxpool.NewWithConfig(ctx, adminCfg)
	if err != nil {
		t.Skipf("real PostgreSQL unavailable for the read-rule proof: %v", err)
	}
	if err := admin.Ping(ctx); err != nil {
		admin.Close()
		t.Skipf("real PostgreSQL unavailable for the read-rule proof; preflight TEST_DATABASE_URL before trusting this skip: %v", err)
	}
	name := "village_read_rule_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		admin.Close()
		t.Fatalf("create an isolated database for the read-rule proof (the TEST_DATABASE_URL user needs CREATEDB): %v", err)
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
		t.Fatalf("open the read-rule proof database %s: %v", name, err)
	}
	t.Cleanup(pool.Close)
	if err := database.RunMigrations(pool); err != nil {
		t.Fatalf("apply every registered migration to %s: %v", name, err)
	}
	return pool
}

// sqlReadRule asks PostgreSQL for the member grant and for the web read.
func sqlReadRule(t *testing.T, pool *pgxpool.Pool, readSetting string, role *string) (memberRead, read bool) {
	t.Helper()
	err := pool.QueryRow(context.Background(),
		`SELECT collective_member_reads($1::text, $2::text),
		        $1::text = 'public' OR collective_member_reads($1::text, $2::text)`,
		readSetting, role).Scan(&memberRead, &read)
	if err != nil {
		t.Fatalf("evaluate collective_member_reads(%q, %v): %v", readSetting, role, err)
	}
	return memberRead, read
}

// TestReadMatrixSQLAgreesWithFixture evaluates the SQL rule for every cell
// of the shared fixture. A signed-out viewer and a viewer with no row both
// pass a NULL role: SQL holds no session, so the two differ only in the Go
// reason.
func TestReadMatrixSQLAgreesWithFixture(t *testing.T) {
	pool := newMigratedScratchDatabase(t)
	for _, c := range loadReadMatrix(t).Cells {
		t.Run(c.Name, func(t *testing.T) {
			memberRead, read := sqlReadRule(t, pool, c.ReadSetting, c.Role)
			if memberRead != c.MemberRead.Allowed {
				t.Errorf("cell %q: member grant in SQL = %v, fixture wants %v", c.Name, memberRead, c.MemberRead.Allowed)
			}
			if read != c.Read.Allowed {
				t.Errorf("cell %q: web read in SQL = %v, fixture wants %v", c.Name, read, c.Read.Allowed)
			}
		})
	}
}

// sqlShareRule asks PostgreSQL for the rule of one approved share. fact is
// nil for a NULL fourth argument.
func sqlShareRule(t *testing.T, pool *pgxpool.Pool, readSetting string, role *string, visibility string, fact *bool) bool {
	t.Helper()
	var allowed bool
	err := pool.QueryRow(context.Background(),
		`SELECT collective_share_rule($1::text, $2::text, $3::text, $4::boolean)`,
		readSetting, role, visibility, fact).Scan(&allowed)
	if err != nil {
		t.Fatalf("evaluate collective_share_rule(%q, %v, %q, %v): %v", readSetting, role, visibility, fact, err)
	}
	return allowed
}

// TestShareMatrixSQLAgreesWithFixture evaluates collective_share_rule for
// every share cell, the null cells included.
func TestShareMatrixSQLAgreesWithFixture(t *testing.T) {
	pool := newMigratedScratchDatabase(t)
	for _, c := range loadReadMatrix(t).ShareCells {
		t.Run(c.Name, func(t *testing.T) {
			if got := sqlShareRule(t, pool, c.ReadSetting, c.Role, c.Visibility, c.Fact.sqlArg()); got != c.ShareRead.Allowed {
				t.Errorf("share cell %q: collective_share_rule = %v, fixture wants %v", c.Name, got, c.ShareRead.Allowed)
			}
		})
	}
}

// TestSQLRuleAgreesWithAllowsOverTheContractSets loops over every read value
// x every role of the contract, plus a NULL role and one value outside each
// set, and compares the SQL answer with Allows. It holds no expected values
// of its own: a value added to the contract fails here until the SQL literal
// sets and the Go policy handle it the same way.
func TestSQLRuleAgreesWithAllowsOverTheContractSets(t *testing.T) {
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
			subject := Subject{SignedIn: true}
			label := "no row"
			if role != nil {
				subject.Standing, subject.Authority = FromRole(schema.VillageCollectiveRole(*role))
				label = "role " + *role
			}
			resource := Collective{Read: schema.VillageCollectiveDataAccess(readSetting)}
			for _, visibility := range shareVisibilities() {
				for _, opens := range []bool{false, true} {
					goShare := Allows(Request{Subject: subject, Action: ActionReadShare, Resource: resource,
						Share: Share{Visibility: VisibilityFromStored(schema.VillageTranscriptVisibility(visibility)), OpensToEveryReader: opens}}).Allowed
					if sqlShare := sqlShareRule(t, pool, readSetting, role, visibility, &opens); goShare != sqlShare {
						t.Errorf("%s, read setting %q, visibility %q, opens %v: share rule differs: Go %v, SQL %v; make collective_share_rule in migration 059 follow the contract sets", label, readSetting, visibility, opens, goShare, sqlShare)
					}
				}
			}
			goMember := Allows(Request{Subject: subject, Action: ActionMemberRead, Resource: resource}).Allowed
			goRead := Allows(Request{Subject: subject, Action: ActionRead, Resource: resource}).Allowed
			sqlMember, sqlRead := sqlReadRule(t, pool, readSetting, role)
			if goMember != sqlMember {
				t.Errorf("%s, read setting %q: member grant differs: Go %v, SQL %v; make the SQL literal sets in migration 059 follow the contract sets", label, readSetting, goMember, sqlMember)
			}
			if goRead != sqlRead {
				t.Errorf("%s, read setting %q: web read differs: Go %v, SQL %v; make the SQL literal sets in migration 059 follow the contract sets", label, readSetting, goRead, sqlRead)
			}
		}
	}
}

//go:build integration

package sqlc

// The plan test of the read rule. Each statement that applies a read rule
// carries the key `rule` in queries/testdata/transcript-shares-statements.yaml.
// This test prepares the generated text of each one on a migrated database and
// reads its generic plan. The three functions of migration 059 must not show as
// calls: PostgreSQL inlined them. A `share` statement and the `facts` statement
// keep one call, share_opens_to_every_reader of migration 058, which reads two
// tables and is never inlined. A `member` statement must not have that call.
//
// No behaviour test turns red when a function stops inlining; only the plan
// shows it. Exit: when the consent becomes a column and no statement calls the
// function of 058, delete this test, the key `rule` and its check.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"gopkg.in/yaml.v3"

	"github.com/peasant-labs/village/backend/internal/database/queryplan"
)

// readRuleStatementText maps each statement name to the generated text that the
// code runs. A renamed or removed statement is a compile error here; a rule line
// with no entry, or an entry with no rule line, fails the test.
var readRuleStatementText = map[string]string{
	"ListReadableTranscriptIDs":                listReadableTranscriptIDs,
	"ListCollectiveGroupedCandidates":          listCollectiveGroupedCandidates,
	"ListGroupTranscripts":                     listGroupTranscripts,
	"GetGroupTranscriptStats":                  getGroupTranscriptStats,
	"ListGroupModelBreakdown":                  listGroupModelBreakdown,
	"ListGroupContributors":                    listGroupContributors,
	"ListAttachedPullRequestCandidatesByGroup": listAttachedPullRequestCandidatesByGroup,
	"ListProjectTranscriptsForViewer":          listProjectTranscriptsForViewer,
	"ListOwnersMatchingRepositoryFilter":       listOwnersMatchingRepositoryFilter,
	"ListGroupedTranscriptCandidates":          listGroupedTranscriptCandidates,
	"ListPullableTranscripts":                  listPullableTranscripts,
	"CountPullableTranscripts":                 countPullableTranscripts,
	"ListPullableTranscriptsInCollective":      listPullableTranscriptsInCollective,
	"CountPullableTranscriptsInCollective":     countPullableTranscriptsInCollective,
	"ListPullableTranscriptsByIDs":             listPullableTranscriptsByIDs,
	"ListTranscriptShareReadFacts":             listTranscriptShareReadFacts,
}

type readRuleLine struct {
	Name       string   `yaml:"name"`
	File       string   `yaml:"file"`
	Kind       string   `yaml:"kind"`
	Rule       string   `yaml:"rule"`
	ParamTypes []string `yaml:"param_types"`
}

// The rule values; the database package's manifest guard refuses any other.
const (
	planRuleShare  = "share"
	planRuleMember = "member"
	planRuleFacts  = "facts"
)

func loadReadRuleLines(t *testing.T) []readRuleLine {
	t.Helper()
	// unstring-allow: go-data-path-literal — the statement manifest lives in the parent package's fixtures
	raw, err := os.ReadFile(filepath.Join("..", "queries", "testdata", "transcript-shares-statements.yaml"))
	if err != nil {
		t.Fatalf("read the statement manifest: %v", err)
	}
	var all []readRuleLine
	if err := yaml.Unmarshal(raw, &all); err != nil {
		t.Fatalf("decode the statement manifest: %v", err)
	}
	var lines []readRuleLine
	for _, line := range all {
		if line.Rule != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func TestReadRuleStatementsInlineTheRule(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in -short mode")
	}
	ctx := context.Background()
	start := time.Now()
	conn, err := pgx.Connect(ctx, testDatabaseURL(t))
	if err != nil {
		t.Fatalf("connect to the migrated test database: %v", err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // the transaction only plans
	if _, err := tx.Exec(ctx, `SET LOCAL plan_cache_mode = force_generic_plan`); err != nil {
		t.Fatal(err)
	}

	lines := loadReadRuleLines(t)
	listed := map[string]bool{}
	for _, line := range lines {
		listed[line.Name] = true
	}
	var missing, extra []string
	for name := range readRuleStatementText {
		if !listed[name] {
			extra = append(extra, name)
		}
	}
	for name := range listed {
		if _, ok := readRuleStatementText[name]; !ok {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 || len(extra) > 0 {
		t.Fatalf("readRuleStatementText and the manifest lines with rule differ: lines with no text %v, text with no line %v. "+
			"Add the generated constant of each new rule line here, and remove each one whose line lost its rule.", missing, extra)
	}

	for i, line := range lines {
		plan, err := queryplan.ExplainGeneric(ctx, tx, fmt.Sprintf("read_rule_%d", i), readRuleStatementText[line.Name], line.ParamTypes)
		if err != nil {
			t.Fatalf("plan %s: %v", line.Name, err)
		}
		for _, fn := range []string{"collective_member_reads(", "collective_share_rule(", "collective_share_reads("} {
			if strings.Contains(plan, fn) {
				t.Errorf("the plan of %s calls %s instead of inlining it. Pass a column, a parameter or a constant for each "+
					"argument (no sub-select), and keep the functions of migration 059 free of a SET clause:\n%s", line.Name, fn, plan)
			}
		}
		hasConsent := strings.Contains(plan, "share_opens_to_every_reader(")
		switch line.Rule {
		case planRuleShare, planRuleFacts:
			if !hasConsent {
				t.Errorf("the plan of %s (rule %s) has no call of share_opens_to_every_reader; the consent lookup is missing:\n%s", line.Name, line.Rule, plan)
			}
		case planRuleMember:
			if hasConsent {
				t.Errorf("the plan of %s (rule member) calls share_opens_to_every_reader; a member statement keeps out the public grant:\n%s", line.Name, plan)
			}
		default:
			t.Errorf("manifest line %s has rule %q, which is not share, member or facts", line.Name, line.Rule)
		}
	}

	// Control: a function with a SET clause is never inlined, so its call must
	// show. If this fails on a new major version, the inlining rules changed.
	if _, err := tx.Exec(ctx, `CREATE FUNCTION pinned_plan_probe(read_setting text, member_role text)
		RETURNS boolean LANGUAGE sql IMMUTABLE SET search_path = pg_catalog, public
		AS $$ SELECT collective_member_reads(read_setting, member_role) $$`); err != nil {
		t.Fatalf("create the pinned probe function: %v", err)
	}
	probe, err := queryplan.ExplainGeneric(ctx, tx, "read_rule_probe",
		`SELECT g.id FROM groups g LEFT JOIN group_members gm ON gm.group_id = g.id AND gm.user_id = $1 WHERE pinned_plan_probe(g.data_access, gm.role)`,
		[]string{"uuid"})
	if err != nil {
		t.Fatalf("plan the probe: %v", err)
	}
	if !strings.Contains(probe, "pinned_plan_probe(") {
		t.Fatalf("the plan inlined a function with a SET clause, so this test cannot see a call:\n%s", probe)
	}
	t.Logf("planned %d statements and the control in %s", len(lines), time.Since(start))
}

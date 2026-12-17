//go:build integration

package sqlc

// The plan test of the collective policy. Each statement that asks the policy
// carries the key `action` or `facts_for` in
// queries/testdata/transcript-shares-statements.yaml. This test prepares the
// generated text of each one on a migrated database and reads its generic
// plan. No function of migration 059 may show as a call: PostgreSQL inlined
// the row function and the fact functions inside it. A read_transcript
// statement and the facts statement keep one call, share_opens_to_every_reader
// of migration 058, which reads two tables and is never inlined. A
// pull_transcript or list_transcript_globally statement must not have that
// call.
//
// Each statement is PREPAREd from its generated text on the migrated database
// (queryplan.ExplainGeneric), so PostgreSQL resolves each call of a function
// with the real column types of that production statement. A call that does
// not resolve fails at PREPARE, for example on a database that applied an
// earlier text of migration 059: "function collective_allows_read_transcript(
// character varying, ...) does not exist".
//
// No behaviour test turns red when a function stops inlining; only the plan
// shows it. Exit: when the consent becomes a column and no statement calls the
// function of 058, delete this test, the keys and their check.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"gopkg.in/yaml.v3"

	"github.com/peasant-labs/village/backend/internal/collectiveaccess"
	"github.com/peasant-labs/village/backend/internal/database/queryplan"
)

// readRuleStatementText maps each statement name to the generated text that the
// code runs. A renamed or removed statement is a compile error here; a policy
// line with no entry, or an entry with no policy line, fails the test.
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
	Name       string     `yaml:"name"`
	File       string     `yaml:"file"`
	Kind       string     `yaml:"kind"`
	Action     planAction `yaml:"action"`
	FactsFor   planAction `yaml:"facts_for"`
	ParamTypes []string   `yaml:"param_types"`
}

// planAction is an action of the collective policy named by a manifest line;
// the database package's manifest guard refuses any action that SQL does not
// decide.
type planAction struct{ collectiveaccess.Action }

// UnmarshalYAML refuses a name that is not an action.
func (a *planAction) UnmarshalYAML(node *yaml.Node) error {
	i := slices.IndexFunc(collectiveaccess.AllActions, func(x collectiveaccess.Action) bool { return x.String() == node.Value })
	if i < 0 {
		return fmt.Errorf("line %d: %q is not an action of the collective policy", node.Line, node.Value)
	}
	a.Action = collectiveaccess.AllActions[i]
	return nil
}

// planFunctionNames are the functions of migration 059 whose call must not
// show in a plan: every fact that SQL reads and every row function.
func planFunctionNames() []string {
	names := []string{"collective_allows_read_transcript_from_facts"}
	for _, a := range collectiveaccess.AllActions {
		names = append(names, "collective_allows_"+a.String())
	}
	for _, f := range collectiveaccess.AllFacts {
		names = append(names, f.String())
	}
	return names
}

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
		if line.Action.Action != 0 || line.FactsFor.Action != 0 {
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
		t.Fatalf("readRuleStatementText and the manifest lines with action or facts_for differ: lines with no text %v, text with no line %v. "+
			"Add the generated constant of each new policy line here, and remove each one whose line lost its key.", missing, extra)
	}

	for i, line := range lines {
		plan, err := queryplan.ExplainGeneric(ctx, tx, fmt.Sprintf("read_rule_%d", i), readRuleStatementText[line.Name], line.ParamTypes)
		if err != nil {
			t.Fatalf("plan %s: %v", line.Name, err)
		}
		for _, name := range planFunctionNames() {
			if fn := name + "("; strings.Contains(plan, fn) {
				t.Errorf("the plan of %s calls %s instead of inlining it. Pass a column, a parameter or a constant for each "+
					"argument (no sub-select), and keep the functions of migration 059 free of a SET clause:\n%s", line.Name, fn, plan)
			}
		}
		hasConsent := strings.Contains(plan, "share_opens_to_every_reader(")
		wantConsent := line.FactsFor.Action == collectiveaccess.ActionReadTranscript || line.Action.Action == collectiveaccess.ActionReadTranscript
		if hasConsent != wantConsent {
			t.Errorf("the plan of %s (action %s, facts_for %s) shows share_opens_to_every_reader = %v, want %v: only the read_transcript row and its facts read the consent record:\n%s",
				line.Name, line.Action, line.FactsFor, hasConsent, wantConsent, plan)
		}
	}

	// Control: a function with a SET clause is never inlined, so its call must
	// show. If this fails on a new major version, the inlining rules changed.
	if _, err := tx.Exec(ctx, `CREATE FUNCTION pinned_plan_probe(read_setting text, member_role text)
		RETURNS boolean LANGUAGE sql IMMUTABLE SET search_path = pg_catalog, public
		AS $$ SELECT collective_allows_pull_transcript(read_setting, member_role, 'shared') $$`); err != nil {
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

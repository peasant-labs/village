package database

import (
	"bytes"
	_ "embed"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/peasant-labs/village/backend/internal/collectiveaccess"
	"github.com/peasant-labs/village/backend/internal/database/queryplan"
)

// The policy keys of the statement manifest
// (queries/testdata/transcript-shares-statements.yaml). The manifest itself is
// decoded by query_write_fence_test.go; this file holds the closed set of its
// keys `action` and `facts_for` and the check that every statement naming a
// function of the collective policy has the key.

// statementAction is an action of the collective policy whose row a SQL
// statement asks: read_transcript, pull_transcript or list_transcript_globally.
// The zero value is no action.
type statementAction struct{ collectiveaccess.Action }

// sqlDecidedActions are the actions that SQL has a row function for.
var sqlDecidedActions = []collectiveaccess.Action{
	collectiveaccess.ActionReadTranscript,
	collectiveaccess.ActionPullTranscript,
	collectiveaccess.ActionListTranscriptGlobally,
}

// UnmarshalYAML refuses an action outside sqlDecidedActions at decode time.
func (a *statementAction) UnmarshalYAML(node *yaml.Node) error {
	i := slices.IndexFunc(sqlDecidedActions, func(x collectiveaccess.Action) bool { return x.String() == node.Value })
	if i < 0 {
		return fmt.Errorf("line %d: %q is not an action whose row a statement asks; the actions are %v", node.Line, node.Value, sqlDecidedActions)
	}
	a.Action = sqlDecidedActions[i]
	return nil
}

// set reports whether the key was given.
func (a statementAction) set() bool { return a.Action != collectiveaccess.Action(0) }

// rowFunction is the SQL function a statement of the action calls: the row
// function, named after the action.
func (a statementAction) rowFunction() string {
	return "collective_allows_" + a.String()
}

// consentLookup is the consent lookup of migration 058. A `facts_for` statement
// names it, so that Go asks its row with its answer. The other places that
// name it are the three row functions for a query of migration 062
// (collective_allows_read_transcript, collective_allows_pull_transcript and
// collective_allows_list_transcript_globally).
const consentLookup = "share_opens_to_every_reader"

// policyFunctions are the functions of the collective policy (migration 062)
// and the consent lookup. A statement that names one of them must say so in
// the manifest.
func policyFunctions() []string {
	out := []string{consentLookup,
		"collective_allows_read_transcript_from_facts",
		"collective_allows_pull_transcript_from_facts",
		"collective_allows_list_transcript_globally_from_facts",
	}
	for _, a := range sqlDecidedActions {
		out = append(out, statementAction{a}.rowFunction())
	}
	for _, f := range collectiveaccess.AllFacts {
		out = append(out, f.String())
	}
	return out
}

// TestPolicyStatementsAreDeclared holds the keys `action` and `facts_for` of
// the statement manifest to the text of queries/*.sql. A statement names a
// function of the collective policy if and only if its line has one of the
// two keys. An `action` line names its row function collective_allows_<action>
// and no other function of the policy; a `facts_for` line names only the
// consent lookup share_opens_to_every_reader. No statement names a fact
// function: a statement names its action. With the source test of the
// handler package this is the closed set of the places that name the consent
// lookup: the function collective_allows_read_transcript and the facts
// statement.
func TestPolicyStatementsAreDeclared(t *testing.T) {
	declared := map[string]declaredStatement{}
	for _, row := range loadDeclaredStatements(t) {
		declared[row.Name] = row
		if row.Action.set() && row.FactsFor.set() {
			t.Errorf("statement manifest line %q has both action and facts_for; a statement either asks an action's row or reads the facts of one", row.Name)
		}
	}
	parsed := parseQueryStatements(t)
	present := map[string]bool{}
	for _, statement := range parsed {
		present[statement.Name] = true
	}
	for _, statement := range parsed {
		sql := stripLineComments(statement.Body)
		var named []string
		for _, function := range policyFunctions() {
			if callsFunction(sql, function) {
				named = append(named, function)
			}
		}
		row := declared[statement.Name]
		want := ""
		switch {
		case row.Action.set():
			want = row.Action.rowFunction()
		case row.FactsFor.set():
			want = consentLookup
		default:
			if len(named) > 0 {
				t.Errorf("query %q in %s names %v but its line in the statement manifest has no action and no facts_for. "+
					"Add action: <read_transcript, pull_transcript or list_transcript_globally> to that line, so that the plan test checks that its row is inlined.",
					statement.Name, statement.File, named)
			}
			continue
		}
		if !callsFunction(sql, want) {
			t.Errorf("query %q in %s is declared for %s but does not call %s. Call that function, or correct the line.",
				statement.Name, statement.File, row.declaredAction(), want)
		}
		for _, function := range named {
			if function == want {
				continue
			}
			t.Errorf("query %q in %s is declared for %s but also names %s. A statement names only %s: the row function of its action, "+
				"or, for the facts statement, the consent lookup; it names no fact function.",
				statement.Name, statement.File, row.declaredAction(), function, want)
		}
	}
	for name, row := range declared {
		if (row.Action.set() || row.FactsFor.set()) && !present[name] {
			t.Errorf("statement manifest line %q is declared for %s but no statement of queries/*.sql has that name", name, row.declaredAction())
		}
	}
}

// callsFunction reports whether the SQL text calls the function: its name,
// then any white space, then an opening parenthesis. A column alias with the
// name of a fact (the facts statement has one) is not a call.
func callsFunction(sql, function string) bool {
	return regexp.MustCompile(`\b` + regexp.QuoteMeta(function) + `\s*\(`).MatchString(sql)
}

// statementFilter is a fact of the collective access policy that a statement
// also tests with its own filter. The zero value is no filter.
type statementFilter struct{ collectiveaccess.Fact }

// UnmarshalYAML accepts only a fact whose filter text the check knows.
func (f *statementFilter) UnmarshalYAML(node *yaml.Node) error {
	if node.Value != collectiveaccess.FactTranscriptIsShared.String() {
		return fmt.Errorf("line %d: filter %q is not a fact whose filter text the check knows; the one known filter is %s", node.Line, node.Value, collectiveaccess.FactTranscriptIsShared)
	}
	f.Fact = collectiveaccess.FactTranscriptIsShared
	return nil
}

func (f statementFilter) set() bool { return f.Fact != collectiveaccess.Fact(0) }

//go:embed testdata/visibility-filter-samples.yaml
var visibilityFilterSamplesYAML []byte

const visibilityFilterSamplesFile = "testdata/visibility-filter-samples.yaml"

// requiredVisibilityFilterSamples names each sample of the visibility filter
// check; the fixture must hold exactly these.
var requiredVisibilityFilterSamples = []string{
	"old-pull-join-form",
	"pull-mentions-the-visibility-without-a-filter",
	"trailing-comment-holds-the-text",
	"block-comment-holds-the-text",
	"literal-holds-comparison-text",
	"double-dash-inside-a-string-literal",
	"in-list-of-shared",
	"any-of-an-array-literal",
	"second-table-alias",
	"declared-filter-on-public",
	"declared-with-no-call",
	"filter-on-one-of-two-arms",
	"declared-filter-on-each-arm",
	"nested-exists-with-its-own-arm",
	"read-row-may-compare-undeclared",
	"reversed-comparison",
	"not-equal-comparison",
	"cast-on-the-column",
	"any-of-an-array-constructor",
	"comparison-inside-case",
	"comparison-in-a-union-statement",
	"comparison-in-a-cte-statement",
	"arm-without-parentheses-in-where",
	"arm-without-parentheses-inside-an-outer-parenthesis",
	"select-list-exists-without-a-comparison",
	"select-list-exists-with-an-unreadable-comparison",
}

type visibilityFilterSample struct {
	Name     string          `yaml:"name"`
	Action   statementAction `yaml:"action"`
	Declared bool            `yaml:"declared"`
	SQL      string          `yaml:"sql"`
	Fails    bool            `yaml:"fails"`
	Reason   string          `yaml:"reason"`
}

// statementFilterProblems is the one check of a statement's own visibility
// filter against its manifest line: see TestStatementFiltersFollowTheirRows.
func statementFilterProblems(sql string, action statementAction, filter statementFilter) []string {
	problems := queryplan.FilterProblems(sql, action.rowFunction(), filter.set(),
		action.Action == collectiveaccess.ActionReadTranscript)
	if filter.set() && !collectiveaccess.EveryAlternativeNeeds(action.Action, filter.Fact) {
		problems = append(problems, fmt.Sprintf("filters by %s before it asks %s, but an alternative of that row does not need %s, so the filter hides an answer the row allows; remove the filter and the declaration",
			filter, action, filter))
	}
	return problems
}

// TestStatementFiltersFollowTheirRows ties a statement's own filter of the
// transcript's visibility to its row. With the SQL comments stripped (line
// and block), it finds each comparison of the transcript's visibility with a
// literal or a list in the scope of each call of the statement's row function:
// the EXISTS arm that holds the call, or, for a call in no EXISTS, the join
// conditions and WHERE of the statement. A line that declares
// `filter: transcript_is_shared` must have such a filter on 'shared' alone in
// the scope of EVERY call, and every alternative of the row must need the
// fact; a line of a pull_transcript or list_transcript_globally statement that
// declares none must have no visibility comparison in the scope of any call.
// A read_transcript statement may compare the visibility without declaring
// it: its own public arm is outside the policy. The samples of
// testdata/visibility-filter-samples.yaml prove that the check fails where it
// must (TestVisibilityFilterCheckFailsOnSamples).
func TestStatementFiltersFollowTheirRows(t *testing.T) {
	declared := map[string]declaredStatement{}
	for _, row := range loadDeclaredStatements(t) {
		declared[row.Name] = row
		if row.Filter.set() && !row.Action.set() {
			t.Errorf("statement manifest line %q has filter but no action; a filter belongs to the arm that asks a row", row.Name)
		}
	}
	checked := 0
	for _, statement := range parseQueryStatements(t) {
		row, ok := declared[statement.Name]
		if !ok || !row.Action.set() {
			continue
		}
		if row.Filter.set() {
			checked++
		}
		for _, problem := range statementFilterProblems(statement.Body, row.Action, row.Filter) {
			t.Errorf("query %q in %s (action %s, filter %s): %s", statement.Name, statement.File, row.Action, row.Filter, problem)
		}
	}
	if checked == 0 {
		t.Fatal("no statement of the manifest declares a filter; the global-list statements declare filter: transcript_is_shared")
	}
}

// TestVisibilityFilterCheckFailsOnSamples proves the check of
// TestStatementFiltersFollowTheirRows on short statements.
func TestVisibilityFilterCheckFailsOnSamples(t *testing.T) {
	var doc struct {
		Samples []visibilityFilterSample `yaml:"samples"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(visibilityFilterSamplesYAML))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("decode %s (an unknown key fails on purpose): %v", visibilityFilterSamplesFile, err)
	}
	var names []string
	for _, sample := range doc.Samples {
		names = append(names, sample.Name)
		filter := statementFilter{}
		if sample.Declared {
			filter.Fact = collectiveaccess.FactTranscriptIsShared
		}
		problems := statementFilterProblems(sample.SQL, sample.Action, filter)
		t.Logf("sample %s: %d problems %v", sample.Name, len(problems), problems)
		if got := len(problems) > 0; got != sample.Fails {
			t.Errorf("sample %s: the check reported %v, the fixture says fails=%v", sample.Name, problems, sample.Fails)
		}
		if sample.Fails != (sample.Reason != "") {
			t.Errorf("sample %s: a failing sample names its reason and a passing one names none", sample.Name)
		}
		if sample.Reason != "" && !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, sample.Reason) }) {
			t.Errorf("sample %s: no problem holds %q; it failed for another reason: %v", sample.Name, sample.Reason, problems)
		}
	}
	want := slices.Clone(requiredVisibilityFilterSamples)
	slices.Sort(names)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("%s has samples %v, requiredVisibilityFilterSamples requires exactly %v", visibilityFilterSamplesFile, names, want)
	}
}

// declaredAction writes the policy key of a line for a message.
func (d declaredStatement) declaredAction() string {
	if d.FactsFor.set() {
		return "facts_for " + d.FactsFor.String()
	}
	return "action " + d.Action.String()
}

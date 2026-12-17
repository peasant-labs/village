package database

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/peasant-labs/village/backend/internal/collectiveaccess"
)

// The policy keys of the statement manifest
// (queries/testdata/transcript-shares-statements.yaml). The manifest itself is
// decoded by query_write_fence_test.go; this file holds the closed set of its
// keys `action` and `facts_for` and the check that every statement naming a
// function of the collective policy has the key.

// statementAction is an action of the collective policy that a SQL statement
// decides: read_transcript, pull_transcript or list_transcript_globally. The
// zero value is no action.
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
		return fmt.Errorf("line %d: %q is not an action that a statement decides; the actions are %v", node.Line, node.Value, sqlDecidedActions)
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
// names it, so that Go decides from its answer.
const consentLookup = "share_opens_to_every_reader"

// policyFunctions are the functions of the collective policy (migration 059)
// and the consent lookup. A statement that names one of them must say so in
// the manifest.
func policyFunctions() []string {
	out := []string{consentLookup, "collective_allows_read_transcript_from_facts"}
	for _, a := range sqlDecidedActions {
		out = append(out, statementAction{a}.rowFunction())
	}
	for _, f := range collectiveaccess.AllFacts {
		out = append(out, f.String())
	}
	return out
}

// TestReadRuleStatementsAreDeclared holds the keys `action` and `facts_for` of
// the statement manifest to the text of queries/*.sql. A statement names a
// function of the collective policy if and only if its line has one of the
// two keys. An `action` line names its row function collective_allows_<action>
// and no other function of the policy; a `facts_for` line names only the
// consent lookup share_opens_to_every_reader. No statement names a fact
// function: a statement names its action. With the source test of the
// handler package this is the closed set of the places that name the consent
// lookup: the function collective_allows_read_transcript and the facts
// statement.
func TestReadRuleStatementsAreDeclared(t *testing.T) {
	declared := map[string]declaredStatement{}
	for _, row := range loadDeclaredStatements(t) {
		declared[row.Name] = row
		if row.Action.set() && row.FactsFor.set() {
			t.Errorf("statement manifest line %q has both action and facts_for; a statement either decides an action or reads the facts of one", row.Name)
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

// sharedFilterOpen is the statement's own filter for transcript_is_shared on
// the arm that asks a row: the filter, then the EXISTS whose sub-select calls
// the row function.
var sharedFilterOpen = regexp.MustCompile(`t\.visibility\s*=\s*'shared'\s+AND\s+EXISTS\s*\(`)

// filtersArm reports whether the SQL text has the shared filter on an arm whose
// EXISTS calls the row function (before the next EXISTS).
func filtersArm(sql, rowFunction string) bool {
	for _, loc := range sharedFilterOpen.FindAllStringIndex(sql, -1) {
		rest := sql[loc[1]:]
		if next := strings.Index(rest, "EXISTS"); next >= 0 {
			rest = rest[:next]
		}
		if callsFunction(rest, rowFunction) {
			return true
		}
	}
	return false
}

// TestStatementFiltersFollowTheirRows ties a statement's own filter on a fact
// to its row. A statement declares `filter: transcript_is_shared` if and only
// if its text has the filter on the arm that asks its row, and only when every
// alternative of the row holds that fact, so the filter narrows nothing. A row
// that gains an alternative without the fact, a filter removed from a
// statement that declares it, or a filter added to a pull or global-list
// statement that does not declare it fails here. A read_transcript statement
// may filter by visibility without declaring it: its row also opens a public
// transcript, which the statement's own public arm (outside the policy) serves.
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
		sql := stripLineComments(statement.Body)
		has := filtersArm(sql, row.Action.rowFunction())
		switch {
		case row.Filter.set() && !has:
			t.Errorf("query %q in %s declares filter %s but its text has no such filter on the arm that calls %s; remove the declaration or restore the filter",
				statement.Name, statement.File, row.Filter, row.Action.rowFunction())
		case !row.Filter.set() && has && row.Action.Action != collectiveaccess.ActionReadTranscript:
			t.Errorf("query %q in %s filters by %s before it calls %s but its manifest line declares no filter; declare `filter: %s` so the check ties it to the row, or remove the filter",
				statement.Name, statement.File, collectiveaccess.FactTranscriptIsShared, row.Action.rowFunction(), collectiveaccess.FactTranscriptIsShared)
		}
		if row.Filter.set() {
			checked++
			if !collectiveaccess.EveryAlternativeNeeds(row.Action.Action, row.Filter.Fact) {
				t.Errorf("query %q in %s filters by %s before it asks %s, but an alternative of that row does not need %s, so the filter hides an answer the row allows; remove the filter and the declaration",
					statement.Name, statement.File, row.Filter, row.Action, row.Filter)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no statement of the manifest declares a filter; the global-list statements declare filter: transcript_is_shared")
	}
}

// declaredAction writes the policy key of a line for a message.
func (d declaredStatement) declaredAction() string {
	if d.FactsFor.set() {
		return "facts_for " + d.FactsFor.String()
	}
	return "action " + d.Action.String()
}

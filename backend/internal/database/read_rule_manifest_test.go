package database

import (
	"fmt"
	"regexp"
	"slices"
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

// declaredAction writes the policy key of a line for a message.
func (d declaredStatement) declaredAction() string {
	if d.FactsFor.set() {
		return "facts_for " + d.FactsFor.String()
	}
	return "action " + d.Action.String()
}

package database

import (
	"fmt"
	"testing"

	"gopkg.in/yaml.v3"
)

// The read-rule key of the statement manifest
// (queries/testdata/transcript-shares-statements.yaml). The manifest itself is
// decoded by query_write_fence_test.go; this file holds the closed set of its
// key `rule` and the check that every statement naming a rule function has it.

// ReadRule is the closed set of read rules a statement can apply. Each one is
// stated by one SQL function of migration 059, or, for ReadRuleFacts, by the
// consent lookup of migration 058 that the Go policy decides from.
type ReadRule string

const (
	ReadRuleNone   ReadRule = ""
	ReadRuleShare  ReadRule = "share"
	ReadRuleMember ReadRule = "member"
	ReadRuleFacts  ReadRule = "facts"
)

// UnmarshalYAML refuses a rule outside the closed set at decode time.
func (r *ReadRule) UnmarshalYAML(node *yaml.Node) error {
	switch rule := ReadRule(node.Value); rule {
	case ReadRuleShare, ReadRuleMember, ReadRuleFacts:
		*r = rule
		return nil
	default:
		return fmt.Errorf("line %d: rule %q is not a read rule; the rules are share, member and facts", node.Line, node.Value)
	}
}

// ruleFunction is the one SQL function a statement of the rule must name.
func (r ReadRule) ruleFunction() string {
	switch r {
	case ReadRuleShare:
		return "collective_share_reads"
	case ReadRuleMember:
		return "collective_member_reads"
	case ReadRuleFacts:
		return "share_opens_to_every_reader"
	default:
		return ""
	}
}

// readRuleFunctions are the functions that state a read rule. A statement that
// names one of them applies a rule, so its manifest line must say which.
var readRuleFunctions = []string{
	"collective_member_reads",
	"collective_share_rule",
	"collective_share_reads",
	"share_opens_to_every_reader",
}

// TestReadRuleStatementsAreDeclared holds the key `rule` of the statement
// manifest to the text of queries/*.sql. A statement names a rule function if
// and only if its line has `rule`; a share line names collective_share_reads, a
// member line names collective_member_reads, and only the facts line names the
// consent lookup share_opens_to_every_reader. With the source test of the
// handler package this is the closed set of the places that name that lookup:
// the function collective_share_reads and the facts statement.
func TestReadRuleStatementsAreDeclared(t *testing.T) {
	declared := map[string]declaredStatement{}
	for _, row := range loadDeclaredStatements(t) {
		declared[row.Name] = row
	}
	parsed := parseQueryStatements(t)
	present := map[string]bool{}
	for _, statement := range parsed {
		present[statement.Name] = true
	}
	for _, statement := range parsed {
		sql := stripLineComments(statement.Body)
		var named []string
		for _, function := range readRuleFunctions {
			if mentionsTable(sql, function) {
				named = append(named, function)
			}
		}
		row, listed := declared[statement.Name]
		rule := ReadRuleNone
		if listed {
			rule = row.Rule
		}
		if rule == ReadRuleNone {
			if len(named) > 0 {
				t.Errorf("query %q in %s names %v but its line in the statement manifest has no rule. "+
					"Add rule: share, member or facts to that line, so that the plan test checks that the rule is inlined.",
					statement.Name, statement.File, named)
			}
			continue
		}
		want := rule.ruleFunction()
		if !mentionsTable(sql, want) {
			t.Errorf("query %q in %s is declared rule %q but does not call %s. Call that function, or correct the rule.",
				statement.Name, statement.File, rule, want)
		}
		for _, function := range named {
			if function == want {
				continue
			}
			t.Errorf("query %q in %s is declared rule %q but also names %s. A %s statement names only %s; "+
				"share_opens_to_every_reader is named only by the facts statement and by collective_share_reads.",
				statement.Name, statement.File, rule, function, rule, want)
		}
	}
	for name, row := range declared {
		if row.Rule == ReadRuleNone {
			continue
		}
		if !present[name] {
			t.Errorf("statement manifest line %q has rule %q but no statement of queries/*.sql has that name", name, row.Rule)
		}
	}
}

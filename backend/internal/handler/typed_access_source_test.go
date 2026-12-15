package handler

import (
	_ "embed"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/peasant-labs/schema"
	"gopkg.in/yaml.v3"
)

// This is a source check, not a behaviour check. The unstring guard does not
// yet report a plain string of a closed set in a comparison, a case clause, a
// map key or a call argument (peasant-labs/infra#81), and a behaviour case
// cannot see a literal that came back where a typed value was. So this test
// reads the named production files and refuses such a literal.
//
// Remove this test and testdata/typed-access-files.yaml when
// peasant-labs/infra#81 closes and `make check-unstring` reports these cases.

//go:embed testdata/typed-access-files.yaml
var typedAccessFilesYAML []byte

// typedAccessFixturePath names the embedded fixture in failure messages.
const typedAccessFixturePath = "testdata/typed-access-files.yaml"

// typedAccessContext is a refused position of a literal.
type typedAccessContext string

const (
	typedAccessComparison   typedAccessContext = "comparison"
	typedAccessCaseClause   typedAccessContext = "case clause"
	typedAccessMapKey       typedAccessContext = "composite key"
	typedAccessElement      typedAccessContext = "composite element"
	typedAccessIndex        typedAccessContext = "index"
	typedAccessCallArgument typedAccessContext = "call argument"
	typedAccessReturn       typedAccessContext = "return value"
	typedAccessAssignment   typedAccessContext = "assignment"
)

// typedAccessException allows one literal in one refused position: a file, a
// function ("" for package level), the literal and its position kind, exactly
// Count times. It does not name a line, so it survives edits elsewhere in the
// file; the count makes a new occurrence under the same exception fail.
type typedAccessException struct {
	File     string             `yaml:"file"`
	Function string             `yaml:"function"`
	Literal  string             `yaml:"literal"`
	Context  typedAccessContext `yaml:"context"`
	Count    int                `yaml:"count"`
	Reason   string             `yaml:"reason"`
}

type typedAccessSample struct {
	Name   string `yaml:"name"`
	Fails  bool   `yaml:"fails"`
	Source string `yaml:"source"`
}

// typedAccessExclusion keeps one production file out of the closed-set check,
// with the reason.
type typedAccessExclusion struct {
	File   string `yaml:"file"`
	Reason string `yaml:"reason"`
}

type typedAccessFixture struct {
	Excluded       []typedAccessExclusion `yaml:"excluded_files"`
	Exceptions     []typedAccessException `yaml:"exceptions"`
	RuleStatements []ruleStatement        `yaml:"rule_statements"`
	RuleSamples    []ruleSample           `yaml:"rule_samples"`
	Samples        []typedAccessSample    `yaml:"samples"`
}

// statementRule is the read rule a Go-built statement applies: the same closed
// set as the key `rule` of the SQL statement manifest, less `facts`, which only
// a query file holds.
type statementRule uint8

const (
	statementRuleShare statementRule = iota + 1
	statementRuleMember
)

// UnmarshalYAML refuses a rule outside the closed set at decode time.
func (r *statementRule) UnmarshalYAML(node *yaml.Node) error {
	for _, rule := range []statementRule{statementRuleShare, statementRuleMember} {
		if rule.String() == node.Value {
			*r = rule
			return nil
		}
	}
	return fmt.Errorf("line %d: rule %q is not a rule of a Go-built statement; the rules are share and member", node.Line, node.Value)
}

// function is the one rule function a statement of the rule calls.
func (r statementRule) function() string {
	if r == statementRuleShare {
		return "collective_share_reads"
	}
	return "collective_member_reads"
}

func (r statementRule) String() string {
	if r == statementRuleShare {
		return "share"
	}
	return "member"
}

// ruleStatement is one SQL statement that Go builds and that applies a read
// rule. TextIn names the declaration that holds the call of the rule function
// when it is not Declaration itself.
type ruleStatement struct {
	File        string        `yaml:"file"`
	Declaration string        `yaml:"declaration"`
	Rule        statementRule `yaml:"rule"`
	TextIn      string        `yaml:"text_in"`
}

func (s ruleStatement) textDeclaration() string {
	if s.TextIn != "" {
		return s.TextIn
	}
	return s.Declaration
}

// ruleSample is a short Go source that the check of rule literals reads, with
// the declarations that may name a rule function in it.
type ruleSample struct {
	Name    string                   `yaml:"name"`
	Fails   bool                     `yaml:"fails"`
	Allowed map[string]statementRule `yaml:"allowed"`
	Source  string                   `yaml:"source"`
}

var requiredRuleSamples = []string{
	"rule-name-outside-a-listed-declaration", "rule-name-in-its-listed-declaration",
	"rule-name-with-space-before-the-parenthesis", "rule-name-split-across-joined-literals",
	"consent-lookup-named-in-go", "other-rule-function-in-a-listed-declaration",
	"rule-name-in-a-comment-only", "method-with-the-name-of-a-listed-function",
}

// requiredRuleStatements is the deletion guard of rule_statements, by
// declaration: the fixture's list must equal it.
var requiredRuleStatements = []string{"pagedReadCensusQuery", "pagedReadSampleQuery", "buildTranscriptListQuery"}

// ruleFunctionNames are the SQL functions that state a read rule.
var ruleFunctionNames = []string{"collective_member_reads", "collective_share_rule", "collective_share_reads"}

// consentLookupName is the consent lookup of migration 058. Only the function
// collective_share_reads and the facts statement of the query files name it.
const consentLookupName = "share_opens_to_every_reader"

// typedAccessFiles returns every production Go file of the handler package
// that the fixture does not exclude. A new file is checked without an edit.
func typedAccessFiles(t *testing.T, fixture typedAccessFixture) []string {
	t.Helper()
	excluded := map[string]bool{}
	for _, exclusion := range fixture.Excluded {
		excluded[exclusion.File] = true
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read the handler package directory: %v", err)
	}
	var files []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		if !excluded[name] {
			files = append(files, name)
		}
	}
	return files
}

var requiredTypedAccessSamples = []string{
	"comparison-with-an-acceptance-mode", "case-clause-with-a-read-value",
	"call-argument-with-a-read-value", "map-key-with-a-role", "returned-literal", "assignment-of-a-literal",
	"composite-element-with-a-role", "named-constant-at-package-level", "set-word-inside-a-longer-message",
}

// closedSetLiteral is one string literal in a refused position.
type closedSetLiteral struct {
	Value    string
	Position token.Position
	Context  typedAccessContext
	Function string
}

// closedSetValues returns every value of the contract's closed sets that the
// access code paths decide on, read from the schema module's lists.
func closedSetValues() map[string]string {
	values := map[string]string{}
	for _, mode := range schema.AllVillageCollectiveAcceptanceModes {
		values[string(mode)] = "AllVillageCollectiveAcceptanceModes"
	}
	for _, read := range schema.AllVillageCollectiveDataAccessPolicies {
		values[string(read)] = "AllVillageCollectiveDataAccessPolicies"
	}
	for _, role := range schema.AllVillageCollectiveRoles {
		values[string(role)] = "AllVillageCollectiveRoles"
	}
	return values
}

// findClosedSetLiterals parses one source and returns each literal of a closed
// set value in a refused position. A literal in a package-level const or var
// declaration is the named-constant idiom and is not refused; a struct tag is
// not an expression and is never seen.
func findClosedSetLiterals(name, source string, values map[string]string) ([]closedSetLiteral, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, source, 0)
	if err != nil {
		return nil, err
	}
	var refused []closedSetLiteral
	for _, decl := range file.Decls {
		function := ""
		if fn, ok := decl.(*ast.FuncDecl); ok {
			function = fn.Name.Name
			if fn.Recv != nil && len(fn.Recv.List) == 1 {
				function = receiverName(fn.Recv.List[0].Type) + "." + function
			}
		} else if gen, ok := decl.(*ast.GenDecl); ok && (gen.Tok == token.CONST || gen.Tok == token.VAR) {
			// Package-level values: only a composite literal inside one is read.
			for _, spec := range gen.Specs {
				for _, value := range spec.(*ast.ValueSpec).Values {
					if _, isLit := ast.Unparen(value).(*ast.BasicLit); isLit {
						continue
					}
					refused = append(refused, refusedIn(fset, value, "", values)...)
				}
			}
			continue
		}
		refused = append(refused, refusedIn(fset, decl, function, values)...)
	}
	return refused, nil
}

func receiverName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return receiverName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return receiverName(t.X)
	}
	return "?"
}

// refusedIn walks one node and returns each closed-set literal in a refused
// position.
func refusedIn(fset *token.FileSet, root ast.Node, function string, values map[string]string) []closedSetLiteral {
	var found []closedSetLiteral
	mark := func(expr ast.Expr, context typedAccessContext) {
		lit, ok := ast.Unparen(expr).(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return
		}
		value, err := strconv.Unquote(lit.Value)
		if err != nil {
			return
		}
		if _, closed := values[value]; closed {
			found = append(found, closedSetLiteral{Value: value, Position: fset.Position(lit.Pos()), Context: context, Function: function})
		}
	}
	ast.Inspect(root, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.BinaryExpr:
			if n.Op == token.EQL || n.Op == token.NEQ {
				mark(n.X, typedAccessComparison)
				mark(n.Y, typedAccessComparison)
			}
		case *ast.CaseClause:
			for _, expr := range n.List {
				mark(expr, typedAccessCaseClause)
			}
		case *ast.CompositeLit:
			for _, element := range n.Elts {
				if pair, ok := element.(*ast.KeyValueExpr); ok {
					mark(pair.Key, typedAccessMapKey)
					mark(pair.Value, typedAccessElement)
					continue
				}
				mark(element, typedAccessElement)
			}
		case *ast.IndexExpr:
			mark(n.Index, typedAccessIndex)
		case *ast.CallExpr:
			for _, arg := range n.Args {
				mark(arg, typedAccessCallArgument)
			}
		case *ast.ReturnStmt:
			for _, result := range n.Results {
				mark(result, typedAccessReturn)
			}
		case *ast.AssignStmt:
			for _, value := range n.Rhs {
				mark(value, typedAccessAssignment)
			}
		case *ast.ValueSpec:
			for _, value := range n.Values {
				mark(value, typedAccessAssignment)
			}
		}
		return true
	})
	return found
}

func (e typedAccessException) covers(file string, literal closedSetLiteral) bool {
	return e.File == file && e.Literal == literal.Value && e.Function == literal.Function && e.Context == literal.Context
}

func loadTypedAccessFixture(t *testing.T) typedAccessFixture {
	t.Helper()
	fixture, err := decodeFixtureDocument[typedAccessFixture](typedAccessFilesYAML)
	if err != nil {
		t.Fatalf("%s: %v", typedAccessFixturePath, err)
	}
	for _, exclusion := range fixture.Excluded {
		if _, err := os.Stat(exclusion.File); err != nil {
			t.Fatalf("%s excludes %s, which is not a file of the handler package; remove the exclusion", typedAccessFixturePath, exclusion.File)
		}
		if strings.TrimSpace(exclusion.Reason) == "" {
			t.Fatalf("%s excludes %s with no reason; say why the file is not checked", typedAccessFixturePath, exclusion.File)
		}
	}
	var samples []string
	for _, sample := range fixture.Samples {
		samples = append(samples, sample.Name)
	}
	wantSamples := slices.Clone(requiredTypedAccessSamples)
	sort.Strings(samples)
	sort.Strings(wantSamples)
	if !slices.Equal(samples, wantSamples) {
		t.Fatalf("%s has samples %v, the driver's manifest requires exactly %v", typedAccessFixturePath, samples, wantSamples)
	}
	for _, exception := range fixture.Exceptions {
		if slices.ContainsFunc(fixture.Excluded, func(e typedAccessExclusion) bool { return e.File == exception.File }) {
			t.Fatalf("the exception for %q in %s names an excluded file; remove the exception or the exclusion", exception.Literal, exception.File)
		}
		if exception.Count < 1 {
			t.Fatalf("the exception for %q in %s has count %d; give the exact number of occurrences it allows (at least 1)", exception.Literal, exception.File, exception.Count)
		}
		if strings.TrimSpace(exception.Reason) == "" {
			t.Fatalf("the exception for %q in %s has no reason; say why the literal is allowed", exception.Literal, exception.File)
		}
		switch exception.Context {
		case typedAccessComparison, typedAccessCaseClause, typedAccessMapKey, typedAccessElement,
			typedAccessIndex, typedAccessCallArgument, typedAccessReturn, typedAccessAssignment:
		default:
			t.Fatalf("the exception for %q in %s has context %q, which is not a refused position", exception.Literal, exception.File, exception.Context)
		}
	}
	return fixture
}

// TestNoPlainStringForAClosedSet reads the named access files and refuses a
// plain string of a closed set of the contract in a decision position.
func TestNoPlainStringForAClosedSet(t *testing.T) {
	fixture := loadTypedAccessFixture(t)
	values := closedSetValues()
	seen := make([]int, len(fixture.Exceptions))
	for _, name := range typedAccessFiles(t, fixture) {
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s, a file named in %s: %v; restore the file or remove it from the list and the manifest", name, typedAccessFixturePath, err)
		}
		refused, err := findClosedSetLiterals(name, string(source), values)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, literal := range refused {
			allowed := false
			for i, exception := range fixture.Exceptions {
				if exception.covers(name, literal) {
					allowed = true
					seen[i]++
				}
			}
			if !allowed {
				t.Errorf("%s: the string %q (a value of schema.%s) is a %s in %s. A closed-set value must be the schema's typed constant, compared or passed as that type; replace the literal with the constant, or add an exception for this file, function, literal and position with its reason to %s",
					literal.Position, literal.Value, values[literal.Value], literal.Context, functionLabel(literal.Function), typedAccessFixturePath)
			}
		}
	}
	for i, exception := range fixture.Exceptions {
		switch {
		case seen[i] == 0:
			t.Errorf("the exception for %q as a %s in %s of %s allows no refused literal; remove it so it cannot hide a new one", exception.Literal, exception.Context, functionLabel(exception.Function), exception.File)
		case seen[i] != exception.Count:
			t.Errorf("the exception for %q as a %s in %s of %s allows %d occurrences, and the file has %d. A new occurrence must be the schema's typed constant; if the change is intended, set count in %s to the new number with its reason",
				exception.Literal, exception.Context, functionLabel(exception.Function), exception.File, exception.Count, seen[i], typedAccessFixturePath)
		}
	}
}

// TestClosedSetSourceCheckFailsOnSamples proves the check reports a literal in
// each refused position and does not report a set word inside a longer text.
func TestClosedSetSourceCheckFailsOnSamples(t *testing.T) {
	fixture := loadTypedAccessFixture(t)
	values := closedSetValues()
	for _, sample := range fixture.Samples {
		t.Run(sample.Name, func(t *testing.T) {
			refused, err := findClosedSetLiterals(sample.Name+".go", sample.Source, values)
			if err != nil {
				t.Fatalf("parse the sample: %v", err)
			}
			if got := len(refused) > 0; got != sample.Fails {
				t.Fatalf("sample %s: the check reported %v, the fixture says fails=%v", sample.Name, describeLiterals(refused), sample.Fails)
			}
		})
	}
}

func functionLabel(function string) string {
	if function == "" {
		return "package scope"
	}
	return "func " + function
}

func describeLiterals(literals []closedSetLiteral) string {
	var parts []string
	for _, literal := range literals {
		parts = append(parts, fmt.Sprintf("%q as %s at %s", literal.Value, literal.Context, literal.Position))
	}
	if len(parts) == 0 {
		return "nothing"
	}
	return strings.Join(parts, "; ")
}

// ruleLiteral is one string literal that names a rule function, with the
// top-level declaration it is in.
type ruleLiteral struct {
	Function    string
	Declaration string
	Position    token.Position
}

// findRuleLiterals returns each string literal of a source that names a rule
// function or the consent lookup, with its top-level declaration (a function
// name, or the name of a package-level const or var).
func findRuleLiterals(name, source string) ([]ruleLiteral, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, source, 0)
	if err != nil {
		return nil, err
	}
	var found []ruleLiteral
	report := func(value string, pos token.Pos, declaration string) {
		for _, function := range append(slices.Clone(ruleFunctionNames), consentLookupName) {
			if ruleCallPattern(function).MatchString(value) {
				found = append(found, ruleLiteral{Function: function, Declaration: declaration, Position: fset.Position(pos)})
			}
		}
	}
	scan := func(root ast.Node, declaration string) {
		inChain := map[ast.Node]bool{}
		ast.Inspect(root, func(node ast.Node) bool {
			if chain, ok := node.(*ast.BinaryExpr); ok && chain.Op == token.ADD && !inChain[chain] {
				// A chain of string literals joined with +: read it as one text,
				// so that a name split across two literals is still seen.
				if value, ok := concatenatedLiterals(chain, inChain); ok {
					report(value, chain.Pos(), declaration)
					return false
				}
			}
			lit, ok := node.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			value, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			report(value, lit.Pos(), declaration)
			return true
		})
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			// A method is keyed Receiver.Method, as in the closed-set check,
			// so a method never shares the key of a function of its name.
			declaration := d.Name.Name
			if d.Recv != nil && len(d.Recv.List) == 1 {
				declaration = receiverName(d.Recv.List[0].Type) + "." + declaration
			}
			scan(d, declaration)
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				value, ok := spec.(*ast.ValueSpec)
				if !ok {
					scan(spec, "")
					continue
				}
				for i, v := range value.Values {
					declaration := ""
					if i < len(value.Names) {
						declaration = value.Names[i].Name
					}
					scan(v, declaration)
				}
			}
		}
	}
	return found, nil
}

// ruleCallPattern matches a call of one function in SQL text, with any white
// space before the opening parenthesis.
func ruleCallPattern(function string) *regexp.Regexp {
	return regexp.MustCompile(`\b` + regexp.QuoteMeta(function) + `\s*\(`)
}

// concatenatedLiterals returns the text of a + chain whose every operand is a
// string literal, and marks each inner chain as read.
func concatenatedLiterals(expr ast.Expr, inChain map[ast.Node]bool) (string, bool) {
	switch e := ast.Unparen(expr).(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		value, err := strconv.Unquote(e.Value)
		return value, err == nil
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		left, ok := concatenatedLiterals(e.X, inChain)
		if !ok {
			return "", false
		}
		right, ok := concatenatedLiterals(e.Y, inChain)
		if !ok {
			return "", false
		}
		inChain[e] = true
		return left + right, true
	}
	return "", false
}

// ruleLiteralProblems checks one source against the declarations that may
// name a rule function in it (declaration -> the one function it may name).
// It returns each problem as text, and the declarations that named their
// function.
func ruleLiteralProblems(name, source string, allowed map[string]string) ([]string, map[string]bool, error) {
	literals, err := findRuleLiterals(name, source)
	if err != nil {
		return nil, nil, err
	}
	var problems []string
	seen := map[string]bool{}
	for _, literal := range literals {
		if literal.Function == consentLookupName {
			problems = append(problems, fmt.Sprintf("%s: a string literal in %s names %s. Only the function collective_share_reads and the facts statement of the query files name it; "+
				"call collective_share_reads, or read the facts with ListTranscriptShareReadFacts", literal.Position, functionLabel(literal.Declaration), consentLookupName))
			continue
		}
		function, listed := allowed[literal.Declaration]
		if !listed {
			problems = append(problems, fmt.Sprintf("%s: a string literal in %s names %s, and %s lists no rule statement there. Add the declaration that holds or returns the statement to rule_statements, "+
				"with its rule, so that the plan test checks that the rule is inlined", literal.Position, functionLabel(literal.Declaration), literal.Function, typedAccessFixturePath))
			continue
		}
		if literal.Function != function {
			problems = append(problems, fmt.Sprintf("%s: %s is listed with the rule function %s but names %s; correct the statement or its rule", literal.Position, literal.Declaration, function, literal.Function))
			continue
		}
		seen[literal.Declaration] = true
	}
	return problems, seen, nil
}

// TestRuleLiteralCheckFailsOnSamples proves that the check of rule literals
// reports a name outside a listed declaration, a name with white space before
// its parenthesis, a name split across joined literals and the consent lookup,
// and that it accepts a listed declaration.
func TestRuleLiteralCheckFailsOnSamples(t *testing.T) {
	fixture := loadTypedAccessFixture(t)
	var names []string
	for _, sample := range fixture.RuleSamples {
		names = append(names, sample.Name)
		t.Run(sample.Name, func(t *testing.T) {
			allowed := map[string]string{}
			for declaration, rule := range sample.Allowed {
				allowed[declaration] = rule.function()
			}
			problems, _, err := ruleLiteralProblems(sample.Name+".go", sample.Source, allowed)
			if err != nil {
				t.Fatalf("parse the sample: %v", err)
			}
			if got := len(problems) > 0; got != sample.Fails {
				t.Fatalf("sample %s: the check reported %v, the fixture says fails=%v", sample.Name, problems, sample.Fails)
			}
		})
	}
	want := slices.Clone(requiredRuleSamples)
	sort.Strings(names)
	sort.Strings(want)
	if !slices.Equal(names, want) {
		t.Fatalf("%s has rule_samples %v, the driver's manifest requires exactly %v", typedAccessFixturePath, names, want)
	}
}

// TestReadRuleStatementsBuiltInGo holds rule_statements to the source of the
// handler package. A string literal that names a rule function is inside a
// listed declaration (or its text_in) and names that entry's rule function; no
// string literal names share_opens_to_every_reader; and each listed text names
// its rule function. With the check of the key `rule` of the SQL statement
// manifest, this is the closed set of places that name the consent lookup.
func TestReadRuleStatementsBuiltInGo(t *testing.T) {
	fixture := loadTypedAccessFixture(t)
	var declared []string
	allowed := map[string]map[string]string{} // file -> declaration -> function
	for _, statement := range fixture.RuleStatements {
		declared = append(declared, statement.Declaration)
		if allowed[statement.File] == nil {
			allowed[statement.File] = map[string]string{}
		}
		allowed[statement.File][statement.textDeclaration()] = statement.Rule.function()
	}
	want := slices.Clone(requiredRuleStatements)
	sort.Strings(declared)
	sort.Strings(want)
	if !slices.Equal(declared, want) {
		t.Fatalf("%s lists rule_statements %v, the driver's manifest requires exactly %v; add or remove the entry in both places", typedAccessFixturePath, declared, want)
	}

	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read the handler package directory: %v", err)
	}
	seen := map[string]bool{}
	for _, entry := range files {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		problems, named, err := ruleLiteralProblems(name, string(source), allowed[name])
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, problem := range problems {
			t.Error(problem)
		}
		for declaration := range named {
			seen[name+"/"+declaration] = true
		}
	}
	for _, statement := range fixture.RuleStatements {
		if !seen[statement.File+"/"+statement.textDeclaration()] {
			t.Errorf("rule statement %s (rule %s) of %s: no string literal of %s in %s names %s; correct the entry or the statement",
				statement.Declaration, statement.Rule, typedAccessFixturePath, statement.textDeclaration(), statement.File, statement.Rule.function())
		}
	}
}

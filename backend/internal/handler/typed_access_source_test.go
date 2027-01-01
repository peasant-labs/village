package handler

import (
	_ "embed"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/url"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/peasant-labs/schema"
	"gopkg.in/yaml.v3"

	"github.com/peasant-labs/village/backend/internal/collectiveaccess"
	"github.com/peasant-labs/village/backend/internal/database/queryplan"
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
	Excluded         []typedAccessExclusion `yaml:"excluded_files"`
	Exceptions       []typedAccessException `yaml:"exceptions"`
	PolicyStatements []policyStatement      `yaml:"policy_statements"`
	PolicySamples    []policySample         `yaml:"policy_samples"`
	Samples          []typedAccessSample    `yaml:"samples"`
	ActionFiles      []actionFile           `yaml:"action_files"`
	ImportSamples    []typedAccessSample    `yaml:"import_samples"`
}

// statementAction is the action of the collective policy whose row a Go-built
// statement asks: the same closed set as the key `action` of the SQL
// statement manifest. Only the actions with a SQL row function are accepted.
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
		return fmt.Errorf("line %d: action %q is not an action whose row a statement asks; the actions are %v", node.Line, node.Value, sqlDecidedActions)
	}
	a.Action = sqlDecidedActions[i]
	return nil
}

// function is the one row function a statement of the action calls.
func (a statementAction) function() string {
	return "collective_allows_" + a.String()
}

// policyStatement is one SQL statement that Go builds and that asks the row of
// an action of the collective policy. TextIn names the declaration that holds
// the call of the row function when it is not Declaration itself.
type policyStatement struct {
	File        string          `yaml:"file"`
	Declaration string          `yaml:"declaration"`
	Action      statementAction `yaml:"action"`
	TextIn      string          `yaml:"text_in"`
	// Filter names a fact that the statement also tests with its own filter
	// before it asks its row (TestGoBuiltStatementFiltersFollowTheirRows).
	Filter statementFilter `yaml:"filter"`
}

// statementFilter is a fact of the collective access policy that a Go-built
// statement also tests with its own filter. The zero value is no filter.
type statementFilter struct{ collectiveaccess.Fact }

// UnmarshalYAML accepts only a fact whose filter text the check knows.
func (f *statementFilter) UnmarshalYAML(node *yaml.Node) error {
	if node.Value != collectiveaccess.FactTranscriptIsShared.String() {
		return fmt.Errorf("line %d: filter %q is not a fact whose filter text the check knows; the one known filter is %s", node.Line, node.Value, collectiveaccess.FactTranscriptIsShared)
	}
	f.Fact = collectiveaccess.FactTranscriptIsShared
	return nil
}

func (s policyStatement) textDeclaration() string {
	if s.TextIn != "" {
		return s.TextIn
	}
	return s.Declaration
}

// policySample is a short Go source that the check of row-function literals reads, with
// the declarations that may name a row function in it.
type policySample struct {
	Name    string                     `yaml:"name"`
	Fails   bool                       `yaml:"fails"`
	Allowed map[string]statementAction `yaml:"allowed"`
	Source  string                     `yaml:"source"`
}

var requiredPolicySamples = []string{
	"row-function-name-outside-a-listed-declaration", "row-function-name-in-its-listed-declaration",
	"row-function-name-with-space-before-the-parenthesis", "row-function-name-split-across-joined-literals",
	"consent-lookup-named-in-go", "other-row-function-in-a-listed-declaration",
	"row-function-name-in-a-comment-only", "method-with-the-name-of-a-listed-function",
}

// requiredPolicyStatements is the deletion guard of policy_statements, by
// declaration: the fixture's list must equal it.
var requiredPolicyStatements = []string{"pagedReadCensusQuery", "pagedReadSampleQuery", "pagedReadOneReaderQuery", "buildTranscriptListQuery"}

// policyFunctionNames are the SQL functions of the collective policy
// (migration 062): each row function and each fact function.
var policyFunctionNames = func() []string {
	names := []string{
		"collective_allows_read_transcript_from_facts",
		"collective_allows_pull_transcript_from_facts",
		"collective_allows_list_transcript_globally_from_facts",
	}
	for _, a := range collectiveaccess.AllActions {
		names = append(names, "collective_allows_"+a.String())
	}
	for _, f := range collectiveaccess.AllFacts {
		names = append(names, f.String())
	}
	return names
}()

// consentLookupName is the consent lookup of migration 058. Only the three row
// functions for a query (collective_allows_read_transcript,
// collective_allows_pull_transcript and
// collective_allows_list_transcript_globally) and the two facts statements of
// the query files name it.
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

// rowFunctionLiteral is one string literal that names a row function, with the
// top-level declaration it is in.
type rowFunctionLiteral struct {
	Function    string
	Declaration string
	Position    token.Position
}

// findRowFunctionLiterals returns each string literal of a source that names a row
// function or the consent lookup, with its top-level declaration (a function
// name, or the name of a package-level const or var).
func findRowFunctionLiterals(name, source string) ([]rowFunctionLiteral, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, source, 0)
	if err != nil {
		return nil, err
	}
	var found []rowFunctionLiteral
	report := func(value string, pos token.Pos, declaration string) {
		for _, function := range append(slices.Clone(policyFunctionNames), consentLookupName) {
			if functionCallPattern(function).MatchString(value) {
				found = append(found, rowFunctionLiteral{Function: function, Declaration: declaration, Position: fset.Position(pos)})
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

// functionCallPattern matches a call of one function in SQL text, with any white
// space before the opening parenthesis.
func functionCallPattern(function string) *regexp.Regexp {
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

// rowFunctionLiteralProblems checks one source against the declarations that may
// name a row function in it (declaration -> the one function it may name).
// It returns each problem as text, and the declarations that named their
// function.
func rowFunctionLiteralProblems(name, source string, allowed map[string]string) ([]string, map[string]bool, error) {
	literals, err := findRowFunctionLiterals(name, source)
	if err != nil {
		return nil, nil, err
	}
	var problems []string
	seen := map[string]bool{}
	for _, literal := range literals {
		if literal.Function == consentLookupName {
			problems = append(problems, fmt.Sprintf("%s: a string literal in %s names %s. Only the three row functions for a query and the two facts statements of the query files name it; "+
				"call the row function for a query of the action, or read the facts with ListTranscriptShareReadFacts or ListApprovedShareReadFactsForViewer", literal.Position, functionLabel(literal.Declaration), consentLookupName))
			continue
		}
		function, listed := allowed[literal.Declaration]
		if !listed {
			problems = append(problems, fmt.Sprintf("%s: a string literal in %s names %s, and %s lists no policy statement there. Add the declaration that holds or returns the statement to policy_statements, "+
				"with its action, so that the plan test checks that the row is inlined", literal.Position, functionLabel(literal.Declaration), literal.Function, typedAccessFixturePath))
			continue
		}
		if literal.Function != function {
			problems = append(problems, fmt.Sprintf("%s: %s is listed with the row function %s but names %s; correct the statement or its action", literal.Position, literal.Declaration, function, literal.Function))
			continue
		}
		seen[literal.Declaration] = true
	}
	return problems, seen, nil
}

// TestRowFunctionLiteralCheckFailsOnSamples proves that the check of row-function literals
// reports a name outside a listed declaration, a name with white space before
// its parenthesis, a name split across joined literals and the consent lookup,
// and that it accepts a listed declaration.
func TestRowFunctionLiteralCheckFailsOnSamples(t *testing.T) {
	fixture := loadTypedAccessFixture(t)
	var names []string
	for _, sample := range fixture.PolicySamples {
		names = append(names, sample.Name)
		t.Run(sample.Name, func(t *testing.T) {
			allowed := map[string]string{}
			for declaration, action := range sample.Allowed {
				allowed[declaration] = action.function()
			}
			problems, _, err := rowFunctionLiteralProblems(sample.Name+".go", sample.Source, allowed)
			if err != nil {
				t.Fatalf("parse the sample: %v", err)
			}
			if got := len(problems) > 0; got != sample.Fails {
				t.Fatalf("sample %s: the check reported %v, the fixture says fails=%v", sample.Name, problems, sample.Fails)
			}
		})
	}
	want := slices.Clone(requiredPolicySamples)
	sort.Strings(names)
	sort.Strings(want)
	if !slices.Equal(names, want) {
		t.Fatalf("%s has policy_samples %v, the driver's manifest requires exactly %v", typedAccessFixturePath, names, want)
	}
}

// TestPolicyStatementsBuiltInGo holds policy_statements to the source of the
// handler package. A string literal that names a function of the policy is
// inside a listed declaration (or its text_in) and names that entry's row
// function; no string literal names share_opens_to_every_reader or a fact
// function; and each listed text names its row function. With the check of the
// keys `action` and `facts_for` of the SQL statement manifest, this is the closed set of places
// that name the consent lookup.
func TestPolicyStatementsBuiltInGo(t *testing.T) {
	fixture := loadTypedAccessFixture(t)
	var declared []string
	allowed := map[string]map[string]string{} // file -> declaration -> function
	for _, statement := range fixture.PolicyStatements {
		declared = append(declared, statement.Declaration)
		if allowed[statement.File] == nil {
			allowed[statement.File] = map[string]string{}
		}
		allowed[statement.File][statement.textDeclaration()] = statement.Action.function()
	}
	want := slices.Clone(requiredPolicyStatements)
	sort.Strings(declared)
	sort.Strings(want)
	if !slices.Equal(declared, want) {
		t.Fatalf("%s lists policy_statements %v, the driver's manifest requires exactly %v; add or remove the entry in both places", typedAccessFixturePath, declared, want)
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
		problems, named, err := rowFunctionLiteralProblems(name, string(source), allowed[name])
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
	for _, statement := range fixture.PolicyStatements {
		if !seen[statement.File+"/"+statement.textDeclaration()] {
			t.Errorf("policy statement %s (action %s) of %s: no string literal of %s in %s names %s; correct the entry or the statement",
				statement.Declaration, statement.Action, typedAccessFixturePath, statement.textDeclaration(), statement.File, statement.Action.function())
		}
	}
}

// actionFile names the one constructor of the collective policy that one
// production file of the handler package calls, or none, with the reason.
type actionFile struct {
	File        string `yaml:"file"`
	Constructor string `yaml:"constructor"`
	Reason      string `yaml:"reason"`
}

// actionConstructors maps the name of each request constructor of package
// collectiveaccess to its action. A constructor added to the package needs an
// entry here.
var actionConstructors = map[string]collectiveaccess.Action{
	"ViewCollectivePage":     collectiveaccess.ActionViewCollectivePage,
	"ReadTranscript":         collectiveaccess.ActionReadTranscript,
	"PullTranscript":         collectiveaccess.ActionPullTranscript,
	"ListTranscriptGlobally": collectiveaccess.ActionListTranscriptGlobally,
	"ReadRepositories":       collectiveaccess.ActionReadRepositories,
	"SeeRetractedNotice":     collectiveaccess.ActionSeeRetractedNotice,
	"ReadSharingLog":         collectiveaccess.ActionReadSharingLog,
}

// requiredActionFiles is the deletion guard of action_files, by file.
// requiredImportSamples names the samples of import_samples that prove the
// import check can fail.
var requiredImportSamples = []string{"alias-import", "dot-import", "plain-import"}

var requiredActionFiles = []string{
	"attachment_effects.go", "collective_access.go", "collective_read_facts.go", "collective_repos.go",
	"pull.go", "sharing_log.go", "transcript_absentee.go", "transcripts.go",
}

// constructorCalls returns the name of each constructor of package
// collectiveaccess that a source calls, as collectiveaccess.<Name>, with the
// position of each call.
func constructorCalls(name, source string) (map[string][]token.Position, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, source, 0)
	if err != nil {
		return nil, err
	}
	calls := map[string][]token.Position{}
	ast.Inspect(file, func(node ast.Node) bool {
		sel, ok := node.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok || pkg.Name != "collectiveaccess" {
			return true
		}
		if _, isConstructor := actionConstructors[sel.Sel.Name]; isConstructor {
			calls[sel.Sel.Name] = append(calls[sel.Sel.Name], fset.Position(sel.Pos()))
		}
		return true
	})
	return calls, nil
}

// TestEachHandlerFileAsksItsOneAction holds each production file of the
// handler package to the constructor that action_files names for it: a file
// that names a constructor of package collectiveaccess is listed, names only
// its listed constructor, and a listed file names it. No file names
// ListTranscriptGlobally: only SQL asks that action's row. Two rows are equal
// today, so a wrong constructor at a call site changes no answer; this source
// guard is what sees it.
func TestEachHandlerFileAsksItsOneAction(t *testing.T) {
	fixture := loadTypedAccessFixture(t)
	listed := map[string]actionFile{}
	var files []string
	for _, entry := range fixture.ActionFiles {
		if _, repeated := listed[entry.File]; repeated {
			t.Fatalf("%s lists %s twice in action_files", typedAccessFixturePath, entry.File)
		}
		if entry.Constructor != "" {
			if _, ok := actionConstructors[entry.Constructor]; !ok {
				t.Fatalf("%s names the constructor %q for %s, which is not a constructor of package collectiveaccess", typedAccessFixturePath, entry.Constructor, entry.File)
			}
		}
		if strings.TrimSpace(entry.Reason) == "" {
			t.Fatalf("%s lists %s in action_files with no reason; say which action the file asks and why", typedAccessFixturePath, entry.File)
		}
		listed[entry.File] = entry
		files = append(files, entry.File)
	}
	want := slices.Clone(requiredActionFiles)
	sort.Strings(files)
	sort.Strings(want)
	if !slices.Equal(files, want) {
		t.Fatalf("%s lists action_files %v, the driver's manifest requires exactly %v; add or remove the entry in both places", typedAccessFixturePath, files, want)
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read the handler package directory: %v", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		calls, err := constructorCalls(name, string(source))
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		if problem := collectiveAccessImportProblem(name, string(source)); problem != "" {
			t.Error(problem)
		}
		if at, ok := calls["ListTranscriptGlobally"]; ok {
			t.Errorf("%v: %s names collectiveaccess.ListTranscriptGlobally; only SQL asks the list_transcript_globally row (collective_allows_list_transcript_globally)", at, name)
		}
		entry, isListed := listed[name]
		if !isListed {
			if len(calls) > 0 {
				t.Errorf("%s calls the constructors %v of package collectiveaccess and is not in action_files of %s; add it with its one constructor and the reason", name, constructorNames(calls), typedAccessFixturePath)
			}
			continue
		}
		for constructor, at := range calls {
			if constructor != entry.Constructor {
				t.Errorf("%v: %s calls collectiveaccess.%s, but %s holds it to %q; a file asks its one action, so call the constructor of that action or move the call",
					at, name, constructor, typedAccessFixturePath, entry.Constructor)
			}
		}
		if entry.Constructor != "" && len(calls[entry.Constructor]) == 0 {
			t.Errorf("%s is held to collectiveaccess.%s in %s but does not call it; correct the entry", name, entry.Constructor, typedAccessFixturePath)
		}
	}
}

// collectiveAccessPackage is the import path of the collective access policy.
const collectiveAccessPackage = "github.com/peasant-labs/village/backend/internal/collectiveaccess"

// collectiveAccessImportProblem reports an import of the policy package under
// another name (an alias, a dot import or a blank import). constructorCalls
// sees only collectiveaccess.<Name>, so such an import would hide a call.
func collectiveAccessImportProblem(name, source string) string {
	file, err := parser.ParseFile(token.NewFileSet(), name, source, parser.ImportsOnly)
	if err != nil {
		return fmt.Sprintf("parse the imports of %s: %v", name, err)
	}
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || path != collectiveAccessPackage || spec.Name == nil || spec.Name.Name == "collectiveaccess" {
			continue
		}
		return fmt.Sprintf("%s imports %s as %q; import it under its own name so the source guard sees each constructor it calls", name, collectiveAccessPackage, spec.Name.Name)
	}
	return ""
}

func constructorNames(m map[string][]token.Position) []string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// goBuiltStatementTexts returns each text that the declaration of one entry of
// policy_statements builds, with each string argument written into its
// placeholder as a quoted literal (and every other argument as NULL), so the
// visibility comparison the code makes is in the text. A new entry needs a
// case here.
func goBuiltStatementTexts(t *testing.T, declaration string) []string {
	t.Helper()
	switch declaration {
	case "pagedReadCensusQuery":
		return []string{pagedReadCensusQuery}
	case "pagedReadSampleQuery":
		return []string{pagedReadSampleQuery}
	case "pagedReadOneReaderQuery":
		return []string{pagedReadOneReaderQuery}
	case "buildTranscriptListQuery":
		viewer := &AuthUser{ID: uuid.MustParse("00000000-0000-0000-0000-000000000001"), Username: "filter-viewer"}
		built := buildTranscriptListQuery(transcriptListQueryInput{Viewer: viewer, Query: url.Values{}, Paging: transcriptListPage{page: 1, perPage: 20}})
		return []string{
			withArguments(built.selectQuery, built.selectArgs),
			withArguments(built.countQuery, built.countArgs),
			withArguments(built.agentCountQuery, built.agentCountArgs),
		}
	default:
		t.Fatalf("policy_statements lists %s, and the filter check has no text for it; add a case to goBuiltStatementTexts", declaration)
		return nil
	}
}

var placeholder = regexp.MustCompile(`\$(\d+)`)

// withArguments writes each string argument into its placeholder as a quoted
// literal, and NULL for any other argument.
func withArguments(text string, args []any) string {
	return placeholder.ReplaceAllStringFunc(text, func(p string) string {
		n, _ := strconv.Atoi(p[1:])
		if n < 1 || n > len(args) {
			return p
		}
		if v, ok := args[n-1].(string); ok {
			return "'" + strings.ReplaceAll(v, "'", "''") + "'"
		}
		return "NULL"
	})
}

// TestGoBuiltStatementFiltersFollowTheirRows applies the check of
// TestStatementFiltersFollowTheirRows (database package) to the statements
// that Go builds: it builds each text with its arguments, and holds the
// visibility comparisons in the scope of each call of the entry's row function
// to the entry's `filter`, and the filter to the row.
func TestGoBuiltStatementFiltersFollowTheirRows(t *testing.T) {
	fixture := loadTypedAccessFixture(t)
	checked := 0
	for _, statement := range fixture.PolicyStatements {
		declared := statement.Filter.Fact != collectiveaccess.Fact(0)
		if declared {
			checked++
			if !collectiveaccess.EveryAlternativeNeeds(statement.Action.Action, statement.Filter.Fact) {
				t.Errorf("policy statement %s filters by %s before it asks %s, but an alternative of that row does not need %s; remove the filter and the declaration",
					statement.Declaration, statement.Filter, statement.Action, statement.Filter)
			}
		}
		for _, text := range goBuiltStatementTexts(t, statement.Declaration) {
			for _, problem := range queryplan.FilterProblems(text, statement.Action.function(), declared,
				statement.Action.Action == collectiveaccess.ActionReadTranscript) {
				t.Errorf("policy statement %s (action %s, filter %s): %s", statement.Declaration, statement.Action, statement.Filter, problem)
			}
		}
	}
	if checked == 0 {
		t.Fatalf("%s declares no filter on policy_statements; buildTranscriptListQuery declares filter: transcript_is_shared", typedAccessFixturePath)
	}
}

// TestCollectiveAccessImportCheckFailsOnSamples proves the import check reports
// an alias and a dot import, and accepts the plain import.
func TestCollectiveAccessImportCheckFailsOnSamples(t *testing.T) {
	fixture := loadTypedAccessFixture(t)
	var names []string
	for _, sample := range fixture.ImportSamples {
		names = append(names, sample.Name)
		if got := collectiveAccessImportProblem(sample.Name+".go", sample.Source) != ""; got != sample.Fails {
			t.Errorf("import sample %s: the check reported %v, the fixture says fails=%v", sample.Name, got, sample.Fails)
		}
	}
	want := slices.Clone(requiredImportSamples)
	sort.Strings(names)
	sort.Strings(want)
	if !slices.Equal(names, want) {
		t.Fatalf("%s has import_samples %v, the driver requires exactly %v", typedAccessFixturePath, names, want)
	}
}

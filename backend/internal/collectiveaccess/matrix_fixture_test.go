package collectiveaccess

import (
	"bytes"
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/peasant-labs/schema"
	"gopkg.in/yaml.v3"
)

// readMatrixFile is the shared policy fixture. The Go driver
// (collectiveaccess_test.go) and the SQL driver (sql_policy_integration_test.go)
// both load it through loadReadMatrix.
const readMatrixFile = "testdata/collective-read-matrix.yaml"

//go:embed testdata/collective-read-matrix.yaml
var readMatrixYAML []byte

// fixtureFacts is the through list of an answer, decoded strictly into Facts.
type fixtureFacts []Fact

// UnmarshalYAML refuses a name that is not a fact.
func (fs *fixtureFacts) UnmarshalYAML(node *yaml.Node) error {
	var names []string
	if err := node.Decode(&names); err != nil {
		return err
	}
	out := make(fixtureFacts, 0, len(names))
	for _, name := range names {
		i := slices.IndexFunc(AllFacts, func(f Fact) bool { return f.String() == name })
		if i < 0 {
			return fmt.Errorf("line %d: %q is not a fact of AllFacts", node.Line, name)
		}
		out = append(out, AllFacts[i])
	}
	*fs = out
	return nil
}

// fixtureRefusal is the refusal of an answer, decoded strictly.
type fixtureRefusal Refusal

// UnmarshalYAML refuses a name that is not a refusal.
func (r *fixtureRefusal) UnmarshalYAML(node *yaml.Node) error {
	i := slices.IndexFunc(allRefusals, func(x Refusal) bool { return x.String() == node.Value })
	if i < 0 {
		return fmt.Errorf("line %d: %q is not a refusal of allRefusals", node.Line, node.Value)
	}
	*r = fixtureRefusal(allRefusals[i])
	return nil
}

// matrixAnswer is one expected answer: allowed through the alternative of
// Through, or refused with Refusal. A null share cell has neither.
type matrixAnswer struct {
	Allowed bool           `yaml:"allowed"`
	Through fixtureFacts   `yaml:"through"`
	Refusal fixtureRefusal `yaml:"refusal"`
}

// decision is the Decision this answer names.
func (a matrixAnswer) decision() Decision {
	if a.Allowed {
		return Decision{Allowed: true, Through: Facts(a.Through...)}
	}
	return Decision{Refusal: Refusal(a.Refusal)}
}

// check reports why the answer is malformed, or "" when it is well formed.
// null says whether the cell is a null share cell, which has no through and
// no refusal.
func (a matrixAnswer) check(null bool) string {
	switch {
	case null:
		if len(a.Through) > 0 || a.Refusal != 0 {
			return "a null share cell has no through and no refusal"
		}
	case a.Allowed:
		if len(a.Through) == 0 || a.Refusal != 0 {
			return "an allowed answer has a through list and no refusal"
		}
		if got := Facts(a.Through...).List(); !slices.Equal(got, []Fact(a.Through)) {
			return fmt.Sprintf("through lists %v; write each fact once, in the order of AllFacts: %v", a.Through, got)
		}
	default:
		if len(a.Through) > 0 || a.Refusal == 0 {
			return "a refused answer has a refusal and no through list"
		}
	}
	return ""
}

type matrixCell struct {
	Name               string       `yaml:"name"`
	SignedIn           bool         `yaml:"signed_in"`
	Role               *string      `yaml:"role"`
	ReadSetting        string       `yaml:"read_setting"`
	ViewCollectivePage matrixAnswer `yaml:"view_collective_page"`
	ReadRepositories   matrixAnswer `yaml:"read_repositories"`
	SeeRetractedNotice matrixAnswer `yaml:"see_retracted_notice"`
	ReadSharingLog     matrixAnswer `yaml:"read_sharing_log"`
}

// shareFact is the consent input of a share cell: the answer of
// share_opens_to_every_reader. shareFactNull exists only in SQL.
type shareFact string

const (
	shareFactOpens  shareFact = "opens"
	shareFactClosed shareFact = "closed"
	shareFactNull   shareFact = "null"
)

// UnmarshalYAML refuses a fact outside the set, so a typo cannot become a
// cell that no driver understands.
func (f *shareFact) UnmarshalYAML(node *yaml.Node) error {
	var raw string
	if err := node.Decode(&raw); err != nil {
		return err
	}
	switch v := shareFact(raw); v {
	case shareFactOpens, shareFactClosed, shareFactNull:
		*f = v
		return nil
	default:
		return fmt.Errorf("line %d: fact %q is not opens, closed or null", node.Line, raw)
	}
}

// sqlArg is the consent argument of a row function with the suffix
// _from_facts for this fact.
func (f shareFact) sqlArg() *bool {
	switch f {
	case shareFactOpens:
		v := true
		return &v
	case shareFactClosed:
		v := false
		return &v
	default:
		return nil
	}
}

// shareCell is one cell of the read_transcript row.
type shareCell struct {
	Name           string       `yaml:"name"`
	SignedIn       bool         `yaml:"signed_in"`
	Role           *string      `yaml:"role"`
	ReadSetting    string       `yaml:"read_setting"`
	Visibility     string       `yaml:"visibility"`
	Fact           shareFact    `yaml:"fact"`
	ReadTranscript matrixAnswer `yaml:"read_transcript"`
}

// transcriptCell is one cell of the pull_transcript and
// list_transcript_globally rows.
type transcriptCell struct {
	Name                   string       `yaml:"name"`
	SignedIn               bool         `yaml:"signed_in"`
	Role                   *string      `yaml:"role"`
	ReadSetting            string       `yaml:"read_setting"`
	Visibility             string       `yaml:"visibility"`
	Fact                   shareFact    `yaml:"fact"`
	PullTranscript         matrixAnswer `yaml:"pull_transcript"`
	ListTranscriptGlobally matrixAnswer `yaml:"list_transcript_globally"`
}

// readMatrix is the decoded fixture.
type readMatrix struct {
	Cells           []matrixCell
	ShareCells      []shareCell
	TranscriptCells []transcriptCell
}

// decodeStrict decodes YAML and fails on a key that the target does not
// declare, so a mistyped key cannot silently become a zero value.
func decodeStrict(raw []byte, out any) error {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	return dec.Decode(out)
}

// matrixSlug writes a stored value as a name part: lower-case letters and
// digits stay, "_" becomes "-", any other byte becomes "x" and two hex
// digits, and the empty value becomes "empty".
func matrixSlug(v string) string {
	if v == "" {
		return "empty"
	}
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			b.WriteByte(c)
		case c == '_':
			b.WriteByte('-')
		default:
			fmt.Fprintf(&b, "x%02x", c)
		}
	}
	return b.String()
}

// matrixCellName derives the one name a cell with this content must carry.
func matrixCellName(signedIn bool, role *string, readSetting string) string {
	who := "signed-out"
	switch {
	case !signedIn:
	case role == nil:
		who = "no-row"
	default:
		who = "role-" + matrixSlug(*role)
	}
	return who + "-reads-" + matrixSlug(readSetting)
}

// transcriptCellName derives the one name a transcript cell with this content
// must carry. It differs from the name of a share cell with the same content.
func transcriptCellName(signedIn bool, role *string, readSetting, visibility string, fact shareFact) string {
	return matrixCellName(signedIn, role, readSetting) + "-pull-" + matrixSlug(visibility) + "-" + string(fact)
}

// shareCellName derives the one name a share cell with this content must
// carry.
func shareCellName(signedIn bool, role *string, readSetting, visibility string, fact shareFact) string {
	return matrixCellName(signedIn, role, readSetting) + "-row-" + matrixSlug(visibility) + "-" + string(fact)
}

// loadReadMatrix decodes the fixture strictly and checks its manifest: every
// required name is present, no name repeats across the cell lists, every name
// matches its content, a signed-out cell has no role, and every answer is
// well formed.
func loadReadMatrix(t *testing.T) readMatrix {
	t.Helper()
	var doc struct {
		Required        []string         `yaml:"required"`
		Cells           []matrixCell     `yaml:"cells"`
		ShareCells      []shareCell      `yaml:"share_cells"`
		TranscriptCells []transcriptCell `yaml:"transcript_cells"`
	}
	if err := decodeStrict(readMatrixYAML, &doc); err != nil {
		t.Fatalf("%s does not decode (an unknown key fails on purpose); fix the YAML: %v", readMatrixFile, err)
	}
	if len(doc.Required) == 0 || len(doc.Cells) == 0 || len(doc.ShareCells) == 0 || len(doc.TranscriptCells) == 0 {
		t.Fatalf("%s has an empty required list or an empty cell list; the policy would be checked against nothing", readMatrixFile)
	}
	seen := map[string]bool{}
	name := func(n string, signedIn bool, role *string, want string) {
		t.Helper()
		if seen[n] {
			t.Fatalf("%s names cell %q twice; give each cell one unique name", readMatrixFile, n)
		}
		seen[n] = true
		if !signedIn && role != nil {
			t.Fatalf("%s cell %q is signed out but has a role; a signed-out principal has no membership row", readMatrixFile, n)
		}
		if n != want {
			t.Fatalf("%s cell %q has content that names it %q; a cell must not keep its name and change its content, so rename it or restore its content", readMatrixFile, n, want)
		}
	}
	answer := func(cell string, action Action, a matrixAnswer, null bool) {
		t.Helper()
		if problem := a.check(null); problem != "" {
			t.Fatalf("%s cell %q, %s: %s", readMatrixFile, cell, action, problem)
		}
	}
	for _, c := range doc.Cells {
		name(c.Name, c.SignedIn, c.Role, matrixCellName(c.SignedIn, c.Role, c.ReadSetting))
		answer(c.Name, ActionViewCollectivePage, c.ViewCollectivePage, false)
		answer(c.Name, ActionReadRepositories, c.ReadRepositories, false)
		answer(c.Name, ActionSeeRetractedNotice, c.SeeRetractedNotice, false)
		answer(c.Name, ActionReadSharingLog, c.ReadSharingLog, false)
	}
	for _, c := range doc.ShareCells {
		name(c.Name, c.SignedIn, c.Role, shareCellName(c.SignedIn, c.Role, c.ReadSetting, c.Visibility, c.Fact))
		answer(c.Name, ActionReadTranscript, c.ReadTranscript, c.Fact == shareFactNull)
	}
	for _, c := range doc.TranscriptCells {
		name(c.Name, c.SignedIn, c.Role, transcriptCellName(c.SignedIn, c.Role, c.ReadSetting, c.Visibility, c.Fact))
		answer(c.Name, ActionPullTranscript, c.PullTranscript, c.Fact == shareFactNull)
		answer(c.Name, ActionListTranscriptGlobally, c.ListTranscriptGlobally, c.Fact == shareFactNull)
	}
	for _, n := range doc.Required {
		if !seen[n] {
			t.Fatalf("%s lost required cell %q; restore it, or remove it from the required list on purpose", readMatrixFile, n)
		}
	}
	return readMatrix{Cells: doc.Cells, ShareCells: doc.ShareCells, TranscriptCells: doc.TranscriptCells}
}

// TestReadMatrixCoversTheContractSets requires, for every read value of the
// contract and every principal kind (signed out, no row, each role of the
// contract): a cell; a share cell for every visibility of the contract with
// opens and with closed; and a transcript cell for every visibility of the
// contract with opens and with closed. A value added to the contract fails here until the fixture has
// its cells.
func TestReadMatrixCoversTheContractSets(t *testing.T) {
	have := map[string]bool{}
	m := loadReadMatrix(t)
	for _, c := range m.Cells {
		have[c.Name] = true
	}
	for _, c := range m.ShareCells {
		have[c.Name] = true
	}
	for _, c := range m.TranscriptCells {
		have[c.Name] = true
	}
	type who struct {
		signedIn bool
		role     *string
	}
	principals := []who{{false, nil}, {true, nil}}
	for _, role := range schema.AllVillageCollectiveRoles {
		value := string(role)
		principals = append(principals, who{true, &value})
	}
	for _, read := range schema.AllVillageCollectiveDataAccessPolicies {
		r := string(read)
		var want []string
		for _, s := range principals {
			want = append(want, matrixCellName(s.signedIn, s.role, r))
			for _, v := range schema.AllVillageTranscriptVisibilities {
				for _, f := range []shareFact{shareFactOpens, shareFactClosed} {
					want = append(want, shareCellName(s.signedIn, s.role, r, string(v), f))
					want = append(want, transcriptCellName(s.signedIn, s.role, r, string(v), f))
				}
			}
		}
		for _, name := range want {
			if !have[name] {
				t.Errorf("%s has no cell %q for a contract value; add the cell with its expected answers", readMatrixFile, name)
			}
		}
	}
}

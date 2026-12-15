package collectiveaccess

import (
	"bytes"
	_ "embed"
	"fmt"
	"strings"
	"testing"

	"github.com/peasant-labs/schema"
	"gopkg.in/yaml.v3"
)

// readMatrixFile is the shared read-rule fixture. The Go driver
// (collectiveaccess_test.go) and the SQL driver (sql_rule_integration_test.go)
// both load it through loadReadMatrix.
const readMatrixFile = "testdata/collective-read-matrix.yaml"

//go:embed testdata/collective-read-matrix.yaml
var readMatrixYAML []byte

type matrixAnswer struct {
	Allowed bool   `yaml:"allowed"`
	Reason  string `yaml:"reason"`
}

type matrixCell struct {
	Name        string       `yaml:"name"`
	SignedIn    bool         `yaml:"signed_in"`
	Role        *string      `yaml:"role"`
	ReadSetting string       `yaml:"read_setting"`
	Read        matrixAnswer `yaml:"read"`
	MemberRead  matrixAnswer `yaml:"member_read"`
}

// shareFact is the fourth input of a share cell: the answer of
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

// sqlArg is the fourth argument of collective_share_rule for this fact.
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

// shareCell is one cell of the rule of one approved share.
type shareCell struct {
	Name        string    `yaml:"name"`
	SignedIn    bool      `yaml:"signed_in"`
	Role        *string   `yaml:"role"`
	ReadSetting string    `yaml:"read_setting"`
	Visibility  string    `yaml:"visibility"`
	Fact        shareFact `yaml:"fact"`
	// ShareRead.Reason is empty for a null cell: Go never sees a null fact.
	ShareRead matrixAnswer `yaml:"share_read"`
}

// readMatrix is the decoded fixture.
type readMatrix struct {
	Cells      []matrixCell
	ShareCells []shareCell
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

// shareCellName derives the one name a share cell with this content must
// carry.
func shareCellName(signedIn bool, role *string, readSetting, visibility string, fact shareFact) string {
	return matrixCellName(signedIn, role, readSetting) + "-row-" + matrixSlug(visibility) + "-" + string(fact)
}

// loadReadMatrix decodes the fixture strictly and checks its manifest: every
// required name is present, no name repeats across both cell lists, every
// name matches its content, a signed-out cell has no role, and a share cell
// that Go reads has a reason.
func loadReadMatrix(t *testing.T) readMatrix {
	t.Helper()
	var doc struct {
		Required   []string     `yaml:"required"`
		Cells      []matrixCell `yaml:"cells"`
		ShareCells []shareCell  `yaml:"share_cells"`
	}
	if err := decodeStrict(readMatrixYAML, &doc); err != nil {
		t.Fatalf("%s does not decode (an unknown key fails on purpose); fix the YAML: %v", readMatrixFile, err)
	}
	if len(doc.Required) == 0 || len(doc.Cells) == 0 || len(doc.ShareCells) == 0 {
		t.Fatalf("%s has an empty required list or no cells; the rule would be checked against nothing", readMatrixFile)
	}
	seen := map[string]bool{}
	for _, c := range doc.Cells {
		if seen[c.Name] {
			t.Fatalf("%s names cell %q twice; give each cell one unique name", readMatrixFile, c.Name)
		}
		seen[c.Name] = true
		if !c.SignedIn && c.Role != nil {
			t.Fatalf("%s cell %q is signed out but has a role; a signed-out viewer has no membership row", readMatrixFile, c.Name)
		}
		if want := matrixCellName(c.SignedIn, c.Role, c.ReadSetting); c.Name != want {
			t.Fatalf("%s cell %q has content that names it %q; a cell must not keep its name and change its content, so rename it or restore its content", readMatrixFile, c.Name, want)
		}
	}
	for _, c := range doc.ShareCells {
		if seen[c.Name] {
			t.Fatalf("%s names cell %q twice; give each cell one unique name", readMatrixFile, c.Name)
		}
		seen[c.Name] = true
		if !c.SignedIn && c.Role != nil {
			t.Fatalf("%s share cell %q is signed out but has a role; a signed-out viewer has no membership row", readMatrixFile, c.Name)
		}
		if want := shareCellName(c.SignedIn, c.Role, c.ReadSetting, c.Visibility, c.Fact); c.Name != want {
			t.Fatalf("%s share cell %q has content that names it %q; rename it or restore its content", readMatrixFile, c.Name, want)
		}
		if (c.Fact == shareFactNull) != (c.ShareRead.Reason == "") {
			t.Fatalf("%s share cell %q: a null cell has no reason and every other cell has one; fix share_read", readMatrixFile, c.Name)
		}
	}
	for _, name := range doc.Required {
		if !seen[name] {
			t.Fatalf("%s lost required cell %q; restore it, or remove it from the required list on purpose", readMatrixFile, name)
		}
	}
	return readMatrix{Cells: doc.Cells, ShareCells: doc.ShareCells}
}

// TestReadMatrixCoversTheContractSets requires a signed-in cell for every
// role x every read value of the contract, and a signed-out cell and a no-row
// cell for every read value. A value added to the contract fails here until
// the fixture has its cells.
func TestReadMatrixCoversTheContractSets(t *testing.T) {
	have := map[string]bool{}
	m := loadReadMatrix(t)
	for _, c := range m.Cells {
		have[c.Name] = true
	}
	for _, c := range m.ShareCells {
		have[c.Name] = true
	}
	for _, read := range schema.AllVillageCollectiveDataAccessPolicies {
		r := string(read)
		want := []string{matrixCellName(false, nil, r), matrixCellName(true, nil, r)}
		for _, role := range schema.AllVillageCollectiveRoles {
			roleValue := string(role)
			want = append(want, matrixCellName(true, &roleValue, r))
		}
		var shareWant []string
		for _, w := range []struct {
			signedIn bool
			role     *string
		}{{false, nil}, {true, nil}} {
			for _, v := range schema.AllVillageTranscriptVisibilities {
				for _, f := range []shareFact{shareFactOpens, shareFactClosed} {
					shareWant = append(shareWant, shareCellName(w.signedIn, w.role, r, string(v), f))
				}
			}
		}
		for _, role := range schema.AllVillageCollectiveRoles {
			roleValue := string(role)
			for _, v := range schema.AllVillageTranscriptVisibilities {
				for _, f := range []shareFact{shareFactOpens, shareFactClosed} {
					shareWant = append(shareWant, shareCellName(true, &roleValue, r, string(v), f))
				}
			}
		}
		for _, name := range append(want, shareWant...) {
			if !have[name] {
				t.Errorf("%s has no cell %q for a contract value; add the cell with its expected answers", readMatrixFile, name)
			}
		}
	}
}

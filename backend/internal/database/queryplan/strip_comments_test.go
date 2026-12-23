package queryplan

import (
	"bytes"
	_ "embed"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

//go:embed testdata/strip-sql-comments.yaml
var stripSQLCommentsYAML []byte

// stripSQLCommentsFile names the embedded fixture in failure messages.
const stripSQLCommentsFile = "testdata/strip-sql-comments.yaml"

// requiredStripSQLCommentsCases names each case of the fixture; it must hold
// exactly these.
var requiredStripSQLCommentsCases = []string{
	"line-comment", "line-comment-at-the-end", "block-comment", "nested-block-comment",
	"line-marker-inside-a-literal", "block-marker-inside-a-literal", "doubled-quote-inside-a-literal",
	"unterminated-literal-keeps-the-rest", "unterminated-block-comment-drops-the-rest",
}

// TestStripSQLComments holds StripSQLComments to its cases: line and block
// comments, nested block comments (PostgreSQL nests them), comment markers
// inside string literals, and unterminated literals and comments.
func TestStripSQLComments(t *testing.T) {
	var doc struct {
		Cases []struct {
			Name string `yaml:"name"`
			In   string `yaml:"in"`
			Want string `yaml:"want"`
		} `yaml:"cases"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(stripSQLCommentsYAML))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("decode %s (an unknown key fails on purpose): %v", stripSQLCommentsFile, err)
	}
	var names []string
	for _, c := range doc.Cases {
		names = append(names, c.Name)
		if got := StripSQLComments(c.In); got != c.Want {
			t.Errorf("case %s: StripSQLComments(%q) = %q, want %q", c.Name, c.In, got, c.Want)
		}
	}
	want := slices.Clone(requiredStripSQLCommentsCases)
	slices.Sort(names)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("%s has cases %v, requiredStripSQLCommentsCases requires exactly %v", stripSQLCommentsFile, names, want)
	}
}

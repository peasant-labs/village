package database

import (
	"bytes"
	_ "embed"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

//go:embed testdata/migration-057-annotation-identity.yaml
var migration057YAML []byte

type migration057Fixture struct {
	Column struct {
		Table      string `yaml:"table"`
		Name       string `yaml:"name"`
		Definition string `yaml:"definition"`
	} `yaml:"column"`
	Triggers []struct {
		Name     string `yaml:"name"`
		Table    string `yaml:"table"`
		Events   string `yaml:"events"`
		Function string `yaml:"function"`
	} `yaml:"triggers"`
	Functions []string `yaml:"functions"`
}

var requiredMigration057Triggers = []string{
	"trg_annotations_annotation_identity_revision",
	"trg_users_annotation_identity_revision",
	"trg_transcript_associations_annotation_identity_revision",
}

var requiredMigration057Functions = []string{
	"annotation_target_transcript_ids",
	"bump_annotation_identity_revision",
	"bump_annotation_identity_revision_for_author",
	"bump_annotation_identity_revision_for_association",
}

func loadMigration057Fixture(t *testing.T) migration057Fixture {
	t.Helper()
	var fixture migration057Fixture
	decoder := yaml.NewDecoder(bytes.NewReader(migration057YAML))
	decoder.KnownFields(true)
	if err := decoder.Decode(&fixture); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, trigger := range fixture.Triggers {
		if trigger.Name == "" || seen[trigger.Name] {
			t.Fatalf("invalid or repeated migration 057 trigger %q", trigger.Name)
		}
		seen[trigger.Name] = true
	}
	for _, name := range requiredMigration057Triggers {
		if !seen[name] {
			t.Fatalf("migration 057 trigger %q is missing from the fixture", name)
		}
	}
	seenFunctions := map[string]bool{}
	for _, name := range fixture.Functions {
		if name == "" || seenFunctions[name] {
			t.Fatalf("invalid or repeated migration 057 function %q", name)
		}
		seenFunctions[name] = true
	}
	for _, name := range requiredMigration057Functions {
		if !seenFunctions[name] {
			t.Fatalf("migration 057 function %q is missing from the fixture", name)
		}
	}
	return fixture
}

func TestMigration057AnnotationIdentityRevisionStructure(t *testing.T) {
	fixture := loadMigration057Fixture(t)
	if !isRegisteredMigration(57) {
		t.Fatal("migration 57 is not registered")
	}
	upBytes, err := migrationsFS.ReadFile("migrations/057_annotation_identity_revision.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	up := string(upBytes)
	if fixture.Column.Table != transcriptsTable {
		t.Fatalf("migration 057 fixture column table = %q, want transcripts", fixture.Column.Table)
	}
	if !strings.Contains(up, fixture.Column.Definition) {
		t.Fatalf("migration 057 does not add %s", fixture.Column.Definition)
	}
	for _, trigger := range fixture.Triggers {
		for _, want := range []string{
			"CREATE TRIGGER " + trigger.Name,
			trigger.Events + "\nON " + trigger.Table,
			"EXECUTE FUNCTION " + trigger.Function + "()",
		} {
			if !strings.Contains(up, want) {
				t.Fatalf("migration 057 trigger %s: up migration does not contain %q", trigger.Name, want)
			}
		}
	}
	for _, name := range fixture.Functions {
		if !strings.Contains(up, "CREATE OR REPLACE FUNCTION "+name) {
			t.Fatalf("migration 057 does not create function %s", name)
		}
	}
	downBytes, err := migrationsFS.ReadFile("migrations/057_annotation_identity_revision.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	down := string(downBytes)
	for _, trigger := range fixture.Triggers {
		if !strings.Contains(down, "DROP TRIGGER IF EXISTS "+trigger.Name+" ON "+trigger.Table) {
			t.Fatalf("migration 057 down does not drop trigger %s", trigger.Name)
		}
	}
	for _, name := range fixture.Functions {
		if !strings.Contains(down, "DROP FUNCTION IF EXISTS "+name+"(") {
			t.Fatalf("migration 057 down does not drop function %s", name)
		}
	}
	if !strings.Contains(up, "CHECK (annotation_identity_revision >= 0)") {
		t.Fatal("migration 057 does not carry the nonnegative check on the revision column")
	}
	if !strings.Contains(down, "DROP COLUMN IF EXISTS "+fixture.Column.Name) {
		t.Fatalf("migration 057 down does not drop column %s", fixture.Column.Name)
	}
}

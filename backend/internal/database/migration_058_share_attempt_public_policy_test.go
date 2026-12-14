package database

import (
	"bytes"
	_ "embed"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

//go:embed testdata/migration-058-share-attempt-public-policy.yaml
var migration058YAML []byte

type migration058Fixture struct {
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

var requiredMigration058Triggers = []string{"trg_share_attempt_public_policy"}

var requiredMigration058Functions = []string{"record_share_attempt_public_policy", "share_opens_to_every_reader"}

func loadMigration058Fixture(t *testing.T) migration058Fixture {
	t.Helper()
	var fixture migration058Fixture
	decoder := yaml.NewDecoder(bytes.NewReader(migration058YAML))
	decoder.KnownFields(true)
	if err := decoder.Decode(&fixture); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, trigger := range fixture.Triggers {
		if trigger.Name == "" || seen[trigger.Name] {
			t.Fatalf("invalid or repeated migration 058 trigger %q", trigger.Name)
		}
		seen[trigger.Name] = true
	}
	for _, name := range requiredMigration058Triggers {
		if !seen[name] {
			t.Fatalf("migration 058 trigger %q is missing from the fixture", name)
		}
	}
	seenFunctions := map[string]bool{}
	for _, name := range fixture.Functions {
		if name == "" || seenFunctions[name] {
			t.Fatalf("invalid or repeated migration 058 function %q", name)
		}
		seenFunctions[name] = true
	}
	for _, name := range requiredMigration058Functions {
		if !seenFunctions[name] {
			t.Fatalf("migration 058 function %q is missing from the fixture", name)
		}
	}
	return fixture
}

// TestMigration058ShareAttemptPublicPolicyStructure pins the column, the
// trigger that owns it, the grant function, and a down file that removes all
// three.
func TestMigration058ShareAttemptPublicPolicyStructure(t *testing.T) {
	fixture := loadMigration058Fixture(t)
	if !isRegisteredMigration(58) {
		t.Fatal("migration 58 is not registered")
	}
	upBytes, err := migrationsFS.ReadFile("migrations/058_share_attempt_public_policy.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	up := string(upBytes)
	if !strings.Contains(up, "ALTER TABLE "+fixture.Column.Table+"\n    ADD COLUMN "+fixture.Column.Definition) {
		t.Fatalf("migration 058 does not add %s to %s", fixture.Column.Definition, fixture.Column.Table)
	}
	for _, trigger := range fixture.Triggers {
		for _, want := range []string{
			"CREATE TRIGGER " + trigger.Name,
			trigger.Events + "\nON " + trigger.Table,
			"EXECUTE FUNCTION " + trigger.Function + "()",
		} {
			if !strings.Contains(up, want) {
				t.Fatalf("migration 058 trigger %s: up migration does not contain %q", trigger.Name, want)
			}
		}
	}
	for _, name := range fixture.Functions {
		if !strings.Contains(up, "CREATE OR REPLACE FUNCTION "+name+"(") {
			t.Fatalf("migration 058 does not create function %s", name)
		}
	}
	downBytes, err := migrationsFS.ReadFile("migrations/058_share_attempt_public_policy.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	down := string(downBytes)
	for _, trigger := range fixture.Triggers {
		if !strings.Contains(down, "DROP TRIGGER IF EXISTS "+trigger.Name+" ON "+trigger.Table) {
			t.Fatalf("migration 058 down does not drop trigger %s", trigger.Name)
		}
	}
	for _, name := range fixture.Functions {
		if !strings.Contains(down, "DROP FUNCTION IF EXISTS "+name+"(") {
			t.Fatalf("migration 058 down does not drop function %s", name)
		}
	}
	if !strings.Contains(down, "DROP COLUMN IF EXISTS "+fixture.Column.Name) {
		t.Fatalf("migration 058 down does not drop column %s", fixture.Column.Name)
	}
}

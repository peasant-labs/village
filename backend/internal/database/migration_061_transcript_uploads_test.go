package database

import (
	"bytes"
	_ "embed"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

//go:embed testdata/migration-061-transcript-uploads.yaml
var migration061YAML []byte

type migration061Refusal struct {
	Name     string `yaml:"name"`
	Column   string `yaml:"column"`
	Value    string `yaml:"value"`
	Violates string `yaml:"violates"`
}

type migration061Fixture struct {
	Tables         []string              `yaml:"tables"`
	RefusedUploads []migration061Refusal `yaml:"refused_uploads"`
	RefusedParts   []migration061Refusal `yaml:"refused_parts"`
}

var requiredMigration061Refusals = []string{
	"empty metadata", "empty transcript", "no part size",
	"part zero", "no data key", "unknown algorithm", "no key version", "malformed hash", "a second stored copy",
}

func loadMigration061Fixture(t *testing.T) migration061Fixture {
	t.Helper()
	var fixture migration061Fixture
	decoder := yaml.NewDecoder(bytes.NewReader(migration061YAML))
	decoder.KnownFields(true)
	if err := decoder.Decode(&fixture); err != nil {
		t.Fatal(err)
	}
	if want := []string{"transcript_uploads", "transcript_upload_parts"}; !slices.Equal(fixture.Tables, want) {
		t.Fatalf("migration 061 tables = %v, want %v", fixture.Tables, want)
	}
	seen := map[string]bool{}
	for _, refusal := range slices.Concat(fixture.RefusedUploads, fixture.RefusedParts) {
		if refusal.Name == "" || refusal.Column == "" || refusal.Value == "" || refusal.Violates == "" || seen[refusal.Name] {
			t.Fatalf("invalid or repeated migration 061 refusal %+v", refusal)
		}
		seen[refusal.Name] = true
	}
	for _, name := range requiredMigration061Refusals {
		if !seen[name] {
			t.Fatalf("migration 061 refusal %q is missing from the fixture", name)
		}
	}
	return fixture
}

// TestMigration061TranscriptUploadsStructure pins the tables, every constraint
// the fixture relies on, the two foreign keys that keep an object's only record,
// and a down file that removes both tables.
func TestMigration061TranscriptUploadsStructure(t *testing.T) {
	fixture := loadMigration061Fixture(t)
	if !isRegisteredMigration(61) {
		t.Fatal("migration 61 is not registered")
	}
	read := func(name string) string {
		body, err := migrationsFS.ReadFile("migrations/061_transcript_uploads." + name + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	up, down := read("up"), read("down")
	for _, table := range fixture.Tables {
		if !strings.Contains(up, "CREATE TABLE "+table+" (") {
			t.Fatalf("migration 061 does not create %s", table)
		}
		if !strings.Contains(down, "DROP TABLE IF EXISTS "+table+";") {
			t.Fatalf("migration 061 down does not drop %s", table)
		}
	}
	for _, refusal := range slices.Concat(fixture.RefusedUploads, fixture.RefusedParts) {
		if !strings.Contains(up, refusal.Violates) {
			t.Fatalf("migration 061 does not define %s", refusal.Violates)
		}
	}
	for _, want := range []string{
		"owner_id UUID REFERENCES users(id) ON DELETE SET NULL",
		"upload_id UUID NOT NULL REFERENCES transcript_uploads(id) ON DELETE RESTRICT",
	} {
		if !strings.Contains(up, want) {
			t.Fatalf("migration 061 does not contain %q", want)
		}
	}
}

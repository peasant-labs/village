package database

import (
	"bytes"
	_ "embed"
	"io"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

//go:embed testdata/migration-059-transcript-commit-repository.yaml
var migration059YAML []byte

type migration059Fixture struct {
	RequiredUp   []string `yaml:"required_up"`
	RequiredDown []string `yaml:"required_down"`
	ForbiddenUp  []string `yaml:"forbidden_up"`
}

func loadMigration059Fixture(t *testing.T) migration059Fixture {
	t.Helper()
	var fixture migration059Fixture
	decoder := yaml.NewDecoder(bytes.NewReader(migration059YAML))
	decoder.KnownFields(true)
	if err := decoder.Decode(&fixture); err != nil {
		t.Fatalf("decode strict migration 059 fixture: %v", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		t.Fatalf("migration 059 fixture must contain exactly one YAML document: %v", err)
	}
	if len(fixture.RequiredUp) == 0 || len(fixture.RequiredDown) == 0 {
		t.Fatal("migration 059 fixture must state both required_up and required_down")
	}
	return fixture
}

// TestMigration059TranscriptCommitRepositoryStructure pins the column, its
// nullable TEXT shape with no default or backfill, and the down file that
// removes it.
func TestMigration059TranscriptCommitRepositoryStructure(t *testing.T) {
	fixture := loadMigration059Fixture(t)
	if !isRegisteredMigration(59) {
		t.Fatal("migration 59 is not registered")
	}
	upBytes, err := migrationsFS.ReadFile("migrations/059_transcript_commit_repository.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	up := string(upBytes)
	for _, want := range fixture.RequiredUp {
		if !strings.Contains(up, want) {
			t.Fatalf("migration 059 up does not contain %q", want)
		}
	}
	for _, forbidden := range fixture.ForbiddenUp {
		if strings.Contains(up, forbidden) {
			t.Fatalf("migration 059 up must not contain %q", forbidden)
		}
	}
	downBytes, err := migrationsFS.ReadFile("migrations/059_transcript_commit_repository.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	down := string(downBytes)
	for _, want := range fixture.RequiredDown {
		if !strings.Contains(down, want) {
			t.Fatalf("migration 059 down does not contain %q", want)
		}
	}
}

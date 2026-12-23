package handler

import (
	_ "embed"
	"slices"
	"strings"
	"testing"
)

//go:embed testdata/shared-read-rule-fragments.yaml
var sharedReadRuleFragmentsYAML []byte

type sharedReadRuleFragmentCase struct {
	Name      string `yaml:"name"`
	File      string `yaml:"file"`
	Statement string `yaml:"statement"`
	Kind      string `yaml:"kind"`
	Viewer    string `yaml:"viewer"`
}

var requiredSharedReadRuleFragments = []string{
	"grouped_list", "project_page", "repository_filter", "readable_ids",
	"pull_list", "pull_count", "pull_collective_list", "pull_collective_count", "pull_by_ids",
}

const (
	fragmentKindSharedRead     = "shared_read"
	fragmentKindApprovedReader = "approved_reader"
)

// sqlc statements cannot include the canonical text, so each carries a copy.
// This holds every copy equal to the builder the flat list uses.
func TestSharedReadRuleMatchesTheStatements(t *testing.T) {
	cases, err := decodeFixtureRows[sharedReadRuleFragmentCase](sharedReadRuleFragmentsYAML)
	if err != nil {
		t.Fatalf("load the read rule fragments: %v", err)
	}
	present := map[string]bool{}
	for _, c := range cases {
		present[c.Name] = true
	}
	for _, name := range requiredSharedReadRuleFragments {
		if !present[name] {
			t.Fatalf("the read rule fragments no longer contain %q; restore it", name)
		}
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			var want string
			switch c.Kind {
			case fragmentKindSharedRead:
				want = sharedReadSQL("t", c.Viewer)
			case fragmentKindApprovedReader:
				want = approvedReaderSQL("gm", "g", "ts")
			default:
				t.Fatalf("unknown fragment kind %q", c.Kind)
			}
			if !strings.Contains(squeezeSQL(statementOf(t, c.File, c.Statement)), squeezeSQL(want)) {
				t.Fatalf("%s no longer carries the read rule:\n%s", c.Statement, want)
			}
		})
	}
}

//go:embed testdata/approved-share-readers.yaml
var approvedShareReadersYAML []byte

type approvedShareReaderCase struct {
	Name       string   `yaml:"name"`
	DataAccess string   `yaml:"data_access"`
	Reads      []string `yaml:"reads"`
}

var requiredApprovedShareReaders = []string{"members_only", "contributors", "public", "an_access_value_nobody_named"}

// TestApprovedShareReaders pins the one rule for each role and data_access. The
// integration tests hold its SQL form to the same answers.
func TestApprovedShareReaders(t *testing.T) {
	cases, err := decodeFixtureRows[approvedShareReaderCase](approvedShareReadersYAML)
	if err != nil {
		t.Fatalf("load the approved share readers: %v", err)
	}
	names := []string{}
	for _, c := range cases {
		names = append(names, c.Name)
		for _, role := range []string{"owner", "member", "contributor", "pending", ""} {
			if got, want := readsApprovedShares(role, c.DataAccess), slices.Contains(c.Reads, role); got != want {
				t.Errorf("%s: role %q reads = %t, want %t", c.Name, role, got, want)
			}
		}
	}
	if !slices.Equal(names, requiredApprovedShareReaders) {
		t.Fatalf("the approved share readers cover %v, want %v", names, requiredApprovedShareReaders)
	}
}

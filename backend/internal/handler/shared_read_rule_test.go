package handler

import (
	_ "embed"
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
	fragmentKindSharedRead   = "shared_read"
	fragmentKindAcceptedRole = "accepted_role"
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
			case fragmentKindAcceptedRole:
				want = acceptedReaderRoleSQL("gm")
			default:
				t.Fatalf("unknown fragment kind %q", c.Kind)
			}
			if !strings.Contains(squeezeSQL(statementOf(t, c.File, c.Statement)), squeezeSQL(want)) {
				t.Fatalf("%s no longer carries the read rule:\n%s", c.Statement, want)
			}
		})
	}
}

// The roles in the SQL are the ones canReadData accepts.
func TestAcceptedReaderRolesMatchCanReadData(t *testing.T) {
	sql := acceptedReaderRoleSQL("gm")
	for _, role := range []string{"owner", "member", "contributor", "pending"} {
		if got, want := strings.Contains(sql, "'"+role+"'"), canReadData(role, "contributors"); got != want {
			t.Errorf("role %s: the SQL accepts it = %t, canReadData = %t", role, got, want)
		}
	}
}

package handler

import (
	_ "embed"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/peasant-labs/schema"
)

//go:embed testdata/contribution-family-fragments.yaml
var contributionFamilyFragmentsYAML []byte

type contributionFamilyFragmentCase struct {
	Name      string `yaml:"name"`
	File      string `yaml:"file"`
	Statement string `yaml:"statement"`
	Kind      string `yaml:"kind"`
	Alias     string `yaml:"alias"`
	A         string `yaml:"a"`
	B         string `yaml:"b"`
	// Occurrences, when set, is how many times the statement must carry the
	// fragment; otherwise once or more.
	Occurrences int `yaml:"occurrences"`
}

var requiredContributionFamilyFragments = []string{
	"picker_projects_loop_walk_declaration",
	"picker_projects_root_condition",
	"picker_counts_loop_walk_declaration",
	"picker_counts_root_condition",
	"picker_counts_descent",
	"picker_counts_member_match",
	"picker_counts_root_name_match",
	"picker_counts_provider_match",
	"picker_counts_latest_attempt",
	"picker_counts_live",
	"picker_facets_loop_walk_declaration",
	"picker_facets_root_condition",
	"picker_facets_descent",
	"picker_facets_member_match",
	"picker_facets_root_name_match",
	"paged_loop_walk_declaration",
	"paged_root_condition",
	"paged_descent",
	"paged_member_match",
	"paged_root_name_match",
	"paged_provider_match",
	"paged_latest_attempt",
	"paged_live",
	"selection_root_condition",
	"selection_latest_attempt",
	"selection_live",
}

func squeezeSQL(s string) string { return strings.Join(strings.Fields(s), "") }

// statementOf returns the text of one named sqlc statement, comments included.
func statementOf(t *testing.T, file, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "database", "queries", file))
	if err != nil {
		t.Fatal(err)
	}
	marker := "-- name: " + name + " "
	text := string(raw)
	start := strings.Index(text, marker)
	if start < 0 {
		t.Fatalf("%s has no statement %s", file, name)
	}
	body := text[start:]
	if end := strings.Index(body[len(marker):], "-- name: "); end >= 0 {
		body = body[:len(marker)+end]
	}
	return body
}

// The fragment kinds a family fixture case can name, one per canonical SQL
// fragment the contribution statements share.
const (
	fragmentKindRoot                = "root"
	fragmentKindDescent             = "descent"
	fragmentKindLoopWalkDeclaration = "loop_walk_declaration"
	fragmentKindMember              = "member"
	fragmentKindRootName            = "root_name"
	fragmentKindProvider            = "provider"
	fragmentKindLatest              = "latest"
	fragmentKindLive                = "live"
)

func canonicalFragment(t *testing.T, c contributionFamilyFragmentCase) string {
	t.Helper()
	switch c.Kind {
	case fragmentKindRoot:
		return contributionRootCondition(c.Alias)
	case fragmentKindDescent:
		return contributionDescentSQL(c.A, c.Alias)
	case fragmentKindLoopWalkDeclaration:
		return contributionLoopWalkDeclarationSQL
	case fragmentKindMember:
		return contributionMemberMatchSQL(c.Alias, c.A, c.B)
	case fragmentKindRootName:
		return contributionRootNameMatchSQL(c.Alias, c.A)
	case fragmentKindProvider:
		return contributionProviderMatchSQL(c.Alias, c.A)
	case fragmentKindLatest:
		return contributionLatestAttemptSQL(c.Alias, c.A, c.B)
	case fragmentKindLive:
		return contributionLiveSQL(c.Alias)
	}
	t.Fatalf("case %s names the unknown fragment kind %q", c.Name, c.Kind)
	return ""
}

// The picker and the paged view are sqlc statements, which cannot include the
// canonical fragments, so each carries a copy. This holds every copy equal to
// the text the snapshot is built from.
func TestContributionFamilyFragmentsMatchTheStatements(t *testing.T) {
	cases, err := decodeFixtureRows[contributionFamilyFragmentCase](contributionFamilyFragmentsYAML)
	if err != nil {
		t.Fatalf("load the fragment corpus: %v", err)
	}
	present := map[string]bool{}
	for _, c := range cases {
		present[c.Name] = true
	}
	for _, required := range requiredContributionFamilyFragments {
		if !present[required] {
			t.Fatalf("the fragment corpus no longer contains %q; restore it rather than dropping it from the manifest", required)
		}
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			want := squeezeSQL(canonicalFragment(t, c))
			got := squeezeSQL(statementOf(t, c.File, c.Statement))
			n := strings.Count(got, want)
			if n == 0 {
				t.Fatalf("%s no longer carries the canonical %s fragment:\n%s", c.Statement, c.Kind, canonicalFragment(t, c))
			}
			if c.Occurrences != 0 && n != c.Occurrences {
				t.Errorf("%s carries the canonical %s fragment %d times, want %d", c.Statement, c.Kind, n, c.Occurrences)
			}
		})
	}
}

// The snapshot is built from the same builders, so it holds the one text the
// sqlc statements are compared with above.
func TestContributionSnapshotSQLIsBuiltFromTheCanonicalFragments(t *testing.T) {
	filter := contributionFamilyFilter{Query: "needle", QueryProjects: []string{"h"}, Provider: "codex"}
	sql, args := contributionSnapshotSQL(filter, pgtype.UUID{}, pgtype.UUID{}, "hash")
	if len(args) != 3+4 {
		t.Fatalf("the snapshot passes %d arguments, want the owner, project, collective, pattern, text, projects and provider", len(args))
	}
	got := squeezeSQL(sql)
	for name, fragment := range map[string]string{
		"root condition":      contributionRootCondition("r"),
		"descent":             contributionDescentSQL("f", "c"),
		"root member match":   contributionMemberMatchSQL("r", "$4::text", "$5::text"),
		"root project name":   contributionRootNameMatchSQL("r", "$6::text[]"),
		"helper member match": contributionMemberMatchSQL("c", "$4::text", "$5::text"),
		"root provider":       contributionProviderMatchSQL("r", "$7::text"),
		"helper provider":     contributionProviderMatchSQL("c", "$7::text"),
		"latest attempt":      contributionLatestAttemptSQL("f", "$3", "a"),
	} {
		if !strings.Contains(got, squeezeSQL(fragment)) {
			t.Errorf("the snapshot statement lacks the canonical %s:\n%s\nin\n%s", name, fragment, sql)
		}
	}
	if strings.Contains(got, squeezeSQL(contributionRootNameMatchSQL("c", "$6::text[]"))) {
		t.Error("a helper's own project name must not match the search")
	}
}

// TestContributionLiveStatusesAreTheContractsOpenStatuses pins the server's
// live set to the contract's open contribution statuses. The contribute page
// reads a snapshot record as live by that same contract list, so the two can
// only agree while this set is exactly the contract's.
func TestContributionLiveStatusesAreTheContractsOpenStatuses(t *testing.T) {
	got := map[string]bool{}
	for _, status := range contributionLiveStatuses {
		if got[string(status)] {
			t.Errorf("live status %q is listed twice", status)
		}
		got[string(status)] = true
	}
	want := map[string]bool{}
	for _, status := range schema.AllVillageContributionStatuses {
		want[string(status)] = true
	}
	for status := range want {
		if !got[status] {
			t.Errorf("the contract's open status %q is not a live status", status)
		}
	}
	for status := range got {
		if !want[status] {
			t.Errorf("live status %q is not one of the contract's open statuses", status)
		}
	}
}

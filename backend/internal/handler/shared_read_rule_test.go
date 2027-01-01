package handler

import (
	_ "embed"
	"slices"
	"testing"

	"github.com/peasant-labs/village/backend/internal/collectiveaccess"
)

//go:embed testdata/approved-share-readers.yaml
var approvedShareReadersYAML []byte

type approvedShareReaderCase struct {
	Name       string   `yaml:"name"`
	DataAccess string   `yaml:"data_access"`
	Reads      []string `yaml:"reads"`
}

var requiredApprovedShareReaders = []string{"members_only", "contributors", "public", "an_access_value_nobody_named"}

// TestApprovedShareReaders states, for each role and data_access, who reads an
// approved share of a shared transcript that does not open to every reader. It
// asks the read_transcript row of the policy table; the integration tests hold
// the SQL row functions to the same answers.
func TestApprovedShareReaders(t *testing.T) {
	cases, err := decodeFixtureRows[approvedShareReaderCase](approvedShareReadersYAML)
	if err != nil {
		t.Fatalf("load the approved share readers: %v", err)
	}
	names := []string{}
	for _, c := range cases {
		names = append(names, c.Name)
		for _, role := range []string{"owner", "member", "contributor", "pending", ""} {
			got := collectiveaccess.Allows(collectiveaccess.ReadTranscript(collectivePrincipal(true, role), collectiveOf(c.DataAccess), transcriptOf("shared"), shareOf(false))).Allowed
			if want := slices.Contains(c.Reads, role); got != want {
				t.Errorf("%s: role %q reads = %t, want %t", c.Name, role, got, want)
			}
		}
	}
	if !slices.Equal(names, requiredApprovedShareReaders) {
		t.Fatalf("the approved share readers cover %v, want %v", names, requiredApprovedShareReaders)
	}
}

package main

import (
	_ "embed"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/google/uuid"
	"github.com/peasant-labs/schema"
	"gopkg.in/yaml.v3"
)

func TestDevelopmentSeedProfilesStrictFixture(t *testing.T) {
	profiles, err := loadSeedProfiles()
	if err != nil {
		t.Fatal(err)
	}
	if profiles[0].Name != "core" || profiles[1].Name != "privacy" {
		t.Fatalf("unexpected profiles: %+v", profiles)
	}
}

//go:embed testdata/development_seed/contract_cases.yaml
var seedContractCasesYAML []byte

type seedContractCases struct {
	Rows []struct {
		Name        string             `yaml:"name"`
		ID          string             `yaml:"id"`
		OwnerID     string             `yaml:"ownerid"`
		LocalID     string             `yaml:"localid"`
		ProjectHash schema.ProjectHash `yaml:"projecthash"`
		WantError   bool               `yaml:"want_error"`
	} `yaml:"rows"`
	SQLScripts []string `yaml:"sql_scripts"`
}

func loadSeedContractCases(t *testing.T) seedContractCases {
	t.Helper()
	var cases seedContractCases
	if err := yaml.Unmarshal(seedContractCasesYAML, &cases); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, row := range cases.Rows {
		got[row.Name] = true
	}
	for _, name := range []string{"contract row accepted", "short project hash refused", "version zero transcript id refused", "version zero owner id refused", "free-form local id refused"} {
		if !got[name] {
			t.Fatalf("contract_cases.yaml lost required case %q", name)
		}
	}
	return cases
}

func TestSeedTranscriptContractCases(t *testing.T) {
	for _, row := range loadSeedContractCases(t).Rows {
		t.Run(row.Name, func(t *testing.T) {
			err := checkSeedTranscriptContract(seedTranscript{ID: row.ID, OwnerID: row.OwnerID, LocalID: row.LocalID, ProjectHash: row.ProjectHash})
			if (err != nil) != row.WantError {
				t.Fatalf("checkSeedTranscriptContract error = %v, want error %v", err, row.WantError)
			}
		})
	}
}

var seedSQLUUIDLiteral = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)

// The SQL seed scripts create the users, collectives and shares the seeded
// transcripts belong to; a strict client refuses any response naming an id
// outside RFC 4122.
func TestDevelopmentSeedSQLUsesContractUUIDs(t *testing.T) {
	cases := loadSeedContractCases(t)
	if len(cases.SQLScripts) == 0 {
		t.Fatal("contract_cases.yaml lists no SQL seed scripts")
	}
	for _, script := range cases.SQLScripts {
		body, err := os.ReadFile(filepath.Join("..", "..", "..", script))
		if err != nil {
			t.Fatal(err)
		}
		literals := seedSQLUUIDLiteral.FindAllString(string(body), -1)
		if len(literals) == 0 {
			t.Fatalf("%s has no UUID literals; the scan is not reading the seed", script)
		}
		for _, literal := range literals {
			if literal == uuid.Nil.String() {
				continue
			}
			if err := checkSeedUUID(literal); err != nil {
				t.Errorf("%s: %v", script, err)
			}
		}
	}
}

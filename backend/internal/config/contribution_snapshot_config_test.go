package config

import (
	"bytes"
	_ "embed"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

//go:embed testdata/contribution_snapshot/cases.yaml
var contributionSnapshotCasesYAML []byte

type contributionSnapshotCase[T any] struct {
	Name  string `yaml:"name"`
	Raw   string `yaml:"raw"`
	Want  T      `yaml:"want"`
	Error bool   `yaml:"error"`
}

type contributionSnapshotCases struct {
	Timeout       []contributionSnapshotCase[time.Duration] `yaml:"timeout"`
	MaxConcurrent []contributionSnapshotCase[int]           `yaml:"max_concurrent"`
}

// requiredContributionSnapshotCases names the cases the fixture must keep, so
// deleting one fails here instead of silently dropping its coverage.
var requiredContributionSnapshotCases = map[string][]string{
	"timeout": {
		"unset applies the handler default",
		"one millisecond is the floor",
		"zero",
		"below a millisecond would disable the database timeout",
	},
	"max_concurrent": {
		"unset derives the bound from the pool",
		"zero",
		"negative",
	},
}

func loadContributionSnapshotCases(t *testing.T) contributionSnapshotCases {
	t.Helper()
	dec := yaml.NewDecoder(bytes.NewReader(contributionSnapshotCasesYAML))
	dec.KnownFields(true)
	var cases contributionSnapshotCases
	if err := dec.Decode(&cases); err != nil {
		t.Fatal(err)
	}
	present := map[string]map[string]bool{"timeout": {}, "max_concurrent": {}}
	for _, c := range cases.Timeout {
		present["timeout"][c.Name] = true
	}
	for _, c := range cases.MaxConcurrent {
		present["max_concurrent"][c.Name] = true
	}
	for group, names := range requiredContributionSnapshotCases {
		for _, name := range names {
			if !present[group][name] {
				t.Fatalf("contribution snapshot fixture lost required %s case %q", group, name)
			}
		}
	}
	return cases
}

func TestParseContributionSnapshotTimeout(t *testing.T) {
	for _, tc := range loadContributionSnapshotCases(t).Timeout {
		t.Run(tc.Name, func(t *testing.T) {
			got, err := ParseContributionSnapshotTimeout(tc.Raw)
			checkContributionSnapshotParse(t, EnvContributionSnapshotTimeout, tc, got, err)
		})
	}
}

func TestParseContributionSnapshotMaxConcurrent(t *testing.T) {
	for _, tc := range loadContributionSnapshotCases(t).MaxConcurrent {
		t.Run(tc.Name, func(t *testing.T) {
			got, err := ParseContributionSnapshotMaxConcurrent(tc.Raw)
			checkContributionSnapshotParse(t, EnvContributionSnapshotMaxConcurrent, tc, got, err)
		})
	}
}

func checkContributionSnapshotParse[T comparable](t *testing.T, variable string, tc contributionSnapshotCase[T], got T, err error) {
	t.Helper()
	if tc.Error {
		if err == nil || !strings.Contains(err.Error(), variable) {
			t.Fatalf("%q: error = %v; want one naming %s", tc.Raw, err, variable)
		}
		return
	}
	if err != nil || got != tc.Want {
		t.Fatalf("%q = %v, %v; want %v", tc.Raw, got, err, tc.Want)
	}
}

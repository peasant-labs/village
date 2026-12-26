package handler

import (
	_ "embed"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

//go:embed testdata/republish-owner-text.yaml
var republishOwnerTextYAML []byte

type republishOwnerTextCase struct {
	Name   string `yaml:"name"`
	Stored struct {
		Title       *string `yaml:"title"`
		Description *string `yaml:"description"`
		Generated   *string `yaml:"generated"`
		Project     *string `yaml:"project"`
		Remote      *string `yaml:"remote"`
		Harness     string  `yaml:"harness"`
		Model       *string `yaml:"model"`
	} `yaml:"stored"`
	IncomingTitle   string  `yaml:"incoming_title"`
	WantTitle       *string `yaml:"want_title"`
	WantDescription *string `yaml:"want_description"`
}

var requiredRepublishOwnerTextCases = []string{
	"untouched_title_follows_the_session",
	"changed_title_stays",
	"title_changed_only_in_spacing_stays",
	"emptied_title_stays_empty",
	"title_set_back_to_the_original_follows_again",
	"description_stays_beside_an_untouched_title",
	"no_generated_title_project_and_model_follows",
	"no_generated_title_changed_title_stays",
	"no_generated_title_emptied_title_stays_empty",
	"empty_generated_title_counts_as_absent",
	"row_that_never_had_a_title_gets_one",
	"backfilled_title_that_matches_follows",
	"backfilled_title_that_names_another_repository_is_kept",
}

func loadRepublishOwnerTextCases(t *testing.T) []republishOwnerTextCase {
	t.Helper()
	cases, err := decodeFixtureRows[republishOwnerTextCase](republishOwnerTextYAML)
	if err != nil {
		t.Fatalf("load the republish owner text fixture: %v", err)
	}
	present := map[string]bool{}
	for _, c := range cases {
		if present[c.Name] {
			t.Fatalf("the fixture repeats case %q", c.Name)
		}
		present[c.Name] = true
	}
	requireFixtureNames(t, "republish-owner-text.yaml", present, requiredRepublishOwnerTextCases)
	return cases
}

func TestRepublishKeepsWhatTheOwnerWrote(t *testing.T) {
	for _, c := range loadRepublishOwnerTextCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			locked := sqlc.Transcript{
				Title:          stringPtrToPgText(c.Stored.Title),
				Description:    stringPtrToPgText(c.Stored.Description),
				TitleGenerated: stringPtrToPgText(c.Stored.Generated),
				ProjectName:    stringPtrToPgText(c.Stored.Project),
				GitRemote:      stringPtrToPgText(c.Stored.Remote),
				ModelProvider:  c.Stored.Harness,
				ModelName:      stringPtrToPgText(c.Stored.Model),
			}
			incoming := pgtype.Text{String: c.IncomingTitle, Valid: true}
			params := sqlc.UpdateTranscriptByOwnerAndLocalIDParams{Title: incoming, TitleGenerated: incoming}

			pinRepublishOwnerText(locked, &params)

			if want := stringPtrToPgText(c.WantTitle); params.Title != want {
				t.Errorf("the update writes title %+v, want %+v", params.Title, want)
			}
			if want := stringPtrToPgText(c.WantDescription); params.Description != want {
				t.Errorf("the update writes description %+v, want %+v", params.Description, want)
			}
			if params.TitleGenerated != incoming {
				t.Errorf("the update writes title_generated %+v, want the session's new title %+v", params.TitleGenerated, incoming)
			}
		})
	}
}

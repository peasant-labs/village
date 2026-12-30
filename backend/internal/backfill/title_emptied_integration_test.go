//go:build integration

package backfill

import (
	"bytes"
	"context"
	_ "embed"
	"os"
	"sort"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/peasant-labs/redact"
	"github.com/peasant-labs/village/backend/internal/database"
	"gopkg.in/yaml.v3"
)

//go:embed testdata/title_backfill/emptied_titles.yaml
var emptiedTitlesYAML []byte

type emptiedTitleCase struct {
	Name   string `yaml:"name"`
	Stored struct {
		Generated string `yaml:"generated"`
		Harness   string `yaml:"harness"`
		Project   string `yaml:"project"`
		Remote    string `yaml:"remote"`
		Model     string `yaml:"model"`
	} `yaml:"stored"`
	UserTurn      string `yaml:"user_turn"`
	WantTitle     string `yaml:"want_title"`
	WantGenerated string `yaml:"want_generated"`
}

var requiredEmptiedTitleCaseNames = []string{
	"emptied_title_beside_a_generated_one_stays_empty",
	"emptied_title_stays_empty_while_the_generated_one_is_cleaned",
	"emptied_title_beside_a_placeholder_stays_empty",
	"emptied_title_with_only_a_generated_one_stays_empty",
	"emptied_title_with_only_a_harness_stays_empty",
	"emptied_title_with_only_a_project_stays_empty",
	"emptied_title_with_only_a_remote_stays_empty",
	"emptied_title_with_only_a_model_stays_empty",
	"row_that_never_had_a_title_gets_one",
}

func loadEmptiedTitleCases(t *testing.T) []emptiedTitleCase {
	t.Helper()
	decoder := yaml.NewDecoder(bytes.NewReader(emptiedTitlesYAML))
	decoder.KnownFields(true)
	var cases []emptiedTitleCase
	if err := decoder.Decode(&cases); err != nil {
		t.Fatalf("decode the emptied title fixture: %v", err)
	}
	var names []string
	for _, tc := range cases {
		if tc.UserTurn == "" {
			t.Fatalf("emptied title case %q has no user_turn, so a title brought back from the session would go unseen", tc.Name)
		}
		names = append(names, tc.Name)
	}
	required := append([]string(nil), requiredEmptiedTitleCaseNames...)
	sort.Strings(names)
	sort.Strings(required)
	if len(names) != len(required) {
		t.Fatalf("emptied title cases are %v, want exactly %v", names, required)
	}
	for i := range names {
		if names[i] != required[i] {
			t.Fatalf("emptied title cases are %v, want exactly %v", names, required)
		}
	}
	return cases
}

// TestTitleBackfillEmptiedTitles runs the operator's apply mode, twice, over
// rows with an empty title. A title its owner emptied stays empty; a row that
// never had one gets one.
func TestTitleBackfillEmptiedTitles(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Fatal("TEST_DATABASE_URL is required; refusing to skip the emptied title proof")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := database.RunMigrations(pool); err != nil {
		t.Fatal(err)
	}
	pipeline, err := redact.NewTitlePipeline()
	if err != nil {
		t.Fatal(err)
	}
	optional := func(value string) pgtype.Text { return pgtype.Text{String: value, Valid: value != ""} }
	for _, tc := range loadEmptiedTitleCases(t) {
		t.Run(tc.Name, func(t *testing.T) {
			id, owner, _ := insertMaintenanceRow(t, ctx, pool, false, 1)
			defer deleteMaintenanceOwner(t, ctx, pool, owner)
			markedExec(t, ctx, pool, `UPDATE transcripts
				SET title=NULL,title_generated=$2,model_provider=$3,project_name=$4,git_remote=$5,model_name=$6,
				    project_path='/Users/developer/work/sample-app'
				WHERE id=$1`, id, optional(tc.Stored.Generated), tc.Stored.Harness,
				optional(tc.Stored.Project), optional(tc.Stored.Remote), optional(tc.Stored.Model))
			store := &titleBlobStore{raw: buildTitleBackfillRawPayload(t, 0, []string{tc.UserTurn})}
			job, err := NewTitleBackfill(pool, store, pipeline, nil, 1)
			if err != nil {
				t.Fatal(err)
			}
			for _, run := range []string{"first run", "second run"} {
				result, err := job.Run(ctx, TitleBackfillModeApply)
				if err != nil || result.Failed != 0 {
					t.Fatalf("%s: result=%+v err=%v", run, result, err)
				}
				assertStoredTitles(t, ctx, pool, id, tc.WantTitle, tc.WantGenerated)
			}
		})
	}
}

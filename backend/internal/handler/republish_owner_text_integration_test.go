//go:build integration

package handler

import (
	"context"
	_ "embed"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/peasant-labs/redact"
	"github.com/peasant-labs/schema"

	"github.com/peasant-labs/village/backend/internal/config"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

//go:embed testdata/republish-owner-text-journey.yaml
var republishOwnerTextJourneyYAML []byte

type republishOwnerTextJourney struct {
	Name  string `yaml:"name"`
	Steps []struct {
		Publish string `yaml:"publish"`
		Edit    string `yaml:"edit"`
	} `yaml:"steps"`
	Want struct {
		Title       *string  `yaml:"title"`
		Generated   *string  `yaml:"generated"`
		Description *string  `yaml:"description"`
		Tags        []string `yaml:"tags"`
		Visibility  string   `yaml:"visibility"`
	} `yaml:"want"`
}

var requiredRepublishOwnerTextJourneys = []string{
	"every_field_the_owner_changed_stays",
	"untouched_title_follows_and_the_rest_stays",
	"emptied_title_stays_empty",
	"title_set_back_to_the_original_follows_again",
	"cleaned_generated_title_still_follows",
}

// TestRepublishKeepsOwnerEdits_RealPostgres drives the mounted publish and edit
// handlers and reads the stored row after the last step.
func TestRepublishKeepsOwnerEdits_RealPostgres(t *testing.T) {
	journeys, err := decodeFixtureRows[republishOwnerTextJourney](republishOwnerTextJourneyYAML)
	if err != nil {
		t.Fatalf("load the republish owner text journeys: %v", err)
	}
	present := map[string]bool{}
	for _, journey := range journeys {
		if present[journey.Name] {
			t.Fatalf("the fixture repeats journey %q", journey.Name)
		}
		present[journey.Name] = true
	}
	requireFixtureNames(t, "republish-owner-text-journey.yaml", present, requiredRepublishOwnerTextJourneys)

	pool := publishLockPool(t, 8)
	ctx := context.Background()
	owner := pullInsertUser(t, ctx, pool, 991569, "republish-owner-text")
	defer cleanupOwners(t, ctx, pool, owner)
	blobs := authoritativeTestBlobStore(t)
	titles, err := redact.NewTitlePipeline()
	if err != nil {
		t.Fatalf("construct real title pipeline: %v", err)
	}
	h := &Handler{pool: pool, queries: sqlc.New(pool), blobs: blobs, titles: titles, cfg: &config.Config{FrontendURL: "https://village.example"}}
	user := &AuthUser{ID: uuid.UUID(owner.Bytes), Username: "republish-owner-text"}
	const content = `{"contractVersion":"0.1.0","kind":"session_detail","sessionDetail":{"id":"republish-owner-text","harness":"claude-code","startTime":"2026-01-01T00:00:00Z","endTime":"2026-01-01T00:01:00Z","durationMins":1,"tokensIn":60,"tokensOut":40,"totalTokens":100,"toolCallCount":0,"turnCount":0,"turns":[]}}`

	for _, journey := range journeys {
		t.Run(journey.Name, func(t *testing.T) {
			localID := uuid.NewString()
			var tid pgtype.UUID
			publishes := 0
			for i, step := range journey.Steps {
				if step.Edit != "" {
					if edited := mountedOwnerPatchBody(h, user, tid, step.Edit); edited.Code != http.StatusOK {
						t.Fatalf("step %d: edit status=%d body=%s", i, edited.Code, edited.Body.String())
					}
					continue
				}
				license, wantStatus := schema.License(""), http.StatusOK
				if publishes == 0 {
					license, wantStatus = schema.LicenseCCBY, http.StatusCreated
				}
				fixture := titleWriteFixture{Harness: string(schema.HarnessClaudeCode), ProjectPath: "/Users/developer/work/sample-app", Candidate: step.Publish}
				published := mountedTitlePublish(t, h, user, localID, content+strings.Repeat(" ", publishes), fixture, license)
				if published.Code != wantStatus {
					t.Fatalf("step %d: publish status=%d want %d body=%s", i, published.Code, wantStatus, published.Body.String())
				}
				if publishes == 0 {
					var receipt schema.AuthoritativePublishResponse
					if err := json.Unmarshal(published.Body.Bytes(), &receipt); err != nil {
						t.Fatal(err)
					}
					tid = toPgUUID(uuid.MustParse(receipt.TranscriptID.String()))
					defer deleteCurrentTitleTestBlob(t, ctx, h, blobs, tid)
				}
				publishes++
			}

			row, err := h.queries.GetTranscriptByID(ctx, tid)
			if err != nil {
				t.Fatal(err)
			}
			if want := stringPtrToPgText(journey.Want.Title); row.Title != want {
				t.Errorf("title=%+v want %+v", row.Title, want)
			}
			if want := stringPtrToPgText(journey.Want.Generated); row.TitleGenerated != want {
				t.Errorf("generated title=%+v want %+v", row.TitleGenerated, want)
			}
			if want := stringPtrToPgText(journey.Want.Description); row.Description != want {
				t.Errorf("description=%+v want %+v", row.Description, want)
			}
			if row.Visibility != journey.Want.Visibility {
				t.Errorf("visibility=%q want %q", row.Visibility, journey.Want.Visibility)
			}
			if row.LicenseID.String != string(schema.LicenseCCBY) {
				t.Errorf("license=%+v want the one the first publish set", row.LicenseID)
			}
			tags, err := h.queries.GetTranscriptTags(ctx, tid)
			if err != nil {
				t.Fatal(err)
			}
			names := make([]string, 0, len(tags))
			for _, tag := range tags {
				names = append(names, tag.Name)
			}
			if !slices.Equal(names, journey.Want.Tags) {
				t.Errorf("tags=%v want %v", names, journey.Want.Tags)
			}
		})
	}
}

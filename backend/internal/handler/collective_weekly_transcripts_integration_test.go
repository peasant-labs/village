//go:build integration

package handler

// Transcripts per week in a collective's stats, through the real
// GetGroupTranscriptStats statement and both forms of GET /collectives/{id}.
// The cases live in testdata/collective-weekly-transcripts.yaml.

import (
	"context"
	_ "embed"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/peasant-labs/schema"
	"github.com/peasant-labs/village/backend/internal/config"
)

//go:embed testdata/collective-weekly-transcripts.yaml
var collectiveWeeklyTranscriptsYAML []byte

const collectiveWeeklyTranscriptsFixture = "testdata/collective-weekly-transcripts.yaml"

type weeklyTranscriptsCase struct {
	Name string `yaml:"name"`
	Why  string `yaml:"why"`
	Rows []struct {
		Name          string    `yaml:"name"`
		Visibility    string    `yaml:"visibility"`
		ContributedAt time.Time `yaml:"contributedAt"`
	} `yaml:"rows"`
	Expected map[rootPagingViewer][]struct {
		Week        string `yaml:"week"`
		Transcripts int32  `yaml:"transcripts"`
	} `yaml:"expected"`
}

type weeklyTranscriptsFixture struct {
	SessionTimeZone string                  `yaml:"sessionTimeZone"`
	RequiredNames   []string                `yaml:"requiredNames"`
	Cases           []weeklyTranscriptsCase `yaml:"cases"`
}

func loadWeeklyTranscriptsFixture(t *testing.T) weeklyTranscriptsFixture {
	t.Helper()
	fixture, err := decodeFixtureDocument[weeklyTranscriptsFixture](collectiveWeeklyTranscriptsYAML)
	if err != nil {
		t.Fatalf("load %s: %v", collectiveWeeklyTranscriptsFixture, err)
	}
	names := make([]string, 0, len(fixture.Cases))
	for _, c := range fixture.Cases {
		for _, viewer := range rootPagingViewers {
			if _, ok := c.Expected[viewer]; !ok || c.Why == "" {
				t.Fatalf("%s case %q needs a why and the weeks viewer %s expects", collectiveWeeklyTranscriptsFixture, c.Name, viewer)
			}
		}
		names = append(names, c.Name)
	}
	slices.Sort(names)
	slices.Sort(fixture.RequiredNames)
	if !slices.Equal(names, fixture.RequiredNames) || fixture.SessionTimeZone == "" {
		t.Fatalf("%s must state a sessionTimeZone and exactly the required cases:\nrequired %v\nactual   %v", collectiveWeeklyTranscriptsFixture, fixture.RequiredNames, names)
	}
	return fixture
}

func TestCollectiveWeeklyTranscripts(t *testing.T) {
	fixture := loadWeeklyTranscriptsFixture(t)
	ctx := context.Background()
	base := govTestPool(t)
	base.Close()
	zoned := base.Config()
	zoned.ConnConfig.RuntimeParams["timezone"] = fixture.SessionTimeZone
	pool, err := pgxpool.NewWithConfig(ctx, zoned)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	h := New(&config.Config{}, pool, nil)
	if err := h.registerCollectiveGroupedScopes(); err != nil {
		t.Fatal(err)
	}

	// The seeding helper places each submission some minutes before a fixed time.
	reference := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			seed := rootPagingCase{Name: c.Name}
			for _, row := range c.Rows {
				seed.Rows = append(seed.Rows, rootPagingRow{Name: row.Name, Owner: "a", LocalID: row.Name, Visibility: row.Visibility,
					ContributedMinutesAgo: int(reference.Sub(row.ContributedAt) / time.Minute)})
			}
			world := seedRootPagingCase(t, ctx, pool, seed, reference)
			for _, viewer := range rootPagingViewers {
				t.Run(string(viewer), func(t *testing.T) {
					want := []schema.VillageCollectiveWeek{}
					for _, week := range c.Expected[viewer] {
						want = append(want, schema.VillageCollectiveWeek{WeekStart: week.Week, Transcripts: week.Transcripts})
					}
					var userID *pgtype.UUID
					if viewer == rootPagingMember {
						userID = &world.member
					}
					// Each read also validates the body, which holds the weeks to the total.
					flat := getRootPagingDetail[schema.VillageCollectiveDetailResponse](t, h, world, userID, "").Stats
					grouped := getRootPagingDetail[schema.VillageGroupedCollectiveDetailResponse](t, h, world, userID, "?view=grouped").Stats
					if !reflect.DeepEqual(flat.WeeklyTranscripts, want) {
						t.Errorf("flat weekly_transcripts = %v; want %v (%s)", flat.WeeklyTranscripts, want, c.Why)
					}
					if !reflect.DeepEqual(grouped.WeeklyTranscripts, want) {
						t.Errorf("grouped weekly_transcripts = %v; want %v (%s)", grouped.WeeklyTranscripts, want, c.Why)
					}
				})
			}
		})
	}
}

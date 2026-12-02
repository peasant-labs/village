package database

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

const (
	contributionActivityIndexVersion  = 56
	contributionActivityIndexUpFile   = "migrations/056_contribution_activity_index.up.sql"
	contributionActivityIndexDownFile = "migrations/056_contribution_activity_index.down.sql"
	contributionActivityIndexName     = "idx_transcripts_owner_last_activity"
	// contributionPageQueryFile is the sqlc source of the paged contribution
	// read, whose root order the index serves.
	contributionPageQueryFile = "queries/contribution_page.sql"
	// contributionPageQueryAlias is the alias the page query reads transcripts
	// under; the index key names the same columns without it.
	contributionPageQueryAlias = "t."
)

// contributionPageSortTime finds the expression the page query orders roots by:
// the one it names sort_time.
var contributionPageSortTime = regexp.MustCompile(`(?m)^\s*(COALESCE\(.+\)) AS sort_time,?\s*$`)

// activityIndexKey splits the index key into its leading owner column, the
// order expression, and the id tie-break.
var activityIndexKey = regexp.MustCompile(`^owner_id, \((.+)\) DESC, id$`)

// TestMigration056ContributionActivityIndex checks the index serves the paged
// contribution read's root order, without a database.
//
// The owner leads so one owner's transcripts are one range. Then comes the
// expression the page query orders roots by, descending, and id ascending as the
// tie-break, so the index yields the roots in page order and a keyset cursor
// resumes inside it. The expression is read from the page query, not restated
// here: an index whose expression differs from the query's in any character is
// a different key, and the planner silently goes back to sorting every
// transcript of the owner.
func TestMigration056ContributionActivityIndex(t *testing.T) {
	requireRegisteredMigration(t, contributionActivityIndexVersion, contributionActivityIndexUpFile)
	index := readCreateIndex(t, contributionActivityIndexUpFile)
	if index.name != contributionActivityIndexName || index.table != transcriptsTable {
		t.Fatalf("migration %d creates %s on %s, want %s on %s", contributionActivityIndexVersion, index.name, index.table, contributionActivityIndexName, transcriptsTable)
	}
	key := activityIndexKey.FindStringSubmatch(index.key)
	if key == nil {
		t.Fatalf("migration %d indexes (%s), want (owner_id, (<root order>) DESC, id)", contributionActivityIndexVersion, index.key)
	}

	query, err := os.ReadFile(contributionPageQueryFile)
	if err != nil {
		t.Fatal(err)
	}
	orders := contributionPageSortTime.FindAllStringSubmatch(string(query), -1)
	if len(orders) != 1 {
		t.Fatalf("%s names sort_time %d times, want once", contributionPageQueryFile, len(orders))
	}
	if want := strings.ReplaceAll(orders[0][1], contributionPageQueryAlias, ""); key[1] != want {
		t.Fatalf("migration %d orders by %s, but the page query orders roots by %s", contributionActivityIndexVersion, key[1], want)
	}
	requireDropIndexDown(t, contributionActivityIndexDownFile, contributionActivityIndexName)
}

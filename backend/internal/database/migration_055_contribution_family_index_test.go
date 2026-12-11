package database

import (
	"regexp"
	"strings"
	"testing"
)

const (
	contributionFamilyIndexVersion  = 55
	contributionFamilyIndexUpFile   = "migrations/055_contribution_family_index.up.sql"
	contributionFamilyIndexDownFile = "migrations/055_contribution_family_index.down.sql"
	contributionFamilyIndexName     = "idx_transcripts_owner_parent_session"
)

// TestMigration055ContributionFamilyIndex pins the index's statement without a
// database: the table, the column order and the plain (non-concurrent) build.
//
// The column order is the point. The family expansion filters on owner_id first
// and then matches parent_session_id, so the owner must lead for the pair to be
// one index range.
func TestMigration055ContributionFamilyIndex(t *testing.T) {
	requireRegisteredMigration(t, contributionFamilyIndexVersion, contributionFamilyIndexUpFile)
	index := readCreateIndex(t, contributionFamilyIndexUpFile)
	if index.name != contributionFamilyIndexName || index.table != transcriptsTable {
		t.Fatalf("migration %d creates %s on %s, want %s on %s", contributionFamilyIndexVersion, index.name, index.table, contributionFamilyIndexName, transcriptsTable)
	}
	if want := "owner_id, parent_session_id"; index.key != want {
		t.Fatalf("migration %d indexes (%s), want (%s): the owner must lead", contributionFamilyIndexVersion, index.key, want)
	}
	requireDropIndexDown(t, contributionFamilyIndexDownFile, contributionFamilyIndexName)
}

// transcriptsTable is the table both contribution indexes are built on.
const transcriptsTable = "transcripts"

// createIndex is the one plain CREATE INDEX statement a migration file holds.
type createIndex struct {
	name, table, key string
}

// createIndexStatement matches a plain CREATE INDEX. It does not match CREATE
// INDEX CONCURRENTLY or CREATE UNIQUE INDEX: each migration runs inside one
// transaction, where CONCURRENTLY cannot run, and these indexes add no
// constraint.
var createIndexStatement = regexp.MustCompile(`^CREATE INDEX (\w+) ON (\w+) \((.+)\);$`)

// readCreateIndex reads a migration file that holds exactly one plain CREATE
// INDEX statement and returns its parts.
func readCreateIndex(t *testing.T, file string) createIndex {
	t.Helper()
	up, err := migrationsFS.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	// The statements, not the file: the prose above the statement names the
	// columns and the build mode, and reading the whole file would match it.
	statement := sqlStatementsWithoutComments(string(up))
	parts := createIndexStatement.FindStringSubmatch(statement)
	if parts == nil {
		t.Fatalf("%s holds %q, want exactly one plain CREATE INDEX statement", file, statement)
	}
	return createIndex{name: parts[1], table: parts[2], key: parts[3]}
}

// downLockTimeout bounds how long a down migration waits for the ACCESS
// EXCLUSIVE lock its DROP INDEX takes on transcripts.
const downLockTimeout = "SET LOCAL lock_timeout = '5s';"

// requireDropIndexDown checks a down migration bounds its lock wait and then
// drops exactly the named index and nothing else.
func requireDropIndexDown(t *testing.T, file, index string) {
	t.Helper()
	down, err := migrationsFS.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := sqlStatementsWithoutComments(string(down)), downLockTimeout+" DROP INDEX IF EXISTS "+index+";"; got != want {
		t.Fatalf("%s holds %q, want %q", file, got, want)
	}
}

// requireRegisteredMigration checks the runner registers file under version.
func requireRegisteredMigration(t *testing.T, version int, file string) {
	t.Helper()
	for _, m := range migrations {
		if m.version == version {
			if m.file != file {
				t.Fatalf("migration %d is registered as %s, want %s", version, m.file, file)
			}
			return
		}
	}
	t.Fatalf("migration %d (%s) is not registered", version, file)
}

var sqlLineComment = regexp.MustCompile(`(?m)^\s*--.*$`)

// sqlStatementsWithoutComments drops whole-line comments and collapses the rest
// to single spaces, so a multi-line statement compares as the statement it is.
func sqlStatementsWithoutComments(sql string) string {
	return strings.Join(strings.Fields(sqlLineComment.ReplaceAllString(sql, "")), " ")
}

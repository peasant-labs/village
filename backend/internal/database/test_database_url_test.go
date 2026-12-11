package database

import "os"

const (
	// testDatabaseURLEnv names the variable that points the database tests at a
	// PostgreSQL server.
	testDatabaseURLEnv = "TEST_DATABASE_URL"
	// defaultTestDatabaseURL is the server TESTING.md sets up when the variable
	// is not set.
	defaultTestDatabaseURL = "postgres://test:test@localhost:5432/village_test?sslmode=disable"
)

// testDatabaseURL is the PostgreSQL server the database tests connect to.
func testDatabaseURL() string {
	if dsn := os.Getenv(testDatabaseURLEnv); dsn != "" {
		return dsn
	}
	return defaultTestDatabaseURL
}

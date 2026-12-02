//go:build integration

package database

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// nonUTCProcessZone stands in for a server host whose local zone is not UTC.
// pgx scans timestamptz into the process's local zone unless the connection
// says otherwise, so this is the zone the test runs the scan in.
var nonUTCProcessZone = time.FixedZone("UTC-7", -7*60*60)

// TestPoolConfigReadsTimesInUTC proves a pool built by PoolConfig scans stored
// times into UTC, alone or in an array, on a host whose local zone is not UTC.
// The process's local zone is switched for the test, so the proof does not
// depend on where the test runs. The database session's zone is not changed:
// pgx reads timestamptz in binary, which carries no zone, so the session zone
// cannot affect the scan.
func TestPoolConfigReadsTimesInUTC(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	processZone := time.Local
	time.Local = nonUTCProcessZone
	t.Cleanup(func() { time.Local = processZone })

	cfg, err := PoolConfig(testDatabaseURL())
	if err != nil {
		t.Fatalf("PoolConfig: %v", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Skipf("PostgreSQL unavailable while opening the pool: %v", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		t.Skipf("PostgreSQL unavailable; preflight %s before trusting this skip: %v", testDatabaseURLEnv, err)
	}

	const stored = "2026-01-02T03:04:05Z"
	want, err := time.Parse(time.RFC3339, stored)
	if err != nil {
		t.Fatal(err)
	}

	var single pgtype.Timestamptz
	var asTime time.Time
	var list []time.Time
	if err := pool.QueryRow(ctx,
		"SELECT $1::timestamptz, $1::timestamptz, ARRAY[$1::timestamptz, $1::timestamptz]",
		stored,
	).Scan(&single, &asTime, &list); err != nil {
		t.Fatalf("scan stored times: %v", err)
	}

	if len(list) != 2 {
		t.Fatalf("array scan returned %d times, want 2", len(list))
	}
	got := map[string]time.Time{
		"pgtype.Timestamptz":   single.Time,
		"time.Time":            asTime,
		"first array element":  list[0],
		"second array element": list[1],
	}
	for name, at := range got {
		if at.Location() != time.UTC {
			t.Errorf("%s scanned in %v, want UTC", name, at.Location())
		}
		if !at.Equal(want) {
			t.Errorf("%s scanned %v, want the instant %v", name, at, want)
		}
		if s := at.Format(time.RFC3339); s != stored {
			t.Errorf("%s prints %q, want %q", name, s, stored)
		}
	}
}

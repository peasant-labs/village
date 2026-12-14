//go:build integration

package database

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestMigration058ShareAttemptPublicPolicyLifecycle proves, against real
// PostgreSQL, the consent record and the grant that reads it:
//
//   - a submission records whether its collective was public at that moment,
//     whatever status it is inserted with, and a withdrawal records false;
//   - a decision on a pending submission keeps the submission's record, and no
//     update can change it;
//   - share_opens_to_every_reader opens only a latest approved attempt that
//     was submitted while public, and only while the collective is public;
//   - an approval that exists when the migration runs (here: inserted after
//     the down migration, then the up migration re-run) records false, so a
//     collective already public at deploy keeps it closed to non-members.
func TestMigration058ShareAttemptPublicPolicyLifecycle(t *testing.T) {
	ctx := context.Background()
	pool := newMigrationScratchDatabase(t)
	mustRunMigrations(t, pool)

	seed := time.Now().UnixNano()
	var owner string
	if err := pool.QueryRow(ctx,
		`INSERT INTO users (github_id, github_username, provider_user_id) VALUES ($1,$2,$3) RETURNING id::text`,
		seed, "mig058-owner", fmt.Sprint(seed)).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	insertTranscript := func(localID string) string {
		t.Helper()
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, "SELECT set_config('app.transcript_writer_version','1',true), set_config('app.actor_id',$1,true)", SystemActorID); err != nil {
			t.Fatal(err)
		}
		var id string
		if err := tx.QueryRow(ctx, `
			INSERT INTO transcripts (owner_id, local_id, title, visibility, model_provider, blob_key, schema_version, project_hash, wrapped_data_key, encryption_algorithm, key_version)
			VALUES ($1,$2,'seed','shared','claude-code',$3,'1','c4e19a2f0b73',decode('01','hex'),'aes-256-gcm-random-nonce-v1',1)
			RETURNING id::text`, owner, localID, "transcripts/"+uuid.NewString()+".bin").Scan(&id); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		return id
	}
	insertGroup := func(name, dataAccess string) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO groups (name, created_by, data_access) VALUES ($1,$2,$3) RETURNING id::text`,
			name, owner, dataAccess).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	setAccess := func(group, dataAccess string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `UPDATE groups SET data_access=$2 WHERE id=$1`, group, dataAccess); err != nil {
			t.Fatal(err)
		}
	}
	submit := func(transcript, group, status string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `
			INSERT INTO transcript_share_attempts (transcript_id, group_id, event_num, status, submitted_while_public)
			SELECT $1, $2, COALESCE(MAX(event_num), 0) + 1, $3, true
			FROM transcript_share_attempts WHERE transcript_id=$1 AND group_id=$2`, transcript, group, status); err != nil {
			t.Fatalf("submit %s: %v", status, err)
		}
	}
	latestRecord := func(transcript, group string) bool {
		t.Helper()
		var recorded bool
		if err := pool.QueryRow(ctx, `SELECT submitted_while_public FROM transcript_share_attempts
			WHERE transcript_id=$1 AND group_id=$2 ORDER BY event_num DESC LIMIT 1`, transcript, group).Scan(&recorded); err != nil {
			t.Fatal(err)
		}
		return recorded
	}
	opens := func(transcript, group string) bool {
		t.Helper()
		var open bool
		if err := pool.QueryRow(ctx, `SELECT share_opens_to_every_reader($1, $2)`, transcript, group).Scan(&open); err != nil {
			t.Fatal(err)
		}
		return open
	}
	want := func(step string, got, expected bool) {
		t.Helper()
		if got != expected {
			t.Fatalf("%s: got %v, want %v", step, got, expected)
		}
	}

	// Submitted under members_only, approved after the switch to public. The
	// insert claims true; the trigger, not the writer, decides.
	early := insertTranscript("mig058-early")
	group := insertGroup("mig058-collective", "members_only")
	submit(early, group, "pending")
	want("pending submission under members_only records", latestRecord(early, group), false)
	setAccess(group, "public")
	if _, err := pool.Exec(ctx, `UPDATE transcript_share_attempts SET status='approved', decided_at=now()
		WHERE transcript_id=$1 AND group_id=$2 AND status='pending'`, early, group); err != nil {
		t.Fatal(err)
	}
	want("approval after the switch keeps the submission's record", latestRecord(early, group), false)
	want("a submission made before the switch opens", opens(early, group), false)

	// No update changes the record: a decided attempt is history (migration
	// 036 refuses it first), and a pending one keeps its record (058).
	_, err := pool.Exec(ctx, `UPDATE transcript_share_attempts SET submitted_while_public = true WHERE transcript_id=$1 AND group_id=$2`, early, group)
	if err == nil || !strings.Contains(err.Error(), "cannot be modified") {
		t.Fatalf("rewriting a decided consent record answered %v, want the attempt-history refusal", err)
	}
	want("a refused rewrite leaves the record", latestRecord(early, group), false)
	late := insertTranscript("mig058-late")
	submit(late, group, "pending")
	_, err = pool.Exec(ctx, `UPDATE transcript_share_attempts SET submitted_while_public = false WHERE transcript_id=$1 AND group_id=$2`, late, group)
	if err == nil || !strings.Contains(err.Error(), "cannot be changed") {
		t.Fatalf("rewriting a pending consent record answered %v, want the trigger's refusal", err)
	}
	want("pending submission while public records", latestRecord(late, group), true)
	want("a pending submission opens", opens(late, group), false)
	if _, err := pool.Exec(ctx, `UPDATE transcript_share_attempts SET status='approved', decided_at=now()
		WHERE transcript_id=$1 AND group_id=$2 AND status='pending'`, late, group); err != nil {
		t.Fatal(err)
	}
	want("an approved submission made while public opens", opens(late, group), true)

	// The grant follows the collective's current policy.
	setAccess(group, "members_only")
	want("switched back to members_only", opens(late, group), false)
	setAccess(group, "public")
	want("switched to public again", opens(late, group), true)

	// A withdrawal submits nothing and closes the grant; a new submission
	// while public opens it again.
	submit(late, group, "retracted")
	want("a withdrawal records", latestRecord(late, group), false)
	want("a withdrawn share opens", opens(late, group), false)
	submit(late, group, "approved")
	want("a resubmission while public opens", opens(late, group), true)

	// Already public at deploy: an approval that exists when the migration
	// runs records false and stays closed to non-members.
	down, err := migrationsFS.ReadFile("migrations/058_share_attempt_public_policy.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	up, err := migrationsFS.ReadFile("migrations/058_share_attempt_public_policy.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(down)); err != nil {
		t.Fatalf("reverse migration 058: %v", err)
	}
	var columns int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
		WHERE table_name='transcript_share_attempts' AND column_name='submitted_while_public'`).Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if columns != 0 {
		t.Fatalf("after the down migration the column count = %d, want 0", columns)
	}
	atDeploy := insertTranscript("mig058-at-deploy")
	publicAtDeploy := insertGroup("mig058-public-at-deploy", "public")
	if _, err := pool.Exec(ctx, `INSERT INTO transcript_share_attempts (transcript_id, group_id, event_num, status) VALUES ($1,$2,1,'approved')`,
		atDeploy, publicAtDeploy); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(up)); err != nil {
		t.Fatalf("re-run migration 058 up after down: %v", err)
	}
	want("an approval in a collective already public at deploy records", latestRecord(atDeploy, publicAtDeploy), false)
	want("an approval in a collective already public at deploy opens", opens(atDeploy, publicAtDeploy), false)
	want("every attempt recorded before the up migration reads false", latestRecord(late, group), false)
}

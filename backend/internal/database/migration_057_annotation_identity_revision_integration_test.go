//go:build integration

package database

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestMigration057AnnotationIdentityRevisionTriggers proves, against real
// PostgreSQL, that the annotation identity revision advances exactly on the
// writes that change the annotation authors a transcript serves: annotation
// insert, delete and re-author/retarget, association insert and delete, and
// the profile columns ListPublicOwnersForViewer serves (handle, display
// name, avatar, and the discoverability flag whose clearing withdraws a
// profile). Unrelated writes - a transcript title edit as a negative
// control, a profile change by an author with no annotations, an annotation
// value edit - do not advance it, and targeting follows the same three
// predicates the pull counts use, each arm exercised on its own: the UUID
// arm, both local-id arms (session_id and entry_session_id) on insert,
// delete and single-column retarget, the association arm, per-column
// UPDATE guards for every guarded column, and same-value profile updates.
func TestMigration057AnnotationIdentityRevisionTriggers(t *testing.T) {
	ctx := context.Background()
	pool := newMigrationScratchDatabase(t)
	mustRunMigrations(t, pool)

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('app.transcript_writer_version','1',true), set_config('app.actor_id',$1,true)", SystemActorID); err != nil {
		t.Fatal(err)
	}
	seed := time.Now().UnixNano()
	insertUser := func(handle string) string {
		t.Helper()
		var id string
		if err := tx.QueryRow(ctx,
			`INSERT INTO users (github_id, github_username, provider_user_id) VALUES ($1,$2,$3) RETURNING id::text`,
			seed, handle, fmt.Sprint(seed)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		seed++
		return id
	}
	owner := insertUser("mig057-owner")
	author := insertUser("mig057-author")
	other := insertUser("mig057-other")

	insertTranscript := func(ownerID, localID string) string {
		t.Helper()
		var id string
		if err := tx.QueryRow(ctx, `
			INSERT INTO transcripts (owner_id, local_id, title, visibility, model_provider, blob_key, schema_version, project_hash, wrapped_data_key, encryption_algorithm, key_version)
			VALUES ($1,$2,'seed','private','claude-code',$3,'1','c4e19a2f0b73',decode('01','hex'),'aes-256-gcm-random-nonce-v1',1)
			RETURNING id::text`, ownerID, localID, "transcripts/"+uuid.NewString()+".bin").Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	t1 := insertTranscript(owner, "sess-one")
	t2 := insertTranscript(owner, "sess-two")
	t3 := insertTranscript(other, "sess-one")
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	revision := func(id string) int64 {
		t.Helper()
		var rev int64
		if err := pool.QueryRow(ctx, `SELECT annotation_identity_revision FROM transcripts WHERE id=$1`, id).Scan(&rev); err != nil {
			t.Fatalf("read revision of %s: %v", id, err)
		}
		return rev
	}
	want := func(step string, w1, w2, w3 int64) {
		t.Helper()
		if got := [3]int64{revision(t1), revision(t2), revision(t3)}; got != [3]int64{w1, w2, w3} {
			t.Fatalf("%s: revisions (t1,t2,t3) = %v, want [%d %d %d]", step, got, w1, w2, w3)
		}
	}
	exec := func(step, sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
	}
	want("baseline", 0, 0, 0)

	// Predicate (i): exact transcript UUID.
	var ann1 string
	if err := pool.QueryRow(ctx, `
		INSERT INTO annotations (content_hash, owner_id, target_kind, target_transcript_id, type_id, value)
		VALUES ('mig057-hash-1',$1,'session',$2,'mig057.type','value') RETURNING id::text`, author, t1).Scan(&ann1); err != nil {
		t.Fatal(err)
	}
	want("insert targeting t1 by uuid", 1, 0, 0)

	// Predicate (ii): the author's own transcript named by local session id.
	var ann2 string
	if err := pool.QueryRow(ctx, `
		INSERT INTO annotations (content_hash, owner_id, target_kind, session_id, type_id, value)
		VALUES ('mig057-hash-2',$1,'session','sess-two','mig057.type','value') RETURNING id::text`, owner).Scan(&ann2); err != nil {
		t.Fatal(err)
	}
	want("insert targeting t2 by owner session", 1, 1, 0)

	exec("delete ann1", `DELETE FROM annotations WHERE id=$1`, ann1)
	want("delete targeting t1", 2, 1, 0)

	// A session id named by a non-owner targets nothing under predicate (ii)
	// and there is no UUID or association target, so nothing advances.
	var ann3 string
	if err := pool.QueryRow(ctx, `
		INSERT INTO annotations (content_hash, owner_id, target_kind, session_id, type_id, value)
		VALUES ('mig057-hash-3',$1,'session','sess-one','mig057.type','value') RETURNING id::text`, author).Scan(&ann3); err != nil {
		t.Fatal(err)
	}
	want("non-owner session insert targets nothing", 2, 1, 0)

	// Associations: insert and delete advance the bound transcript, and an
	// association-targeted annotation advances it under predicate (iii).
	exec("insert association", `
		INSERT INTO transcript_associations (owner_id, association_id, transcript_id, observed_commit_sha)
		VALUES ($1,'assoc-one',$2,'commit-one')`, owner, t1)
	want("association insert", 3, 1, 0)
	var ann4 string
	if err := pool.QueryRow(ctx, `
		INSERT INTO annotations (content_hash, owner_id, target_kind, target_association_id, type_id, value)
		VALUES ('mig057-hash-4',$1,'association','assoc-one','mig057.type','value') RETURNING id::text`, owner).Scan(&ann4); err != nil {
		t.Fatal(err)
	}
	want("insert targeting t1 by association", 4, 1, 0)
	exec("delete ann4", `DELETE FROM annotations WHERE id=$1`, ann4)
	want("delete association annotation", 5, 1, 0)
	exec("delete association", `DELETE FROM transcript_associations WHERE owner_id=$1 AND association_id='assoc-one'`, owner)
	want("association delete", 6, 1, 0)

	// Re-author and retarget: an UPDATE advances old and new targets once.
	var ann5 string
	if err := pool.QueryRow(ctx, `
		INSERT INTO annotations (content_hash, owner_id, target_kind, target_transcript_id, type_id, value)
		VALUES ('mig057-hash-5',$1,'session',$2,'mig057.type','value') RETURNING id::text`, author, t1).Scan(&ann5); err != nil {
		t.Fatal(err)
	}
	want("insert ann5 targeting t1", 7, 1, 0)
	exec("re-author ann5", `UPDATE annotations SET owner_id=$2 WHERE id=$1`, ann5, owner)
	want("re-author ann5 to owner", 8, 1, 0)
	exec("retarget ann5", `UPDATE annotations SET target_transcript_id=$2 WHERE id=$1`, ann5, t2)
	want("retarget ann5 t1 to t2", 9, 2, 0)
	exec("value-only edit ann5", `UPDATE annotations SET value='edited' WHERE id=$1`, ann5)
	want("value-only edit does not advance", 9, 2, 0)

	// Profile identity: the author's annotations target t3 only (ann3
	// targets nothing), so handle, withdrawal and restoration advance t3.
	var ann6 string
	if err := pool.QueryRow(ctx, `
		INSERT INTO annotations (content_hash, owner_id, target_kind, target_transcript_id, type_id, value)
		VALUES ('mig057-hash-6',$1,'session',$2,'mig057.type','value') RETURNING id::text`, author, t3).Scan(&ann6); err != nil {
		t.Fatal(err)
	}
	want("insert ann6 targeting t3", 9, 2, 1)
	exec("rename author", `UPDATE users SET github_username='mig057-author-renamed' WHERE id=$1`, author)
	want("author rename", 9, 2, 2)
	exec("withdraw author profile", `UPDATE users SET is_discoverable=false WHERE id=$1`, author)
	want("author profile withdrawn", 9, 2, 3)
	exec("restore author profile", `UPDATE users SET is_discoverable=true WHERE id=$1`, author)
	want("author profile restored", 9, 2, 4)
	exec("author display name", `UPDATE users SET display_name='Renamed' WHERE id=$1`, author)
	want("author display name change", 9, 2, 5)

	// The transcript owner's annotations target t2, so the owner's profile
	// change advances t2 only.
	exec("owner rename", `UPDATE users SET github_username='mig057-owner-renamed' WHERE id=$1`, owner)
	want("owner rename", 9, 3, 5)

	// Negative controls: writes outside every guard set do not advance
	// anything. A title edit touches no annotation, author, or targeting
	// column; an avatar change by a user with no live annotations matches
	// no transcript in the author trigger's EXISTS arm.
	exec("title edit", `UPDATE transcripts SET title='new title' WHERE id=$1`, t1)
	want("title edit does not advance", 9, 3, 5)
	exec("other user avatar", `UPDATE users SET avatar_url='https://example.invalid/a.png' WHERE id=$1`, other)
	want("no-annotation author avatar change", 9, 3, 5)

	// Predicate (ii) entry arm alone: no session_id is set, so only the
	// entry_session_id disjunct can target t1.
	var ann7 string
	if err := pool.QueryRow(ctx, `
		INSERT INTO annotations (content_hash, owner_id, target_kind, entry_session_id, type_id, value)
		VALUES ('mig057-hash-7',$1,'entry','sess-one','mig057.type','value') RETURNING id::text`, owner).Scan(&ann7); err != nil {
		t.Fatal(err)
	}
	want("insert targeting t1 by entry session only", 10, 3, 5)
	// Entry-only retarget: the old target (t1) and the new target (t2)
	// each advance exactly once.
	exec("retarget ann7 by entry only", `UPDATE annotations SET entry_session_id='sess-two' WHERE id=$1`, ann7)
	want("entry-only retarget ann7 t1 to t2", 11, 4, 5)

	// Session-only retarget, the mirror arm.
	var ann8 string
	if err := pool.QueryRow(ctx, `
		INSERT INTO annotations (content_hash, owner_id, target_kind, session_id, type_id, value)
		VALUES ('mig057-hash-8',$1,'session','sess-two','mig057.type','value') RETURNING id::text`, owner).Scan(&ann8); err != nil {
		t.Fatal(err)
	}
	want("insert ann8 targeting t2 by session", 11, 5, 5)
	exec("retarget ann8 by session only", `UPDATE annotations SET session_id='sess-one' WHERE id=$1`, ann8)
	want("session-only retarget ann8 t2 to t1", 12, 6, 5)

	// Association-only retarget: two ledger rows under the same owner,
	// one bound to each transcript.
	exec("insert assoc-two", `
		INSERT INTO transcript_associations (owner_id, association_id, transcript_id, observed_commit_sha)
		VALUES ($1,'assoc-two',$2,'commit-two')`, owner, t2)
	want("assoc-two insert", 12, 7, 5)
	exec("insert assoc-three", `
		INSERT INTO transcript_associations (owner_id, association_id, transcript_id, observed_commit_sha)
		VALUES ($1,'assoc-three',$2,'commit-three')`, owner, t1)
	want("assoc-three insert", 13, 7, 5)
	var ann9 string
	if err := pool.QueryRow(ctx, `
		INSERT INTO annotations (content_hash, owner_id, target_kind, target_association_id, type_id, value)
		VALUES ('mig057-hash-9',$1,'association','assoc-two','mig057.type','value') RETURNING id::text`, owner).Scan(&ann9); err != nil {
		t.Fatal(err)
	}
	want("insert ann9 targeting t2 by assoc-two", 13, 8, 5)
	exec("retarget ann9 by association only", `UPDATE annotations SET target_association_id='assoc-three' WHERE id=$1`, ann9)
	want("association-only retarget ann9 t2 to t1", 14, 9, 5)

	// Deleting an entry-targeted annotation advances its entry target.
	exec("delete ann7", `DELETE FROM annotations WHERE id=$1`, ann7)
	want("delete entry-targeted ann7 from t2", 14, 10, 5)

	// Stored author display: ann2 targets t2 by session. Changing only
	// annotator_name, then only annotator_kind, each advances t2, because
	// the served author display is the stored name for agent annotations.
	exec("ann2 annotator_name only", `UPDATE annotations SET annotator_name='Agent Smith' WHERE id=$1`, ann2)
	want("annotator_name-only update", 14, 11, 5)
	exec("ann2 annotator_kind only", `UPDATE annotations SET annotator_kind='agent' WHERE id=$1`, ann2)
	want("annotator_kind-only update", 14, 12, 5)

	// Row-level semantics: one statement inserting two annotations that
	// both target t1 advances t1 by two. The client contract compares the
	// counter for equality only, so the jump size carries no meaning.
	exec("multi-row insert targeting t1", `
		INSERT INTO annotations (content_hash, owner_id, target_kind, target_transcript_id, type_id, value) VALUES
			('mig057-hash-10',$1,'session',$2,'mig057.type','value'),
			('mig057-hash-11',$1,'session',$2,'mig057.type','value')`, author, t1)
	want("multi-row insert jumps t1 by two", 16, 12, 5)

	// Wrong-owner association control: 'assoc-shared' is bound under
	// `other` to t3. The annotations foreign key (owner_id,
	// target_association_id) makes a cross-owner reference uninsertable,
	// and predicate (iii) is owner-scoped, so an annotation by `other`
	// naming it targets t3 only - it must not advance t1 or t2.
	exec("insert assoc-shared under other", `
		INSERT INTO transcript_associations (owner_id, association_id, transcript_id, observed_commit_sha)
		VALUES ($1,'assoc-shared',$2,'commit-shared')`, other, t3)
	want("assoc-shared insert under other", 16, 12, 6)
	var annOther string
	if err := pool.QueryRow(ctx, `
		INSERT INTO annotations (content_hash, owner_id, target_kind, target_association_id, type_id, value)
		VALUES ('mig057-hash-12',$1,'association','assoc-shared','mig057.type','value') RETURNING id::text`, other).Scan(&annOther); err != nil {
		t.Fatal(err)
	}
	want("other-owner association annotation targets t3 only", 16, 12, 7)

	// Same-value profile updates fire UPDATE OF but not the WHEN clause:
	// setting the handle the author already holds advances nothing.
	exec("same-value rename author", `UPDATE users SET github_username='mig057-author-renamed' WHERE id=$1`, author)
	want("same-value username update", 16, 12, 7)
	// An avatar change is a served-profile change: the author's live
	// annotations target t1 (the multi-row pair, once via EXISTS) and t3.
	exec("author avatar change", `UPDATE users SET avatar_url='https://example.invalid/auth.png' WHERE id=$1`, author)
	want("author avatar change bumps t1 and t3", 17, 12, 8)
	exec("same-value avatar author", `UPDATE users SET avatar_url='https://example.invalid/auth.png' WHERE id=$1`, author)
	want("same-value avatar update", 17, 12, 8)

	// Author trigger through a non-UUID arm only: this author's sole
	// annotation targets its author's own transcript through the
	// association ledger, with no UUID target anywhere.
	func() {
		ctx2 := ctx
		tx2, err := pool.Begin(ctx2)
		if err != nil {
			t.Fatal(err)
		}
		defer tx2.Rollback(ctx2)
		if _, err := tx2.Exec(ctx2, "SELECT set_config('app.transcript_writer_version','1',true), set_config('app.actor_id',$1,true)", SystemActorID); err != nil {
			t.Fatal(err)
		}
		var assocAuthor, t4 string
		if err := tx2.QueryRow(ctx2,
			`INSERT INTO users (github_id, github_username, provider_user_id) VALUES ($1,'mig057-assoc-author',$2) RETURNING id::text`,
			seed, fmt.Sprint(seed)).Scan(&assocAuthor); err != nil {
			t.Fatal(err)
		}
		seed++
		if err := tx2.QueryRow(ctx2, `
			INSERT INTO transcripts (owner_id, local_id, title, visibility, model_provider, blob_key, schema_version, project_hash, wrapped_data_key, encryption_algorithm, key_version)
			VALUES ($1,'sess-four','seed','private','claude-code',$2,'1','c4e19a2f0b73',decode('01','hex'),'aes-256-gcm-random-nonce-v1',1)
			RETURNING id::text`, assocAuthor, "transcripts/"+uuid.NewString()+".bin").Scan(&t4); err != nil {
			t.Fatal(err)
		}
		if err := tx2.Commit(ctx2); err != nil {
			t.Fatal(err)
		}
		wantT4 := func(step string, w int64) {
			t.Helper()
			if got := revision(t4); got != w {
				t.Fatalf("%s: t4 revision = %d, want %d", step, got, w)
			}
		}
		wantT4("assoc-author transcript baseline", 0)
		exec("insert assoc-aa", `
			INSERT INTO transcript_associations (owner_id, association_id, transcript_id, observed_commit_sha)
			VALUES ($1,'assoc-aa',$2,'commit-aa')`, assocAuthor, t4)
		wantT4("assoc-aa insert", 1)
		var annAA string
		if err := pool.QueryRow(ctx2, `
			INSERT INTO annotations (content_hash, owner_id, target_kind, target_association_id, type_id, value)
			VALUES ('mig057-hash-13',$1,'association','assoc-aa','mig057.type','value') RETURNING id::text`, assocAuthor).Scan(&annAA); err != nil {
			t.Fatal(err)
		}
		wantT4("assoc-author annotation by association", 2)
		exec("rename assoc author", `UPDATE users SET github_username='mig057-assoc-author-renamed' WHERE id=$1`, assocAuthor)
		wantT4("assoc-author rename via association arm", 3)
		exec("withdraw assoc author", `UPDATE users SET is_discoverable=false WHERE id=$1`, assocAuthor)
		wantT4("assoc-author withdrawal via association arm", 4)
		want("assoc-author steps leave t1-t3 alone", 17, 12, 8)
	}()

	// Deleted-author cascade: deleting a user cascades their annotations
	// away; the delete trigger still advances the surviving transcript
	// they targeted, and the cascade must not error.
	func() {
		tx3, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx3.Rollback(ctx)
		var delAuthor string
		if err := tx3.QueryRow(ctx,
			`INSERT INTO users (github_id, github_username, provider_user_id) VALUES ($1,'mig057-del-author',$2) RETURNING id::text`,
			seed, fmt.Sprint(seed)).Scan(&delAuthor); err != nil {
			t.Fatal(err)
		}
		seed++
		if err := tx3.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		var annDel string
		if err := pool.QueryRow(ctx, `
			INSERT INTO annotations (content_hash, owner_id, target_kind, target_transcript_id, type_id, value)
			VALUES ('mig057-hash-14',$1,'session',$2,'mig057.type','value') RETURNING id::text`, delAuthor, t1).Scan(&annDel); err != nil {
			t.Fatal(err)
		}
		want("deleted-author annotation insert", 18, 12, 8)
		exec("delete author user", `DELETE FROM users WHERE id=$1`, delAuthor)
		want("author delete cascade bumps t1", 19, 12, 8)
	}()

	// The down migration removes triggers, functions and column; the up
	// migration restores the column at its zero default.
	down, err := migrationsFS.ReadFile("migrations/057_annotation_identity_revision.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	up, err := migrationsFS.ReadFile("migrations/057_annotation_identity_revision.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(down)); err != nil {
		t.Fatalf("reverse migration 057: %v", err)
	}
	var columns int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM information_schema.columns
		WHERE table_name='transcripts' AND column_name='annotation_identity_revision'`).Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if columns != 0 {
		t.Fatalf("after down migration the column count = %d, want 0", columns)
	}
	if _, err := pool.Exec(ctx, string(up)); err != nil {
		t.Fatalf("re-run migration 057 up after down: %v", err)
	}
	if got := revision(t1); got != 0 {
		t.Fatalf("after re-running up migration revision = %d, want default 0", got)
	}
}

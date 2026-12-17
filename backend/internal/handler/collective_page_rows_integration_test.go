//go:build integration

package handler

// The listed transcripts of the collective page, read through the real
// ListGroupTranscripts statement for one viewer. The statement asks the
// read_transcript row with the viewer's own membership record, so it lists
// exactly the transcripts that the row allows that viewer to read, and a call
// with no viewer fails closed.

import (
	"context"
	_ "embed"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

//go:embed testdata/collective-page-rows.yaml
var collectivePageRowsYAML []byte

// collectivePageRowsFixture names the embedded fixture in error messages.
const collectivePageRowsFixture = "testdata/collective-page-rows.yaml"

type collectivePageRowsCase struct {
	Name           string `yaml:"name"`
	Why            string `yaml:"why"`
	SubmittedUnder string `yaml:"submitted_under"`
	ReadSetting    string `yaml:"read_setting"`
	Visibility     string `yaml:"visibility"`
	SignedIn       bool   `yaml:"signed_in"`
	Role           string `yaml:"role"`
	Rows           int    `yaml:"rows"`
}

// requiredCollectivePageRows is the manifest of case names: a case that goes
// missing from the fixture fails by its name.
var requiredCollectivePageRows = []string{
	"join-request-on-a-public-collective-with-consent-lists-the-row",
	"member-on-a-members-only-collective-does-not-list-a-private-row",
	"member-on-a-members-only-collective-lists-the-row",
	"no-row-on-a-public-collective-without-consent-lists-no-row",
	"no-viewer-on-a-members-only-collective-lists-no-row",
	"no-viewer-on-a-public-collective-lists-a-public-transcript",
	"owner-on-a-members-only-collective-lists-the-row",
}

func TestCollectivePageRowsFollowReadTranscript(t *testing.T) {
	cases, err := decodeFixtureRows[collectivePageRowsCase](collectivePageRowsYAML)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(cases))
	for _, c := range cases {
		names = append(names, c.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, requiredCollectivePageRows) {
		t.Fatalf("%s names %v, the manifest requires exactly %v", collectivePageRowsFixture, names, requiredCollectivePageRows)
	}
	ctx := context.Background()
	pool := govTestPool(t)
	defer pool.Close()
	queries := sqlc.New(pool)

	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
			owner := shareInsertUser(t, ctx, pool, "rows-owner-"+suffix)
			author := shareInsertUser(t, ctx, pool, "rows-author-"+suffix)
			reader := shareInsertUser(t, ctx, pool, "rows-reader-"+suffix)
			var group pgtype.UUID
			if err := pool.QueryRow(ctx, `
				INSERT INTO groups (name, created_by, acceptance_mode, data_access) VALUES ($1, $2, 'curated', $3) RETURNING id
			`, "rows-"+suffix, owner, c.SubmittedUnder).Scan(&group); err != nil {
				t.Fatalf("create the collective: %v", err)
			}
			defer func() {
				if _, err := pool.Exec(ctx, "DELETE FROM groups WHERE id = $1", group); err != nil {
					t.Errorf("cleanup collective: %v", err)
				}
				cleanupOwners(t, ctx, pool, owner, author, reader)
			}()
			shareAddMember(t, ctx, pool, group, owner, "owner")
			shareAddMember(t, ctx, pool, group, author, "member")

			transcript := shareInsertTranscript(t, ctx, pool, author, "rows-"+suffix, c.Visibility)
			if _, err := pool.Exec(ctx, `
				INSERT INTO transcript_share_attempts (transcript_id, group_id, event_num, status) VALUES ($1, $2, 1, 'approved')
			`, transcript, group); err != nil {
				t.Fatalf("approve the share: %v", err)
			}
			if _, err := pool.Exec(ctx, "UPDATE groups SET data_access = $2 WHERE id = $1", group, c.ReadSetting); err != nil {
				t.Fatalf("set the read setting: %v", err)
			}

			var viewer pgtype.UUID
			if c.SignedIn {
				viewer = reader
				if c.Role != "" {
					shareAddMember(t, ctx, pool, group, reader, c.Role)
				}
			}

			rows, err := queries.ListGroupTranscripts(ctx, sqlc.ListGroupTranscriptsParams{GroupID: group, ViewerID: viewer, Limit: 100, Offset: 0})
			if err != nil {
				t.Fatalf("ListGroupTranscripts: %v", err)
			}
			if len(rows) != c.Rows {
				t.Fatalf("ListGroupTranscripts signed in %v with role %q listed %d rows, want %d (%s)", c.SignedIn, c.Role, len(rows), c.Rows, c.Why)
			}
		})
	}
}

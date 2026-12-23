//go:build integration

package handler

import (
	"context"
	_ "embed"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	schemaRoute "github.com/peasant-labs/schema/route"
	"github.com/peasant-labs/village/backend/internal/config"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

//go:embed testdata/collective-owner-read-window.yaml
var collectiveOwnerReadWindowYAML []byte

type ownerReadWindowCase struct {
	Name        string   `yaml:"name"`
	Acceptance  string   `yaml:"acceptance"`
	Steps       []string `yaml:"steps"`
	Share       string   `yaml:"share"`
	Visibility  string   `yaml:"visibility"`
	OwnerReads  bool     `yaml:"owner_reads"`
	MemberReads bool     `yaml:"member_reads"`
}

var requiredOwnerReadWindowCases = []string{
	"never_submitted", "waiting", "waiting_then_made_private",
	"rejected", "rejected_then_made_private", "rejected_then_withdrawn", "rejected_then_author_leaves",
	"rejected_then_submitted_again", "rejected_submitted_again_then_withdrawn", "withdrawn_while_waiting",
	"approved", "approved_then_made_private", "approved_then_withdrawn", "approved_then_removed",
	"open_accepted_then_made_private",
}

// TestCollectiveOwnerReadWindow walks a submission through its states and asks
// every statement of the read rule, at each one, whether the collective's owner
// and an ordinary member read the transcript.
func TestCollectiveOwnerReadWindow(t *testing.T) {
	ctx := context.Background()
	pool := govTestPool(t)
	defer pool.Close()
	h := New(&config.Config{}, pool, nil)

	cases, err := decodeFixtureRows[ownerReadWindowCase](collectiveOwnerReadWindowYAML)
	if err != nil {
		t.Fatalf("load the owner read window fixture: %v", err)
	}
	names := make([]string, 0, len(cases))
	for _, c := range cases {
		names = append(names, c.Name)
	}
	for _, name := range requiredOwnerReadWindowCases {
		if !slices.Contains(names, name) {
			t.Fatalf("the owner read window fixture no longer contains %q; restore it", name)
		}
	}

	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			w := newShareWorld(t, ctx, pool, "owner-window", c.Acceptance)
			defer w.cleanup(t, ctx)
			member := shareInsertUser(t, ctx, pool, "owner-window-member-"+strings.ReplaceAll(uuid.NewString(), "-", "")[:12])
			defer cleanupOwners(t, ctx, pool, member)
			shareAddMember(t, ctx, pool, w.group, member, "member")
			id := uuid.UUID(w.transcript.Bytes).String()
			path := contractPath(t)

			for i, step := range c.Steps {
				var status int
				switch step {
				case "submit":
					status = w.submitTo(t, h, w.group)
				case "approve":
					status = w.decideIn(t, h, w.group, string(ShareStatusApproved))
				case "reject":
					status = w.decideIn(t, h, w.group, "rejected")
				case "withdraw":
					status = w.unshareFrom(t, h, w.group)
				case "remove":
					status = w.remove(t, h)
				case "leave":
					status = w.leaveCollective(t, h)
				case dbVisibilityPrivate:
					rec := httptest.NewRecorder()
					h.UpdateTranscript(rec, w.request(w.owner, w.ownerName, http.MethodPatch, path(schemaRoute.VillageUpdateTranscriptPath(id)),
						[]byte(`{"visibility":"private"}`), map[string]string{"id": id}))
					status = rec.Code
				default:
					t.Fatalf("step %d asks for %q, which this fixture interpreter does not perform", i, step)
				}
				if status != http.StatusOK {
					t.Fatalf("step %d (%s) answered %d, want 200", i, step, status)
				}
			}

			row, err := h.queries.GetTranscriptByID(ctx, w.transcript)
			if err != nil {
				t.Fatal(err)
			}
			share := "none"
			err = pool.QueryRow(ctx, `SELECT status FROM transcript_shares WHERE transcript_id = $1 AND group_id = $2`,
				w.transcript, w.group).Scan(&share)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				t.Fatal(err)
			}
			if share != c.Share || row.Visibility != c.Visibility {
				t.Fatalf("the steps left share %s and visibility %s, want %s and %s", share, row.Visibility, c.Share, c.Visibility)
			}

			for _, reader := range []struct {
				who  string
				id   pgtype.UUID
				want bool
			}{{"the collective's owner", w.moderator, c.OwnerReads}, {"a member", member, c.MemberReads}} {
				viewer := &AuthUser{ID: uuid.UUID(reader.id.Bytes)}
				one, err := h.transcriptViewAccess(ctx, viewer, row)
				if err != nil {
					t.Fatal(err)
				}
				page, err := h.queries.ListReadableTranscriptIDs(ctx, sqlc.ListReadableTranscriptIDsParams{
					TranscriptIds: []pgtype.UUID{w.transcript}, ViewerID: reader.id})
				if err != nil {
					t.Fatal(err)
				}
				// The author holds only this transcript, so an empty filter names
				// the author exactly when the reader can read it.
				authors, err := h.queries.ListOwnersMatchingRepositoryFilter(ctx, sqlc.ListOwnersMatchingRepositoryFilterParams{ViewerID: reader.id})
				if err != nil {
					t.Fatal(err)
				}
				served := httptest.NewRecorder()
				h.GetTranscript(served, w.request(reader.id, "reader", http.MethodGet, path(schemaRoute.VillageGetTranscriptMetadataPath(id)), nil, map[string]string{"id": id}))
				wantStatus := http.StatusNotFound
				if reader.want {
					wantStatus = http.StatusOK
				}
				if one != reader.want || (len(page) == 1) != reader.want || slices.Contains(authors, w.owner) != reader.want || served.Code != wantStatus {
					t.Errorf("%s: one-transcript rule %v, page rule %v, repository filter rule %v, detail %d; want %v and %d",
						reader.who, one, len(page) == 1, slices.Contains(authors, w.owner), served.Code, reader.want, wantStatus)
				}
			}
			beyond, err := h.readableBeyondItsAuthor(ctx, row)
			if err != nil {
				t.Fatal(err)
			}
			if want := c.OwnerReads || c.MemberReads; beyond != want {
				t.Errorf("the prompt check says someone besides the author reads it: %v, want %v", beyond, want)
			}
		})
	}
}

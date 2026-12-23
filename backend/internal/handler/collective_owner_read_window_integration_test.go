//go:build integration

package handler

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peasant-labs/schema"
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
	// WaitingListed: on the owner's waiting list and in the author's count.
	WaitingListed bool `yaml:"waiting_listed"`
}

var requiredOwnerReadWindowCases = []string{
	"never_submitted", "waiting", "waiting_then_made_private",
	"waiting_private_then_shared_again", "private_cannot_be_approved", "private_cannot_be_rejected",
	"refused_then_shared_again_and_approved",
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
	if err := h.registerCollectiveGroupedScopes(); err != nil {
		t.Fatal(err)
	}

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
				case "approve_refused":
					w.assertPrivateDecisionRefused(t, h, schema.VillageReviewDecisionApproved)
					continue
				case "reject_refused":
					w.assertPrivateDecisionRefused(t, h, schema.VillageReviewDecisionRejected)
					continue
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
			w.assertWaiting(t, h, c.WaitingListed)
		})
	}
}

// assertPrivateDecisionRefused decides the transcript through both routes
// while it is private, and expects neither to decide it.
func (w *shareWorld) assertPrivateDecisionRefused(t *testing.T, h *Handler, decision schema.VillageReviewDecision) {
	t.Helper()
	id, group := uuid.UUID(w.transcript.Bytes).String(), uuid.UUID(w.group.Bytes).String()
	path := contractPath(t)
	body, err := json.Marshal(schema.VillageReviewShareRequest{Status: decision})
	if err != nil {
		t.Fatal(err)
	}
	one := httptest.NewRecorder()
	h.ReviewShare(one, w.request(w.moderator, "moderator", http.MethodPatch, path(schemaRoute.VillageReviewSharePath(group, id)), body,
		map[string]string{"id": group, "transcriptID": id}))
	var refusal struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(one.Body.Bytes(), &refusal); err != nil {
		t.Fatalf("decode the refusal: %v (%s)", err, one.Body)
	}
	if one.Code != http.StatusForbidden || refusal.Error != privateSubmissionRefusal {
		t.Errorf("deciding a private transcript answered %d %q, want 403 %q", one.Code, refusal.Error, privateSubmissionRefusal)
	}

	body, err = json.Marshal(schema.VillageBatchReviewRequest{Status: decision, TranscriptIDs: []schema.TranscriptID{schema.TranscriptID(id)}})
	if err != nil {
		t.Fatal(err)
	}
	batch := httptest.NewRecorder()
	h.BatchReviewShares(batch, w.request(w.moderator, "moderator", http.MethodPatch, path(schemaRoute.VillageBatchReviewSharesPath(group)), body,
		map[string]string{"id": group}))
	var outcome batchReviewResponse
	if err := json.Unmarshal(batch.Body.Bytes(), &outcome); err != nil {
		t.Fatalf("decode the batch answer: %v (%s)", err, batch.Body)
	}
	if batch.Code != http.StatusOK || len(outcome.Decided) != 0 || !slices.Equal(outcome.AlreadyDecided, []string{id}) {
		t.Errorf("a batch with a private transcript answered %d %+v, want 200 with it not decided", batch.Code, outcome)
	}
}

// assertWaiting checks that the waiting list, its grouped view and the author's
// count agree on whether the transcript waits for a decision.
func (w *shareWorld) assertWaiting(t *testing.T, h *Handler, want bool) {
	t.Helper()
	group := uuid.UUID(w.group.Bytes).String()
	path := contractPath(t)
	flat := httptest.NewRecorder()
	h.ListPendingShares(flat, w.request(w.moderator, "moderator", http.MethodGet, path(schemaRoute.VillageListPendingSharesPath(group)), nil, map[string]string{"id": group}))
	var rows []json.RawMessage
	if err := json.Unmarshal(flat.Body.Bytes(), &rows); err != nil {
		t.Fatalf("decode the waiting list: %v (%s)", err, flat.Body)
	}
	grouped := httptest.NewRecorder()
	h.ListPendingShares(grouped, w.request(w.moderator, "moderator", http.MethodGet, path(schemaRoute.VillageListPendingSharesPath(group))+"?view=grouped", nil, map[string]string{"id": group}))
	var page struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(grouped.Body.Bytes(), &page); err != nil || grouped.Code != http.StatusOK {
		t.Fatalf("read the grouped waiting list: %d %v (%s)", grouped.Code, err, grouped.Body)
	}
	mine := httptest.NewRecorder()
	h.ListMyCollectiveContributions(mine, w.request(w.owner, w.ownerName, http.MethodGet, schemaRoute.VillageListMyCollectiveContributions.Pattern(), nil, nil))
	var contributions struct {
		Collectives []contributedCollective `json:"collectives"`
	}
	if err := json.Unmarshal(mine.Body.Bytes(), &contributions); err != nil {
		t.Fatalf("decode the author's contributions: %v (%s)", err, mine.Body)
	}
	counted := 0
	for _, c := range contributions.Collectives {
		counted += int(c.PendingCount)
	}
	expected := 0
	if want {
		expected = 1
	}
	if len(rows) != expected || len(page.Items) != expected || counted != expected {
		t.Errorf("waiting: %d on the list, %d on the grouped list, %d in the author's count; want %d in each", len(rows), len(page.Items), counted, expected)
	}
}

package handler

import (
	"context"
	_ "embed"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

//go:embed testdata/member-removal-policy.yaml
var memberRemovalPolicyYAML []byte

type memberRemovalPolicyCase struct {
	Name    string `yaml:"name"`
	Policy  string `yaml:"policy"`
	Read    string `yaml:"read"`
	Retract bool   `yaml:"retract"`
	Want    struct {
		Status    int  `yaml:"status"`
		Removed   bool `yaml:"removed"`
		Retracted bool `yaml:"retracted"`
	} `yaml:"want"`
}

// requiredMemberRemovalPolicyCases is the deletion guard: every name must stay
// in the fixture, and the fixture may not carry a case this list omits.
var requiredMemberRemovalPolicyCases = []string{
	"their-transcripts-stay-unless-they-ask",
	"their-transcripts-come-out-when-they-ask",
	"the-collective-takes-them-out-without-being-asked",
	"a-failed-read-of-the-collective-removes-nobody",
	"a-missing-collective-removes-nobody",
}

// removalQueries records the two writes a removal can make.
type removalQueries struct {
	*mockQuerier
	removed, retracted bool
}

func (q *removalQueries) RemoveGroupMember(context.Context, sqlc.RemoveGroupMemberParams) error {
	q.removed = true
	return nil
}

func (q *removalQueries) RetractUserSharesInGroup(context.Context, sqlc.RetractUserSharesInGroupParams) error {
	q.retracted = true
	return nil
}

// TestRemovingAMemberFollowsTheCollectivesChoice drives the production removal
// handler. Mutation check: letting the removal go on when the collective can't
// be read fails the last two cases.
func TestRemovingAMemberFollowsTheCollectivesChoice(t *testing.T) {
	cases, err := decodeFixtureRows[memberRemovalPolicyCase](memberRemovalPolicyYAML)
	if err != nil {
		t.Fatalf("load member-removal-policy.yaml: %v", err)
	}
	names := make(map[string]struct{}, len(cases))
	for _, c := range cases {
		names[c.Name] = struct{}{}
	}
	assertExactTitleFixtureNames(t, "member-removal-policy", names, requiredMemberRemovalPolicyCases)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			q := &removalQueries{mockQuerier: &mockQuerier{
				getGroupMember: memberStub("owner"),
				getGroupByID: func(_ context.Context, id pgtype.UUID) (sqlc.Group, error) {
					switch c.Read {
					case "ok":
						return sqlc.Group{ID: id, TranscriptDeletionPolicy: c.Policy}, nil
					case "fails":
						return sqlc.Group{}, errors.New("the read failed")
					case "no-such-row":
						return sqlc.Group{}, pgx.ErrNoRows
					}
					t.Fatalf("unknown read %q", c.Read)
					return sqlc.Group{}, nil
				},
			}}
			h := newTestHandler(q, nil)
			r := chi.NewRouter()
			r.Delete("/groups/{id}/members/{userID}", h.RemoveGroupMember)
			path := "/groups/" + testGroupID + "/members/" + uuid.NewString()
			if c.Retract {
				path += "?retract=true"
			}
			req := httptest.NewRequest(http.MethodDelete, path, nil)
			req = req.WithContext(withTestUser(req.Context()))
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != c.Want.Status {
				t.Fatalf("answered %d: %s, want %d", rec.Code, rec.Body.String(), c.Want.Status)
			}
			if q.removed != c.Want.Removed || q.retracted != c.Want.Retracted {
				t.Fatalf("removed %v, retracted %v; want %v, %v", q.removed, q.retracted, c.Want.Removed, c.Want.Retracted)
			}
		})
	}
}

package handler

import (
	"context"
	_ "embed"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/peasant-labs/village/backend/internal/collectiveaccess"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

//go:embed testdata/collective-grouped-scope-refusals.yaml
var collectiveGroupedScopeRefusalsYAML []byte

type collectiveGroupedScopeRefusalCase struct {
	Name        string `yaml:"name"`
	ReadSetting string `yaml:"read_setting"`
	Role        string `yaml:"role"`
	Status      int    `yaml:"status"`
	// Refusal is the stable name of the refusal of a refused case.
	Refusal string `yaml:"refusal"`
	// Message is a part of the error text of an allowed case.
	Message string `yaml:"message"`
}

// The 403 branch of the collective grouped scope is reached for every viewer
// the view_collective_page row refuses, with the plain message of the refusal,
// and passed for every viewer it allows.
func TestCollectiveGroupedScopeFollowsViewCollectivePage(t *testing.T) {
	cases, err := decodeFixtureRows[collectiveGroupedScopeRefusalCase](collectiveGroupedScopeRefusalsYAML)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range cases {
		names = append(names, c.Name)
	}
	want := []string{
		"join-request-in-a-contributors-collective-is-refused",
		"member-under-a-stray-read-setting-passes-the-gate",
		"no-row-in-a-members-only-collective-is-refused",
		"no-row-in-a-public-collective-passes-the-gate",
		"owner-under-a-stray-read-setting-passes-the-gate",
		"self-joiner-in-a-contributors-collective-passes-the-gate",
		"self-joiner-in-a-members-only-collective-is-refused",
		"self-joiner-under-a-stray-read-setting-is-refused",
	}
	slices.Sort(names)
	if !slices.Equal(names, want) {
		t.Fatalf("collective-grouped-scope-refusals.yaml names %v, the manifest requires exactly %v", names, want)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			collective := uuid.New()
			viewer := &AuthUser{ID: uuid.New()}
			q := &mockQuerier{
				getGroupByID: func(context.Context, pgtype.UUID) (sqlc.Group, error) {
					return sqlc.Group{ID: toPgUUID(collective), DataAccess: c.ReadSetting}, nil
				},
				getGroupMember: func(_ context.Context, arg sqlc.GetGroupMemberParams) (sqlc.GroupMember, error) {
					if c.Role == "" {
						return sqlc.GroupMember{}, pgx.ErrNoRows
					}
					return sqlc.GroupMember{GroupID: arg.GroupID, UserID: arg.UserID, Role: c.Role}, nil
				},
			}
			h := newTestHandler(q, nil)
			ctx := context.WithValue(context.Background(), UserContextKey, viewer)
			_, err := h.resolveCollectiveGroupedScope(ctx, GroupedScopeRequest{
				Variant: GroupedRouteCollective, ViewerID: viewer.ID.String(), Collective: collective.String(),
			})
			part := c.Message
			if c.Refusal != "" {
				// The test builds the page request with its own calls, so a
				// handler that passes another principal or collective gives
				// another text.
				page := collectiveaccess.ViewCollectivePage(collectivePrincipal(true, c.Role), collectiveOf(c.ReadSetting))
				if got := collectiveaccess.Allows(page).Refusal.String(); got != c.Refusal {
					t.Fatalf("the view_collective_page row refuses %q as %q with %q, the fixture wants %q", c.ReadSetting, c.Role, got, c.Refusal)
				}
				part = strings.TrimSuffix(collectiveaccess.RefusalMessage(page), ".")
			}
			var failure *GroupedScopeError
			if !errors.As(err, &failure) || failure.Status != c.Status || part == "" || !strings.Contains(failure.Message, part) {
				t.Fatalf("grouped scope under %q as %q answered %v, want status %d with %q", c.ReadSetting, c.Role, err, c.Status, part)
			}
		})
	}
}

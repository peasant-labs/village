package handler

import (
	"context"
	_ "embed"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

//go:embed testdata/retracted-audience.yaml
var retractedAudienceYAML []byte

type retractedAudienceCase struct {
	Name        string `yaml:"name"`
	ReadSetting string `yaml:"read_setting"`
	// Viewer is signed-out, no-row, or the viewer's stored role.
	Viewer string `yaml:"viewer"`
	Notice bool   `yaml:"notice"`
}

// sharedRetractionQuerier records one retraction of a shared transcript whose
// recorded audience is one collective.
type sharedRetractionQuerier struct {
	*mockQuerier
	audience pgtype.UUID
}

func (sharedRetractionQuerier) GetLatestRetractionVisibility(context.Context, pgtype.UUID) (string, error) {
	return dbVisibilityShared, nil
}

func (q sharedRetractionQuerier) ListRetractionAudiences(context.Context, pgtype.UUID) ([]pgtype.UUID, error) {
	return []pgtype.UUID{q.audience}, nil
}

func TestRetractedNoticeFollowsSeeRetractedNoticeOfTheAudience(t *testing.T) {
	cases, err := decodeFixtureRows[retractedAudienceCase](retractedAudienceYAML)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, c := range cases {
		names = append(names, c.Name)
	}
	want := []string{
		"retracted-through-a-members-only-collective-member-sees-the-notice",
		"retracted-through-a-members-only-collective-self-joiner-is-404",
		"retracted-through-a-public-collective-is-404-join-request",
		"retracted-through-a-public-collective-is-404-no-row",
		"retracted-through-a-public-collective-is-404-signed-out",
		"retracted-through-a-public-collective-member-sees-the-notice",
		"retracted-through-a-public-collective-self-joiner-is-404",
		"retracted-under-a-stray-read-value-member-sees-the-notice",
		"retracted-under-a-stray-read-value-owner-sees-the-notice",
	}
	slices.Sort(names)
	if !slices.Equal(names, want) {
		t.Fatalf("retracted-audience.yaml names %v, the manifest requires exactly %v", names, want)
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			group := toPgUUID(uuid.New())
			q := &mockQuerier{
				getGroupByID: func(context.Context, pgtype.UUID) (sqlc.Group, error) {
					return sqlc.Group{ID: group, DataAccess: tc.ReadSetting}, nil
				},
				getGroupMember: func(_ context.Context, arg sqlc.GetGroupMemberParams) (sqlc.GroupMember, error) {
					if tc.Viewer == "no-row" || tc.Viewer == "signed-out" {
						return sqlc.GroupMember{}, pgx.ErrNoRows
					}
					return sqlc.GroupMember{GroupID: arg.GroupID, UserID: arg.UserID, Role: tc.Viewer}, nil
				},
			}
			h := newTestHandler(sharedRetractionQuerier{mockQuerier: q, audience: group}, nil)
			var viewer *AuthUser
			if tc.Viewer != "signed-out" {
				viewer = &AuthUser{ID: uuid.New()}
			}
			notice, err := h.retractedTranscriptVisible(context.Background(), toPgUUID(uuid.New()), viewer)
			if err != nil {
				t.Fatal(err)
			}
			if notice != tc.Notice {
				t.Fatalf("viewer %s under %s: notice=%v, want %v", tc.Viewer, tc.ReadSetting, notice, tc.Notice)
			}
		})
	}
}

package handler

import (
	"context"
	_ "embed"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/peasant-labs/schema"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

// The batched collective read queries on the shared mock. The settings and
// role reads answer from the per-row stubs the older tests already set
// (GetGroupByID, GetGroupMember), so a test written against the per-row reads
// keeps its meaning. The share facts answer from listTranscriptShareReadFacts,
// or with no approved share when it is not set. The mock never reports the
// fact share_has_public_reading_consent unless a stub says so: that fact is
// SQL (migration 058), so its cases run against real PostgreSQL.
func (m *mockQuerier) ListTranscriptShareReadFacts(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.ListTranscriptShareReadFactsRow, error) {
	if m.listTranscriptShareReadFacts != nil {
		return m.listTranscriptShareReadFacts(ctx, transcriptID)
	}
	return []sqlc.ListTranscriptShareReadFactsRow{}, nil
}

func (m *mockQuerier) ListCollectiveReadSettings(ctx context.Context, groupIds []pgtype.UUID) ([]sqlc.ListCollectiveReadSettingsRow, error) {
	rows := []sqlc.ListCollectiveReadSettingsRow{}
	for _, id := range groupIds {
		group, err := m.GetGroupByID(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		rows = append(rows, sqlc.ListCollectiveReadSettingsRow{ID: id, DataAccess: group.DataAccess})
	}
	return rows, nil
}

func (m *mockQuerier) ListViewerCollectiveRoles(ctx context.Context, arg sqlc.ListViewerCollectiveRolesParams) ([]sqlc.ListViewerCollectiveRolesRow, error) {
	rows := []sqlc.ListViewerCollectiveRolesRow{}
	for _, id := range arg.GroupIds {
		member, err := m.GetGroupMember(ctx, sqlc.GetGroupMemberParams{GroupID: id, UserID: arg.ViewerID})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		rows = append(rows, sqlc.ListViewerCollectiveRolesRow{GroupID: id, Role: member.Role})
	}
	return rows, nil
}

// failingRolesQuerier fails every membership read and reports the consent fact
// of each share (share_has_public_reading_consent) as the case sets it, so a
// test can prove which reads depend on the membership read.
type failingRolesQuerier struct {
	*mockQuerier
	shareHasPublicReadingConsent bool
}

var errMembershipReadFailed = errors.New("membership read failed")

func (failingRolesQuerier) ListViewerCollectiveRoles(context.Context, sqlc.ListViewerCollectiveRolesParams) ([]sqlc.ListViewerCollectiveRolesRow, error) {
	return nil, errMembershipReadFailed
}

func (q failingRolesQuerier) ListTranscriptShareReadFacts(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.ListTranscriptShareReadFactsRow, error) {
	rows, err := q.mockQuerier.ListTranscriptShareReadFacts(ctx, transcriptID)
	for i := range rows {
		rows[i].ShareHasPublicReadingConsent = q.shareHasPublicReadingConsent
	}
	return rows, err
}

//go:embed testdata/transcript-read-membership-failure.yaml
var transcriptReadMembershipFailureYAML []byte

type transcriptReadMembershipFailureCase struct {
	Name                         string                             `yaml:"name"`
	ReadSetting                  schema.VillageCollectiveDataAccess `yaml:"read_setting"`
	ShareHasPublicReadingConsent bool                               `yaml:"share_has_public_reading_consent"`
	Allowed                      bool                               `yaml:"allowed"`
	MembershipFailureReturned    bool                               `yaml:"membership_failure_returned"`
}

// A share with share_has_public_reading_consent allows the one-transcript read
// without reading any membership: a failed membership read cannot refuse it.
// Any other share reaches the membership read, and its failure is returned.
func TestTranscriptReadThroughAConsentedShareNeedsNoMembershipRead(t *testing.T) {
	cases, err := decodeFixtureRows[transcriptReadMembershipFailureCase](transcriptReadMembershipFailureYAML)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, c := range cases {
		names = append(names, c.Name)
	}
	want := []string{
		"consented-public-share-allows-without-the-membership-read",
		"members-only-collective-returns-the-membership-failure",
		"public-share-without-consent-returns-the-membership-failure",
	}
	slices.Sort(names)
	if !slices.Equal(names, want) {
		t.Fatalf("transcript-read-membership-failure.yaml names %v, the manifest requires exactly %v", names, want)
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			group := toPgUUID(uuid.New())
			transcript := sqlc.Transcript{ID: toPgUUID(uuid.New()), OwnerID: toPgUUID(uuid.New()), Visibility: dbVisibilityShared}
			q := &mockQuerier{
				listTranscriptShareReadFacts: func(context.Context, pgtype.UUID) ([]sqlc.ListTranscriptShareReadFactsRow, error) {
					return []sqlc.ListTranscriptShareReadFactsRow{{GroupID: group, DataAccess: string(tc.ReadSetting)}}, nil
				},
				getGroupByID: func(context.Context, pgtype.UUID) (sqlc.Group, error) {
					return sqlc.Group{ID: group, DataAccess: string(tc.ReadSetting)}, nil
				},
			}
			h := newTestHandler(failingRolesQuerier{mockQuerier: q, shareHasPublicReadingConsent: tc.ShareHasPublicReadingConsent}, nil)
			allowed, err := h.transcriptViewAccess(context.Background(), &AuthUser{ID: uuid.New()}, transcript)
			if allowed != tc.Allowed || errors.Is(err, errMembershipReadFailed) != tc.MembershipFailureReturned {
				t.Fatalf("read under %s (share_has_public_reading_consent %v): allowed=%v err=%v; want allowed=%v, membership failure returned=%v", tc.ReadSetting, tc.ShareHasPublicReadingConsent, allowed, err, tc.Allowed, tc.MembershipFailureReturned)
			}
		})
	}
}

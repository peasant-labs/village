package handler

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/peasant-labs/village/backend/internal/collectiveaccess"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

// This file holds the database reads that feed the collective read policy
// (package collectiveaccess): the facts of each approved share, the stored read
// settings, and the viewer's own roles. The request builders in
// collective_access.go read nothing; the reads are here, so a caller can see
// which read each decision depends on.

// transcriptShareReadFacts reads, for each approved share of one transcript,
// the collective, its stored read setting and the consent fact of the share
// (share_has_public_reading_consent). It reads no membership.
func (h *Handler) transcriptShareReadFacts(ctx context.Context, transcriptID pgtype.UUID) ([]sqlc.ListTranscriptShareReadFactsRow, error) {
	facts, err := h.queries.ListTranscriptShareReadFacts(ctx, transcriptID)
	if err != nil {
		return nil, fmt.Errorf("handler.transcriptShareReadFacts: the approved shares of the transcript and their read facts could not be read, so nothing was allowed through a collective; retry the request: %w", err)
	}
	return facts, nil
}

// shareFactsOpenWithoutMembership reports whether the read_transcript row
// allows a reader with no role in its collective to read the transcript
// through one approved share: the
// read_transcript row, asked with no membership. signedIn changes only the
// refusal.
func shareFactsOpenWithoutMembership(signedIn bool, visibility string, facts []sqlc.ListTranscriptShareReadFactsRow) bool {
	for _, fact := range facts {
		req := collectiveaccess.ReadTranscript(collectivePrincipal(signedIn, ""), collectiveOf(fact.DataAccess), transcriptOf(visibility), shareOf(fact.ShareHasPublicReadingConsent))
		if collectiveaccess.Allows(req).Allowed {
			return true
		}
	}
	return false
}

// shareFactsOpenForRoles reports whether the read_transcript row allows a
// signed-in person with the given stored roles, keyed by collective, to read
// the transcript through one approved share: the read_transcript row. A
// collective with no role in the map is skipped: the caller asks the
// no-membership question first.
func shareFactsOpenForRoles(visibility string, facts []sqlc.ListTranscriptShareReadFactsRow, roles map[pgtype.UUID]string) bool {
	for _, fact := range facts {
		role, ok := roles[fact.GroupID]
		if !ok {
			continue
		}
		req := collectiveaccess.ReadTranscript(collectivePrincipal(true, role), collectiveOf(fact.DataAccess), transcriptOf(visibility), shareOf(fact.ShareHasPublicReadingConsent))
		if collectiveaccess.Allows(req).Allowed {
			return true
		}
	}
	return false
}

// shareFactGroups lists the collectives of the facts, in order.
func shareFactGroups(facts []sqlc.ListTranscriptShareReadFactsRow) []pgtype.UUID {
	groups := make([]pgtype.UUID, 0, len(facts))
	for _, fact := range facts {
		groups = append(groups, fact.GroupID)
	}
	return groups
}

// viewerCollectiveRoles reads the viewer's own stored role in each named
// collective that holds a row for them, in one query. It is read only after a
// question asked with no membership refused, so a failed membership read never
// refuses a read that an alternative with collective_is_public allows.
func (h *Handler) viewerCollectiveRoles(ctx context.Context, groups []pgtype.UUID, viewer pgtype.UUID) (map[pgtype.UUID]string, error) {
	roles := make(map[pgtype.UUID]string, len(groups))
	if len(groups) == 0 {
		return roles, nil
	}
	rows, err := h.queries.ListViewerCollectiveRoles(ctx, sqlc.ListViewerCollectiveRolesParams{GroupIds: groups, ViewerID: viewer})
	if err != nil {
		return nil, fmt.Errorf("handler.viewerCollectiveRoles: the viewer's roles in %d collectives could not be read, so nothing was allowed through a membership; retry the request: %w", len(groups), err)
	}
	for _, row := range rows {
		roles[row.GroupID] = row.Role
	}
	return roles, nil
}

// collectiveReadSettings reads the stored read setting of each named
// collective in one query. A collective deleted since its id was read is
// absent from the map and allows nothing.
func (h *Handler) collectiveReadSettings(ctx context.Context, groups []pgtype.UUID) (map[pgtype.UUID]string, error) {
	settings := make(map[pgtype.UUID]string, len(groups))
	if len(groups) == 0 {
		return settings, nil
	}
	rows, err := h.queries.ListCollectiveReadSettings(ctx, groups)
	if err != nil {
		return nil, fmt.Errorf("handler.collectiveReadSettings: the read settings of %d collectives could not be read, so nothing was allowed; retry the request: %w", len(groups), err)
	}
	for _, row := range rows {
		settings[row.ID] = row.DataAccess
	}
	return settings, nil
}

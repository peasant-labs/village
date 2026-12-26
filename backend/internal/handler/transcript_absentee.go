package handler

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/peasant-labs/village/backend/internal/collectiveaccess"
	"github.com/peasant-labs/village/backend/internal/contentstate"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

const retractedTranscriptCopy = "This transcript was retracted by its publisher. Its content has been deleted and cannot be shown."
const unavailableTranscriptCopy = "This transcript's stored content has been lost and cannot be loaded. Village operators recorded the loss; there is no copy to restore."

func refuseUnavailableTranscript(w http.ResponseWriter, row sqlc.Transcript) bool {
	if row.ContentState != contentstate.Unavailable.String() {
		return false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeError(w, http.StatusGone, unavailableTranscriptCopy)
	return true
}

func writeRetractedTranscript(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "private, no-store")
	writeError(w, http.StatusGone, retractedTranscriptCopy)
}

// retractedTranscriptVisible uses only the recorded audience, not the actor
// retained in the legal audit. An owner receives no special access. A shared
// transcript shows the notice only to a person whom the see_retracted_notice
// row (collectiveaccess.SeeRetractedNotice) of one of its audience collectives
// allows, asked with the collective's stored read setting. The public read
// setting of a collective shows it to nobody: every other reader, signed in or
// not, gets the answer of a missing id.
func (h *Handler) retractedTranscriptVisible(ctx context.Context, id pgtype.UUID, user *AuthUser) (bool, error) {
	visibility, err := h.queries.GetLatestRetractionVisibility(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	switch visibility {
	case dbVisibilityPublic:
		return true, nil
	case dbVisibilityShared:
		if user == nil {
			return false, nil
		}
		groups, err := h.queries.ListRetractionAudiences(ctx, id)
		if err != nil {
			return false, err
		}
		return h.memberOfRetractionAudience(ctx, user, groups)
	default:
		return false, nil
	}
}

// memberOfRetractionAudience reports whether the see_retracted_notice row of
// one of the audience collectives allows the signed-in viewer. It reads the
// viewer's roles first, so a viewer with no row costs no settings read.
func (h *Handler) memberOfRetractionAudience(ctx context.Context, user *AuthUser, groups []pgtype.UUID) (bool, error) {
	roles, err := h.viewerCollectiveRoles(ctx, groups, user.PgID())
	if err != nil || len(roles) == 0 {
		return false, err
	}
	settings, err := h.collectiveReadSettings(ctx, groups)
	if err != nil {
		return false, err
	}
	for group, role := range roles {
		read, ok := settings[group]
		if !ok {
			continue // deleted between the two reads: allows nothing
		}
		if collectiveaccess.Allows(collectiveaccess.SeeRetractedNotice(collectivePrincipal(true, role), collectiveOf(read))).Allowed {
			return true, nil
		}
	}
	return false, nil
}

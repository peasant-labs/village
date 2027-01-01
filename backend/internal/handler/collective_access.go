package handler

import (
	"github.com/peasant-labs/schema"

	"github.com/peasant-labs/village/backend/internal/collectiveaccess"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

// The builders of the attributes that the collective policy (package
// collectiveaccess) reads. They take stored values alone, type them here once,
// and read no database; the policy says what a value outside its set means.
// Each caller passes them to the constructor of its one action.

// collectivePrincipal builds the principal from whether the viewer is signed in
// and the viewer's stored role in the collective ("" when the viewer has no
// row; FromRole maps it to no standing). FromRole gives the standing, the
// authority and the grant of the principal. A role given for a signed-out
// viewer is ignored: without a session there is no member.
// The grant (principal.Grant) is TEMPORARY: replaced by village#516. Delete with it.
func collectivePrincipal(signedIn bool, role string) collectiveaccess.Principal {
	principal := collectiveaccess.Principal{SignedIn: signedIn}
	if signedIn {
		principal.Standing, principal.Authority, principal.Grant = collectiveaccess.FromRole(schema.VillageCollectiveRole(role))
	}
	return principal
}

// collectivePrincipalOf builds the principal from the rows a handler already read.
// user is nil when the viewer is signed out; member is nil when the viewer has
// no membership row.
func collectivePrincipalOf(user *AuthUser, member *sqlc.GroupMember) collectiveaccess.Principal {
	role := ""
	if member != nil {
		role = member.Role
	}
	return collectivePrincipal(user != nil, role)
}

// collectiveOf builds the collective from its stored read setting
// (groups.data_access).
func collectiveOf(readSetting string) collectiveaccess.Collective {
	return collectiveaccess.Collective{Read: schema.VillageCollectiveDataAccess(readSetting)}
}

// transcriptOf builds the transcript from its stored visibility.
func transcriptOf(visibility string) collectiveaccess.Transcript {
	return collectiveaccess.Transcript{Visibility: collectiveaccess.VisibilityFromStored(schema.VillageTranscriptVisibility(visibility))}
}

// shareOf builds the share from the answer of share_opens_to_every_reader
// (migration 058) for the pair.
func shareOf(hasPublicReadingConsent bool) collectiveaccess.Share {
	return collectiveaccess.Share{HasPublicReadingConsent: hasPublicReadingConsent}
}

// collectivePageDecision is the view_collective_page decision for one viewer:
// can_read is its answer, and OnlyThroughCollectiveIsPublic says that the page
// lists and counts only the transcripts that read_transcript allows a principal
// with no role to read. It reads no database.
func collectivePageDecision(signedIn bool, group sqlc.Group, role string) collectiveaccess.Decision {
	return collectiveaccess.Allows(collectivePageRequest(signedIn, group, role))
}

// collectivePageRequest is the view_collective_page request for one viewer.
func collectivePageRequest(signedIn bool, group sqlc.Group, role string) collectiveaccess.Request {
	return collectiveaccess.ViewCollectivePage(collectivePrincipal(signedIn, role), collectiveOf(group.DataAccess))
}

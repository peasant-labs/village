package handler

import (
	"github.com/peasant-labs/schema"

	"github.com/peasant-labs/village/backend/internal/collectiveaccess"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

// collectiveReadRequest builds the policy question for one viewer and one
// collective from the rows a handler already read. user is nil when the
// viewer is signed out; member is nil when the viewer has no membership row.
// A row given for a signed-out viewer is ignored: without a session there is
// no member.
//
// It only extracts the stored values and calls collectiveReadRequestForRole.
func collectiveReadRequest(user *AuthUser, group sqlc.Group, member *sqlc.GroupMember, action collectiveaccess.Action) collectiveaccess.Request {
	role := ""
	if member != nil {
		role = member.Role
	}
	return collectiveReadRequestForRole(user != nil, group.DataAccess, role, action)
}

// collectiveReadRequestForRole builds the policy question; every other builder
// calls it. It takes stored values alone: whether the viewer is signed in, the
// collective's stored read setting, and the viewer's stored role in it (""
// when the viewer has no row; FromRole maps it to no standing). The stored
// values are typed here, once, and the policy decides what a value outside its
// set means. A role given for a signed-out viewer is ignored: without a
// session there is no member. It reads no database.
func collectiveReadRequestForRole(signedIn bool, readSetting, role string, action collectiveaccess.Action) collectiveaccess.Request {
	subject := collectiveaccess.Subject{SignedIn: signedIn}
	if signedIn {
		subject.Standing, subject.Authority = collectiveaccess.FromRole(schema.VillageCollectiveRole(role))
	}
	return collectiveaccess.Request{
		Subject:  subject,
		Action:   action,
		Resource: collectiveaccess.Collective{Read: schema.VillageCollectiveDataAccess(readSetting)},
	}
}

// collectiveShareReadRequest builds the ActionReadShare question for one
// transcript through one approved share. It takes the same stored values as
// collectiveReadRequestForRole, plus the transcript's stored visibility and
// opensToEveryReader, the answer of share_opens_to_every_reader for the pair.
// A caller that asks with no membership passes signedIn false or role "". It
// reads no database.
func collectiveShareReadRequest(signedIn bool, readSetting, role, visibility string, opensToEveryReader bool) collectiveaccess.Request {
	req := collectiveReadRequestForRole(signedIn, readSetting, role, collectiveaccess.ActionReadShare)
	req.Share = collectiveaccess.Share{
		Visibility:         collectiveaccess.VisibilityFromStored(schema.VillageTranscriptVisibility(visibility)),
		OpensToEveryReader: opensToEveryReader,
	}
	return req
}

// collectivePageDecision is the ActionRead decision of the collective page for
// one viewer: can_read is its answer, and OnlyThroughPublicSetting says that
// the page lists and counts only the rows the share rule opens to a reader
// with no role. It reads no database.
func collectivePageDecision(signedIn bool, group sqlc.Group, role string) collectiveaccess.Decision {
	return collectiveaccess.Allows(collectiveReadRequestForRole(signedIn, group.DataAccess, role, collectiveaccess.ActionRead))
}

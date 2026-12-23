package handler

import "github.com/peasant-labs/schema"

// A list shows a transcript only to someone the transcript page opens for.
// transcriptViewAccess answers that for one transcript; the lists need the same
// answer inside a statement, before counting and paging. The SQL for the part
// that depends on a collective has one canonical text, built here. The flat
// list builds its statement from it; the sqlc statements carry the same text,
// because sqlc cannot include a fragment, and shared_read_rule_test.go fails
// when one of them stops doing so. The integration test of the same name
// compares every list with the page.

// readsApprovedShares reports whether a role in a collective reads everything
// that collective approved, given its own data_access. Owners and members always
// do; a contributor does only where data_access is contributors. A request to
// join that was not accepted yet holds no role that reads.
//
// In a public collective a contributor reads what every reader may: the
// submissions share_opens_to_every_reader opens, and their own.
func readsApprovedShares(role, dataAccess string) bool {
	switch schema.VillageGroupRole(role) {
	case schema.VillageGroupRoleOwner, schema.VillageGroupRoleMember:
		return true
	case schema.VillageGroupRoleContributor:
		return dataAccess == string(schema.VillageCollectiveDataAccessContributors)
	default:
		return false
	}
}

// approvedReaderSQL is true when the membership aliased member reads the
// approved share aliased share of the collective aliased group: through
// readsApprovedShares, or as a contributor of a public collective whose share
// opens to every reader. An access value it does not name reads as members_only.
func approvedReaderSQL(member, group, share string) string {
	return "(" + member + ".role IN ('owner', 'member') OR (" + member + ".role = 'contributor' AND (" +
		group + ".data_access = 'contributors' OR (" + group + ".data_access = 'public' AND share_opens_to_every_reader(" +
		share + ".transcript_id, " + share + ".group_id)))))"
}

// sharedReadSQL is true when viewer reads the transcript aliased alias through a
// collective they belong to: it is shared, and either a collective that lets
// them read approved it, or it waits for a decision in a collective they own.
//
// A transcript every reader may open because its collective is public is not
// part of this: these lists show it to that collective's members and
// contributors only, and the collective's own page lists it for everyone else.
func sharedReadSQL(alias, viewer string) string {
	return "(" + alias + ".visibility = 'shared' AND EXISTS (" +
		"SELECT 1 FROM transcript_shares ts JOIN groups g ON g.id = ts.group_id JOIN group_members gm ON gm.group_id = ts.group_id" +
		" WHERE ts.transcript_id = " + alias + ".id AND gm.user_id = " + viewer +
		" AND ((ts.status = 'approved' AND " + approvedReaderSQL("gm", "g", "ts") + ")" +
		" OR (ts.status = 'pending' AND gm.role = 'owner'))))"
}

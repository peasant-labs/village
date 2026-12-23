package handler

// A list shows a transcript only to someone the transcript page opens for.
// transcriptViewAccess answers that for one transcript; the lists need the same
// answer inside a statement, before counting and paging. The SQL for the part
// that depends on a collective has one canonical text, built here. The flat
// list builds its statement from it; the sqlc statements carry the same text,
// because sqlc cannot include a fragment, and shared_read_rule_test.go fails
// when one of them stops doing so. The integration test of the same name
// compares every list with the page.

// acceptedReaderRoleSQL is true when the membership aliased member may read what
// its collective approved: canReadData(role, "contributors") in SQL. A request
// to join that was not accepted yet reads nothing.
func acceptedReaderRoleSQL(member string) string {
	return member + ".role IN ('owner', 'member', 'contributor')"
}

// sharedReadSQL is true when viewer reads the transcript aliased alias through a
// collective they belong to: it is shared, and either one of their collectives
// approved it, or it waits for a decision in a collective they own.
//
// A transcript every reader may open because its collective is public is not
// part of this: these lists show it to that collective's members only, and the
// collective's own page lists it for everyone else.
func sharedReadSQL(alias, viewer string) string {
	return "(" + alias + ".visibility = 'shared' AND EXISTS (" +
		"SELECT 1 FROM transcript_shares ts JOIN group_members gm ON gm.group_id = ts.group_id" +
		" WHERE ts.transcript_id = " + alias + ".id AND gm.user_id = " + viewer +
		" AND ((ts.status = 'approved' AND " + acceptedReaderRoleSQL("gm") + ")" +
		" OR (ts.status = 'pending' AND gm.role = 'owner'))))"
}

package collectiveaccess

import (
	"testing"

	"github.com/peasant-labs/schema"
)

func subjectOf(c matrixCell) Subject {
	s := Subject{SignedIn: c.SignedIn}
	if c.SignedIn && c.Role != nil {
		s.Standing, s.Authority = FromRole(schema.VillageCollectiveRole(*c.Role))
	}
	return s
}

func checkAnswer(t *testing.T, cell string, action Action, got Decision, want matrixAnswer) {
	t.Helper()
	if got.Allowed != want.Allowed || got.Reason.String() != want.Reason {
		t.Errorf("cell %q, %s: Allows = {allowed %v, reason %q}, fixture wants {allowed %v, reason %q}",
			cell, action, got.Allowed, got.Reason, want.Allowed, want.Reason)
	}
}

// TestReadMatrixGoAgreesWithFixture runs Allows over every cell of the shared
// read matrix, for the web read and for the member grant alone.
func TestReadMatrixGoAgreesWithFixture(t *testing.T) {
	for _, c := range loadReadMatrix(t).Cells {
		t.Run(c.Name, func(t *testing.T) {
			res := Collective{Read: schema.VillageCollectiveDataAccess(c.ReadSetting)}
			s := subjectOf(c)
			checkAnswer(t, c.Name, ActionRead, Allows(Request{Subject: s, Action: ActionRead, Resource: res}), c.Read)
			checkAnswer(t, c.Name, ActionMemberRead, Allows(Request{Subject: s, Action: ActionMemberRead, Resource: res}), c.MemberRead)
		})
	}
}

// outOfSetAction is the first Action value after the modelled set.
func outOfSetAction() Action { return AllActions[len(AllActions)-1] + 1 }

// TestEveryDecisionHasAReason checks that no decision of the matrix, for any
// modelled action, the zero action or one past the set, has an empty reason.
func TestEveryDecisionHasAReason(t *testing.T) {
	actions := append([]Action{actionUnset, outOfSetAction()}, AllActions...)
	m := loadReadMatrix(t)
	for _, c := range m.Cells {
		res := Collective{Read: schema.VillageCollectiveDataAccess(c.ReadSetting)}
		for _, a := range actions {
			if d := Allows(Request{Subject: subjectOf(c), Action: a, Resource: res}); d.Reason.String() == "" {
				t.Errorf("cell %q, action %d: decision %+v has an empty reason", c.Name, a, d)
			}
		}
	}
	for _, c := range goShareCells(m) {
		req := shareRequestOf(c)
		for _, a := range actions {
			req.Action = a
			if d := Allows(req); d.Reason.String() == "" {
				t.Errorf("share cell %q, action %d: decision %+v has an empty reason", c.Name, a, d)
			}
		}
	}
}

// goShareCells is every share cell that Go reads: a null fact exists only in
// SQL.
func goShareCells(m readMatrix) []shareCell {
	var out []shareCell
	for _, c := range m.ShareCells {
		if c.Fact != shareFactNull {
			out = append(out, c)
		}
	}
	return out
}

// shareRequestOf builds the ActionReadShare question of one share cell.
func shareRequestOf(c shareCell) Request {
	s := Subject{SignedIn: c.SignedIn}
	if c.SignedIn && c.Role != nil {
		s.Standing, s.Authority = FromRole(schema.VillageCollectiveRole(*c.Role))
	}
	return Request{
		Subject:  s,
		Action:   ActionReadShare,
		Resource: Collective{Read: schema.VillageCollectiveDataAccess(c.ReadSetting)},
		Share: Share{
			Visibility:         VisibilityFromStored(schema.VillageTranscriptVisibility(c.Visibility)),
			OpensToEveryReader: c.Fact == shareFactOpens,
		},
	}
}

// TestShareMatrixGoAgreesWithFixture runs Allows with ActionReadShare over
// every share cell that Go reads.
func TestShareMatrixGoAgreesWithFixture(t *testing.T) {
	for _, c := range goShareCells(loadReadMatrix(t)) {
		t.Run(c.Name, func(t *testing.T) {
			checkAnswer(t, c.Name, ActionReadShare, Allows(shareRequestOf(c)), c.ShareRead)
		})
	}
}

// TestOnlyThroughPublicSettingIsExact asks the flag of the page decision for
// every ActionRead cell: it is true only when the decision allows with the
// reason public_setting.
func TestOnlyThroughPublicSettingIsExact(t *testing.T) {
	for _, c := range loadReadMatrix(t).Cells {
		d := Allows(Request{Subject: subjectOf(c), Action: ActionRead, Resource: Collective{Read: schema.VillageCollectiveDataAccess(c.ReadSetting)}})
		want := c.Read.Allowed && c.Read.Reason == ReasonPublicSetting.String()
		if got := d.OnlyThroughPublicSetting(); got != want {
			t.Errorf("cell %q: OnlyThroughPublicSetting = %v for decision %+v, want %v", c.Name, got, d, want)
		}
	}
}

// TestVisibilityFromStoredCoversEveryStoredVisibility maps each value of the
// contract set to its own Visibility, and a value outside the set to the zero
// value, which refuses.
func TestVisibilityFromStoredCoversEveryStoredVisibility(t *testing.T) {
	want := map[schema.VillageTranscriptVisibility]Visibility{
		schema.VillageTranscriptVisibilityPrivate: VisibilityPrivate,
		schema.VillageTranscriptVisibilityShared:  VisibilityShared,
		schema.VillageTranscriptVisibilityPublic:  VisibilityPublic,
	}
	for _, v := range schema.AllVillageTranscriptVisibilities {
		w, ok := want[v]
		if !ok {
			t.Fatalf("the contract visibility set has %q, which VisibilityFromStored does not map on purpose; decide what a share does with it and add it here", v)
		}
		if got := VisibilityFromStored(v); got != w {
			t.Errorf("VisibilityFromStored(%q) = %d, want %d", v, got, w)
		}
	}
	for _, stray := range []schema.VillageTranscriptVisibility{"", "Shared", "unlisted", " public "} {
		if got := VisibilityFromStored(stray); got != visibilityUnset {
			t.Errorf("VisibilityFromStored(%q) = %d, want the zero value", stray, got)
		}
	}
}

func TestActionOutsideTheSetIsNotModelled(t *testing.T) {
	owner := Subject{SignedIn: true, Standing: StandingMember, Authority: AuthorityOwner}
	pub := Collective{Read: schema.VillageCollectiveDataAccessPublic}
	for _, a := range []Action{actionUnset, outOfSetAction()} {
		if d := Allows(Request{Subject: owner, Action: a, Resource: pub}); d != (Decision{Reason: ReasonNotModelled}) {
			t.Errorf("action %d: Allows = %+v, want a refusal with not_modelled", a, d)
		}
	}
}

// TestOwnerAuthorityWithoutMemberStandingIsNotAnOwnerGrant covers a pair that
// FromRole never builds: owner authority with no member standing. Authority
// alone must grant nothing; only the public setting can admit it.
func TestOwnerAuthorityWithoutMemberStandingIsNotAnOwnerGrant(t *testing.T) {
	for _, standing := range []Standing{StandingNone, StandingJoinRequest} {
		s := Subject{SignedIn: true, Standing: standing, Authority: AuthorityOwner}
		for _, read := range []schema.VillageCollectiveDataAccess{schema.VillageCollectiveDataAccessMembersOnly, "owners_only"} {
			for _, a := range AllActions {
				d := Allows(Request{Subject: s, Action: a, Resource: Collective{Read: read}})
				if d.Allowed || d.Reason == ReasonOwnerAuthority {
					t.Errorf("standing %d with owner authority, %s on %q: Allows = %+v, want a refusal", standing, a, read, d)
				}
			}
		}
		d := Allows(Request{Subject: s, Action: ActionRead, Resource: Collective{Read: schema.VillageCollectiveDataAccessPublic}})
		if d != (Decision{Allowed: true, Reason: ReasonPublicSetting}) {
			t.Errorf("standing %d with owner authority, read on public: Allows = %+v, want the public grant", standing, d)
		}
	}
}

func TestZeroDecisionRefuses(t *testing.T) {
	if (Decision{}).Allowed {
		t.Fatal("the zero Decision allows; it must refuse")
	}
}

// TestAllReasonsIsComplete walks the Reason values upward from the first one
// after the zero value until String gives "". Every named value must be in
// AllReasons, so a new Reason left out of the list fails here.
func TestAllReasonsIsComplete(t *testing.T) {
	listed := map[Reason]bool{}
	for _, r := range AllReasons {
		listed[r] = true
	}
	seenNames := map[string]bool{}
	named := 0
	for r := reasonUnset + 1; r.String() != ""; r++ {
		named++
		if !listed[r] {
			t.Errorf("reason %q (value %d) has a name but is not in AllReasons; add it", r, r)
		}
		if seenNames[r.String()] {
			t.Errorf("reason name %q repeats", r)
		}
		seenNames[r.String()] = true
	}
	if named != len(AllReasons) {
		t.Errorf("AllReasons has %d entries, but %d consecutive named reasons exist; a listed reason has no name or the list repeats one", len(AllReasons), named)
	}
	if reasonUnset.String() != "" {
		t.Error("the zero Reason has a name; it must stay empty so an unset reason is visible")
	}
}

// TestAllActionsIsComplete does the same for Action.
func TestAllActionsIsComplete(t *testing.T) {
	listed := map[Action]bool{}
	for _, a := range AllActions {
		listed[a] = true
	}
	named := 0
	for a := actionUnset + 1; a.String() != ""; a++ {
		named++
		if !listed[a] {
			t.Errorf("action %q (value %d) has a name but is not in AllActions; add it", a, a)
		}
		if d := Allows(Request{Action: a}); d.Reason == ReasonNotModelled {
			t.Errorf("action %q is named but Allows does not model it", a)
		}
	}
	if named != len(AllActions) {
		t.Errorf("AllActions has %d entries, but %d consecutive named actions exist", len(AllActions), named)
	}
	if actionUnset.String() != "" {
		t.Error("the zero Action has a name; it must stay empty")
	}
}

func TestFromRoleCoversEveryStoredRole(t *testing.T) {
	want := map[schema.VillageCollectiveRole]struct {
		s Standing
		a Authority
	}{
		schema.VillageCollectiveRoleOwner:       {StandingMember, AuthorityOwner},
		schema.VillageCollectiveRoleMember:      {StandingMember, AuthorityNone},
		schema.VillageCollectiveRoleContributor: {StandingMember, AuthorityNone},
		schema.VillageCollectiveRolePending:     {StandingJoinRequest, AuthorityNone},
	}
	for _, role := range schema.AllVillageCollectiveRoles {
		w, ok := want[role]
		if !ok {
			t.Fatalf("the contract role set has %q, which FromRole does not map on purpose; decide its standing and add it here", role)
		}
		if s, a := FromRole(role); s != w.s || a != w.a {
			t.Errorf("FromRole(%q) = (%d, %d), want (%d, %d)", role, s, a, w.s, w.a)
		}
	}
}

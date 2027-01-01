package collectiveaccess

import (
	_ "embed"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/peasant-labs/schema"
	"gopkg.in/yaml.v3"
)

func principalOf(signedIn bool, role *string) Principal {
	s := Principal{SignedIn: signedIn}
	if signedIn && role != nil {
		s.Standing, s.Authority, s.Grant = FromRole(schema.VillageCollectiveRole(*role))
	}
	return s
}

func collectiveOf(readSetting string) Collective {
	return Collective{Read: schema.VillageCollectiveDataAccess(readSetting)}
}

func transcriptOf(visibility string) Transcript {
	return Transcript{Visibility: VisibilityFromStored(schema.VillageTranscriptVisibility(visibility))}
}

func checkAnswer(t *testing.T, cell string, action Action, got Decision, want matrixAnswer) {
	t.Helper()
	if w := want.decision(); got != w {
		t.Errorf("cell %q, %s: Allows = {allowed %v, through [%s], refusal %q}, fixture wants {allowed %v, through [%s], refusal %q}",
			cell, action, got.Allowed, got.Through.join(", "), got.Refusal, w.Allowed, w.Through.join(", "), w.Refusal)
	}
}

// TestReadMatrixGoAgreesWithFixture runs Allows over every cell, for the
// four actions that read no transcript.
func TestReadMatrixGoAgreesWithFixture(t *testing.T) {
	for _, c := range loadReadMatrix(t).Cells {
		t.Run(c.Name, func(t *testing.T) {
			s, col := principalOf(c.SignedIn, c.Role), collectiveOf(c.ReadSetting)
			checkAnswer(t, c.Name, ActionViewCollectivePage, Allows(ViewCollectivePage(s, col)), c.ViewCollectivePage)
			checkAnswer(t, c.Name, ActionReadRepositories, Allows(ReadRepositories(s, col)), c.ReadRepositories)
			checkAnswer(t, c.Name, ActionSeeRetractedNotice, Allows(SeeRetractedNotice(s, col)), c.SeeRetractedNotice)
			checkAnswer(t, c.Name, ActionReadSharingLog, Allows(ReadSharingLog(s, col)), c.ReadSharingLog)
		})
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

// shareRequestOf builds the read_transcript question of one share cell.
func shareRequestOf(c shareCell) Request {
	return ReadTranscript(principalOf(c.SignedIn, c.Role), collectiveOf(c.ReadSetting), transcriptOf(c.Visibility),
		Share{HasPublicReadingConsent: c.Fact == shareFactOpens})
}

// TestShareMatrixGoAgreesWithFixture runs Allows with read_transcript over
// every share cell that Go reads.
func TestShareMatrixGoAgreesWithFixture(t *testing.T) {
	for _, c := range goShareCells(loadReadMatrix(t)) {
		t.Run(c.Name, func(t *testing.T) {
			checkAnswer(t, c.Name, ActionReadTranscript, Allows(shareRequestOf(c)), c.ReadTranscript)
		})
	}
}

// goTranscriptCells is every transcript cell that Go reads: a null fact
// exists only in SQL.
func goTranscriptCells(m readMatrix) []transcriptCell {
	var out []transcriptCell
	for _, c := range m.TranscriptCells {
		if c.Fact != shareFactNull {
			out = append(out, c)
		}
	}
	return out
}

// transcriptRequestsOf builds the pull_transcript and list_transcript_globally
// questions of one transcript cell.
func transcriptRequestsOf(c transcriptCell) (pull, list Request) {
	s, col, tr := principalOf(c.SignedIn, c.Role), collectiveOf(c.ReadSetting), transcriptOf(c.Visibility)
	sh := Share{HasPublicReadingConsent: c.Fact == shareFactOpens}
	return PullTranscript(s, col, tr, sh), ListTranscriptGlobally(s, col, tr, sh)
}

// TestTranscriptMatrixGoAgreesWithFixture runs Allows with pull_transcript
// and list_transcript_globally over every transcript cell that Go reads.
func TestTranscriptMatrixGoAgreesWithFixture(t *testing.T) {
	for _, c := range goTranscriptCells(loadReadMatrix(t)) {
		t.Run(c.Name, func(t *testing.T) {
			pull, list := transcriptRequestsOf(c)
			checkAnswer(t, c.Name, ActionPullTranscript, Allows(pull), c.PullTranscript)
			checkAnswer(t, c.Name, ActionListTranscriptGlobally, Allows(list), c.ListTranscriptGlobally)
		})
	}
}

// allMatrixRequests is every request that the matrix builds, for each action.
func allMatrixRequests(m readMatrix) []Request {
	var out []Request
	for _, c := range m.Cells {
		s, col := principalOf(c.SignedIn, c.Role), collectiveOf(c.ReadSetting)
		out = append(out, ViewCollectivePage(s, col), ReadRepositories(s, col), SeeRetractedNotice(s, col), ReadSharingLog(s, col))
	}
	for _, c := range goShareCells(m) {
		out = append(out, shareRequestOf(c))
	}
	for _, c := range goTranscriptCells(m) {
		pull, list := transcriptRequestsOf(c)
		out = append(out, pull, list)
	}
	return out
}

// TestEveryDecisionHasAnAnswer checks that each decision of the matrix
// either allows through a non-empty alternative or refuses with a refusal
// other than not_modelled.
func TestEveryDecisionHasAnAnswer(t *testing.T) {
	for _, req := range allMatrixRequests(loadReadMatrix(t)) {
		d := Allows(req)
		switch {
		case d.Allowed && (d.Through == 0 || d.Refusal != refusalUnset):
			t.Errorf("%s: decision %+v allows with no alternative, or carries a refusal", req.action, d)
		case !d.Allowed && (d.Refusal == refusalUnset || d.Refusal == RefusalNotModelled || d.Through != 0):
			t.Errorf("%s: decision %+v refuses with no refusal of its row", req.action, d)
		}
	}
}

// TestOnlyThroughCollectiveIsPublicIsExact asks the flag of the page decision for
// every cell: it is true only when the page is allowed through the
// alternative collective_is_public alone. On every other action it is false,
// for every request of the matrix (the read_transcript alternatives that hold
// collective_is_public included).
func TestOnlyThroughCollectiveIsPublicIsExact(t *testing.T) {
	for _, c := range loadReadMatrix(t).Cells {
		d := Allows(ViewCollectivePage(principalOf(c.SignedIn, c.Role), collectiveOf(c.ReadSetting)))
		want := c.ViewCollectivePage.Allowed && slices.Equal([]Fact(c.ViewCollectivePage.Through), []Fact{FactCollectiveIsPublic})
		if got := d.OnlyThroughCollectiveIsPublic(); got != want {
			t.Errorf("cell %q: OnlyThroughCollectiveIsPublic = %v for decision %+v, want %v", c.Name, got, d, want)
		}
	}
	throughPublic := 0
	for _, req := range allMatrixRequests(loadReadMatrix(t)) {
		if req.action == ActionViewCollectivePage {
			continue
		}
		d := Allows(req)
		if d.Allowed && d.Through.Has(FactCollectiveIsPublic) {
			throughPublic++
		}
		if d.OnlyThroughCollectiveIsPublic() {
			t.Errorf("%s: OnlyThroughCollectiveIsPublic is true for decision %+v; it is true only on view_collective_page", req.action, d)
		}
	}
	if throughPublic == 0 {
		t.Fatal("no request of another action is allowed through an alternative with collective_is_public; the false answer above was not asked where it matters")
	}
}

// TestZeroRequestIsNotModelled: the zero Request and a request with an action
// outside the set are refused with not_modelled.
func TestZeroRequestIsNotModelled(t *testing.T) {
	if d := Allows(Request{}); d != (Decision{Refusal: RefusalNotModelled}) {
		t.Errorf("Allows(Request{}) = %+v, want a refusal with not_modelled", d)
	}
	owner := Principal{SignedIn: true, Standing: StandingMember, Authority: AuthorityOwner}
	req := ViewCollectivePage(owner, Collective{Read: schema.VillageCollectiveDataAccessPublic})
	req.action = AllActions[len(AllActions)-1] + 1
	if d := Allows(req); d != (Decision{Refusal: RefusalNotModelled}) {
		t.Errorf("an action outside the set: Allows = %+v, want a refusal with not_modelled", d)
	}
	if _, ok := rowOf(req.action); ok {
		t.Error("rowOf found a row for an action outside the set")
	}
}

// TestOwnerAuthorityWithoutMemberStandingIsNotAnOwner covers a pair that
// FromRole never builds: owner authority with no member standing. Authority
// alone holds no fact; only collective_is_public can admit it.
func TestOwnerAuthorityWithoutMemberStandingIsNotAnOwner(t *testing.T) {
	for _, standing := range []Standing{StandingNone, StandingJoinRequest} {
		s := Principal{SignedIn: true, Standing: standing, Authority: AuthorityOwner}
		shared := Transcript{Visibility: VisibilityShared}
		for _, read := range []schema.VillageCollectiveDataAccess{schema.VillageCollectiveDataAccessMembersOnly, "owners_only"} {
			c := Collective{Read: read}
			for _, req := range []Request{
				ViewCollectivePage(s, c), ReadTranscript(s, c, shared, Share{}), PullTranscript(s, c, shared, Share{}),
				ListTranscriptGlobally(s, c, shared, Share{}), ReadRepositories(s, c), SeeRetractedNotice(s, c),
				ReadSharingLog(s, c),
			} {
				if d := Allows(req); d.Allowed || d.Through.Has(FactPrincipalOwnsCollective) {
					t.Errorf("standing %d with owner authority, %s on %q: Allows = %+v, want a refusal", standing, req.action, read, d)
				}
			}
		}
		d := Allows(ViewCollectivePage(s, Collective{Read: schema.VillageCollectiveDataAccessPublic}))
		if d != (Decision{Allowed: true, Through: Facts(FactCollectiveIsPublic)}) {
			t.Errorf("standing %d with owner authority, page of a public collective: Allows = %+v, want allowed through collective_is_public", standing, d)
		}
	}
}

func TestZeroDecisionRefuses(t *testing.T) {
	if (Decision{}).Allowed {
		t.Fatal("the zero Decision allows; it must refuse")
	}
}

// completeSet walks the values of a closed set upward from the first one
// after the zero value until name gives "", and requires every named value to
// be listed exactly once, with no repeated name.
func completeSet[T ~uint8](t *testing.T, kind string, zero T, all []T, name func(T) string) {
	t.Helper()
	listed := map[T]bool{}
	for _, v := range all {
		if listed[v] {
			t.Errorf("%s value %q is listed twice", kind, name(v))
		}
		listed[v] = true
	}
	names := map[string]bool{}
	named := 0
	for v := zero + 1; name(v) != ""; v++ {
		named++
		if !listed[v] {
			t.Errorf("%s %q (value %d) has a name but is not in its All list; add it", kind, name(v), v)
		}
		if names[name(v)] {
			t.Errorf("%s name %q repeats", kind, name(v))
		}
		names[name(v)] = true
	}
	if named != len(all) {
		t.Errorf("the All list of %s has %d entries, but %d consecutive named values exist", kind, len(all), named)
	}
	if name(zero) != "" {
		t.Errorf("the zero %s has a name; it must stay empty so an unset value is visible", kind)
	}
}

func TestAllActionsIsComplete(t *testing.T) {
	completeSet(t, "action", actionUnset, AllActions, Action.String)
}

func TestAllFactsIsComplete(t *testing.T) {
	completeSet(t, "fact", factUnset, AllFacts, Fact.String)
	if !slices.IsSorted(AllFacts) {
		t.Error("AllFacts is not in the order of the Fact values; Decision.Through and FactSet.List follow AllFacts, so keep the two orders equal")
	}
}

func TestAllRefusalsIsComplete(t *testing.T) {
	completeSet(t, "refusal", refusalUnset, allRefusals, Refusal.String)
}

// TestEveryActionHasOneRow requires exactly one row of the table for each
// action, in the order of AllActions, each with at least one alternative, no
// empty alternative, and a last refusal entry that applies always.
func TestEveryActionHasOneRow(t *testing.T) {
	var actions []Action
	for _, r := range policy {
		actions = append(actions, r.Action)
		if len(r.Alternatives) == 0 || len(r.Refusals) == 0 {
			t.Errorf("row %s has no alternative or no refusal entry", r.Action)
			continue
		}
		for i, alt := range r.Alternatives {
			if alt == 0 {
				t.Errorf("row %s: alternative %d has no fact, so it would allow every request; give it its facts or remove it", r.Action, i)
			}
		}
		if last := r.Refusals[len(r.Refusals)-1]; last.Holds != 0 || last.Lacks != 0 {
			t.Errorf("row %s: its last refusal entry has a condition; the last entry must apply always", r.Action)
		}
	}
	if !slices.Equal(actions, AllActions) {
		t.Errorf("the rows of policy name %v, want one row for each action in the order of AllActions %v", actions, AllActions)
	}
}

// TestRowOfReturnsACopy changes the row that rowOf returned and asks again.
func TestRowOfReturnsACopy(t *testing.T) {
	r, ok := rowOf(ActionPullTranscript)
	if !ok {
		t.Fatal("rowOf has no row for pull_transcript")
	}
	r.Alternatives[0] = Facts(FactPrincipalIsSignedIn)
	r.Refusals[0].Refusal = RefusalNotModelled
	again, _ := rowOf(ActionPullTranscript)
	if again.Alternatives[0] == Facts(FactPrincipalIsSignedIn) || again.Refusals[0].Refusal == RefusalNotModelled {
		t.Fatal("a change to the row that rowOf returned changed the policy table")
	}
}

// TestStubFactIsNeverHeldOrNamed holds the stub principal_agreed_to_collective_terms:
// no alternative and no refusal entry names it, and no request of the matrix
// holds it.
func TestStubFactIsNeverHeldOrNamed(t *testing.T) {
	stub := FactPrincipalAgreedToCollectiveTerms
	for _, r := range policy {
		for _, alt := range r.Alternatives {
			if alt.Has(stub) {
				t.Errorf("row %s has an alternative with the stub fact %s; the stub is filled only when the gated pull is designed", r.Action, stub)
			}
		}
		for _, e := range r.Refusals {
			if e.Holds.Has(stub) || e.Lacks.Has(stub) {
				t.Errorf("row %s has a refusal entry that names the stub fact %s", r.Action, stub)
			}
		}
	}
	for _, req := range allMatrixRequests(loadReadMatrix(t)) {
		if heldFacts(req).Has(stub) {
			t.Fatalf("%s: the held facts include the stub fact %s; it must never hold", req.action, stub)
		}
	}
}

// transcriptFacts are the facts over the transcript's attributes.
var transcriptFacts = Facts(FactTranscriptIsShared, FactTranscriptIsPublic, FactTranscriptIsSharedOrPublic)

// TestNotSharedIfAndOnlyIfNoAlternativeHasTheTranscriptFacts holds what
// pull.go relies on when it asks its row with the transcript alone: for each
// row that reads a transcript, the answer is not_shared if and only if no
// alternative's transcript facts are held, whoever asks.
func TestNotSharedIfAndOnlyIfNoAlternativeHasTheTranscriptFacts(t *testing.T) {
	for _, req := range allMatrixRequests(loadReadMatrix(t)) {
		r, _ := rowOf(req.action)
		held := heldFacts(req)
		reachable := false
		for _, alt := range r.Alternatives {
			if held.HasAll(alt & transcriptFacts) {
				reachable = true
			}
		}
		if got := Allows(req).Refusal == RefusalNotShared; got != !reachable {
			t.Errorf("%s with held facts [%s]: not_shared = %v, want %v (no alternative has its transcript facts = %v)",
				req.action, held.join(", "), got, !reachable, !reachable)
		}
	}
}

// TestPullAskedWithTheTranscriptAloneRefusesNotShared holds the question that
// pull.go asks before it reads any share: pull_transcript with the transcript
// alone (an empty principal and collective). The answer is not_shared exactly
// when the transcript is not shared. It depends on the order of the refusal
// entries of the pull_transcript row (not_shared before the entries of the
// principal), so a change of that order fails here.
func TestPullAskedWithTheTranscriptAloneRefusesNotShared(t *testing.T) {
	for _, v := range []Visibility{visibilityUnset, VisibilityPrivate, VisibilityShared, VisibilityPublic} {
		d := Allows(PullTranscript(Principal{}, Collective{}, Transcript{Visibility: v}, Share{}))
		if got := d.Refusal == RefusalNotShared; got != (v != VisibilityShared) {
			t.Errorf("pull_transcript asked with the visibility %d alone: %+v; want not_shared exactly when the transcript is not shared", v, d)
		}
	}
}

// The delimiters of the text block of the policy table.
const (
	policyBlockBegin = "BEGIN POLICY TABLE"
	policyBlockEnd   = "END POLICY TABLE"
)

// policyBlock returns the lines between the delimiters, each trimmed of a
// Go comment marker and of white space.
func policyBlock(t *testing.T, file, text string) []string {
	t.Helper()
	var lines []string
	in, found := false, false
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "//"))
		switch {
		case line == policyBlockBegin:
			if found {
				t.Fatalf("%s has a second %q block; keep exactly one", file, policyBlockBegin)
			}
			in, found = true, true
		case line == policyBlockEnd:
			in = false
		case in && line != "":
			lines = append(lines, line)
		}
	}
	if !found || in {
		t.Fatalf("%s has no complete block from %q to %q; write the policy table between the two lines", file, policyBlockBegin, policyBlockEnd)
	}
	return lines
}

// TestPolicyTableIsDocumented writes each row of the table as one text line
// and requires exactly those lines, in order, in the block of the package doc
// comment and of docs/database-invariants.md: a missing, changed, extra or
// stale line fails.
func TestPolicyTableIsDocumented(t *testing.T) {
	var want []string
	for _, r := range policy {
		want = append(want, r.line())
	}
	for _, file := range []string{
		"collectiveaccess.go",
		"../../../docs/database-invariants.md",
	} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		if got := policyBlock(t, file, string(raw)); !slices.Equal(got, want) {
			t.Errorf("the policy table block of %s differs from the table in policy.\n got:\n  %s\nwant:\n  %s\nCopy the wanted lines into the block.",
				file, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
		}
	}
}

func TestVisibilityFromStoredCoversEveryStoredVisibility(t *testing.T) {
	want := map[schema.VillageTranscriptVisibility]Visibility{
		schema.VillageTranscriptVisibilityPrivate: VisibilityPrivate,
		schema.VillageTranscriptVisibilityShared:  VisibilityShared,
		schema.VillageTranscriptVisibilityPublic:  VisibilityPublic,
	}
	for _, v := range schema.AllVillageTranscriptVisibilities {
		w, ok := want[v]
		if !ok {
			t.Fatalf("the contract visibility set has %q, which VisibilityFromStored does not map on purpose; decide its facts and add it here", v)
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

func TestFromRoleCoversEveryStoredRole(t *testing.T) {
	want := map[schema.VillageCollectiveRole]struct {
		s Standing
		a Authority
		g Grant
	}{
		schema.VillageCollectiveRoleOwner:       {StandingMember, AuthorityOwner, GrantNone},
		schema.VillageCollectiveRoleMember:      {StandingMember, AuthorityNone, GrantReadApprovedShares},
		schema.VillageCollectiveRoleContributor: {StandingMember, AuthorityNone, GrantNone},
		schema.VillageCollectiveRolePending:     {StandingJoinRequest, AuthorityNone, GrantNone},
	}
	for _, role := range schema.AllVillageCollectiveRoles {
		w, ok := want[role]
		if !ok {
			t.Fatalf("the contract role set has %q, which FromRole does not map on purpose; decide its standing and add it here", role)
		}
		if s, a, g := FromRole(role); s != w.s || a != w.a || g != w.g {
			t.Errorf("FromRole(%q) = (%d, %d, %d), want (%d, %d, %d)", role, s, a, g, w.s, w.a, w.g)
		}
	}
}

// The fact fixture.

const factsFile = "testdata/collective-facts.yaml"

//go:embed testdata/collective-facts.yaml
var factsYAML []byte

// fixtureFact is one fact, decoded strictly.
type fixtureFact Fact

// UnmarshalYAML refuses a name that is not a fact.
func (f *fixtureFact) UnmarshalYAML(node *yaml.Node) error {
	i := slices.IndexFunc(AllFacts, func(x Fact) bool { return x.String() == node.Value })
	if i < 0 {
		return fmt.Errorf("line %d: %q is not a fact of AllFacts", node.Line, node.Value)
	}
	*f = fixtureFact(AllFacts[i])
	return nil
}

type factCase struct {
	Name        string      `yaml:"name"`
	Fact        fixtureFact `yaml:"fact"`
	SignedIn    bool        `yaml:"signed_in"`
	Role        *string     `yaml:"role"`
	ReadSetting string      `yaml:"read_setting"`
	Visibility  string      `yaml:"visibility"`
	Consent     bool        `yaml:"consent"`
	Holds       bool        `yaml:"holds"`
}

// request is the read_transcript request of the case: it carries every
// attribute that a fact reads.
func (c factCase) request() Request {
	return ReadTranscript(principalOf(c.SignedIn, c.Role), collectiveOf(c.ReadSetting), transcriptOf(c.Visibility),
		Share{HasPublicReadingConsent: c.Consent})
}

// loadFactCases decodes the fact fixture strictly and checks its required
// names, and that each fact of AllFacts but the stub has a case that holds
// and a case that does not. The stub has its own test.
func loadFactCases(t *testing.T) []factCase {
	t.Helper()
	var doc struct {
		Required []string   `yaml:"required"`
		Cases    []factCase `yaml:"cases"`
	}
	if err := decodeStrict(factsYAML, &doc); err != nil {
		t.Fatalf("%s does not decode (an unknown key fails on purpose): %v", factsFile, err)
	}
	var names []string
	holds, lacks := FactSet(0), FactSet(0)
	for _, c := range doc.Cases {
		names = append(names, c.Name)
		if c.Holds {
			holds |= Facts(Fact(c.Fact))
		} else {
			lacks |= Facts(Fact(c.Fact))
		}
	}
	want := slices.Clone(doc.Required)
	slices.Sort(names)
	slices.Sort(want)
	if len(want) == 0 || !slices.Equal(names, want) {
		t.Fatalf("%s has cases %v, its required list names exactly %v; add, restore or remove a case in both places on purpose", factsFile, names, want)
	}
	for _, f := range AllFacts {
		if f == FactPrincipalAgreedToCollectiveTerms {
			continue
		}
		if !lacks.Has(f) {
			t.Errorf("%s has no case where %s does not hold", factsFile, f)
		}
		if !holds.Has(f) {
			t.Errorf("%s has no case where %s holds", factsFile, f)
		}
	}
	return doc.Cases
}

// TestFactsGoAgreeWithFixture tests each Go fact alone.
func TestFactsGoAgreeWithFixture(t *testing.T) {
	for _, c := range loadFactCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			if got := heldFacts(c.request()).Has(Fact(c.Fact)); got != c.Holds {
				t.Errorf("case %q: %s = %v, %s wants %v", c.Name, Fact(c.Fact), got, factsFile, c.Holds)
			}
		})
	}
}

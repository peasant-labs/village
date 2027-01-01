// Package collectiveaccess is the collective access policy: it says which
// actions a principal may do through one collective. It is attribute-based: an
// ACTION names an operation, a FACT is a named predicate over one attribute of
// the principal, the collective, the transcript or the share, and one POLICY
// TABLE holds one ROW for each action. A row lists the ALTERNATIVES that allow
// the action (each a conjunction of facts) and the REFUSALS that answer
// otherwise. One evaluator, Allows, reads the table. In SQL, a ROW FUNCTION is
// the function collective_allows_<action> that states one action's row.
// "Row" in this package means only one action's entry in the table. Its
// production code is pure: it reads no database and no request. A caller reads
// the collective's record and the principal's membership record, builds a
// Request with the constructor of its action, and asks Allows.
//
// Scope. The table says which actions one collective allows on a transcript:
// through one approved share of one transcript to one collective. A transcript
// is also readable in three other ways, and they are outside the table: a
// public transcript is readable by each reader; an author reads, lists and
// pulls their own transcript; an owner of a collective previews a submission to
// it while it waits for the decision and the transcript is not private. The
// test of the share state ("approved") is at each call
// site, and collective discovery is not part of the table.
// docs/database-invariants.md names where each outside way is written and the
// test that holds it.
//
// Actions. Each has one row and one constructor:
//
//	view_collective_page      ViewCollectivePage      the collective page (can_read)
//	read_transcript           ReadTranscript          whether this collective lets the principal read it
//	pull_transcript           PullTranscript          whether this collective lets the principal pull it
//	list_transcript_globally  ListTranscriptGlobally  whether this collective puts it in the principal's global lists
//	read_repositories         ReadRepositories        the repository list and commits
//	see_retracted_notice      SeeRetractedNotice      the notice of a retracted transcript
//	read_sharing_log          ReadSharingLog          the log of the sharing actions of the collective
//
// A collective's page lists what that collective allows the reader to read, so
// its lists ask read_transcript; a global list shows a shared transcript only
// to an accepted member whom a collective that holds it admits, so it asks
// list_transcript_globally.
//
// Only accepted members pull today, and that is a policy row, not a property
// of the operation: each alternative of pull_transcript needs
// principal_owns_collective, principal_holds_read_grant or
// principal_is_member. The planned alternative for a person who did not join
// reads the stub fact principal_agreed_to_collective_terms, when the gated pull
// is designed. Today no row names that fact and it is never held.
//
// The table, one line for each row: "allows" lists the alternatives in order,
// each a conjunction of facts joined with "+"; "refuses" lists the refusal
// entries in order, and the first entry that applies is the answer. The same
// block is in docs/database-invariants.md, and TestPolicyTableIsDocumented
// holds both equal to the table in this file.
//
//	BEGIN POLICY TABLE
//	view_collective_page allows: principal_owns_collective | principal_holds_read_grant | principal_is_member + collective_read_setting_is_contributors | collective_is_public; refuses: lacks collective_read_setting_is_known: unknown_setting; holds principal_is_member: not_authorized; lacks principal_is_signed_in: not_signed_in; holds principal_has_join_request: join_request; else not_a_member
//	read_transcript allows: principal_owns_collective + transcript_is_shared_or_public | principal_holds_read_grant + transcript_is_shared_or_public | principal_is_member + collective_read_setting_is_contributors + transcript_is_shared_or_public | collective_is_public + transcript_is_public | collective_is_public + transcript_is_shared + share_has_public_reading_consent; refuses: lacks transcript_is_shared_or_public: not_shared; holds principal_is_member, lacks collective_read_setting_is_known: unknown_setting; holds principal_is_member: not_authorized; lacks principal_is_signed_in: not_signed_in; holds principal_has_join_request: join_request; else not_a_member
//	pull_transcript allows: principal_owns_collective + transcript_is_shared | principal_holds_read_grant + transcript_is_shared | principal_is_member + collective_read_setting_is_contributors + transcript_is_shared | principal_is_member + collective_is_public + transcript_is_shared + share_has_public_reading_consent; refuses: lacks transcript_is_shared: not_shared; holds principal_is_member, lacks collective_read_setting_is_known: unknown_setting; holds principal_is_member: not_authorized; lacks principal_is_signed_in: not_signed_in; holds principal_has_join_request: join_request; else not_a_member
//	list_transcript_globally allows: principal_owns_collective + transcript_is_shared | principal_holds_read_grant + transcript_is_shared | principal_is_member + collective_read_setting_is_contributors + transcript_is_shared | principal_is_member + collective_is_public + transcript_is_shared + share_has_public_reading_consent; refuses: lacks transcript_is_shared: not_shared; holds principal_is_member, lacks collective_read_setting_is_known: unknown_setting; holds principal_is_member: not_authorized; lacks principal_is_signed_in: not_signed_in; holds principal_has_join_request: join_request; else not_a_member
//	read_repositories allows: principal_owns_collective | principal_is_member; refuses: lacks principal_is_signed_in: not_signed_in; holds principal_has_join_request: join_request; else not_a_member
//	see_retracted_notice allows: principal_owns_collective | principal_holds_read_grant | principal_is_member + collective_read_setting_is_contributors; refuses: holds principal_is_member, lacks collective_read_setting_is_known: unknown_setting; holds principal_is_member: not_authorized; lacks principal_is_signed_in: not_signed_in; holds principal_has_join_request: join_request; else not_a_member
//	read_sharing_log allows: principal_owns_collective; refuses: holds principal_is_member: not_authorized; lacks principal_is_signed_in: not_signed_in; holds principal_has_join_request: join_request; else not_a_member
//	END POLICY TABLE
//
// Facts read by refusals only: principal_is_signed_in,
// principal_has_join_request and collective_read_setting_is_known. They change
// only which refusal answers.
//
// SQL. Migration 062 writes the same policy for the three actions that a
// statement asks: a function for each fact that SQL reads (named as the
// Go fact), and a row function collective_allows_<action> for read_transcript,
// pull_transcript and list_transcript_globally. A shared fixture,
// testdata/collective-read-matrix.yaml, holds Go and SQL equal cell by cell.
// Production code of this package reads no database; an integration-tagged
// test file imports the database package to hold the SQL equal.
package collectiveaccess

import (
	"slices"
	"strings"

	"github.com/peasant-labs/schema"
)

// Standing is how the principal stands in the collective. A join request adds
// no fact except principal_has_join_request, which only changes a refusal.
type Standing uint8

const (
	// StandingNone is a principal with no membership record, or with a stored role
	// outside the role set.
	StandingNone Standing = iota
	// StandingJoinRequest is a principal whose membership record is a join request.
	StandingJoinRequest
	// StandingMember is an accepted member, owners included.
	StandingMember
)

// Authority is the principal's authority over the collective.
type Authority uint8

const (
	AuthorityNone Authority = iota
	AuthorityOwner
)

// Grant is a kind of grant that a principal holds beyond the default of the
// collective. Today one kind exists, and it comes from the stored role of
// the principal in the collective of the request (FromRole). A grant may
// later be held on a collective or on one transcript; nothing here says
// that a grant belongs to a collective.
// TEMPORARY: replaced by village#516. Delete with it.
type Grant uint8

const (
	GrantNone Grant = iota
	// GrantReadApprovedShares: the principal reads every approved share of
	// the collective, whatever its read setting.
	// TEMPORARY: replaced by village#516. Delete with it.
	GrantReadApprovedShares
)

// The stored roles are temporary inputs. Today the stored role "member" (a
// person that an owner invited, or to whom an owner gave the role) holds the
// read grant, and the stored role "contributor" (a person who joined by their
// own act) holds none and reads by the read setting of the collective. A
// later change replaces the roles with stored grants. No fact, row or refusal
// of the table names a role.
//
// FromRole is the one place that maps a stored role to typed attributes.
// owner gives StandingMember and AuthorityOwner, and no grant: an owner reads
// through authority. member gives StandingMember and GrantReadApprovedShares.
// contributor gives StandingMember and no grant. pending gives
// StandingJoinRequest. A value outside the role set gives StandingNone.
// TEMPORARY: replaced by village#516. The Grant return value goes with it
// (the signature changes).
func FromRole(role schema.VillageCollectiveRole) (Standing, Authority, Grant) {
	switch role {
	case schema.VillageCollectiveRoleOwner:
		return StandingMember, AuthorityOwner, GrantNone
	case schema.VillageCollectiveRoleMember:
		return StandingMember, AuthorityNone, GrantReadApprovedShares
	case schema.VillageCollectiveRoleContributor:
		return StandingMember, AuthorityNone, GrantNone
	case schema.VillageCollectiveRolePending:
		return StandingJoinRequest, AuthorityNone, GrantNone
	default:
		return StandingNone, AuthorityNone, GrantNone
	}
}

// Principal holds the attributes of one principal in one collective.
type Principal struct {
	SignedIn  bool
	Standing  Standing
	Authority Authority
	// Grant is the grant that the principal holds in the collective of the
	// request. Only an accepted member holds one.
	Grant Grant

	// InLinkedOrg, InAnyOrg and Invited are declared for the join row. No
	// code path sets them and no fact reads them yet. They are filled when
	// the wire contract defines the join setting, the server stores it, and
	// the table gains the join row that reads them.
	InLinkedOrg bool // holds the collective's linked organization on record
	InAnyOrg    bool // holds an organization on record
	Invited     bool // holds an open invitation to this collective
}

// Collective holds the attributes of one collective.
type Collective struct {
	// Read is the stored read setting (groups.data_access). The column has
	// no CHECK, so a value outside the set can reach here.
	Read schema.VillageCollectiveDataAccess

	// HasLinkedOrg is declared for the join row. No code path sets it and no
	// fact reads it yet. It is filled when the wire contract defines the join
	// setting, the server stores it, and the table gains the join row. The
	// Join and Review settings are added beside it in the same change that
	// re-pins a contract defining their typed sets; they are not declared now
	// because the pinned contract has no such types.
	HasLinkedOrg bool
}

// Visibility is the stored visibility of a transcript (transcripts.visibility).
// The zero value is not a visibility: it stands for a stored value outside the
// set, and no transcript fact holds for it.
type Visibility uint8

const (
	visibilityUnset Visibility = iota
	VisibilityPrivate
	VisibilityShared
	VisibilityPublic
)

// VisibilityFromStored is the one place that maps a stored transcript
// visibility to Visibility. A value outside the contract set maps to the zero
// value.
func VisibilityFromStored(v schema.VillageTranscriptVisibility) Visibility {
	switch v {
	case schema.VillageTranscriptVisibilityPrivate:
		return VisibilityPrivate
	case schema.VillageTranscriptVisibilityShared:
		return VisibilityShared
	case schema.VillageTranscriptVisibilityPublic:
		return VisibilityPublic
	default:
		return visibilityUnset
	}
}

// Transcript holds the attributes of the transcript that read_transcript,
// pull_transcript and list_transcript_globally read.
type Transcript struct {
	Visibility Visibility
}

// Share holds the attributes of one approved share of one transcript to the
// collective. read_transcript, pull_transcript and list_transcript_globally
// read it.
type Share struct {
	// HasPublicReadingConsent is the answer of share_opens_to_every_reader
	// (migration 058) for this transcript and collective: the contributor
	// submitted the share while the collective was public, its latest attempt
	// is approved, and the collective is public now. So the value already
	// includes collective_is_public; the alternative that reads this fact
	// lists collective_is_public too, and the matrix holds the two equal.
	HasPublicReadingConsent bool
}

// Action names an operation that a principal asks to do. The zero value is not
// an action.
type Action uint8

const (
	actionUnset Action = iota
	// ActionViewCollectivePage is the collective page: its answer is the
	// page's can_read.
	ActionViewCollectivePage
	// ActionReadTranscript is whether one collective lets the principal read one
	// transcript through one approved share, on the web. The one-transcript
	// read, the prompt check, and the lists and counts of a collective page
	// ask it. The transcript's own arms (public, its author, the owner's
	// preview) are outside the table.
	ActionReadTranscript
	// ActionPullTranscript is whether this collective lets the principal pull
	// one transcript, through one approved share of it.
	ActionPullTranscript
	// ActionListTranscriptGlobally is whether this collective puts one
	// transcript in the principal's global lists: a list that is not one
	// collective's page.
	ActionListTranscriptGlobally
	// ActionReadRepositories is the collective's repository list and the
	// commits of a repository: one action.
	ActionReadRepositories
	// ActionSeeRetractedNotice is the notice of a transcript that was shared
	// to the collective when it was retracted.
	ActionSeeRetractedNotice
	// ActionReadSharingLog is the log of the sharing actions of one collective:
	// each submission, approval, rejection, withdrawal and removal, with its time
	// and the class of its actor. It gives no content of a transcript. Only an
	// owner of the collective reads it.
	// TODO: will implement as followup to #604 once village#502 is done, design contained in peasant-labs/polyrepo#37
	ActionReadSharingLog
)

// AllActions lists every action, in the order of the table.
var AllActions = []Action{
	ActionViewCollectivePage,
	ActionReadTranscript,
	ActionPullTranscript,
	ActionListTranscriptGlobally,
	ActionReadRepositories,
	ActionSeeRetractedNotice,
	ActionReadSharingLog,
}

// String returns the stable name of the action. The zero value and a value
// outside the set return "".
func (a Action) String() string {
	switch a {
	case ActionViewCollectivePage:
		return "view_collective_page"
	case ActionReadTranscript:
		return "read_transcript"
	case ActionPullTranscript:
		return "pull_transcript"
	case ActionListTranscriptGlobally:
		return "list_transcript_globally"
	case ActionReadRepositories:
		return "read_repositories"
	case ActionSeeRetractedNotice:
		return "see_retracted_notice"
	case ActionReadSharingLog:
		return "read_sharing_log"
	default:
		return ""
	}
}

// Fact is a named predicate over one attribute. It is not a permission: the
// table says what a set of facts allows. The prefix of a name is the owner
// of the attribute. The zero value is not a fact.
type Fact uint8

const (
	factUnset Fact = iota
	// FactPrincipalIsSignedIn: the request has a session.
	FactPrincipalIsSignedIn
	// FactPrincipalHasJoinRequest: the principal is signed in and their membership
	// record is a join request.
	FactPrincipalHasJoinRequest
	// FactPrincipalIsMember: the principal is signed in and is an accepted member
	// (member, contributor or owner). It reads no setting.
	FactPrincipalIsMember
	// FactPrincipalHoldsReadGrant: the principal is signed in, is an accepted
	// member, and holds GrantReadApprovedShares.
	// TEMPORARY: replaced by village#516. Delete with it.
	FactPrincipalHoldsReadGrant
	// FactPrincipalOwnsCollective: the principal is a member with the owner
	// authority.
	FactPrincipalOwnsCollective
	// FactCollectiveReadSettingIsKnown: the stored read setting is a value of
	// the contract's menu. Under a value outside the menu only an owner and a
	// holder of the read grant read, so that an owner can repair the setting.
	// Only refusal entries read it.
	FactCollectiveReadSettingIsKnown
	// FactCollectiveReadSettingIsContributors: the stored read setting is
	// contributors.
	// TEMPORARY: replaced by village#516. Delete with it.
	FactCollectiveReadSettingIsContributors
	// FactCollectiveIsPublic: the stored read setting is public.
	FactCollectiveIsPublic
	// FactTranscriptIsShared: the stored visibility is shared.
	FactTranscriptIsShared
	// FactTranscriptIsPublic: the stored visibility is public.
	FactTranscriptIsPublic
	// FactTranscriptIsSharedOrPublic: the stored visibility is shared or
	// public. One fact, so that the read_transcript row does not need one
	// alternative for each of the two visibilities.
	FactTranscriptIsSharedOrPublic
	// FactShareHasPublicReadingConsent: see Share.HasPublicReadingConsent.
	// The Go fact receives the value of migration 058's
	// share_opens_to_every_reader, which keeps its name because 058 is
	// shipped.
	FactShareHasPublicReadingConsent
	// FactPrincipalAgreedToCollectiveTerms is a STUB: it is never held, and no
	// row names it. It is filled when the gated pull is designed: a principal
	// who agreed to the collective's terms, as a gated dataset asks, and a
	// stored record of that agreement.
	FactPrincipalAgreedToCollectiveTerms
)

// AllFacts lists every fact, in the order of the facts table. Decision.Through
// and FactSet.List give their facts in this order.
var AllFacts = []Fact{
	FactPrincipalIsSignedIn,
	FactPrincipalHasJoinRequest,
	FactPrincipalIsMember,
	FactPrincipalHoldsReadGrant,
	FactPrincipalOwnsCollective,
	FactCollectiveReadSettingIsKnown,
	FactCollectiveReadSettingIsContributors,
	FactCollectiveIsPublic,
	FactTranscriptIsShared,
	FactTranscriptIsPublic,
	FactTranscriptIsSharedOrPublic,
	FactShareHasPublicReadingConsent,
	FactPrincipalAgreedToCollectiveTerms,
}

// String returns the stable name of the fact, which is also the name of its
// SQL function when SQL reads it. The zero value returns "".
func (f Fact) String() string {
	switch f {
	case FactPrincipalIsSignedIn:
		return "principal_is_signed_in"
	case FactPrincipalHasJoinRequest:
		return "principal_has_join_request"
	case FactPrincipalIsMember:
		return "principal_is_member"
	case FactPrincipalHoldsReadGrant:
		return "principal_holds_read_grant"
	case FactPrincipalOwnsCollective:
		return "principal_owns_collective"
	case FactCollectiveReadSettingIsKnown:
		return "collective_read_setting_is_known"
	case FactCollectiveReadSettingIsContributors:
		return "collective_read_setting_is_contributors"
	case FactCollectiveIsPublic:
		return "collective_is_public"
	case FactTranscriptIsShared:
		return "transcript_is_shared"
	case FactTranscriptIsPublic:
		return "transcript_is_public"
	case FactTranscriptIsSharedOrPublic:
		return "transcript_is_shared_or_public"
	case FactShareHasPublicReadingConsent:
		return "share_has_public_reading_consent"
	case FactPrincipalAgreedToCollectiveTerms:
		return "principal_agreed_to_collective_terms"
	default:
		return ""
	}
}

// FactSet is a set of facts.
type FactSet uint16

// Facts returns the set of the given facts.
func Facts(facts ...Fact) FactSet {
	var s FactSet
	for _, f := range facts {
		s |= 1 << f
	}
	return s
}

// Has reports whether f is in the set.
func (s FactSet) Has(f Fact) bool { return s&(1<<f) != 0 }

// HasAll reports whether every fact of o is in the set.
func (s FactSet) HasAll(o FactSet) bool { return s&o == o }

// HasAny reports whether one fact of o is in the set.
func (s FactSet) hasAny(o FactSet) bool { return s&o != 0 }

// List returns the facts of the set in the order of AllFacts.
func (s FactSet) List() []Fact {
	var out []Fact
	for _, f := range AllFacts {
		if s.Has(f) {
			out = append(out, f)
		}
	}
	return out
}

// join writes the facts of the set in the order of AllFacts, joined with sep.
func (s FactSet) join(sep string) string {
	var names []string
	for _, f := range s.List() {
		names = append(names, f.String())
	}
	return strings.Join(names, sep)
}

// Refusal says why a request was refused. It is a closed set.
type Refusal uint8

const (
	refusalUnset Refusal = iota
	// RefusalNotSignedIn: the request has no session.
	RefusalNotSignedIn
	// RefusalJoinRequest: the principal's membership record is a join request.
	RefusalJoinRequest
	// RefusalNotAMember: the principal has no accepted membership.
	RefusalNotAMember
	// RefusalUnknownSetting: the stored read setting is outside its set (a
	// fault of stored data).
	RefusalUnknownSetting
	// RefusalNotShared: the transcript does not have a visibility that the
	// row allows through a share.
	RefusalNotShared
	// RefusalNotModelled: the request names no action of the table.
	RefusalNotModelled
	// RefusalNotAuthorized: the collective knows the principal (the principal
	// joined it), and the principal lacks the authorization that the action needs.
	RefusalNotAuthorized
)

// allRefusals lists every refusal.
var allRefusals = []Refusal{
	RefusalNotSignedIn,
	RefusalJoinRequest,
	RefusalNotAMember,
	RefusalUnknownSetting,
	RefusalNotShared,
	RefusalNotModelled,
	RefusalNotAuthorized,
}

// String returns the stable name of the refusal. The zero value returns "".
func (r Refusal) String() string {
	switch r {
	case RefusalNotSignedIn:
		return "not_signed_in"
	case RefusalJoinRequest:
		return "join_request"
	case RefusalNotAMember:
		return "not_a_member"
	case RefusalUnknownSetting:
		return "unknown_setting"
	case RefusalNotShared:
		return "not_shared"
	case RefusalNotModelled:
		return "not_modelled"
	case RefusalNotAuthorized:
		return "not_authorized"
	default:
		return ""
	}
}

// refusalEntry is one refusal entry of a row. It applies when every fact of
// Holds is held and no fact of Lacks is held; an entry with neither applies
// always.
type refusalEntry struct {
	Holds   FactSet
	Lacks   FactSet
	Refusal Refusal
}

// row is one row of the collective access policy table.
type row struct {
	Action Action
	// Alternatives allow, in order: the first whose facts are all held
	// allows, and the decision names it.
	Alternatives []FactSet
	// Refusals answer, in order, when no alternative allows: the first entry
	// that applies is the answer. The last entry applies always.
	Refusals []refusalEntry
}

// The refusal entries that several rows share, defined once.
var (
	// refusalOfUnknownSettingForMember (entry M): a member under a read
	// setting outside the set.
	refusalOfUnknownSettingForMember = refusalEntry{
		Holds: Facts(FactPrincipalIsMember), Lacks: Facts(FactCollectiveReadSettingIsKnown), Refusal: RefusalUnknownSetting,
	}
	// refusalOfMemberWithoutAuthorization: a member that no alternative admits
	// under a known read setting. It stands before the entries S: a member is
	// signed in and has no join request, so the place gives the same answers.
	refusalOfMemberWithoutAuthorization = refusalEntry{
		Holds: Facts(FactPrincipalIsMember), Refusal: RefusalNotAuthorized,
	}
	// refusalsOfPrincipal (entries S): why a principal that no alternative admits
	// is refused.
	refusalsOfPrincipal = []refusalEntry{
		{Lacks: Facts(FactPrincipalIsSignedIn), Refusal: RefusalNotSignedIn},
		{Holds: Facts(FactPrincipalHasJoinRequest), Refusal: RefusalJoinRequest},
		{Refusal: RefusalNotAMember},
	}
)

// refusals concatenates refusal entries into one new slice.
func refusals(groups ...[]refusalEntry) []refusalEntry {
	var out []refusalEntry
	for _, g := range groups {
		out = append(out, g...)
	}
	return out
}

// lacks is one refusal entry that applies when f is not held.
func lacks(f Fact, r Refusal) []refusalEntry {
	return []refusalEntry{{Lacks: Facts(f), Refusal: r}}
}

// The alternatives that several rows share.
var (
	altOwner = Facts(FactPrincipalOwnsCollective)
	// altGrant: the principal holds the grant to read every approved share.
	// TEMPORARY: replaced by village#516. Delete with it.
	altGrant = Facts(FactPrincipalHoldsReadGrant)
	// altMemberWhereContributorsRead: an accepted member where the read
	// setting lets each accepted member read.
	altMemberWhereContributorsRead = Facts(FactPrincipalIsMember, FactCollectiveReadSettingIsContributors)
)

// memberRefusals are the refusal entries of a member under an unknown read
// setting and of a member without authorization, then the entries S.
func memberRefusals(first ...[]refusalEntry) []refusalEntry {
	return refusals(append(first,
		[]refusalEntry{refusalOfUnknownSettingForMember, refusalOfMemberWithoutAuthorization},
		refusalsOfPrincipal)...)
}

// policy is the one policy table. Each action has exactly one row.
var policy = []row{
	{
		Action:       ActionViewCollectivePage,
		Alternatives: []FactSet{altOwner, altGrant, altMemberWhereContributorsRead, Facts(FactCollectiveIsPublic)},
		Refusals: refusals(lacks(FactCollectiveReadSettingIsKnown, RefusalUnknownSetting),
			[]refusalEntry{refusalOfMemberWithoutAuthorization}, refusalsOfPrincipal),
	},
	{
		Action: ActionReadTranscript,
		Alternatives: []FactSet{
			altOwner | Facts(FactTranscriptIsSharedOrPublic),
			altGrant | Facts(FactTranscriptIsSharedOrPublic),
			altMemberWhereContributorsRead | Facts(FactTranscriptIsSharedOrPublic),
			Facts(FactCollectiveIsPublic, FactTranscriptIsPublic),
			Facts(FactCollectiveIsPublic, FactTranscriptIsShared, FactShareHasPublicReadingConsent),
		},
		Refusals: memberRefusals(lacks(FactTranscriptIsSharedOrPublic, RefusalNotShared)),
	},
	{
		Action: ActionPullTranscript,
		Alternatives: []FactSet{
			altOwner | Facts(FactTranscriptIsShared),
			altGrant | Facts(FactTranscriptIsShared),
			altMemberWhereContributorsRead | Facts(FactTranscriptIsShared),
			Facts(FactPrincipalIsMember, FactCollectiveIsPublic, FactTranscriptIsShared, FactShareHasPublicReadingConsent),
		},
		Refusals: memberRefusals(lacks(FactTranscriptIsShared, RefusalNotShared)),
	},
	{
		Action: ActionListTranscriptGlobally,
		Alternatives: []FactSet{
			altOwner | Facts(FactTranscriptIsShared),
			altGrant | Facts(FactTranscriptIsShared),
			altMemberWhereContributorsRead | Facts(FactTranscriptIsShared),
			Facts(FactPrincipalIsMember, FactCollectiveIsPublic, FactTranscriptIsShared, FactShareHasPublicReadingConsent),
		},
		Refusals: memberRefusals(lacks(FactTranscriptIsShared, RefusalNotShared)),
	},
	{
		// An owner also holds principal_is_member, so altOwner adds no
		// allowed answer here. It stays first so that the answer of an owner
		// names the owner alternative in its Through. Do not remove it as a
		// repeated alternative.
		Action:       ActionReadRepositories,
		Alternatives: []FactSet{altOwner, Facts(FactPrincipalIsMember)},
		Refusals:     refusals(refusalsOfPrincipal),
	},
	{
		Action:       ActionSeeRetractedNotice,
		Alternatives: []FactSet{altOwner, altGrant, altMemberWhereContributorsRead},
		Refusals:     memberRefusals(),
	},
	{
		Action:       ActionReadSharingLog,
		Alternatives: []FactSet{altOwner},
		Refusals:     refusals([]refusalEntry{refusalOfMemberWithoutAuthorization}, refusalsOfPrincipal),
	},
}

// rowOf returns a copy of the row of the action, and false for an action
// outside the table.
func rowOf(a Action) (row, bool) {
	for _, r := range policy {
		if r.Action == a {
			return row{Action: r.Action, Alternatives: slices.Clone(r.Alternatives), Refusals: slices.Clone(r.Refusals)}, true
		}
	}
	return row{}, false
}

// Line writes the row as one text line: the form of the block in the package
// doc comment and in docs/database-invariants.md.
func (r row) line() string {
	var alts []string
	for _, a := range r.Alternatives {
		alts = append(alts, a.join(" + "))
	}
	var refs []string
	for _, e := range r.Refusals {
		var cond []string
		if e.Holds != 0 {
			cond = append(cond, "holds "+e.Holds.join(", "))
		}
		if e.Lacks != 0 {
			cond = append(cond, "lacks "+e.Lacks.join(", "))
		}
		if len(cond) == 0 {
			refs = append(refs, "else "+e.Refusal.String())
			continue
		}
		refs = append(refs, strings.Join(cond, ", ")+": "+e.Refusal.String())
	}
	return r.Action.String() + " allows: " + strings.Join(alts, " | ") + "; refuses: " + strings.Join(refs, "; ")
}

// Request is one question: an action, and the attributes its row reads. It
// has no exported field; only the constructors of the actions build one. The zero
// Request is refused with not_modelled.
type Request struct {
	action     Action
	principal  Principal
	collective Collective
	transcript Transcript
	share      Share
}

// ViewCollectivePage asks whether the principal may view the collective's page.
func ViewCollectivePage(s Principal, c Collective) Request {
	return Request{action: ActionViewCollectivePage, principal: s, collective: c}
}

// ReadTranscript asks whether this collective lets the principal read the
// transcript through one approved share of it.
func ReadTranscript(s Principal, c Collective, t Transcript, sh Share) Request {
	return Request{action: ActionReadTranscript, principal: s, collective: c, transcript: t, share: sh}
}

// PullTranscript asks whether this collective lets the principal pull the
// transcript through one approved share of it.
func PullTranscript(s Principal, c Collective, t Transcript, sh Share) Request {
	return Request{action: ActionPullTranscript, principal: s, collective: c, transcript: t, share: sh}
}

// ListTranscriptGlobally asks whether this collective puts the transcript in
// the principal's global lists. Only SQL asks it today; the Go row exists so
// that the matrix holds the SQL row function equal to it.
func ListTranscriptGlobally(s Principal, c Collective, t Transcript, sh Share) Request {
	return Request{action: ActionListTranscriptGlobally, principal: s, collective: c, transcript: t, share: sh}
}

// ReadRepositories asks whether the principal may read the collective's
// repositories.
func ReadRepositories(s Principal, c Collective) Request {
	return Request{action: ActionReadRepositories, principal: s, collective: c}
}

// SeeRetractedNotice asks whether the principal may see the notice of a
// transcript that was shared to the collective when it was retracted.
func SeeRetractedNotice(s Principal, c Collective) Request {
	return Request{action: ActionSeeRetractedNotice, principal: s, collective: c}
}

// ReadSharingLog is the request for the sharing log of one collective.
func ReadSharingLog(s Principal, c Collective) Request {
	return Request{action: ActionReadSharingLog, principal: s, collective: c}
}

// EveryAlternativeNeeds reports on the fixed table, not on a request: whether
// every alternative of the action's row holds the fact f, so that a statement
// which also filters by f before it asks the row narrows nothing. It exists for
// tests and checks of statements; it takes no request and must not be used to
// decide access. It is false for an action outside the table.
func EveryAlternativeNeeds(a Action, f Fact) bool {
	r, ok := rowOf(a)
	if !ok {
		return false
	}
	for _, alt := range r.Alternatives {
		if !alt.Has(f) {
			return false
		}
	}
	return true
}

// heldFacts computes the facts that hold for the request: one line for each
// fact. No other code names a fact's test.
func heldFacts(r Request) FactSet {
	s, c, t := r.principal, r.collective, r.transcript
	member := s.SignedIn && s.Standing == StandingMember
	var held FactSet
	set := func(f Fact, holds bool) {
		if holds {
			held |= Facts(f)
		}
	}
	set(FactPrincipalIsSignedIn, s.SignedIn)
	set(FactPrincipalHasJoinRequest, s.SignedIn && s.Standing == StandingJoinRequest)
	set(FactPrincipalIsMember, member)
	set(FactPrincipalHoldsReadGrant, member && s.Grant == GrantReadApprovedShares)
	set(FactPrincipalOwnsCollective, member && s.Authority == AuthorityOwner)
	set(FactCollectiveReadSettingIsKnown, slices.Contains(schema.AllVillageCollectiveDataAccessPolicies, c.Read))
	set(FactCollectiveReadSettingIsContributors, c.Read == schema.VillageCollectiveDataAccessContributors)
	set(FactCollectiveIsPublic, c.Read == schema.VillageCollectiveDataAccessPublic)
	set(FactTranscriptIsShared, t.Visibility == VisibilityShared)
	set(FactTranscriptIsPublic, t.Visibility == VisibilityPublic)
	set(FactTranscriptIsSharedOrPublic, t.Visibility == VisibilityShared || t.Visibility == VisibilityPublic)
	set(FactShareHasPublicReadingConsent, r.share.HasPublicReadingConsent)
	return held
}

// Decision is the answer to a Request. The zero value refuses.
type Decision struct {
	Allowed bool
	// Through is the alternative that allowed, when Allowed. Its facts, as
	// FactSet.List gives them, are in the order of AllFacts.
	Through FactSet
	// Refusal is why the request was refused, when not Allowed.
	Refusal Refusal
}

// OnlyThroughCollectiveIsPublic says that the decision allowed through the
// alternative collective_is_public alone: no alternative of the principal's
// standing, authority or grant admitted them. A collective page served on this decision lists and counts only the
// transcripts that read_transcript allows a principal with no role to read. Ask
// it on a view_collective_page decision only: no other row has an alternative
// of collective_is_public alone, so on every other action it is false.
func (d Decision) OnlyThroughCollectiveIsPublic() bool {
	return d.Allowed && d.Through == Facts(FactCollectiveIsPublic)
}

// Allows is the one evaluator. It takes the row of the request's action,
// computes the held facts, and allows through the first alternative whose
// facts are all held; else it answers the first refusal entry that applies.
// A request with no action of the table is refused with not_modelled.
func Allows(req Request) Decision {
	i := slices.IndexFunc(policy, func(r row) bool { return r.Action == req.action })
	if i < 0 {
		return Decision{Refusal: RefusalNotModelled}
	}
	r := policy[i]
	held := heldFacts(req)
	for _, alt := range r.Alternatives {
		if held.HasAll(alt) {
			return Decision{Allowed: true, Through: alt}
		}
	}
	for _, e := range r.Refusals {
		if held.HasAll(e.Holds) && !held.hasAny(e.Lacks) {
			return Decision{Refusal: e.Refusal}
		}
	}
	return Decision{Refusal: RefusalNotModelled}
}

// principalKind is who a principal is for one collective, as the plain
// message of a refusal says it. It is a closed set, read from the held facts
// alone (kindOf).
// TEMPORARY: replaced by village#516. Delete with it.
type principalKind uint8

// The principal kinds. TEMPORARY: replaced by village#516. Delete with it.
const (
	principalKindUnset principalKind = iota
	principalKindSignedOut
	principalKindOwner
	principalKindJoinedWithReadGrant
	principalKindJoinedWithoutReadGrant
	principalKindJoinRequest
	principalKindNotJoined
)

// allPrincipalKinds lists every principal kind, in the order in which kindOf
// tests them.
// TEMPORARY: replaced by village#516. Delete with it.
var allPrincipalKinds = []principalKind{
	principalKindSignedOut,
	principalKindOwner,
	principalKindJoinedWithReadGrant,
	principalKindJoinedWithoutReadGrant,
	principalKindJoinRequest,
	principalKindNotJoined,
}

// String returns the stable name of the kind. The zero value returns "".
// TEMPORARY: replaced by village#516. Delete with it.
func (k principalKind) String() string {
	switch k {
	case principalKindSignedOut:
		return "signed_out"
	case principalKindOwner:
		return "owner"
	case principalKindJoinedWithReadGrant:
		return "joined_with_read_grant"
	case principalKindJoinedWithoutReadGrant:
		return "joined_without_read_grant"
	case principalKindJoinRequest:
		return "join_request"
	case principalKindNotJoined:
		return "not_joined"
	default:
		return ""
	}
}

// kindOf tests the held facts in the order of allPrincipalKinds and answers
// the first kind that fits. It reads facts, never a stored role.
// TEMPORARY: replaced by village#516. Delete with it.
func kindOf(held FactSet) principalKind {
	switch {
	case !held.Has(FactPrincipalIsSignedIn):
		return principalKindSignedOut
	case held.Has(FactPrincipalOwnsCollective):
		return principalKindOwner
	case held.Has(FactPrincipalHoldsReadGrant):
		return principalKindJoinedWithReadGrant
	case held.Has(FactPrincipalIsMember):
		return principalKindJoinedWithoutReadGrant
	case held.Has(FactPrincipalHasJoinRequest):
		return principalKindJoinRequest
	default:
		return principalKindNotJoined
	}
}

// whoSentences is the sentence that says who the principal is, for each kind.
// TEMPORARY: replaced by village#516. Delete with it.
var whoSentences = map[principalKind]string{
	principalKindSignedOut:              "You are not signed in.",
	principalKindOwner:                  "You are an owner of this collective.",
	principalKindJoinedWithReadGrant:    "You joined this collective, and you hold its grant to read every approved transcript.",
	principalKindJoinedWithoutReadGrant: "You joined this collective, and you do not hold its grant to read every approved transcript.",
	principalKindJoinRequest:            "You asked to join this collective, and no owner has accepted your request.",
	principalKindNotJoined:              "You are signed in, and you have not joined this collective.",
}

// pageRefusalSentences is the sentence that says why the collective page is
// refused, for each refusal that its row gives.
// TEMPORARY: replaced by village#516. Delete with it.
var pageRefusalSentences = map[Refusal]string{
	RefusalNotSignedIn:    "A person who is not signed in cannot see the transcripts of this collective.",
	RefusalJoinRequest:    "A person whose request is not accepted cannot see the transcripts of this collective.",
	RefusalNotAMember:     "A person who has not joined this collective cannot see the transcripts of this collective.",
	RefusalNotAuthorized:  "Only the owners of this collective and the holders of that grant can see the transcripts of this collective.",
	RefusalUnknownSetting: "The read setting of this collective holds a value that this server does not know. Until an owner sets it again, only the owners of this collective and the holders of its grant to read every approved transcript can see the transcripts of this collective.",
}

// genericRefusalMessage is the message of a refused request of each action
// other than the collective page, and of the zero Request.
// TEMPORARY: replaced by village#516. Delete with it.
const genericRefusalMessage = "You cannot do this in this collective."

// RefusalMessage gives the plain message of a refused request, for the
// person who asked. For the collective page it says who they are for this
// collective and what they lack. For each other action it is one fixed
// text. It is "" for an allowed request. The text comes from the held facts
// and the refusal alone: it holds no id, no title, no name of a person and
// no stored value, and it names no stored role.
// TEMPORARY: replaced by village#516. Delete with it.
func RefusalMessage(req Request) string {
	d := Allows(req)
	if d.Allowed {
		return ""
	}
	if req.action != ActionViewCollectivePage {
		return genericRefusalMessage
	}
	kind := kindOf(heldFacts(req))
	refusal := d.Refusal
	if kind == principalKindSignedOut {
		// A visitor with no session gets the signed-out message, whatever
		// the refusal, so that no stored fault of the collective is told.
		refusal = RefusalNotSignedIn
	}
	why, ok := pageRefusalSentences[refusal]
	if !ok {
		return genericRefusalMessage
	}
	return whoSentences[kind] + " " + why
}

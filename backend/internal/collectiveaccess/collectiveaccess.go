// Package collectiveaccess is the one policy that decides what a viewer may
// do with one collective. Its production code is pure: it reads no database and
// no request. A caller reads the collective row and the viewer's membership
// row, turns them into a Request, and asks Allows.
//
// The same read rules also exist in SQL, in migration 059: the member grant
// as collective_member_reads, and the rule of one approved share as
// collective_share_rule (see docs/database-invariants.md). A shared fixture,
// testdata/collective-read-matrix.yaml, holds Go and SQL equal cell by cell.
// Production code of this package reads no database; an integration-tagged
// test file imports the database package to hold the SQL rule equal.
//
// The decision table of ActionReadShare, one transcript through one approved
// share. "Member grant": an owner, or an accepted member under a read setting
// of the set. "Opens": the share opens to every reader.
//
//	visibility          member grant      no grant, setting public    no grant, other setting
//	private or unknown  no, not_shared    no, not_shared              no, not_shared
//	shared              yes               yes only if it opens        no
//	                                      (public_consent)
//	public              yes               yes (public_setting)        no
//
// An allowed member answers member_standing or owner_authority. A refused
// viewer with no grant answers unknown_setting (a member under a read value
// outside the set), not_signed_in, not_a_member or join_request. ActionRead
// (the collective page) allows the member grant or a public setting;
// ActionMemberRead allows the member grant alone.
package collectiveaccess

import (
	"slices"

	"github.com/peasant-labs/schema"
)

// Standing is how the viewer stands in the collective. A join request grants
// nothing; it only changes the reason of a refusal.
type Standing uint8

const (
	// StandingNone is a viewer with no membership row, or with a stored role
	// outside the role set.
	StandingNone Standing = iota
	// StandingJoinRequest is a viewer whose row is a join request.
	StandingJoinRequest
	// StandingMember is an accepted member, owners included.
	StandingMember
)

// Authority is the viewer's authority over the collective.
type Authority uint8

const (
	AuthorityNone Authority = iota
	AuthorityOwner
)

// FromRole is the one place that maps a stored role to typed attributes.
// member and contributor both give StandingMember. owner gives StandingMember
// and AuthorityOwner. pending gives StandingJoinRequest. A value outside the
// role set gives StandingNone.
func FromRole(role schema.VillageCollectiveRole) (Standing, Authority) {
	switch role {
	case schema.VillageCollectiveRoleOwner:
		return StandingMember, AuthorityOwner
	case schema.VillageCollectiveRoleMember, schema.VillageCollectiveRoleContributor:
		return StandingMember, AuthorityNone
	case schema.VillageCollectiveRolePending:
		return StandingJoinRequest, AuthorityNone
	default:
		return StandingNone, AuthorityNone
	}
}

// GrantSet holds extra grants given to one subject. Grants only add; no deny
// rule exists.
//
// STUB: always empty, and no code path sets or reads it. Fill it when the
// maintainer chooses a read grant for invited members and the server stores
// that grant; until then Allows ignores it.
type GrantSet struct{}

// Subject is every fact that the policy reads about one viewer and one
// collective.
type Subject struct {
	SignedIn  bool
	Standing  Standing
	Authority Authority

	// InLinkedOrg, InAnyOrg and Invited are declared for the join setting.
	// No code path sets them and Allows does not read them yet. They are
	// filled when the wire contract defines the join setting, the server
	// stores it, and Allows gains the join action that reads them.
	InLinkedOrg bool // holds the collective's linked organization on record
	InAnyOrg    bool // holds an organization on record
	Invited     bool // holds an open invitation to this collective

	Grants GrantSet // STUB: see GrantSet.
}

// Collective is the resource: the settings of one collective.
type Collective struct {
	// Read is the stored read setting (groups.data_access). The column has
	// no CHECK, so a value outside the set can reach here.
	Read schema.VillageCollectiveDataAccess

	// HasLinkedOrg is declared for the join setting. No code path sets it
	// and Allows does not read it yet. It is filled when the wire contract
	// defines the join setting, the server stores it, and Allows gains the
	// join action. The Join and Review settings are added beside it in the
	// same change that re-pins a contract defining their typed sets; they are
	// not declared now because the pinned contract has no such types.
	HasLinkedOrg bool
}

// Visibility is the stored visibility of a transcript (transcripts.visibility).
// The zero value is not a visibility: it stands for a stored value outside the
// set, and ActionReadShare refuses it.
type Visibility uint8

const (
	visibilityUnset Visibility = iota
	VisibilityPrivate
	VisibilityShared
	VisibilityPublic
)

// VisibilityFromStored is the one place that maps a stored transcript
// visibility to Visibility. A value outside the contract set maps to the zero
// value, which refuses.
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

// Share is the part of the resource that is about one approved share of one
// transcript to the collective. Only ActionReadShare reads it.
type Share struct {
	Visibility Visibility
	// OpensToEveryReader is the answer of share_opens_to_every_reader
	// (migration 058) for this transcript and collective: the latest attempt
	// is approved, it was submitted while the collective was public, and the
	// collective is public now.
	OpensToEveryReader bool
}

// Action is what the subject asks to do. The zero value is not an action.
type Action uint8

const (
	actionUnset Action = iota
	// ActionRead is a read of one collective's transcripts on the web: one
	// transcript, the collective page. The member grant or the public grant
	// allows it.
	ActionRead
	// ActionMemberRead is the pull, the repository list and the repository
	// commits. Only the member grant allows it; the public setting admits
	// nobody here.
	ActionMemberRead
	// ActionReadShare is a read of one transcript through one approved share,
	// on the web. It reads Request.Share. The member grant allows a shared or
	// public transcript. Without it, a public collective allows a public
	// transcript, and a shared transcript only when the share opens to every
	// reader. A private transcript is never opened by a share.
	ActionReadShare
)

// AllActions lists every action Allows models.
var AllActions = []Action{ActionRead, ActionMemberRead, ActionReadShare}

// String returns the stable name of the action. The zero value and a value
// outside the set return "".
func (a Action) String() string {
	switch a {
	case ActionRead:
		return "read"
	case ActionMemberRead:
		return "member_read"
	case ActionReadShare:
		return "share_read"
	default:
		return ""
	}
}

// Request is one question: who asks, to do what, about which collective.
type Request struct {
	Subject  Subject
	Action   Action
	Resource Collective
	Share    Share // read only by ActionReadShare
}

// Reason says why a decision was made. It is a closed set.
type Reason uint8

const (
	reasonUnset Reason = iota
	ReasonOwnerAuthority
	ReasonMemberStanding
	ReasonPublicSetting
	ReasonNotSignedIn
	ReasonNotAMember
	ReasonJoinRequest
	ReasonUnknownSetting
	ReasonNotModelled
	// ReasonPublicConsent allows: the collective is public and the share
	// opens to every reader.
	ReasonPublicConsent
	// ReasonNotShared refuses: the transcript is private, or its stored
	// visibility is outside the set; a share does not open it.
	ReasonNotShared
)

// AllReasons lists every reason a decision can carry.
var AllReasons = []Reason{
	ReasonOwnerAuthority,
	ReasonMemberStanding,
	ReasonPublicSetting,
	ReasonNotSignedIn,
	ReasonNotAMember,
	ReasonJoinRequest,
	ReasonUnknownSetting,
	ReasonNotModelled,
	ReasonPublicConsent,
	ReasonNotShared,
}

// String returns the stable name of the reason. The zero value returns "".
func (r Reason) String() string {
	switch r {
	case ReasonOwnerAuthority:
		return "owner_authority"
	case ReasonMemberStanding:
		return "member_standing"
	case ReasonPublicSetting:
		return "public_setting"
	case ReasonNotSignedIn:
		return "not_signed_in"
	case ReasonNotAMember:
		return "not_a_member"
	case ReasonJoinRequest:
		return "join_request"
	case ReasonUnknownSetting:
		return "unknown_setting"
	case ReasonNotModelled:
		return "not_modelled"
	case ReasonPublicConsent:
		return "public_consent"
	case ReasonNotShared:
		return "not_shared"
	default:
		return ""
	}
}

// Decision is the answer to a Request. The zero value refuses.
type Decision struct {
	Allowed bool
	Reason  Reason
}

// OnlyThroughPublicSetting says that an ActionRead decision allowed the
// collective page for the public setting alone: the viewer has no member
// grant. A page served on this decision lists and counts only the rows that
// the share rule opens to a reader with no role.
func (d Decision) OnlyThroughPublicSetting() bool {
	return d.Allowed && d.Reason == ReasonPublicSetting
}

func allow(r Reason) Decision  { return Decision{Allowed: true, Reason: r} }
func refuse(r Reason) Decision { return Decision{Allowed: false, Reason: r} }

// Allows is the one policy. An action outside the set gives
// Decision{Allowed: false, Reason: ReasonNotModelled}.
func Allows(req Request) Decision {
	switch req.Action {
	case ActionRead:
		return allowsRead(req.Subject, req.Resource)
	case ActionMemberRead:
		return allowsMemberRead(req.Subject, req.Resource)
	case ActionReadShare:
		return allowsReadShare(req.Subject, req.Resource, req.Share)
	default:
		return refuse(ReasonNotModelled)
	}
}

func knownReadSetting(read schema.VillageCollectiveDataAccess) bool {
	return slices.Contains(schema.AllVillageCollectiveDataAccessPolicies, read)
}

// allowsRead is the member grant OR the public grant.
func allowsRead(s Subject, c Collective) Decision {
	if s.SignedIn && s.Standing == StandingMember && s.Authority == AuthorityOwner {
		return allow(ReasonOwnerAuthority)
	}
	if !knownReadSetting(c.Read) {
		return refuse(ReasonUnknownSetting)
	}
	if s.SignedIn && s.Standing == StandingMember {
		return allow(ReasonMemberStanding)
	}
	if c.Read == schema.VillageCollectiveDataAccessPublic {
		return allow(ReasonPublicSetting)
	}
	return refuse(refusalOfStanding(s))
}

// allowsMemberRead is the member grant alone.
func allowsMemberRead(s Subject, c Collective) Decision {
	if !s.SignedIn || s.Standing != StandingMember {
		return refuse(refusalOfStanding(s))
	}
	if s.Authority == AuthorityOwner {
		return allow(ReasonOwnerAuthority)
	}
	if !knownReadSetting(c.Read) {
		return refuse(ReasonUnknownSetting)
	}
	return allow(ReasonMemberStanding)
}

// allowsReadShare is the rule of one approved share. The SQL function
// collective_share_rule (migration 059) states the same rule.
func allowsReadShare(s Subject, c Collective, sh Share) Decision {
	if sh.Visibility != VisibilityShared && sh.Visibility != VisibilityPublic {
		return refuse(ReasonNotShared)
	}
	member := allowsMemberRead(s, c)
	if member.Allowed {
		return member
	}
	// The test of the read setting below stays ON PURPOSE, also for the
	// consent arm. The database never gives OpensToEveryReader true with a
	// setting that is not public, because the lookup of migration 058 tests
	// the same setting. This is defence in depth, not a rule of the product:
	// the policy is a truth function of its facts and does not trust where a
	// fact came from.
	if c.Read == schema.VillageCollectiveDataAccessPublic {
		if sh.Visibility == VisibilityPublic {
			return allow(ReasonPublicSetting)
		}
		if sh.OpensToEveryReader {
			return allow(ReasonPublicConsent)
		}
	}
	return member
}

// refusalOfStanding names why a subject that is not an accepted member is
// refused.
func refusalOfStanding(s Subject) Reason {
	switch {
	case !s.SignedIn:
		return ReasonNotSignedIn
	case s.Standing == StandingJoinRequest:
		return ReasonJoinRequest
	default:
		return ReasonNotAMember
	}
}

package handler

import (
	"errors"

	"github.com/peasant-labs/village/backend/internal/collectiveaccess"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
)

// The sharing log is one read of the share ledger for two audiences. This
// file holds what is certain of it today: who may read the log of a
// collective, the two audiences, and the answer until the read exists. Its
// request, its entry and its statement come with the wire contract.
// TODO: will implement as followup to #604 once village#502 is done, design contained in peasant-labs/polyrepo#37

// sharingLogAudience is the closed set of the readers of the sharing log.
type sharingLogAudience uint8

const (
	sharingLogAudienceUnset sharingLogAudience = iota
	// sharingLogForCollectiveOwner: the decided submissions of one collective,
	// for an owner of it (village#604).
	sharingLogForCollectiveOwner
	// sharingLogForAuthor: the submissions of the principal's own transcripts,
	// in each collective (village#52).
	sharingLogForAuthor
)

// errSharingLogNotBuilt is the answer of the log until its statement and its
// route are there.
var errSharingLogNotBuilt = errors.New("the sharing log is not built: its operation is not in the wire contract yet (village#604)")

// sharingLogDecision is the read_sharing_log decision for one principal.
func sharingLogDecision(signedIn bool, group sqlc.Group, role string) collectiveaccess.Decision {
	return collectiveaccess.Allows(collectiveaccess.ReadSharingLog(collectivePrincipal(signedIn, role), collectiveOf(group.DataAccess)))
}

// The log has no caller until its route exists. These references keep the
// three declarations above compiled and reachable for the unused-name check;
// delete them when the route calls sharingLogDecision.
var (
	_ = sharingLogDecision
	_ = errSharingLogNotBuilt
	_ = [...]sharingLogAudience{sharingLogAudienceUnset, sharingLogForCollectiveOwner, sharingLogForAuthor}
)

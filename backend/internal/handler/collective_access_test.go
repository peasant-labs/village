package handler

import (
	"bytes"
	_ "embed"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/peasant-labs/schema"
	"github.com/peasant-labs/village/backend/internal/collectiveaccess"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
	"gopkg.in/yaml.v3"
)

const collectiveReadRequestFile = "testdata/collective-read-request.yaml"

//go:embed testdata/collective-read-request.yaml
var collectiveReadRequestYAML []byte

var requiredCollectiveReadRequestCases = []string{
	"signed-out-without-a-row",
	"signed-out-row-is-ignored",
	"signed-in-without-a-row",
	"join-request",
	"contributor-is-a-member",
	"owner-under-a-stray-read-value",
	"stray-role",
	"empty-role",
	"share-signed-out-consented-shared",
	"share-member-private-not-opened",
	"share-stray-visibility-refuses",
	"share-signed-out-row-is-ignored",
}

type collectiveReadRequestCase struct {
	Name        string  `yaml:"name"`
	SignedIn    bool    `yaml:"signed_in"`
	Role        *string `yaml:"role"`
	ReadSetting string  `yaml:"read_setting"`
	Action      string  `yaml:"action"`
	// Visibility and Opens are read only for the share_read action.
	Visibility string `yaml:"visibility"`
	Opens      bool   `yaml:"opens"`
	Want       struct {
		SignedIn   bool   `yaml:"signed_in"`
		Standing   string `yaml:"standing"`
		Authority  string `yaml:"authority"`
		Read       string `yaml:"read"`
		Visibility string `yaml:"visibility"`
		Opens      bool   `yaml:"opens"`
	} `yaml:"want"`
}

var fixtureActions = map[string]collectiveaccess.Action{
	"read":        collectiveaccess.ActionRead,
	"member_read": collectiveaccess.ActionMemberRead,
	"share_read":  collectiveaccess.ActionReadShare,
}

// fixtureVisibilities maps want.visibility; "" is the zero Share of a request
// that is not a share read, and "outside" is a stored value outside the set.
var fixtureVisibilities = map[string]collectiveaccess.Visibility{
	"":        collectiveaccess.Visibility(0),
	"outside": collectiveaccess.Visibility(0),
	"private": collectiveaccess.VisibilityPrivate,
	"shared":  collectiveaccess.VisibilityShared,
	"public":  collectiveaccess.VisibilityPublic,
}

var fixtureStandings = map[string]collectiveaccess.Standing{
	"none":         collectiveaccess.StandingNone,
	"join_request": collectiveaccess.StandingJoinRequest,
	"member":       collectiveaccess.StandingMember,
}

var fixtureAuthorities = map[string]collectiveaccess.Authority{
	"none":  collectiveaccess.AuthorityNone,
	"owner": collectiveaccess.AuthorityOwner,
}

func TestCollectiveReadRequestBuildsThePolicyQuestion(t *testing.T) {
	var doc struct {
		Cases []collectiveReadRequestCase `yaml:"cases"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(collectiveReadRequestYAML))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("decode %s (an unknown key fails on purpose): %v", collectiveReadRequestFile, err)
	}
	var names []string
	for _, c := range doc.Cases {
		names = append(names, c.Name)
	}
	want := slices.Clone(requiredCollectiveReadRequestCases)
	slices.Sort(names)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("%s has cases %v, requiredCollectiveReadRequestCases requires exactly %v; add, restore or remove a case in both places on purpose", collectiveReadRequestFile, names, want)
	}
	for _, c := range doc.Cases {
		t.Run(c.Name, func(t *testing.T) {
			action, okA := fixtureActions[c.Action]
			standing, okS := fixtureStandings[c.Want.Standing]
			authority, okU := fixtureAuthorities[c.Want.Authority]
			visibility, okV := fixtureVisibilities[c.Want.Visibility]
			if !okA || !okS || !okU || !okV {
				t.Fatalf("case %q names an unknown action, standing, authority or visibility; use the keys of fixtureActions, fixtureStandings, fixtureAuthorities and fixtureVisibilities", c.Name)
			}
			var user *AuthUser
			if c.SignedIn {
				user = &AuthUser{ID: uuid.New()}
			}
			var member *sqlc.GroupMember
			if c.Role != nil {
				member = &sqlc.GroupMember{Role: *c.Role}
			}
			var got collectiveaccess.Request
			if action == collectiveaccess.ActionReadShare {
				role := ""
				if c.Role != nil {
					role = *c.Role
				}
				got = collectiveShareReadRequest(c.SignedIn, c.ReadSetting, role, c.Visibility, c.Opens)
			} else {
				got = collectiveReadRequest(user, sqlc.Group{DataAccess: c.ReadSetting}, member, action)
			}
			want := collectiveaccess.Request{
				Subject:  collectiveaccess.Subject{SignedIn: c.Want.SignedIn, Standing: standing, Authority: authority},
				Action:   action,
				Resource: collectiveaccess.Collective{Read: schema.VillageCollectiveDataAccess(c.Want.Read)},
				Share:    collectiveaccess.Share{Visibility: visibility, OpensToEveryReader: c.Want.Opens},
			}
			if got != want {
				t.Fatalf("collectiveReadRequest = %+v, want %+v", got, want)
			}
		})
	}
}

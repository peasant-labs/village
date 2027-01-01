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
	"share-member-private-not-allowed",
	"share-stray-visibility-refuses",
	"share-signed-out-row-is-ignored",
}

type collectiveReadRequestCase struct {
	Name        string  `yaml:"name"`
	SignedIn    bool    `yaml:"signed_in"`
	Role        *string `yaml:"role"`
	ReadSetting string  `yaml:"read_setting"`
	Action      string  `yaml:"action"`
	// Visibility and Consent are read only for the read_transcript action.
	Visibility string `yaml:"visibility"`
	Consent    bool   `yaml:"consent"`
	Want       struct {
		SignedIn   bool   `yaml:"signed_in"`
		Standing   string `yaml:"standing"`
		Authority  string `yaml:"authority"`
		Grant      string `yaml:"grant"`
		Read       string `yaml:"read"`
		Visibility string `yaml:"visibility"`
		Consent    bool   `yaml:"consent"`
	} `yaml:"want"`
}

// fixtureActions maps the action of a case to the action it names; the keys
// are the String of each action that the builders serve.
var fixtureActions = map[string]collectiveaccess.Action{
	collectiveaccess.ActionViewCollectivePage.String(): collectiveaccess.ActionViewCollectivePage,
	collectiveaccess.ActionReadRepositories.String():   collectiveaccess.ActionReadRepositories,
	collectiveaccess.ActionReadTranscript.String():     collectiveaccess.ActionReadTranscript,
}

// fixtureVisibilities maps want.visibility; "" is the zero Transcript of a
// request that reads no transcript, and "outside" is a stored value outside
// the set.
var fixtureVisibilities = map[string]collectiveaccess.Visibility{
	"":        collectiveaccess.Visibility(0),
	"outside": collectiveaccess.Visibility(0),
	"private": collectiveaccess.VisibilityPrivate,
	"shared":  collectiveaccess.VisibilityShared,
	"public":  collectiveaccess.VisibilityPublic,
}

// fixtureGrants maps want.grant.
var fixtureGrants = map[string]collectiveaccess.Grant{
	"none":                 collectiveaccess.GrantNone,
	"read_approved_shares": collectiveaccess.GrantReadApprovedShares,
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
			grant, okG := fixtureGrants[c.Want.Grant]
			if !okA || !okS || !okU || !okV || !okG {
				t.Fatalf("case %q names an unknown action, standing, authority, visibility or grant; use the keys of fixtureActions, fixtureStandings, fixtureAuthorities, fixtureVisibilities and fixtureGrants", c.Name)
			}
			var user *AuthUser
			if c.SignedIn {
				user = &AuthUser{ID: uuid.New()}
			}
			var member *sqlc.GroupMember
			if c.Role != nil {
				member = &sqlc.GroupMember{Role: *c.Role}
			}
			wantPrincipal := collectiveaccess.Principal{SignedIn: c.Want.SignedIn, Standing: standing, Authority: authority, Grant: grant}
			wantCollective := collectiveaccess.Collective{Read: schema.VillageCollectiveDataAccess(c.Want.Read)}
			var got, want collectiveaccess.Request
			switch action {
			case collectiveaccess.ActionReadTranscript:
				role := ""
				if c.Role != nil {
					role = *c.Role
				}
				got = collectiveaccess.ReadTranscript(collectivePrincipal(c.SignedIn, role), collectiveOf(c.ReadSetting), transcriptOf(c.Visibility), shareOf(c.Consent))
				want = collectiveaccess.ReadTranscript(wantPrincipal, wantCollective,
					collectiveaccess.Transcript{Visibility: visibility}, collectiveaccess.Share{HasPublicReadingConsent: c.Want.Consent})
			case collectiveaccess.ActionReadRepositories:
				got = collectiveaccess.ReadRepositories(collectivePrincipalOf(user, member), collectiveOf(c.ReadSetting))
				want = collectiveaccess.ReadRepositories(wantPrincipal, wantCollective)
			default:
				got = collectiveaccess.ViewCollectivePage(collectivePrincipalOf(user, member), collectiveOf(c.ReadSetting))
				want = collectiveaccess.ViewCollectivePage(wantPrincipal, wantCollective)
			}
			if got != want {
				t.Fatalf("the builders built %+v, want %+v", got, want)
			}
		})
	}
}

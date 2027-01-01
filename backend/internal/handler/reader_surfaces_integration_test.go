//go:build integration

package handler_test

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"gopkg.in/yaml.v3"

	"github.com/peasant-labs/redact"
	"github.com/peasant-labs/schema"
	schemaRoute "github.com/peasant-labs/schema/route"
	"github.com/peasant-labs/village/backend/internal/auth"
	"github.com/peasant-labs/village/backend/internal/config"
	"github.com/peasant-labs/village/backend/internal/database"
	"github.com/peasant-labs/village/backend/internal/database/sqlc"
	"github.com/peasant-labs/village/backend/internal/handler"
	"github.com/peasant-labs/village/backend/internal/router"
	"github.com/peasant-labs/village/backend/internal/storage"
)

// TestReaderSurfacesThroughProductionRouter reads every transcript surface as
// every kind of viewer, through router.New (the constructor the server uses),
// with real session tokens, on one migrated PostgreSQL database and the
// encrypted object store. Each world is seeded once. For each world and viewer
// it requires exactly the rows each list shows, the answer of each
// one-transcript read (a refusal equal to a missing id, an allowance that
// returns the row's own id), and that the batched id read, the pull list, the
// pull count and the one-transcript pull agree. Then each named case is
// compared with the answers the router gave.
//
// It is an external test package because the router imports this package.

//go:embed testdata/reader-surfaces.yaml
var readerSurfacesYAML []byte

// readerSurfacesFixturePath names the embedded fixture in failure messages.
const readerSurfacesFixturePath = "testdata/reader-surfaces.yaml"

// readerContentFixturePath is the canonical valid content document each row
// stores as its content.
const readerContentFixturePath = "testdata/contract/current/valid/content.json"

// readerContentTurn is the text of the content fixture's first turn. Each row
// appends its own marker to it.
const readerContentTurn = "fix the bug"

// readerContentMarker is the text only one row's content holds.
func readerContentMarker(id uuid.UUID) string { return "reader-surfaces-row-" + id.String() }

// readerGitHubIDBase starts the block of GitHub ids this test alone uses. A
// person's id is the base plus world index * 100 plus viewer index, so a run
// is deterministic and a row left by an aborted run is found and removed.
const readerGitHubIDBase int64 = 7_610_000_000

// readerViewer is who reads. Each world has its own person for each viewer.
type readerViewer string

const (
	readerSignedOut       readerViewer = "signed-out"
	readerNoRow           readerViewer = "no-row"
	readerJoinRequest     readerViewer = "join-request"
	readerInvitedMember   readerViewer = "invited-member"
	readerSelfJoiner      readerViewer = "self-joiner"
	readerCollectiveOwner readerViewer = "collective-owner"
	readerTranscriptOwner readerViewer = "transcript-owner"
)

// allReaderViewers is the closed set of viewers; the cells must cover it.
var allReaderViewers = []readerViewer{
	readerSignedOut, readerNoRow, readerJoinRequest, readerInvitedMember,
	readerSelfJoiner, readerCollectiveOwner, readerTranscriptOwner,
}

// readerDefaultRole is the role each viewer holds in every collective of a
// world that does not override it; a viewer absent here holds no row.
var readerDefaultRole = map[readerViewer]schema.VillageCollectiveRole{
	readerJoinRequest:     schema.VillageCollectiveRolePending,
	readerInvitedMember:   schema.VillageCollectiveRoleMember,
	readerSelfJoiner:      schema.VillageCollectiveRoleContributor,
	readerCollectiveOwner: schema.VillageCollectiveRoleOwner,
	readerTranscriptOwner: schema.VillageCollectiveRoleContributor,
}

// readerShareState is the status of a row's latest share attempt.
type readerShareState string

const (
	readerShareApproved  readerShareState = "approved"
	readerSharePending   readerShareState = "pending"
	readerShareRejected  readerShareState = "rejected"
	readerShareRetracted readerShareState = "retracted"
)

var allReaderShareStates = []readerShareState{readerShareApproved, readerSharePending, readerShareRejected, readerShareRetracted}

type readerVisibility string

const (
	readerVisibilityShared  readerVisibility = "shared"
	readerVisibilityPrivate readerVisibility = "private"
	readerVisibilityPublic  readerVisibility = "public"
)

var allReaderVisibilities = []readerVisibility{readerVisibilityShared, readerVisibilityPrivate, readerVisibilityPublic}

// readerConsentRecord says how the share attempt meets the consent record of
// the trigger trg_share_attempt_public_policy. Absent: the trigger runs and
// records consent from the collective's read setting at the insert. none: the
// attempt is inserted with the trigger off, as a row from before the record
// existed.
type readerConsentRecord string

const readerConsentRecordNone readerConsentRecord = "none"

type readerPullAnswer string

const (
	readerPullServed readerPullAnswer = "served"
	readerPullSignIn readerPullAnswer = "sign_in"
)

type readerRepositoryAnswer string

const (
	readerRepositoryAdmitted           readerRepositoryAnswer = "admitted"
	readerRepositoryMembershipRequired readerRepositoryAnswer = "membership_required"
	readerRepositoryUnknownSetting     readerRepositoryAnswer = "unknown_setting"
	readerRepositorySignIn             readerRepositoryAnswer = "sign_in"
)

// readerPendingAnswer is the answer of a collective's pending-review route.
type readerPendingAnswer string

const (
	readerPendingListed        readerPendingAnswer = "listed"
	readerPendingOwnerRequired readerPendingAnswer = "owner_required"
	readerPendingSignIn        readerPendingAnswer = "sign_in"
)

// readerPendingReview is the expected answer of GET /collectives/{id}/pending:
// for an owner, exactly the rows awaiting review.
type readerPendingReview struct {
	Answer readerPendingAnswer `yaml:"answer"`
	Rows   []readerRowName     `yaml:"rows"`
}

// readerRoute names an answer a named case can check.
type readerRoute string

const (
	readerRouteWeb            readerRoute = "web"
	readerRouteGlobal         readerRoute = "global"
	readerRoutePull           readerRoute = "pull"
	readerRoutePage           readerRoute = "page"
	readerRouteCanRead        readerRoute = "can_read"
	readerRoutePullCollective readerRoute = "pull_collective"
	readerRouteRepositories   readerRoute = "repositories"
	readerRoutePendingReview  readerRoute = "pending_review"
	// readerRouteCounts is the counts of a collective page, recorded as one
	// number when stats, the model sum and the contributor sum agree.
	readerRouteCounts readerRoute = "counts"
)

// readerRowName names a row of a world.
type readerRowName string

// readerCollectiveName names a collective of a world.
type readerCollectiveName string

// readerEarlierAttempt is an earlier attempt of the same pair: inserted as
// approved while the collective holds SubmittedUnder, then withdrawn the way
// UnshareTranscript withdraws an accepted contribution (a retracted attempt
// appended after it).
type readerEarlierAttempt struct {
	SubmittedUnder schema.VillageCollectiveDataAccess `yaml:"submitted_under"`
}

type readerShare struct {
	Collective readerCollectiveName `yaml:"collective"`
	State      readerShareState     `yaml:"state"`
	// SubmittedUnder is the read setting the collective holds when the
	// attempt is inserted; empty means the collective's final read setting.
	SubmittedUnder schema.VillageCollectiveDataAccess `yaml:"submitted_under"`
	// DecidedAfter inserts the attempt as pending and approves it after every
	// collective of the world holds its final read setting.
	DecidedAfter    bool                   `yaml:"decided_after"`
	ConsentRecord   readerConsentRecord    `yaml:"consent_record"`
	EarlierAttempts []readerEarlierAttempt `yaml:"earlier_attempts"`
}

// submittedUnder is the read setting in force when the share's own attempt is
// inserted.
func (s readerShare) submittedUnder(final schema.VillageCollectiveDataAccess) schema.VillageCollectiveDataAccess {
	if s.SubmittedUnder != "" {
		return s.SubmittedUnder
	}
	return final
}

type readerRow struct {
	Name       readerRowName    `yaml:"name"`
	Visibility readerVisibility `yaml:"visibility"`
	Shares     []readerShare    `yaml:"shares"`
}

type readerCollective struct {
	Name        readerCollectiveName               `yaml:"name"`
	ReadSetting schema.VillageCollectiveDataAccess `yaml:"read_setting"`
}

type readerWorld struct {
	Name        string                                                                 `yaml:"name"`
	Collectives []readerCollective                                                     `yaml:"collectives"`
	Rows        []readerRow                                                            `yaml:"rows"`
	Roles       map[readerViewer]map[readerCollectiveName]schema.VillageCollectiveRole `yaml:"roles"`
}

// roleOf is the viewer's stored role in one collective, and whether a row
// exists.
func (w readerWorld) roleOf(viewer readerViewer, collective readerCollectiveName) (schema.VillageCollectiveRole, bool) {
	if roles, overridden := w.Roles[viewer]; overridden {
		role, ok := roles[collective]
		return role, ok
	}
	role, ok := readerDefaultRole[viewer]
	return role, ok
}

// readerCounts is what the collective page counts: stats.total_transcripts,
// the sum of the model counts and the sum of the contributor counts.
type readerCounts struct {
	Stats        int `yaml:"stats"`
	Models       int `yaml:"models"`
	Contributors int `yaml:"contributors"`
}

// render is the recorded answer: one number when the three agree.
func (c readerCounts) render() string {
	if c.Stats == c.Models && c.Models == c.Contributors {
		return fmt.Sprint(c.Stats)
	}
	return fmt.Sprintf("stats=%d models=%d contributors=%d", c.Stats, c.Models, c.Contributors)
}

type readerCollectiveAnswer struct {
	CanRead      bool                   `yaml:"can_read"`
	Page         []readerRowName        `yaml:"page"`
	Counts       *readerCounts          `yaml:"counts"`
	PullIDs      []readerRowName        `yaml:"pull_ids"`
	Repositories readerRepositoryAnswer `yaml:"repositories"`
	// PendingReview is optional: when present, the pending-review route is
	// read for this collective.
	PendingReview *readerPendingReview `yaml:"pending_review"`
}

type readerCell struct {
	World       string                                          `yaml:"world"`
	Viewer      readerViewer                                    `yaml:"viewer"`
	Web         []readerRowName                                 `yaml:"web"`
	Global      []readerRowName                                 `yaml:"global"`
	Pull        readerPullAnswer                                `yaml:"pull"`
	PullIDs     []readerRowName                                 `yaml:"pull_ids"`
	Collectives map[readerCollectiveName]readerCollectiveAnswer `yaml:"collectives"`
}

func (c readerCell) name() string { return c.World + "/" + string(c.Viewer) }

type readerExpect struct {
	Cell       string               `yaml:"cell"`
	Route      readerRoute          `yaml:"route"`
	Collective readerCollectiveName `yaml:"collective"`
	Rows       *[]readerRowName     `yaml:"rows"`
	Answer     string               `yaml:"answer"`
}

func (e readerExpect) key() string { return answerKey(e.Cell, e.Route, e.Collective) }

// want renders the expected answer the way the driver records an actual one.
func (e readerExpect) want() string {
	if e.Rows != nil {
		return renderRows(*e.Rows)
	}
	return e.Answer
}

type readerNamedCase struct {
	Name   string         `yaml:"name"`
	Expect []readerExpect `yaml:"expect"`
}

type readerSurfacesFixture struct {
	Refusal struct {
		MembershipRequired string `yaml:"membership_required"`
		UnknownSetting     string `yaml:"unknown_setting"`
		SignIn             string `yaml:"sign_in"`
		NotLinked          string `yaml:"not_linked"`
		OwnerRequired      string `yaml:"owner_required"`
	} `yaml:"refusal"`
	GlobalLists []readerGlobalList `yaml:"global_lists"`
	Worlds      []readerWorld      `yaml:"worlds"`
	Cells       []readerCell       `yaml:"cells"`
	Cases       []readerNamedCase  `yaml:"cases"`
}

// readerGlobalFilter narrows a global list to the rows of one world.
type readerGlobalFilter string

const (
	readerGlobalByOwner      readerGlobalFilter = "owner"
	readerGlobalByRepository readerGlobalFilter = "repository"
)

// readerGlobalList is one global list surface that a world reads: its surface
// name, the filter that narrows it to the world and whether it is the grouped
// view.
type readerGlobalList struct {
	Route   string             `yaml:"route"`
	Filter  readerGlobalFilter `yaml:"filter"`
	Grouped bool               `yaml:"grouped"`
}

// requiredReaderGlobalLists is the deletion guard of global_lists.
var requiredReaderGlobalLists = []string{
	"flat list by owner", "grouped list by owner", "flat list by repository", "grouped list by repository",
}

// The deletion guards: the fixture's names must equal these exactly.
var requiredReaderWorlds = []string{
	"members-only", "contributors", "public", "stray-read-value", "pending-submission",
	"rejected-submission", "retracted-submission", "private-row-in-a-public-collective",
	"two-collectives-members-only-and-public", "two-collectives-stray-and-contributors",
	"two-collectives-both-allow", "owner-preview-pairing",
	"public-consent-mixed", "public-switched-back", "public-again", "two-collectives-consent-in-one",
	"public-no-consent-yet", "public-resubmitted",
}

var requiredReaderCases = []string{
	"self-joiner-of-a-members-only-collective-sees-no-list", "join-request-pulls-nothing-and-lists-nothing",
	"join-request-cannot-read-repositories", "unknown-read-value-admits-the-owner-and-an-invited-member",
	"stray-read-value-admits-the-owner-and-an-invited-member-on-each-surface", "signed-out-reads-only-a-public-collective",
	"stored-contributors-collective-is-unchanged", "invited-member-pulls-and-self-joiner-does-not",
	"global-lists-hide-a-pending-submission", "global-lists-hide-a-rejected-submission",
	"global-lists-keep-the-collective-owners-view", "collective-owner-still-previews",
	"global-lists-do-not-carry-collective-is-public", "repository-filter-follows-the-list-transcript-globally-row",
	"a-retracted-submission-allows-nothing", "a-private-row-with-an-approved-share-allows-no-read",
	"collective-owner-previews-a-private-row-on-the-web-only", "visible-ids-are-exact",
	"a-row-allowed-by-two-collectives-is-listed-once", "owner-preview-pairs-the-owner-with-the-share",
	"signed-out-reads-only-a-consented-share-of-a-public-collective", "approved-before-the-switch-stays-with-members",
	"switched-back-closes-the-public-alternatives", "public-again-allows-only-consented-submissions",
	"the-latest-attempt-decides", "signed-out-page-lists-only-allowed-transcripts-and-counts-them",
	"a-public-collective-with-no-allowed-transcript-shows-an-empty-page", "a-member-of-a-public-collective-lists-every-approved-row",
	"a-transcript-is-allowed-through-the-collective-that-holds-its-consent", "collective-is-public-reaches-no-pull-and-no-global-list",
}

func loadReaderSurfaces(t *testing.T) readerSurfacesFixture {
	t.Helper()
	var fixture readerSurfacesFixture
	decoder := yaml.NewDecoder(bytes.NewReader(readerSurfacesYAML))
	decoder.KnownFields(true)
	if err := decoder.Decode(&fixture); err != nil {
		t.Fatalf("decode %s (unknown fields are refused): %v", readerSurfacesFixturePath, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		t.Fatalf("%s must hold exactly one YAML document; remove what follows it (%v)", readerSurfacesFixturePath, err)
	}
	requireExactNames := func(kind string, got, want []string) {
		t.Helper()
		got, want = slices.Clone(got), slices.Clone(want)
		sort.Strings(got)
		sort.Strings(want)
		if !slices.Equal(got, want) {
			t.Fatalf("%s has %s %v, the driver's manifest requires exactly %v; change both together", readerSurfacesFixturePath, kind, got, want)
		}
	}
	worlds := map[string]readerWorld{}
	var worldNames, caseNames, cellNames, wantCells []string
	for _, world := range fixture.Worlds {
		worldNames = append(worldNames, world.Name)
		worlds[world.Name] = world
		requireWorldShape(t, world)
	}
	requireExactNames("worlds", worldNames, requiredReaderWorlds)
	for _, c := range fixture.Cases {
		caseNames = append(caseNames, c.Name)
	}
	requireExactNames("cases", caseNames, requiredReaderCases)
	cells := map[string]readerCell{}
	for _, cell := range fixture.Cells {
		cellNames = append(cellNames, cell.name())
		cells[cell.name()] = cell
	}
	for _, world := range requiredReaderWorlds {
		for _, viewer := range allReaderViewers {
			wantCells = append(wantCells, world+"/"+string(viewer))
		}
	}
	requireExactNames("cells", cellNames, wantCells)
	for _, cell := range fixture.Cells {
		requireCellShape(t, worlds[cell.World], cell)
	}
	for _, c := range fixture.Cases {
		if len(c.Expect) == 0 {
			t.Fatalf("case %s expects nothing; name the cell, route and answer it claims", c.Name)
		}
		for _, e := range c.Expect {
			cell, ok := cells[e.Cell]
			if !ok {
				t.Fatalf("case %s names the cell %s, which the fixture does not hold", c.Name, e.Cell)
			}
			requireExpectShape(t, c.Name, worlds[cell.World], e)
		}
	}
	var globalLists []string
	for _, spec := range fixture.GlobalLists {
		globalLists = append(globalLists, spec.Route)
	}
	wantGlobal := slices.Clone(requiredReaderGlobalLists)
	slices.Sort(globalLists)
	slices.Sort(wantGlobal)
	if !slices.Equal(globalLists, wantGlobal) {
		t.Fatalf("reader-surfaces.yaml global_lists %v, the driver requires exactly %v", globalLists, wantGlobal)
	}
	if fixture.Refusal.MembershipRequired == "" || fixture.Refusal.UnknownSetting == "" || fixture.Refusal.SignIn == "" || fixture.Refusal.NotLinked == "" || fixture.Refusal.OwnerRequired == "" {
		t.Fatalf("%s must state every refusal text", readerSurfacesFixturePath)
	}
	return fixture
}

func requireWorldShape(t *testing.T, world readerWorld) {
	t.Helper()
	collectives := map[readerCollectiveName]bool{}
	for _, collective := range world.Collectives {
		collectives[collective.Name] = true
	}
	if len(collectives) == 0 || len(world.Rows) == 0 {
		t.Fatalf("world %s needs at least one collective and one row", world.Name)
	}
	for _, row := range world.Rows {
		if !slices.Contains(allReaderVisibilities, row.Visibility) {
			t.Fatalf("world %s row %s: visibility %q is not shared, private or public", world.Name, row.Name, row.Visibility)
		}
		for _, share := range row.Shares {
			if !collectives[share.Collective] || !slices.Contains(allReaderShareStates, share.State) {
				t.Fatalf("world %s row %s: share %+v names an unknown collective or state", world.Name, row.Name, share)
			}
			if share.ConsentRecord != "" && share.ConsentRecord != readerConsentRecordNone {
				t.Fatalf("world %s row %s: consent_record %q is not none; omit it to let the trigger record consent", world.Name, row.Name, share.ConsentRecord)
			}
			if share.ConsentRecord == readerConsentRecordNone && (share.DecidedAfter || len(share.EarlierAttempts) > 0 || share.SubmittedUnder != "") {
				t.Fatalf("world %s row %s: a share with no consent record is inserted once, as the first attempt; it takes no submitted_under, decided_after or earlier_attempts", world.Name, row.Name)
			}
			if share.DecidedAfter && share.State != readerShareApproved {
				t.Fatalf("world %s row %s: decided_after approves the attempt; its state must be approved", world.Name, row.Name)
			}
			for _, setting := range append([]schema.VillageCollectiveDataAccess{share.SubmittedUnder}, func() []schema.VillageCollectiveDataAccess {
				var out []schema.VillageCollectiveDataAccess
				for _, earlier := range share.EarlierAttempts {
					if earlier.SubmittedUnder == "" {
						t.Fatalf("world %s row %s: an earlier attempt names no submitted_under", world.Name, row.Name)
					}
					out = append(out, earlier.SubmittedUnder)
				}
				return out
			}()...) {
				if setting != "" && !slices.Contains(schema.AllVillageCollectiveDataAccessPolicies, setting) {
					t.Fatalf("world %s row %s: submitted_under %q is not a contract read setting", world.Name, row.Name, setting)
				}
			}
		}
	}
	for viewer, roles := range world.Roles {
		if !slices.Contains(allReaderViewers, viewer) || viewer == readerSignedOut {
			t.Fatalf("world %s gives roles to %q, which is not a viewer that can hold a row", world.Name, viewer)
		}
		for collective, role := range roles {
			if !collectives[collective] || !slices.Contains(schema.AllVillageCollectiveRoles, role) {
				t.Fatalf("world %s: %s holds %q in %q; name a collective of the world and a contract role", world.Name, viewer, role, collective)
			}
		}
	}
}

func requireRowNames(t *testing.T, where string, world readerWorld, rows []readerRowName) {
	t.Helper()
	for _, name := range rows {
		if !slices.ContainsFunc(world.Rows, func(row readerRow) bool { return row.Name == name }) {
			t.Fatalf("%s names the row %q, which world %s does not hold", where, name, world.Name)
		}
	}
}

func requireCellShape(t *testing.T, world readerWorld, cell readerCell) {
	t.Helper()
	where := "cell " + cell.name()
	for surface, rows := range map[string][]readerRowName{"web": cell.Web, "global": cell.Global, "pull_ids": cell.PullIDs} {
		if rows == nil {
			t.Fatalf("%s/%s is missing; state it, [] for no row", cell.name(), surface)
		}
		requireRowNames(t, where, world, rows)
	}
	switch cell.Pull {
	case readerPullServed:
	case readerPullSignIn:
		if len(cell.PullIDs) != 0 {
			t.Fatalf("%s: a signed-out viewer cannot list pull rows", where)
		}
	default:
		t.Fatalf("%s: pull %q is not served or sign_in", where, cell.Pull)
	}
	if len(cell.Collectives) != len(world.Collectives) {
		t.Fatalf("%s states %d collectives; the world has %d", where, len(cell.Collectives), len(world.Collectives))
	}
	for _, collective := range world.Collectives {
		answer, ok := cell.Collectives[collective.Name]
		if !ok {
			t.Fatalf("%s states no answer for the collective %s", where, collective.Name)
		}
		if answer.Page == nil || answer.PullIDs == nil || answer.Counts == nil {
			t.Fatalf("%s/collectives/%s: page, pull_ids and counts are each required; one is missing", cell.name(), collective.Name)
		}
		requireRowNames(t, where, world, answer.Page)
		requireRowNames(t, where, world, answer.PullIDs)
		switch answer.Repositories {
		case readerRepositoryAdmitted, readerRepositoryMembershipRequired, readerRepositoryUnknownSetting, readerRepositorySignIn:
		default:
			t.Fatalf("%s: repositories %q is not a known answer", where, answer.Repositories)
		}
		if review := answer.PendingReview; review != nil {
			requireRowNames(t, where, world, review.Rows)
			switch review.Answer {
			case readerPendingListed:
			case readerPendingOwnerRequired, readerPendingSignIn:
				if len(review.Rows) != 0 {
					t.Fatalf("%s: a refused pending-review read lists no rows", where)
				}
			default:
				t.Fatalf("%s: pending_review answer %q is not a known answer", where, review.Answer)
			}
		}
	}
}

func requireExpectShape(t *testing.T, name string, world readerWorld, e readerExpect) {
	t.Helper()
	where := "case " + name
	perCollective := map[readerRoute]bool{readerRoutePage: true, readerRouteCanRead: true, readerRoutePullCollective: true,
		readerRouteRepositories: true, readerRoutePendingReview: true, readerRouteCounts: true}
	switch e.Route {
	case readerRouteWeb, readerRouteGlobal, readerRoutePull, readerRoutePage, readerRouteCanRead, readerRoutePullCollective,
		readerRouteRepositories, readerRoutePendingReview, readerRouteCounts:
	default:
		t.Fatalf("%s: route %q is not a known route", where, e.Route)
	}
	if perCollective[e.Route] != (e.Collective != "") {
		t.Fatalf("%s: route %s %s a collective", where, e.Route, map[bool]string{true: "needs", false: "takes no"}[perCollective[e.Route]])
	}
	if e.Collective != "" && !slices.ContainsFunc(world.Collectives, func(c readerCollective) bool { return c.Name == e.Collective }) {
		t.Fatalf("%s names the collective %s, which world %s does not hold", where, e.Collective, world.Name)
	}
	if (e.Rows != nil) == (e.Answer != "") {
		t.Fatalf("%s: an expect entry for %s %s gives exactly one of rows or answer", where, e.Cell, e.Route)
	}
	if e.Rows != nil {
		requireRowNames(t, where, world, *e.Rows)
	}
}

// seededReaderWorld is one world after seeding.
type seededReaderWorld struct {
	spec        readerWorld
	collectives map[readerCollectiveName]uuid.UUID
	rows        map[readerRowName]uuid.UUID
	names       map[string]readerRowName
	ownerLogin  string
	repository  string
	projectHash string
	people      map[readerViewer]uuid.UUID
	tokens      map[readerViewer]string
}

func TestReaderSurfacesThroughProductionRouter(t *testing.T) {
	fixture := loadReaderSurfaces(t)

	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("set TEST_DATABASE_URL to run the reader-surface proof through the production router")
	}
	ctx := context.Background()
	poolConfig, err := database.PoolConfig(databaseURL)
	if err != nil {
		t.Fatalf("build the pool config: %v", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		t.Skipf("cannot reach the test database: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := database.RunMigrations(pool); err != nil {
		t.Fatalf("run migrations: %v", err)
	}
	objects, err := storage.NewS3ObjectStore(&config.Config{S3Endpoint: os.Getenv("TEST_S3_ENDPOINT"), S3Bucket: os.Getenv("TEST_S3_BUCKET"),
		S3AccessKey: os.Getenv("TEST_S3_ACCESS_KEY"), S3SecretKey: os.Getenv("TEST_S3_SECRET_KEY"), S3UsePathStyle: true})
	if err != nil {
		t.Fatalf("construct the object store from TEST_S3_*: %v", err)
	}
	ring, err := config.ParseTranscriptKeyring(os.Getenv("TRANSCRIPT_KEK_ACTIVE_VERSION"), os.Getenv("TRANSCRIPT_KEK_KEYRING"))
	if err != nil {
		t.Fatalf("construct the keyring from TRANSCRIPT_KEK_*: %v", err)
	}
	blobs, err := storage.NewEncryptedTranscriptStore(objects, ring)
	if err != nil {
		t.Fatalf("construct the encrypted store: %v", err)
	}
	content, err := os.ReadFile(readerContentFixturePath)
	if err != nil {
		t.Fatalf("read the transcript content fixture: %v", err)
	}
	cfg := &config.Config{JWTSecret: "reader-surfaces-secret", FrontendURL: "https://app.example.com"}

	started := time.Now()
	removeReaderPeople(t, ctx, pool, readerGitHubIDBase, readerGitHubIDBase+int64(len(fixture.Worlds))*100)
	worlds := map[string]*seededReaderWorld{}
	for i, spec := range fixture.Worlds {
		worlds[spec.Name] = seedReaderWorld(t, ctx, pool, blobs, cfg, i, spec, content)
	}
	t.Logf("seeded %d worlds in %s", len(worlds), time.Since(started).Round(time.Millisecond))

	titles, err := redact.NewTitlePipeline()
	if err != nil {
		t.Fatalf("construct the title pipeline: %v", err)
	}
	routes := router.New(cfg, pool, blobs, titles)
	queries := sqlc.New(pool)

	assertions := 0
	answers := map[string]string{}
	t.Cleanup(func() { readerFailures.write(t) })
	for _, cell := range fixture.Cells {
		world := worlds[cell.World]
		t.Run(cell.name(), func(t *testing.T) {
			assertions += readCell(t, ctx, routes, queries, fixture, world, cell, answers)
		})
	}
	// The named cases hold their claims against what the router answered.
	for _, c := range fixture.Cases {
		t.Run("case/"+c.Name, func(t *testing.T) {
			for _, e := range c.Expect {
				got, ok := answers[e.key()]
				if !ok {
					t.Fatalf("case %s: no answer was recorded for %s; the cell did not read that route", c.Name, e.key())
				}
				if got != e.want() {
					t.Errorf("case %s: %s answered %s, the case claims %s", c.Name, e.key(), got, e.want())
				}
				assertions++
			}
		})
	}
	t.Logf("checked %d worlds x %d viewers and %d named cases, %d assertions, in %s",
		len(fixture.Worlds), len(allReaderViewers), len(fixture.Cases), assertions, time.Since(started).Round(time.Millisecond))
}

// removeReaderPeople deletes what an aborted earlier run left in this test's
// block of GitHub ids: their transcripts (as the system actor), the
// collectives they created, and the people.
func removeReaderPeople(t *testing.T, ctx context.Context, pool *pgxpool.Pool, low, high int64) {
	t.Helper()
	// The governance audit is append-only except under the maintenance escape
	// (app.audit_maintenance), which the teardown of every test uses; the rows
	// of the transcripts an aborted run left are removed the same way, before
	// the transcripts, while their ids can still be found.
	var leftover []uuid.UUID
	rows, err := pool.Query(ctx, `SELECT t.id FROM transcripts t JOIN users u ON u.id = t.owner_id WHERE u.github_id >= $1 AND u.github_id < $2`, low, high)
	if err != nil {
		t.Fatalf("find the transcripts an earlier run left: %v", err)
	}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			t.Fatalf("read a transcript an earlier run left: %v", err)
		}
		leftover = append(leftover, id)
	}
	rows.Close()
	if len(leftover) > 0 {
		purgeReaderAudit(t, ctx, pool, "left by an earlier run", leftover)
	}
	readerAsSystem(t, ctx, pool, `DELETE FROM transcripts WHERE owner_id IN (SELECT id FROM users WHERE github_id >= $1 AND github_id < $2)`, low, high)
	if _, err := pool.Exec(ctx, `DELETE FROM groups WHERE created_by IN (SELECT id FROM users WHERE github_id >= $1 AND github_id < $2)`, low, high); err != nil {
		t.Fatalf("remove the collectives an earlier run left: %v", err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM users WHERE github_id >= $1 AND github_id < $2`, low, high); err != nil {
		t.Fatalf("remove the people an earlier run left: %v", err)
	}
}

// seedReaderWorld writes one world: its collectives with their read settings,
// one person for each viewer with that viewer's role in each collective, and
// the rows with their content in the encrypted store and their share
// attempts. The cleanup is registered first and removes whatever was written.
func seedReaderWorld(t *testing.T, ctx context.Context, pool *pgxpool.Pool, blobs storage.TranscriptBlobStore,
	cfg *config.Config, index int, spec readerWorld, content []byte) *seededReaderWorld {
	t.Helper()
	world := &seededReaderWorld{spec: spec, people: map[readerViewer]uuid.UUID{}, tokens: map[readerViewer]string{},
		collectives: map[readerCollectiveName]uuid.UUID{}, rows: map[readerRowName]uuid.UUID{}, names: map[string]readerRowName{}}
	var descriptors []storage.BlobDescriptor
	t.Cleanup(func() {
		cleanup := context.Background()
		var rows []uuid.UUID
		for _, id := range world.rows {
			rows = append(rows, id)
		}
		var people []uuid.UUID
		for _, id := range world.people {
			people = append(people, id)
		}
		readerAsSystem(t, cleanup, pool, `DELETE FROM transcripts WHERE id = ANY($1)`, rows)
		for _, id := range world.collectives {
			if _, err := pool.Exec(cleanup, `DELETE FROM groups WHERE id = $1`, id); err != nil {
				t.Errorf("world %s: delete a collective: %v", spec.Name, err)
			}
		}
		if _, err := pool.Exec(cleanup, `DELETE FROM users WHERE id = ANY($1)`, people); err != nil {
			t.Errorf("world %s: delete the people: %v", spec.Name, err)
		}
		purgeReaderAudit(t, cleanup, pool, spec.Name, rows)
		for _, descriptor := range descriptors {
			if err := blobs.Delete(cleanup, descriptor); err != nil {
				t.Errorf("world %s: delete an encrypted transcript: %v", spec.Name, err)
			}
		}
	})

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	for v, viewer := range allReaderViewers {
		if viewer == readerSignedOut {
			continue
		}
		login := "rs-" + suffix + "-" + string(viewer)
		githubID := readerGitHubIDBase + int64(index)*100 + int64(v)
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO users (github_id, github_username, provider_user_id, is_discoverable)
			VALUES ($1, $2, $1::bigint::text, true) RETURNING id`, githubID, login).Scan(&id); err != nil {
			t.Fatalf("world %s: insert the %s: %v", spec.Name, viewer, err)
		}
		world.people[viewer] = id
		token, err := auth.CreateToken(cfg.JWTSecret, id, login)
		if err != nil {
			t.Fatalf("world %s: mint the %s's session: %v", spec.Name, viewer, err)
		}
		world.tokens[viewer] = token
		if viewer == readerTranscriptOwner {
			world.ownerLogin = login
		}
	}
	for _, collective := range spec.Collectives {
		creator := world.people[readerTranscriptOwner]
		for _, viewer := range allReaderViewers {
			if role, ok := spec.roleOf(viewer, collective.Name); ok && role == schema.VillageCollectiveRoleOwner {
				creator = world.people[viewer]
				break
			}
		}
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO groups (name, created_by) VALUES ($1, $2) RETURNING id`,
			"rs-"+suffix+"-"+spec.Name+"-"+string(collective.Name), creator).Scan(&id); err != nil {
			t.Fatalf("world %s: insert the collective %s: %v", spec.Name, collective.Name, err)
		}
		world.collectives[collective.Name] = id
		// A stray value is written the way an old row would hold it: plain SQL.
		if _, err := pool.Exec(ctx, `UPDATE groups SET data_access = $2 WHERE id = $1`, id, string(collective.ReadSetting)); err != nil {
			t.Fatalf("world %s: store the read setting %q of %s: %v", spec.Name, collective.ReadSetting, collective.Name, err)
		}
		for _, viewer := range allReaderViewers {
			role, ok := spec.roleOf(viewer, collective.Name)
			if !ok || viewer == readerSignedOut {
				continue
			}
			if _, err := pool.Exec(ctx, `INSERT INTO group_members (group_id, user_id, role, origin) VALUES ($1, $2, $3, 'legacy')`,
				id, world.people[viewer], string(role)); err != nil {
				t.Fatalf("world %s: add the %s to %s with role %s: %v", spec.Name, viewer, collective.Name, role, err)
			}
		}
	}

	world.repository = "rs-" + suffix
	world.projectHash = strings.Repeat("c", 52) + suffix
	for _, row := range spec.Rows {
		id := uuid.New()
		// Each row stores its own content: the first turn carries the row's
		// marker, so a route that served another row's blob is seen.
		marker := readerContentMarker(id)
		own := bytes.Replace(content, []byte(readerContentTurn), []byte(readerContentTurn+" "+marker), 1)
		if bytes.Equal(own, content) {
			t.Fatalf("%s no longer holds the turn %q that carries each row's marker", readerContentFixturePath, readerContentTurn)
		}
		descriptor, identity, err := blobs.Write(ctx, id, own)
		if err != nil {
			t.Fatalf("world %s: write the encrypted transcript %s: %v", spec.Name, row.Name, err)
		}
		descriptors = append(descriptors, descriptor)
		readerAsSystem(t, ctx, pool, `
			INSERT INTO transcripts (id, owner_id, local_id, title, visibility, model_provider, model_name, blob_key, blob_size_bytes,
			                         schema_version, content_hash, wrapped_data_key, encryption_algorithm, key_version,
			                         project_hash, project_name, git_remote)
			VALUES ($1, $2, $3, 'reader surfaces', $4, 'claude-code', 'model', $5, $6, '0.1.0', $7, $8, $9, $10, $11, $12, $13)`,
			id, world.people[readerTranscriptOwner], "reader-surfaces-"+id.String(), string(row.Visibility),
			string(descriptor.ObjectKey()), identity.PlaintextSize(), string(identity.Hash()), descriptor.WrappedDEK(),
			string(descriptor.Algorithm()), descriptor.KeyVersion(), world.projectHash, "rs-project-"+suffix,
			"github.com/"+world.repository+"/surfaces")
		world.rows[row.Name] = id
		world.names[id.String()] = row.Name
		for _, share := range row.Shares {
			seedReaderShare(t, ctx, pool, spec, world, row.Name, share)
		}
	}
	// Each share is in: every collective now takes its final read setting,
	// and a share decided after that is approved, as a moderator approves it.
	for _, collective := range spec.Collectives {
		storeReaderReadSetting(t, ctx, pool, spec.Name, world.collectives[collective.Name], collective)
	}
	for _, row := range spec.Rows {
		for _, share := range row.Shares {
			if !share.DecidedAfter {
				continue
			}
			tag, err := pool.Exec(ctx, `UPDATE transcript_share_attempts SET status = 'approved', decided_at = now()
				WHERE transcript_id = $1 AND group_id = $2 AND status = 'pending'`, world.rows[row.Name], world.collectives[share.Collective])
			if err != nil || tag.RowsAffected() != 1 {
				t.Fatalf("world %s: approve the pending share of %s in %s after the final read setting (%d rows): %v", spec.Name, row.Name, share.Collective, tag.RowsAffected(), err)
			}
		}
	}
	return world
}

// storeReaderReadSetting writes a read setting the way an old row would hold
// it: plain SQL, so a stray value is stored as it is (the column has no CHECK).
func storeReaderReadSetting(t *testing.T, ctx context.Context, pool *pgxpool.Pool, world string, id uuid.UUID, collective readerCollective) {
	t.Helper()
	setReaderReadSetting(t, ctx, pool, world, id, collective.Name, collective.ReadSetting)
}

func setReaderReadSetting(t *testing.T, ctx context.Context, pool *pgxpool.Pool, world string, id uuid.UUID,
	name readerCollectiveName, setting schema.VillageCollectiveDataAccess) {
	t.Helper()
	if _, err := pool.Exec(ctx, `UPDATE groups SET data_access = $2 WHERE id = $1`, id, string(setting)); err != nil {
		t.Fatalf("world %s: store the read setting %q of %s: %v", world, setting, name, err)
	}
}

// seedReaderShare writes the attempts of one share. The trigger of migration
// 058 records consent from the collective's read setting at each insert, so
// the setting is set first and the driver never writes the consent column.
// Order: each earlier attempt (approved under its setting, then withdrawn);
// then the share's own attempt under submitted_under (pending when it is
// decided after the final setting). A share with no consent record is
// inserted with the trigger off by the helper of the public-collective proof.
func seedReaderShare(t *testing.T, ctx context.Context, pool *pgxpool.Pool, spec readerWorld, world *seededReaderWorld,
	row readerRowName, share readerShare) {
	t.Helper()
	transcript, group := world.rows[row], world.collectives[share.Collective]
	final := schema.VillageCollectiveDataAccess("")
	for _, collective := range spec.Collectives {
		if collective.Name == share.Collective {
			final = collective.ReadSetting
		}
	}
	if share.ConsentRecord == readerConsentRecordNone {
		setReaderReadSetting(t, ctx, pool, spec.Name, group, share.Collective, final)
		handler.ShareBeforeConsentRecord(t, ctx, pool, pgtype.UUID{Bytes: transcript, Valid: true}, pgtype.UUID{Bytes: group, Valid: true}, string(share.State))
		return
	}
	insert := func(event int, status string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO transcript_share_attempts (transcript_id, group_id, event_num, status) VALUES ($1, $2, $3, $4)`,
			transcript, group, event, status); err != nil {
			t.Fatalf("world %s: record the %s attempt %d of %s in %s: %v", spec.Name, status, event, row, share.Collective, err)
		}
	}
	event := 1
	for _, earlier := range share.EarlierAttempts {
		setReaderReadSetting(t, ctx, pool, spec.Name, group, share.Collective, earlier.SubmittedUnder)
		insert(event, string(readerShareApproved))
		insert(event+1, string(readerShareRetracted))
		event += 2
	}
	setReaderReadSetting(t, ctx, pool, spec.Name, group, share.Collective, share.submittedUnder(final))
	status := string(share.State)
	if share.DecidedAfter {
		status = string(readerSharePending)
	}
	insert(event, status)
}

func purgeReaderAudit(t *testing.T, ctx context.Context, pool *pgxpool.Pool, world string, rows []uuid.UUID) {
	t.Helper()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Errorf("world %s: begin the audit purge: %v", world, err)
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SET LOCAL app.audit_maintenance = 'on'"); err != nil {
		t.Errorf("world %s: set the maintenance escape: %v", world, err)
		return
	}
	if _, err := tx.Exec(ctx, `DELETE FROM transcript_governance_events_audit WHERE transcript_id = ANY($1)`, rows); err != nil {
		t.Errorf("world %s: purge the audit rows: %v", world, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		t.Errorf("world %s: commit the audit purge: %v", world, err)
	}
}

func readerAsSystem(t *testing.T, ctx context.Context, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SELECT set_config('app.actor_id', $1, true), set_config('app.transcript_writer_version', '1', true)", database.SystemActorID); err != nil {
		t.Fatalf("declare the system actor: %v", err)
	}
	if _, err := tx.Exec(ctx, sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}
}

// readerFailureSet holds each failing answer as world, viewer and surface. A
// surface is the route label without its " of <row or collective>" suffix.
// When READER_SURFACES_FAILURES_TSV names a file, the test writes the sorted
// set there, one tab-separated line per answer: the run on a base commit that
// the comparison of the expected behaviour changes reads.
type readerFailureSet map[string]bool

var readerFailures = readerFailureSet{}

func (f readerFailureSet) add(world string, viewer readerViewer, route string) {
	if cut := strings.Index(route, " of "); cut >= 0 {
		route = route[:cut]
	}
	f[world+"\t"+string(viewer)+"\t"+route] = true
}

func (f readerFailureSet) write(t *testing.T) {
	t.Helper()
	target := os.Getenv("READER_SURFACES_FAILURES_TSV")
	if target == "" {
		return
	}
	lines := make([]string, 0, len(f))
	for line := range f {
		lines = append(lines, line)
	}
	sort.Strings(lines)
	body := strings.Join(lines, "\n")
	if body != "" {
		body += "\n"
	}
	if err := os.WriteFile(target, []byte(body), 0o600); err != nil {
		t.Errorf("write the failing answers to %s: %v", target, err)
	}
}

func answerKey(cell string, route readerRoute, collective readerCollectiveName) string {
	if collective == "" {
		return cell + " " + string(route)
	}
	return cell + " " + string(route) + " of " + string(collective)
}

func renderRows(rows []readerRowName) string {
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		names = append(names, string(row))
	}
	sort.Strings(names)
	return "[" + strings.Join(names, " ") + "]"
}

// readCell reads every route of one world as one viewer, records each answer
// for the named cases, and returns how many answers it compared.
func readCell(t *testing.T, ctx context.Context, routes http.Handler, queries *sqlc.Queries,
	fixture readerSurfacesFixture, world *seededReaderWorld, cell readerCell, answers map[string]string) int {
	t.Helper()
	token := world.tokens[cell.Viewer]
	serve := func(target string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, req)
		return rec
	}
	// where names a failing answer; it is called only on a failure, and it
	// records the failure as world, viewer and surface for the base
	// comparison.
	where := func(route string) string {
		readerFailures.add(world.spec.Name, cell.Viewer, route)
		return fmt.Sprintf("world %s, viewer %s, route %s", world.spec.Name, cell.Viewer, route)
	}
	// rowNames turns returned ids into row names; an id outside the world is
	// kept as itself so the mismatch shows it.
	rowNames := func(ids []string) []readerRowName {
		names := []readerRowName{}
		for _, id := range ids {
			if name, ok := world.names[id]; ok {
				names = append(names, name)
				continue
			}
			names = append(names, readerRowName("foreign:"+id))
		}
		return names
	}
	record := func(route readerRoute, collective readerCollectiveName, answer string) {
		// Routes of one kind must agree; when they do not, the recorded
		// answer lists each distinct one, so no named case can match it.
		key := answerKey(cell.name(), route, collective)
		previous, seen := answers[key]
		switch {
		case !seen:
			answers[key] = answer
		case previous == answer || strings.Contains(previous, " | "+answer+" |"):
		case strings.HasPrefix(previous, "disagreeing: |"):
			answers[key] = previous + " " + answer + " |"
		default:
			answers[key] = "disagreeing: | " + previous + " | " + answer + " |"
		}
	}
	checks := 0
	exact := func(route string, got []readerRowName, want []readerRowName) string {
		t.Helper()
		checks++
		seen := map[readerRowName]bool{}
		for _, row := range got {
			if seen[row] {
				t.Errorf("%s: listed the row %s more than once; a row is listed once however many collectives allow it", where(route), row)
			}
			seen[row] = true
		}
		rendered := renderRows(got)
		if expected := renderRows(want); rendered != expected {
			t.Errorf("%s: listed rows %s, want exactly %s", where(route), rendered, expected)
		}
		return rendered
	}
	path := func(build func(string) (string, error), id string) string {
		t.Helper()
		built, err := build(id)
		if err != nil {
			t.Fatalf("build a route path: %v", err)
		}
		return built
	}
	decode := func(route string, rec *httptest.ResponseRecorder, into any) bool {
		t.Helper()
		if rec.Code != http.StatusOK {
			t.Errorf("%s: answered %d %s, want 200", where(route), rec.Code, clip(rec.Body.String()))
			return false
		}
		if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
			t.Errorf("%s: decode the body: %v: %s", where(route), err, clip(rec.Body.String()))
			return false
		}
		return true
	}
	// oneTranscript reads a one-transcript route for a row. An allowed read
	// must return that row (idOf reads the id from the body; nil when the
	// body is the content document, which holds no row id). A refusal must
	// be the missing id's answer, byte for byte. It returns whether the read
	// was served.
	oneTranscript := func(route string, build func(string) (string, error), row readerRowName, allowed bool, owns func(body []byte, id string) string) bool {
		t.Helper()
		checks++
		id := world.rows[row].String()
		got := serve(path(build, id))
		label := route + " of " + string(row)
		if allowed {
			if got.Code != http.StatusOK {
				t.Errorf("%s: answered %d %s, want 200", where(label), got.Code, clip(got.Body.String()))
			} else if problem := owns(got.Body.Bytes(), id); problem != "" {
				t.Errorf("%s: answered 200 with %s", where(label), problem)
			}
			return got.Code == http.StatusOK
		}
		missing := serve(path(build, uuid.NewString()))
		if got.Code != http.StatusNotFound || missing.Code != got.Code || missing.Body.String() != got.Body.String() ||
			missing.Header().Get("Cache-Control") != got.Header().Get("Cache-Control") {
			t.Errorf("%s: answered %d %q, want the missing id's 404, which answered %d %q", where(label), got.Code, clip(got.Body.String()), missing.Code, clip(missing.Body.String()))
		}
		return got.Code == http.StatusOK
	}
	refusal := func(route string, rec *httptest.ResponseRecorder, status int, text string) {
		t.Helper()
		checks++
		var body struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if rec.Code != status || body.Error != text {
			t.Errorf("%s: answered %d %s, want %d with error %q", where(route), rec.Code, clip(rec.Body.String()), status, text)
		}
	}
	webID := func(body []byte, id string) string {
		var detail struct {
			Transcript struct {
				ID string `json:"id"`
			} `json:"transcript"`
		}
		_ = json.Unmarshal(body, &detail)
		if detail.Transcript.ID != id {
			return fmt.Sprintf("the id %q, want the row's id %s", detail.Transcript.ID, id)
		}
		return ""
	}
	pullID := func(body []byte, id string) string {
		var info struct {
			TranscriptID string `json:"transcriptId"`
		}
		_ = json.Unmarshal(body, &info)
		if info.TranscriptID != id {
			return fmt.Sprintf("the id %q, want the row's id %s", info.TranscriptID, id)
		}
		return ""
	}
	// ownContent requires the row's own marker in a content body.
	ownContent := func(body []byte, id string) string {
		if !bytes.Contains(body, []byte(readerContentMarker(uuid.MustParse(id)))) {
			return "content that does not carry this row's marker: " + clip(string(body))
		}
		return ""
	}

	// One transcript on the web, for every row, and the batched id read over
	// all rows of the world at once.
	var served []readerRowName
	var batch []pgtype.UUID
	for _, row := range world.spec.Rows {
		allowed := slices.Contains(cell.Web, row.Name)
		metadata := oneTranscript("web metadata", schemaRoute.VillageGetTranscriptMetadataPath, row.Name, allowed, webID)
		body := oneTranscript("web content", schemaRoute.VillageGetTranscriptContentPath, row.Name, allowed, ownContent)
		if metadata && body {
			served = append(served, row.Name)
		}
		batch = append(batch, pgtype.UUID{Bytes: world.rows[row.Name], Valid: true})
	}
	record(readerRouteWeb, "", renderRows(served))
	viewer := pgtype.UUID{}
	if id, ok := world.people[cell.Viewer]; ok {
		viewer = pgtype.UUID{Bytes: id, Valid: true}
	}
	readable, err := queries.ListReadableTranscriptIDs(ctx, sqlc.ListReadableTranscriptIDsParams{TranscriptIds: batch, ViewerID: viewer})
	if err != nil {
		t.Fatalf("%s: %v", where("ListReadableTranscriptIDs"), err)
	}
	var readableIDs []string
	for _, id := range readable {
		readableIDs = append(readableIDs, uuid.UUID(id.Bytes).String())
	}
	exact("ListReadableTranscriptIDs over every row (must equal the one-transcript web reads)", rowNames(readableIDs), cell.Web)
	// D2 directly: the page of ids equals the rows the one-transcript routes
	// served in this run, not only the fixture's expected rows, so a route that
	// weakens on its own is seen here too.
	exact("D2 ListReadableTranscriptIDs equals the served one-transcript reads", rowNames(readableIDs), served)

	// requireCount holds a list's count equal to the number of distinct rows
	// it lists.
	requireCount := func(route string, count int, ids []string) {
		t.Helper()
		checks++
		distinct := map[string]bool{}
		for _, id := range ids {
			distinct[id] = true
		}
		if count != len(distinct) {
			t.Errorf("%s: count %d, but the page lists %d distinct rows; the count and the list disagree", where(route), count, len(distinct))
		}
	}

	// The global lists, each narrowed to this world.
	list := schemaRoute.VillageListTranscripts.Pattern()
	for _, spec := range fixture.GlobalLists {
		global := struct {
			route   string
			target  string
			grouped bool
		}{route: spec.Route, grouped: spec.Grouped}
		query := url.Values{}
		if spec.Grouped {
			query.Set("view", "grouped")
		}
		switch spec.Filter {
		case readerGlobalByOwner:
			query.Set("owner", world.ownerLogin)
		case readerGlobalByRepository:
			query.Set("repo", world.repository)
		default:
			t.Fatalf("global list %q has filter %q; use owner or repository", spec.Route, spec.Filter)
		}
		global.target = list + "?" + query.Encode()
		var ids []string
		if global.grouped {
			var body schema.VillageSessionListPayload
			if !decode(global.route, serve(global.target), &body) {
				record(readerRouteGlobal, "", "failed "+global.route)
				continue
			}
			ids = sessionListIDs(body)
			requireCount(global.route, body.TotalItems, ids)
		} else {
			var body schema.VillageTranscriptListResponse
			if !decode(global.route, serve(global.target), &body) {
				record(readerRouteGlobal, "", "failed "+global.route)
				continue
			}
			for _, row := range body.Transcripts {
				ids = append(ids, row.Transcript.ID.String())
			}
			requireCount(global.route, body.Total, ids)
		}
		record(readerRouteGlobal, "", exact(global.route, rowNames(ids), cell.Global))
	}
	project, err := schemaRoute.VillageGetUserProjectPath(world.ownerLogin, world.projectHash)
	if err != nil {
		t.Fatal(err)
	}
	var projectPage struct {
		Transcripts []struct {
			ID string `json:"id"`
		} `json:"transcripts"`
	}
	if decode("project page", serve(project), &projectPage) {
		var ids []string
		for _, row := range projectPage.Transcripts {
			ids = append(ids, row.ID)
		}
		record(readerRouteGlobal, "", exact("project page", rowNames(ids), cell.Global))
	} else {
		record(readerRouteGlobal, "", "failed project page")
	}

	// The unfiltered pull: list and count, and the one-transcript pull, which
	// must agree with the list.
	pullList := schemaRoute.VillageListPullableTranscripts.Pattern()
	readPullList := func(route, target string, want []readerRowName) string {
		var body schema.PullListResponse
		if !decode(route, serve(target), &body) {
			return "failed " + route
		}
		var ids []string
		for _, row := range body.Transcripts {
			ids = append(ids, string(row.TranscriptID))
		}
		requireCount(route, body.Total, ids)
		return exact(route, rowNames(ids), want)
	}
	switch cell.Pull {
	case readerPullSignIn:
		refusal("pull list", serve(pullList), http.StatusUnauthorized, fixture.Refusal.SignIn)
		for _, row := range world.spec.Rows {
			id := world.rows[row.Name].String()
			refusal("pull metadata of "+string(row.Name), serve(path(schemaRoute.VillageGetPullTranscriptPath, id)), http.StatusUnauthorized, fixture.Refusal.SignIn)
			refusal("pull content of "+string(row.Name), serve(path(schemaRoute.VillageGetPullTranscriptContentPath, id)), http.StatusUnauthorized, fixture.Refusal.SignIn)
		}
		record(readerRoutePull, "", string(readerPullSignIn))
	case readerPullServed:
		record(readerRoutePull, "", readPullList("pull list", pullList, cell.PullIDs))
		for _, row := range world.spec.Rows {
			pulled := slices.Contains(cell.PullIDs, row.Name)
			oneTranscript("pull metadata (must agree with the pull list)", schemaRoute.VillageGetPullTranscriptPath, row.Name, pulled, pullID)
			oneTranscript("pull content (must agree with the pull list)", schemaRoute.VillageGetPullTranscriptContentPath, row.Name, pulled, ownContent)
		}
	}

	// Each collective: its page flat and grouped, the pull list filtered to
	// it, and its repository list and commits. No repository is linked, so an
	// admitted viewer's commits read answers "not linked".
	for _, collective := range world.spec.Collectives {
		id := world.collectives[collective.Name].String()
		want := cell.Collectives[collective.Name]
		label := func(route string) string { return route + " of " + string(collective.Name) }
		page := path(schemaRoute.VillageGetGroupPath, id)
		type counted struct {
			TranscriptCount int `json:"transcript_count"`
		}
		sum := func(items []counted) int {
			total := 0
			for _, item := range items {
				total += item.TranscriptCount
			}
			return total
		}
		var flat struct {
			CanRead     bool `json:"can_read"`
			Transcripts []struct {
				ID string `json:"id"`
			} `json:"transcripts"`
			Stats struct {
				TotalTranscripts int `json:"total_transcripts"`
			} `json:"stats"`
			Models       []counted `json:"models"`
			Contributors []counted `json:"contributors"`
		}
		var pageRows []readerRowName
		flatRead := decode(label("collective page"), serve(page), &flat)
		var counts readerCounts
		if flatRead {
			checks++
			if flat.CanRead != want.CanRead {
				t.Errorf("%s: can_read %v, want %v", where(label("collective page")), flat.CanRead, want.CanRead)
			}
			record(readerRouteCanRead, collective.Name, fmt.Sprint(flat.CanRead))
			var ids []string
			for _, row := range flat.Transcripts {
				ids = append(ids, row.ID)
			}
			pageRows = rowNames(ids)
			record(readerRoutePage, collective.Name, exact(label("collective page"), pageRows, want.Page))
			checks++
			counts = readerCounts{Stats: flat.Stats.TotalTranscripts, Models: sum(flat.Models), Contributors: sum(flat.Contributors)}
			if counts != *want.Counts {
				t.Errorf("%s: counts %+v, want %+v", where(label("collective page counts")), counts, *want.Counts)
			}
			record(readerRouteCounts, collective.Name, counts.render())
			// D1: each listed transcript of the page is served by the
			// one-transcript routes.
			for _, row := range pageRows {
				checks++
				if !slices.Contains(served, row) {
					t.Errorf("%s: the page lists %s, which the one-transcript routes refuse to this viewer", where(label("D1 listed transcript is served on the web")), row)
				}
			}
			// D4: in a world with one collective, for a page reader who is
			// neither the transcript owner nor an owner of the collective, the
			// page is exactly the readable transcripts with an approved share.
			role, hasRole := world.spec.roleOf(cell.Viewer, collective.Name)
			if len(world.spec.Collectives) == 1 && flat.CanRead && cell.Viewer != readerTranscriptOwner &&
				!(hasRole && role == schema.VillageCollectiveRoleOwner) {
				checks++
				var openApproved []readerRowName
				for _, row := range world.spec.Rows {
					if slices.Contains(served, row.Name) && slices.ContainsFunc(row.Shares, func(s readerShare) bool { return s.State == readerShareApproved }) {
						openApproved = append(openApproved, row.Name)
					}
				}
				if renderRows(pageRows) != renderRows(openApproved) {
					t.Errorf("%s: the page lists %s, the allowed transcripts with an approved share are %s", where(label("D4 page equals the allowed approved transcripts")), renderRows(pageRows), renderRows(openApproved))
				}
			}
		}
		var grouped struct {
			CanRead        bool                             `json:"can_read"`
			TranscriptList schema.VillageSessionListPayload `json:"transcriptList"`
		}
		if decode(label("collective page grouped"), serve(page+"?view=grouped"), &grouped) {
			checks++
			if grouped.CanRead != want.CanRead {
				t.Errorf("%s: can_read %v, want %v", where(label("collective page grouped")), grouped.CanRead, want.CanRead)
			}
			record(readerRouteCanRead, collective.Name, fmt.Sprint(grouped.CanRead))
			record(readerRoutePage, collective.Name, exact(label("collective page grouped"), rowNames(sessionListIDs(grouped.TranscriptList)), want.Page))
			// D3: when the page is readable, each count equals the number of
			// distinct rows of the page. The flat page carries no total.
			if flatRead && flat.CanRead {
				distinct := map[readerRowName]bool{}
				for _, row := range pageRows {
					distinct[row] = true
				}
				for name, got := range map[string]int{"stats.total_transcripts": counts.Stats, "the grouped total": grouped.TranscriptList.TotalItems,
					"the sum of the model counts": counts.Models, "the sum of the contributor counts": counts.Contributors} {
					checks++
					if got != len(distinct) {
						t.Errorf("%s: %s is %d, the page lists %d distinct rows", where(label("D3 counts equal the page rows")), name, got, len(distinct))
					}
				}
			}
		}
		filtered := pullList + "?collectives=" + id
		if cell.Pull == readerPullSignIn {
			refusal(label("pull list filtered"), serve(filtered), http.StatusUnauthorized, fixture.Refusal.SignIn)
			record(readerRoutePullCollective, collective.Name, string(readerPullSignIn))
		} else {
			record(readerRoutePullCollective, collective.Name, readPullList(label("pull list filtered"), filtered, want.PullIDs))
		}

		repositories := path(schemaRoute.VillageListGroupRepositoriesPath, id)
		commits, err := schemaRoute.VillageListGroupRepositoryCommitsPath(id, world.repository, "surfaces")
		if err != nil {
			t.Fatal(err)
		}
		listAnswer, commitsAnswer := serve(repositories), serve(commits)
		switch want.Repositories {
		case readerRepositoryAdmitted:
			checks++
			if listAnswer.Code != http.StatusOK {
				t.Errorf("%s: answered %d %s, want 200", where(label("repository list")), listAnswer.Code, clip(listAnswer.Body.String()))
			}
			refusal(label("repository commits"), commitsAnswer, http.StatusNotFound, fixture.Refusal.NotLinked)
		case readerRepositoryMembershipRequired:
			refusal(label("repository list"), listAnswer, http.StatusForbidden, fixture.Refusal.MembershipRequired)
			refusal(label("repository commits"), commitsAnswer, http.StatusForbidden, fixture.Refusal.MembershipRequired)
		case readerRepositoryUnknownSetting:
			refusal(label("repository list"), listAnswer, http.StatusForbidden, fixture.Refusal.UnknownSetting)
			refusal(label("repository commits"), commitsAnswer, http.StatusForbidden, fixture.Refusal.UnknownSetting)
		case readerRepositorySignIn:
			refusal(label("repository list"), listAnswer, http.StatusUnauthorized, fixture.Refusal.SignIn)
			refusal(label("repository commits"), commitsAnswer, http.StatusUnauthorized, fixture.Refusal.SignIn)
		}
		record(readerRouteRepositories, collective.Name, classifyRepositoryAnswer(fixture, listAnswer))
		if review := want.PendingReview; review != nil {
			pending := serve(page + "/pending")
			label := label("pending review")
			switch review.Answer {
			case readerPendingListed:
				var entries []struct {
					TranscriptID string `json:"transcript_id"`
				}
				if decode(label, pending, &entries) {
					var ids []string
					for _, entry := range entries {
						ids = append(ids, entry.TranscriptID)
					}
					exact(label, rowNames(ids), review.Rows)
				}
			case readerPendingOwnerRequired:
				refusal(label, pending, http.StatusForbidden, fixture.Refusal.OwnerRequired)
			case readerPendingSignIn:
				refusal(label, pending, http.StatusUnauthorized, fixture.Refusal.SignIn)
			}
			record(readerRoutePendingReview, collective.Name, classifyPendingAnswer(fixture, pending, rowNames))
		}
	}
	return checks
}

// classifyPendingAnswer names the answer the pending-review route gave: the
// listed rows for an owner, or the refusal in the fixture's vocabulary.
func classifyPendingAnswer(fixture readerSurfacesFixture, rec *httptest.ResponseRecorder, rowNames func([]string) []readerRowName) string {
	var body struct {
		Error string `json:"error"`
	}
	switch {
	case rec.Code == http.StatusOK:
		var entries []struct {
			TranscriptID string `json:"transcript_id"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil {
			return "undecodable " + clip(rec.Body.String())
		}
		var ids []string
		for _, entry := range entries {
			ids = append(ids, entry.TranscriptID)
		}
		return renderRows(rowNames(ids))
	case rec.Code == http.StatusForbidden && json.Unmarshal(rec.Body.Bytes(), &body) == nil && body.Error == fixture.Refusal.OwnerRequired:
		return string(readerPendingOwnerRequired)
	case rec.Code == http.StatusUnauthorized:
		return string(readerPendingSignIn)
	}
	return fmt.Sprintf("status %d %s", rec.Code, clip(rec.Body.String()))
}

// classifyRepositoryAnswer names the answer the repository list gave, in the
// fixture's vocabulary, for the named cases.
func classifyRepositoryAnswer(fixture readerSurfacesFixture, rec *httptest.ResponseRecorder) string {
	var body struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	switch {
	case rec.Code == http.StatusOK:
		return string(readerRepositoryAdmitted)
	case rec.Code == http.StatusForbidden && body.Error == fixture.Refusal.MembershipRequired:
		return string(readerRepositoryMembershipRequired)
	case rec.Code == http.StatusForbidden && body.Error == fixture.Refusal.UnknownSetting:
		return string(readerRepositoryUnknownSetting)
	case rec.Code == http.StatusUnauthorized:
		return string(readerRepositorySignIn)
	}
	return fmt.Sprintf("status %d %s", rec.Code, clip(rec.Body.String()))
}

func sessionListIDs(list schema.VillageSessionListPayload) []string {
	var ids []string
	for _, item := range list.Items {
		if item.Transcript != nil {
			ids = append(ids, string(item.Transcript.Session.ID))
		}
	}
	return ids
}

// clip keeps a failure message readable when a response body is long.
func clip(body string) string {
	const limit = 240
	if len(body) <= limit {
		return body
	}
	return body[:limit] + "..."
}

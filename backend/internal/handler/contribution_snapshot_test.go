package handler

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/peasant-labs/schema"
)

// contributionSnapshotUnitPath names the embedded fixture in failure messages.
const contributionSnapshotUnitPath = "testdata/contribution-snapshot-unit.yaml"

//go:embed testdata/contribution-snapshot-unit.yaml
var contributionSnapshotUnitYAML []byte

type contributionSnapshotUnitFixture struct {
	Capacity []struct {
		Name       string `yaml:"name"`
		Configured int    `yaml:"configured"`
		PoolMax    int32  `yaml:"pool_max"`
		Want       int    `yaml:"want"`
	} `yaml:"capacity"`
	Classify []struct {
		Name      string `yaml:"name"`
		Error     string `yaml:"error"`
		SQLState  string `yaml:"sqlstate"`
		Wrapped   bool   `yaml:"wrapped"`
		TimeBound bool   `yaml:"time_bound"`
	} `yaml:"classify"`
	LikeEscape []struct {
		Name string `yaml:"name"`
		In   string `yaml:"in"`
		Want string `yaml:"want"`
	} `yaml:"like_escape"`
	ProjectNames struct {
		DisplayNames map[string]string `yaml:"display_names"`
		Cases        []struct {
			Name string   `yaml:"name"`
			Q    string   `yaml:"q"`
			Want []string `yaml:"want"`
		} `yaml:"cases"`
	} `yaml:"project_names"`
}

// requiredContributionSnapshotUnitCases names, per section, the cases the
// fixture must keep.
var requiredContributionSnapshotUnitCases = map[string][]string{
	"capacity": {
		"unset_is_a_quarter_of_the_pool", "unset_on_a_small_pool_is_at_least_one",
		"unset_on_a_large_pool_is_at_most_four", "a_negative_value_is_unset", "a_configured_value_is_taken_as_given",
	},
	"classify": {
		"deadline", "wrapped_deadline", "statement_timeout", "lock_timeout", "a_cancelled_request_is_not_a_time_bound",
		"another_postgres_error_is_not_a_time_bound",
	},
	"like_escape": {"percent_is_escaped", "underscore_is_escaped", "backslash_is_escaped"},
	"project_names": {
		"matching_ignores_case_and_sorts", "a_percent_sign_is_literal_text", "no_query_matches_no_project",
	},
}

func loadContributionSnapshotUnitFixture(t *testing.T) contributionSnapshotUnitFixture {
	t.Helper()
	fixture, err := decodeFixtureDocument[contributionSnapshotUnitFixture](contributionSnapshotUnitYAML)
	if err != nil {
		t.Fatalf("%s: %v", contributionSnapshotUnitPath, err)
	}
	present := map[string]map[string]bool{
		"capacity": {}, "classify": {}, "like_escape": {}, "project_names": {},
	}
	for _, c := range fixture.Capacity {
		present["capacity"][c.Name] = true
	}
	for _, c := range fixture.Classify {
		present["classify"][c.Name] = true
	}
	for _, c := range fixture.LikeEscape {
		present["like_escape"][c.Name] = true
	}
	for _, c := range fixture.ProjectNames.Cases {
		present["project_names"][c.Name] = true
	}
	for section, names := range requiredContributionSnapshotUnitCases {
		requireFixtureNames(t, contributionSnapshotUnitPath+" "+section, present[section], names)
	}
	return fixture
}

func TestContributionSnapshotCapacityDefault(t *testing.T) {
	for _, c := range loadContributionSnapshotUnitFixture(t).Capacity {
		if got := contributionSnapshotCapacity(c.Configured, c.PoolMax); got != c.Want {
			t.Errorf("%s: capacity(configured %d, pool %d) = %d, want %d", c.Name, c.Configured, c.PoolMax, got, c.Want)
		}
	}
}

func TestContributionSnapshotDeadlineDefault(t *testing.T) {
	if got := contributionSnapshotDeadline(0); got != 15*time.Second {
		t.Errorf("unset deadline = %v, want 15s", got)
	}
	if got := contributionSnapshotDeadline(-time.Second); got != 15*time.Second {
		t.Errorf("negative deadline = %v, want the 15s default", got)
	}
	if got := contributionSnapshotDeadline(3 * time.Second); got != 3*time.Second {
		t.Errorf("configured deadline = %v, want 3s", got)
	}
}

func TestContributionSnapshotGateBoundsViewerAndInstance(t *testing.T) {
	var gate contributionSnapshotGate
	ctx := context.Background()
	alice, bob, carol := uuid.New(), uuid.New(), uuid.New()

	releaseAlice, ok := gate.acquire(ctx, alice, 2, time.Second)
	if !ok {
		t.Fatal("the first snapshot was refused")
	}
	if _, ok := gate.acquire(ctx, alice, 2, 20*time.Millisecond); ok {
		t.Fatal("a second concurrent snapshot for one viewer was admitted")
	}
	releaseBob, ok := gate.acquire(ctx, bob, 2, time.Second)
	if !ok {
		t.Fatal("another viewer was refused while the instance had a free slot")
	}
	if _, ok := gate.acquire(ctx, carol, 2, 20*time.Millisecond); ok {
		t.Fatal("a snapshot beyond the instance bound was admitted")
	}
	// A refused attempt must not leave the viewer's own slot taken.
	releaseAlice()
	releaseCarol, ok := gate.acquire(ctx, carol, 2, time.Second)
	if !ok {
		t.Fatal("a freed instance slot was not reusable; the refused attempt leaked state")
	}
	releaseBob()
	releaseCarol()
	again, ok := gate.acquire(ctx, alice, 2, time.Second)
	if !ok {
		t.Fatal("the viewer could not snapshot again after releasing")
	}
	again()

	gate.mu.Lock()
	defer gate.mu.Unlock()
	if len(gate.viewers) != 0 {
		t.Errorf("%d viewer slots outlive their snapshots; the map must not grow with every viewer ever seen", len(gate.viewers))
	}
}

func TestContributionSnapshotGateRefusesACancelledWait(t *testing.T) {
	var gate contributionSnapshotGate
	viewer := uuid.New()
	release, ok := gate.acquire(context.Background(), viewer, 1, time.Second)
	if !ok {
		t.Fatal("setup acquire refused")
	}
	defer release()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, ok := gate.acquire(ctx, uuid.New(), 1, time.Minute); ok {
		t.Fatal("a cancelled request was admitted")
	}
}

func TestContributionSnapshotGateReleaseIsIdempotent(t *testing.T) {
	var gate contributionSnapshotGate
	viewer := uuid.New()
	release, ok := gate.acquire(context.Background(), viewer, 1, time.Second)
	if !ok {
		t.Fatal("setup acquire refused")
	}
	release()
	release()
	second, ok := gate.acquire(context.Background(), viewer, 1, time.Second)
	if !ok {
		t.Fatal("a double release broke the gate")
	}
	if _, ok := gate.acquire(context.Background(), uuid.New(), 1, 20*time.Millisecond); ok {
		t.Fatal("a double release freed a slot that is still held; the instance bound is now void")
	}
	second()
}

func TestContributionSnapshotGateNeverExceedsTheBoundUnderLoad(t *testing.T) {
	var gate contributionSnapshotGate
	const capacity = 3
	var inside, peak, admitted, refused atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release, ok := gate.acquire(context.Background(), uuid.New(), capacity, 200*time.Millisecond)
			if !ok {
				refused.Add(1)
				return
			}
			admitted.Add(1)
			now := inside.Add(1)
			for {
				seen := peak.Load()
				if now <= seen || peak.CompareAndSwap(seen, now) {
					break
				}
			}
			time.Sleep(2 * time.Millisecond)
			inside.Add(-1)
			release()
		}()
	}
	wg.Wait()
	if peak.Load() > capacity {
		t.Fatalf("%d snapshots ran at once, bound is %d", peak.Load(), capacity)
	}
	if admitted.Load() == 0 {
		t.Fatal("nothing was ever admitted")
	}
}

// snapshotFixtureErrors maps each error a classify case can name to the
// error it builds. A "postgres" case carries its SQLSTATE in the fixture.
var snapshotFixtureErrors = map[string]func(sqlstate string) error{
	"nil":       func(string) error { return nil },
	"deadline":  func(string) error { return context.DeadlineExceeded },
	"cancelled": func(string) error { return context.Canceled },
	"plain":     func(string) error { return errors.New("boom") },
	"postgres":  func(sqlstate string) error { return &pgconn.PgError{Code: sqlstate, Message: "from the fixture"} },
}

// snapshotFixtureError builds the error a classify case names.
func snapshotFixtureError(t *testing.T, kind, sqlstate string, wrapped bool) error {
	t.Helper()
	build, ok := snapshotFixtureErrors[kind]
	if !ok {
		t.Fatalf("classify case names the error %q, which %s does not define", kind, contributionSnapshotUnitPath)
	}
	err := build(sqlstate)
	if err != nil && wrapped {
		err = fmt.Errorf("read: %w", err)
	}
	return err
}

func TestClassifyContributionSnapshotError(t *testing.T) {
	for _, c := range loadContributionSnapshotUnitFixture(t).Classify {
		code, ok := classifyContributionSnapshotError(snapshotFixtureError(t, c.Error, c.SQLState, c.Wrapped))
		switch {
		case c.TimeBound && (!ok || code != schema.VillageContributionErrorSnapshotTimeout):
			t.Errorf("%s: classified as %q, %v; want %s", c.Name, code, ok, schema.VillageContributionErrorSnapshotTimeout)
		case !c.TimeBound && ok:
			t.Errorf("%s: classified as %q; only a time bound is a snapshot refusal", c.Name, code)
		}
	}
}

func snapshotID(b byte) [16]byte {
	var id [16]byte
	id[0] = b
	id[15] = b
	return id
}

func TestContributionSnapshotSetWritesCompactSortedJSON(t *testing.T) {
	var set contributionSnapshotSet
	project := strings.Repeat("a", 64)
	other := strings.Repeat("b", 64)
	root, helper, bare := snapshotID(0x20), snapshotID(0x10), snapshotID(0x30)
	// Added out of order on purpose: the output must be sorted by id.
	set.addRecord(root, [16]byte{}, false, []byte(project), []byte("shared"), []byte("approved"), []byte("fix the importer"))
	set.addRecord(helper, root, true, []byte(other), []byte("public"), []byte("pending"), []byte("helper"))
	set.addRecord(bare, [16]byte{}, false, []byte(project), []byte("private"), nil, nil)
	if set.Len() != 3 {
		t.Fatalf("Len = %d, want 3", set.Len())
	}

	var out bytes.Buffer
	group := uuid.NewString()
	if err := set.writeJSON(&out, group, project); err != nil {
		t.Fatal(err)
	}
	var got struct {
		GroupID     string `json:"group_id"`
		ProjectHash string `json:"project_hash"`
		Count       int    `json:"count"`
		Records     []map[string]any
	}
	raw := out.Bytes()
	var generic map[string]json.RawMessage
	if err := json.Unmarshal(raw, &generic); err != nil {
		t.Fatalf("the output is not JSON: %v\n%s", err, raw)
	}
	if len(generic) != 4 {
		t.Errorf("envelope keys = %d, want exactly group_id, project_hash, records, count: %s", len(generic), raw)
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(generic["records"], &got.Records); err != nil {
		t.Fatal(err)
	}
	if got.GroupID != group || got.ProjectHash != project || got.Count != 3 || len(got.Records) != 3 {
		t.Fatalf("envelope = %+v", got)
	}
	wantOrder := []string{uuid.UUID(helper).String(), uuid.UUID(root).String(), uuid.UUID(bare).String()}
	for i, record := range got.Records {
		if record["id"] != wantOrder[i] {
			t.Errorf("record %d id = %v, want %s (sorted by id)", i, record["id"], wantOrder[i])
		}
	}
	h := got.Records[0]
	if h["title"] != "helper" || h["visibility"] != string(schema.VillageTranscriptVisibilityPublic) || h["latest_status"] != string(schema.VillageShareStatusPending) || h["project_hash"] != other ||
		h["parent_transcript_id"] != uuid.UUID(root).String() || len(h) != 6 {
		t.Errorf("helper record = %v", h)
	}
	r := got.Records[1]
	if _, has := r["parent_transcript_id"]; has || r["title"] != "fix the importer" || len(r) != 5 {
		t.Errorf("a root must omit parent_transcript_id and carry exactly five fields: %v", r)
	}
	b := got.Records[2]
	if _, has := b["latest_status"]; has || len(b) != 4 {
		t.Errorf("a record with no attempt must omit latest_status and carry exactly four fields: %v", b)
	}
	// An untitled session still states its title, as null: the contract
	// requires the field so a client can always name what it asks consent for.
	if title, has := b["title"]; !has || title != nil {
		t.Errorf("an untitled record must write title as null: %v", b)
	}
	if n := bytes.Count(raw, []byte("null")); n != 1 {
		t.Errorf("the compact form writes null only for a missing title, got %d nulls: %s", n, raw)
	}
}

func TestContributionSnapshotSetEmptyAndEscaping(t *testing.T) {
	var empty contributionSnapshotSet
	var out bytes.Buffer
	if err := empty.writeJSON(&out, "g", strings.Repeat("c", 64)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"records":[]`) || !strings.Contains(out.String(), `"count":0`) {
		t.Errorf("an empty set must be an empty array and a zero count: %s", out.String())
	}

	var odd contributionSnapshotSet
	odd.addRecord(snapshotID(1), [16]byte{}, false, []byte(`p"q`), []byte("sh\\ared"), []byte("ap\"proved\n"), []byte("say \"hi\"\n<b>\u2028\\"))
	out.Reset()
	if err := odd.writeJSON(&out, "g", "p"); err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Records []struct {
			Title        string `json:"title"`
			Visibility   string `json:"visibility"`
			LatestStatus string `json:"latest_status"`
			ProjectHash  string `json:"project_hash"`
		} `json:"records"`
	}
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatalf("unsafe text broke the JSON: %v\n%s", err, out.String())
	}
	if r := decoded.Records[0]; r.Title != "say \"hi\"\n<b>\u2028\\" || r.Visibility != "sh\\ared" || r.LatestStatus != "ap\"proved\n" || r.ProjectHash != `p"q` {
		t.Errorf("round trip = %+v", r)
	}
}

// The size check encodes through the same writer that sends the body, so the
// limit is exact: a limit of the body's own length fits and one byte less does
// not.
func TestContributionSnapshotSetFitsIsExactAtTheLimit(t *testing.T) {
	var set contributionSnapshotSet
	project := strings.Repeat("e", 64)
	root := snapshotID(0x40)
	set.addRecord(root, [16]byte{}, false, []byte(project), []byte("shared"), []byte("approved"), []byte("a title"))
	set.addRecord(snapshotID(0x41), root, true, []byte(project), []byte("private"), nil, nil)
	group := uuid.NewString()

	var out bytes.Buffer
	if err := set.writeJSON(&out, group, project); err != nil {
		t.Fatal(err)
	}
	size := out.Len()
	for _, limit := range []int{size, size + 1} {
		if ok, err := set.fits(group, project, limit); err != nil || !ok {
			t.Errorf("a %d-byte body against a %d-byte limit: fits = %v, err = %v, want it to fit", size, limit, ok, err)
		}
	}
	for _, limit := range []int{size - 1, 1} {
		if ok, err := set.fits(group, project, limit); err != nil || ok {
			t.Errorf("a %d-byte body against a %d-byte limit: fits = %v, err = %v, want a refusal", size, limit, ok, err)
		}
	}
}

// Titles are the part of a record a session sizes, so a set bounded by the byte
// limit stops keeping records once its titles alone pass it: such a body cannot
// fit, the set is refused whole, and it still reports every session it read.
func TestContributionSnapshotSetStopsKeepingTitlesPastTheLimit(t *testing.T) {
	project := []byte(strings.Repeat("f", 64))
	title := []byte(strings.Repeat("x", 100))
	set := contributionSnapshotSet{titleLimit: 250}
	for i := 0; i < 5; i++ {
		set.addRecord(snapshotID(byte(0x50+i)), [16]byte{}, false, project, []byte("private"), nil, title)
	}
	if set.Len() != 5 {
		t.Errorf("Len = %d, want every session read, 5", set.Len())
	}
	if !set.overflowed || len(set.records) != 0 || len(set.titles) != 0 {
		t.Errorf("an overflowed set must hold nothing: overflowed = %v, records = %d, title bytes = %d",
			set.overflowed, len(set.records), len(set.titles))
	}
	if ok, err := set.fits("g", string(project), 1<<20); err != nil || ok {
		t.Errorf("an overflowed set must never fit: fits = %v, err = %v", ok, err)
	}

	under := contributionSnapshotSet{titleLimit: 250}
	under.addRecord(snapshotID(0x60), [16]byte{}, false, project, []byte("private"), nil, title)
	under.addRecord(snapshotID(0x61), [16]byte{}, false, project, []byte("private"), nil, title)
	if under.overflowed || len(under.records) != 2 {
		t.Errorf("titles within the limit must be kept: overflowed = %v, records = %d", under.overflowed, len(under.records))
	}
}

func TestFormatByteLimitNamesTheContractLimit(t *testing.T) {
	if got := formatByteLimit(schema.VillageContributionSnapshotMaxBytes); got != "8 MiB" {
		t.Errorf("formatByteLimit(contract limit) = %q, want %q", got, "8 MiB")
	}
	if got := formatByteLimit(1000); got != "1000-byte" {
		t.Errorf("formatByteLimit(1000) = %q, want %q", got, "1000-byte")
	}
}

func TestContributionSnapshotSetInternsRepeatedText(t *testing.T) {
	var set contributionSnapshotSet
	project := []byte(strings.Repeat("d", 64))
	for i := 0; i < 1000; i++ {
		id := [16]byte{byte(i), byte(i >> 8)}
		set.addRecord(id, [16]byte{}, false, project, []byte("shared"), []byte("approved"), nil)
	}
	if n := len(set.projects.values); n != 1 {
		t.Errorf("1000 records of one project hold %d distinct project strings, want 1", n)
	}
	if n := len(set.visibilities.values); n != 1 {
		t.Errorf("visibility strings = %d, want 1", n)
	}
}

func TestEscapeLikePattern(t *testing.T) {
	for _, c := range loadContributionSnapshotUnitFixture(t).LikeEscape {
		if got := escapeLikePattern(c.In); got != c.Want {
			t.Errorf("%s: escapeLikePattern(%q) = %q, want %q", c.Name, c.In, got, c.Want)
		}
	}
}

func TestProjectHashesNamed(t *testing.T) {
	names := loadContributionSnapshotUnitFixture(t).ProjectNames
	for _, c := range names.Cases {
		got := projectHashesNamed(c.Q, names.DisplayNames)
		if !slices.Equal(got, c.Want) && !(len(got) == 0 && len(c.Want) == 0) {
			t.Errorf("%s: projectHashesNamed(%q) = %v, want %v", c.Name, c.Q, got, c.Want)
		}
	}
}

# Testing Patterns - Village Backend

Code examples and strategies for testing the village backend (Go HTTP API over
PostgreSQL + S3/RustFS). See [`AGENTS.md`](AGENTS.md) for the test package map,
the run-commands cheat sheet, the backend layout, and the cross-repo contract
table - this file holds the **patterns, strategy, and worked examples** that
those tables point at, and does not repeat them.

All Go commands run from `backend/` (the repo is a `go.work` workspace →
`use ./backend`, Go 1.26.0). The race detector is **off by default** while the
test-performance work in `#387` lands: the handler package spends ~19.4m under
it, and most of that is serial per-test database setup and migration re-runs
rather than detector work. Run `RACE=1` (or `go test -race ./...`) to get race
coverage locally; CI restores it explicitly once the suite is measured and
partitioned.

## Where the checks run

The pull-request workflows and the merge queue are the same checks. `journey`
boots the app and posts its evidence comment, `merge-gate` aggregates the
backend and frontend jobs, and `title-guard` validates the pull request title.
The queue re-runs all three on the combined group commit, so a green pull
request is not proof that the group is green; the group build is. Docs-only
pull requests still run the queue and must report every required context.

## Test documentation map

| Layer | Build tag | Needs Postgres? | Runs in CI as | Where it's covered |
|-------|-----------|-----------------|---------------|--------------------|
| Unit - handlers, auth, scanner, storage, fixtures | none | no | `go test -race ./...` | [Unit tests](#unit-tests-mockquerier--httptest) below |
| Integration - migrations, sqlc, real-Postgres handler flows | `//go:build integration` | yes (`TEST_DATABASE_URL`) | `go test -tags=integration -race ./...` (after a migrate step) | [Integration tests](#integration-tests-real-postgres) below |
| Pull skip-gate (batch currency probe) | `//go:build integration` | yes | `-tags=integration -race` | [New families](#pull-skip-gate-publish-idempotency-and-startup-backfill-families) below |
| Publish in parts (refusals, limits, half-sent invisibility, part removal) | unit; lifecycle `//go:build integration` | the lifecycle tests do (PostgreSQL + S3-compatible storage) | both | `backend/internal/handler/transcript_uploads_integration_test.go` (fixture `testdata/transcript-uploads.yaml`), `backend/internal/router/transcript_upload_journey_integration_test.go` |
| Source-keyed publish idempotency | `//go:build integration` | yes | `-tags=integration -race` | [New families](#pull-skip-gate-publish-idempotency-and-startup-backfill-families) below |
| Explicit content-identity backfill | `//go:build integration` | yes | `-tags=integration -race` | Run with `server -backfill-content-identity`; startup does not backfill |
| Migration + sqlc conventions | mixed | the `_integration_test.go` variants do | both of the above | [Migration & sqlc](#migration--sqlc-test-conventions) below |
| Authoritative publication ordering | `//go:build integration` for persistence/order | PostgreSQL + S3-compatible storage | integration `-race` | Publish/PATCH/share locking, audited private-before-replacement, complete association receipts, and fingerprint currency |
| Cross-repo contract (village ↔ schema module ↔ peasant) | none | no | unit | [Cross-repo contract](#cross-repo-contract-tests--gate-faithful-expectations) below |
| Route drift gate (mounted routes = served contract, bidirectional, no manifest; `unstring` `typed.goMountLiteral` enabled with zero exceptions) | none | no | unit | `backend/internal/router/contract_drift_test.go` |
| Contract request-body enforcement (collectives and user-settings mutations) | none | no | unit | `backend/internal/handler/contract_body_test.go`; fixture `testdata/contract_body_operations.yaml` |
| Declared-but-unimplemented routes answer 501 (the segmented transcript reads) | none | no | unit | `backend/internal/router/declared_stubs_test.go`; fixture `testdata/declared_stub_routes.yaml` |
| Pull request reads: visibility rule, transcript list, summaries, counts, no-N+1 guard | mixed | the database families do | both | [Pull request reads](#pull-request-reads-one-rule-four-surfaces) below |
| Thinking-level preservation gate (`thinking_level_v1` proof, advertisement, publish refusal, read validation) | unit; lifecycle `//go:build integration` | the lifecycle test does (PostgreSQL + S3-compatible storage) | both | [Thinking-level preservation gate](#thinking-level-preservation-gate) below |
| Governance rules (fail-closed fixtures, append-only teardown, drift guards, convergence) | mixed | mostly yes | both | [Governance testing](#governance-testing-migration-026) below |
| Transcript integrity (the scry client and fake, the background check, the served flag, the stored publish metadata) | unit; lifecycle `//go:build integration` | the lifecycle tests do (PostgreSQL + S3-compatible storage) | both | [Transcript integrity and the scry fake](#transcript-integrity-and-the-scry-fake) below |
| Test performance (measured levers, template cache) | - | - | - | [Test performance](#test-performance-measured) below |

Database/data-model invariants the suites rely on (triggers, GUCs, audit table,
migration rules) live in [`docs/database-invariants.md`](docs/database-invariants.md).
The cross-system encryption threat model and lifecycle invariants are canonical
in [`docs/transcript-storage-security.md`](docs/transcript-storage-security.md).
The production Railway PostgreSQL and Cloudflare R2 procedure is separate from
local test infrastructure and lives in
[`docs/railway-cloudflare-r2-activation.md`](docs/railway-cloudflare-r2-activation.md).

For the real local aggregate, run `make backend-encrypted-test` from the root.
It creates a uniquely named disposable Compose project, initializes RustFS, and
runs the source-discovered integration packages through the same structured
event checker that rejects top-level and nested test skips. The deterministic
test KEK is scoped to that command and is not production custody.
The CI gate (`.github/workflows/backend-tests.yml`) is **build → unit `-race` → migrate →
integration `-tags=integration -race`** against a Postgres service container. The
unit suite is the only thing that runs with no infrastructure - the integration
suite `t.Skipf`s gracefully when Postgres is unreachable (see below), so a plain
`go test -race ./...` always works on a laptop with no DB.

CI also provisions RustFS and exports the `TEST_S3_*` variables. Authoritative
publication integration tests mount the real handlers over migrated PostgreSQL
and that real S3-compatible service. They fail closed when `CI` is set but the
storage endpoint is absent; an explicit local skip remains available only when
the developer has not requested the infrastructure-backed integration gate.

## Unit tests (`mockQuerier` + `httptest`)

Unit tests run the **real handler** against a **mocked dependency**. The handler
under test is production code; only its collaborators (the sqlc `Querier` and the
S3 uploader) are mocked. This is the core rule - *mock the dependency, not the
subject*.

### The `mockQuerier` DI mock

`Handler` depends on a narrow `Querier` interface (`internal/handler/querier.go`,
a hand-curated subset of the generated `sqlc.Queries` - the methods handlers
actually call), with a compile-time guard that the real implementation satisfies it:

```go
// querier.go: the production sqlc.Queries must satisfy the interface
var _ Querier = (*sqlc.Queries)(nil)
```

The test mock (`internal/handler/auth_test.go`) is a struct of optional function
pointers, one per stubbed method, plus a matching compile-time guard:

```go
// auth_test.go
type mockQuerier struct {
    insertCLISession     func(ctx context.Context, arg sqlc.InsertCLISessionParams) (pgtype.UUID, error)
    getCLISessionByState func(ctx context.Context, oauthState string) (sqlc.CliAuthSession, error)
    // ... one field per method the handlers exercise
}

var _ Querier = (*mockQuerier)(nil)

func (m *mockQuerier) InsertCLISession(ctx context.Context, arg sqlc.InsertCLISessionParams) (pgtype.UUID, error) {
    if m.insertCLISession != nil {
        return m.insertCLISession(ctx, arg)
    }
    panic("InsertCLISession: not stubbed") // fails loudly on an unexpected call
}
```

Two stub styles coexist, deliberately:

- **Panic-on-nil** for the methods a test *expects* to be called - if the handler
  reaches a method the test didn't wire, the test fails loudly instead of
  silently passing on a zero value.
- **Fixed zero-value returns** for methods that exist on `Querier` but are
  irrelevant to the flow under test (e.g. an auth-only test doesn't care about
  transcript queries).

Don't assume *every* method panics; only the function-pointer fields do.

### Building a handler for a test

Helpers in `auth_test.go` assemble a production `Handler` with the mock(s)
injected (the `pool` field stays nil in unit tests - no DB is opened):

```go
func minimalConfig() *config.Config {
    return &config.Config{
        BaseURL:     "https://example.com",
        FrontendURL: "https://app.example.com",
        JWTSecret:   "test-jwt-secret-unused-in-these-tests",
    }
}

func newTestHandler(q Querier, blobs storage.TranscriptBlobStore) *Handler {
    return &Handler{cfg: minimalConfig(), queries: q, blobs: blobs}
}
```

Tests inject a `storage.TranscriptBlobStore`, normally
`mockTranscriptBlobStore`; storage integration tests compose the real S3 object
store, key custodian, and `EncryptedTranscriptStore`.

### `httptest` with a real handler - worked example

Tests call handler methods directly (no router), recording the response with
`httptest.NewRecorder`. Chi route params and the authenticated-user context are
injected with small helpers - `withChiURLParam` (`annotations_test.go`),
`withTestUser` / `withUserID` (`transcripts_test.go`, `pull_test.go`):

```go
func TestCLIExchange_Success(t *testing.T) {
    // Mock ONLY the DB; the Handler itself is the real production code.
    q := &mockQuerier{
        exchangeCLISession: func(ctx context.Context, arg sqlc.ExchangeCLISessionParams) (sqlc.CliAuthSession, error) {
            return session, nil
        },
        createAPIKey: func(ctx context.Context, arg sqlc.CreateAPIKeyParams) (sqlc.ApiKey, error) {
            if arg.Label.String != "peasant-cli" {
                t.Fatalf("unexpected label %q", arg.Label.String)
            }
            return createdKey, nil
        },
    }

    h := newTestHandler(q, nil)             // real Handler, mock DB, no S3 needed
    w := httptest.NewRecorder()
    r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/cli/exchange", body)

    h.CLIExchange(w, r)                      // REAL handler method runs

    if w.Code != http.StatusOK {
        t.Fatalf("status = %d, body = %q", w.Code, w.Body.String())
    }
}
```

Error-body decoding uses the shared `decodeError` helper, which expects the
`{"error": "..."}` shape the handlers emit:

```go
func decodeError(t *testing.T, body []byte) string {
    var resp map[string]string
    if err := json.Unmarshal(body, &resp); err != nil {
        t.Fatalf("failed to decode error body %q: %v", body, err)
    }
    return resp["error"]
}
```

PgType conversion helpers (`pgUUIDFrom`, `pgText`) and fixture constructors
(`publicTranscript()`, `privateTranscript()`, `pullTestTranscript(...)`) live
alongside the mocks in the same package - reuse them rather than re-deriving
`pgtype` values inline.

## Integration tests (real Postgres)

Integration tests carry `//go:build integration` and hit a real PostgreSQL. They
read the database URL from `TEST_DATABASE_URL`, falling back to a hardcoded local
DSN per file when the env var is empty:

```go
func pullTestDatabaseURL(t *testing.T) string {
    t.Helper()
    if url := os.Getenv("TEST_DATABASE_URL"); url != "" {
        return url
    }
    return "postgres://test:test@localhost:55432/village_test?sslmode=disable"
}
```

The fallback DSN differs by file - newer handler tests
(`pull_integration_test.go`, `annotations_push_integration_test.go`,
`cmd/village-setup-demo/setup_integration_test.go`) default to
`postgres://test:test@localhost:55432/village_test`; the database and
migration-era tests (`commit_atomicity_integration_test.go`,
`migration_023_backfill_test.go`, `internal/database/sqlc/cli_sessions_test.go`)
default to `postgres://peasant:peasant@localhost:5432/peasant_test`. **CI sets
`TEST_DATABASE_URL` explicitly to
`postgres://test:test@localhost:5432/village_test?sslmode=disable`**, so set it
yourself to match CI rather than relying on any file's fallback.

### Share attempts: fixtures write attempts, never the derived share row

`transcript_shares` is DERIVED. A database trigger maintains it from
`transcript_share_attempts`, and a second trigger refuses any other write, so a
fixture that inserts a share row directly now fails outright. Write the attempt
and let the derivation produce the row:

```go
pool.Exec(ctx, `
    INSERT INTO transcript_share_attempts (transcript_id, group_id, event_num, status)
    VALUES ($1, $2, 1, $3)`, transcript, group, status)
```

That is also what the dev seed scripts do, so seeded data exercises the real
path. The lattice itself lives in
`internal/handler/share_attempts_integration_test.go` +
`testdata/share-attempts.yaml`, driven through the real HTTP handlers: it has to
be a real database, because a Go test computing its own expected values would
pass with no trigger installed at all, and because decisions and withdrawals are
UPDATEs, a trigger narrowed to INSERT would keep a mock-backed assertion green
while propagating nothing. The migration-level proofs - the backfill of
pre-attempt shares, and the writer fence refusing INSERT, UPDATE and DELETE
separately - are in
`internal/database/migration_036_share_attempts_integration_test.go`.

The projection must always be reconstructible from the ledger, so
`TestShareProjectionRebuildsFromTheLedger` corrupts `transcript_shares` in each
of the four ways it can diverge, proves `check_transcript_shares_drift()` goes
RED for each and classifies it correctly, and proves
`rebuild_transcript_shares()` restores exactly what the derivation produced.
Corrupting the projection needs `app.share_state_derivation` set, which is how a
test stands in for a corrupting bug. Every lifecycle case additionally asserts
the WHOLE projection still equals a latest-event fold, so a transition that
damaged some other pair cannot pass unseen.

A third guard needs no database at all: `query_write_fence_test.go` parses every
statement in `queries/*.sql`, works out what each one writes, and checks it
against the closed inventory in
`queries/testdata/transcript-shares-statements.yaml`. Adding any statement that
touches `transcript_shares` - a JOIN read included - fails until it is declared
there, and it can only be declared as a read. `ListShareAttempts` itself is
outside that inventory: it selects only from `transcript_share_attempts` (the
ledger) and never mentions `transcript_shares` (the derived projection), so the
guard's word-boundary match on the table name does not fire for it and it needs
no entry there.

The same lattice also asserts the transcript's `visibility` after every case,
and every governance event its steps wrote (each a visibility change by the
owner), because an owner's unshare narrows a shared transcript once no
collective holds a live submission, and a share to collectives that are all
live already flips a private transcript back to shared instead of refusing it.
Those cases name their start visibility and, when they need two collectives,
carry the second collective's own attempt sequence. `republish_left_private`
commits the narrowing a republish performs and nothing after it, which is the
state an unconfirmed republish leaves; `unshare_behind_the_publish_lock` proves
the unshare waits for the publish lock; `inject: ledger_refusal` makes the
ledger refuse one step's writes, so a refused withdrawal is shown to answer 500
and change nothing.

### Republish keeps the audience: pre-image by outcome

`internal/handler/republish_audience_integration_test.go` +
`testdata/republish-audience.yaml` drive the real publish, share and owner-edit
handlers over real PostgreSQL, one case per pre-image (`private`, `shared`,
`public`) under each core outcome: success, a failed object write, a known
rollback (a `BEFORE UPDATE` trigger that raises), and an ambiguous commit. On a
shared transcript, more outcomes cover a client that hangs up during the
narrowing, the object write and the replacement statement (a trigger that
sleeps, with the request cancelled once `pg_stat_activity` shows this
database's statement asleep, and the watcher joined before the case asserts),
a compensating restore that is itself refused, and a narrowing whose own commit
is unconfirmed. The ambiguous case installs a `DEFERRABLE INITIALLY DEFERRED`
constraint trigger: PostgreSQL rolls the transaction back and answers the
COMMIT with an error, and the handler classifies every COMMIT error other than
the driver's rollback answer as ambiguous, because a lost acknowledgement of a
commit that happened looks the same. If that classification ever learns to tell
the two apart, those rows fail loudly rather than pass. Every case asserts the
final visibility, the governance events the republish appended (each
attributed to the owner), the live shares, whether a collective member who is
not the owner can still open it, whether the content was replaced, and needles
in the answer that are authored in the corpus; the unconfirmed shared case then
shares again and requires the member's access back without a new attempt. The
restore rule under the row lock, including the rows no mounted path can reach,
is `testdata/republish-visibility-restore.yaml`. The pull request side of the
same rule, a listing that keeps, drops or regains the row, is
`attachment_visibility_drift_integration_test.go`, and a whole-project
contribution that waited through a republish is
`a_visibility_restored_while_waiting_is_not_overwritten` in
`groups-batch-share.yaml`, with its mirror
`a_transcript_made_private_while_waiting_needs_consent`.

### Attaching keeps the audience: four readers, three surfaces

`internal/handler/attach_audience_integration_test.go` +
`testdata/attach-audience.yaml` attach one transcript per row through the
author's preview and confirm, on a public or a private repository, at each
visibility, and then ask four readers (the owner, a member of the linking
collective, a signed-in non-member whom GitHub admits to a private repository,
and nobody signed in) what they can read: the transcript route's status, and
whether the pull request page shows them its title and prompts. Each row also
pins whether the posted comment and check list the prompt, the check's
conclusion, that attaching and then detaching append no governance event and
move no share, and that the detached pull request keeps its binding. Two rows
change the visibility between attach and detach, through the owner's PATCH, and
require the detach to keep it.

Bindings an older attach widened are built directly in the state that attach
left, marked `attach_widened`, by
`attachment_legacy_detach_integration_test.go` + `testdata/legacy-detach.yaml`;
each row detaches through the mounted route and pins the restored visibility,
both collectives' live shares, the owner-attributed event when the detach
narrowed, and the cleared mark. The same file proves the release waits for the
transcript's publish lock (the share stays approved while the lock is held) and
that a narrowing release reposts another pull request that listed the
transcript. The database-level half, that a binding keeps its recorded value
and kind through the detach transition and a re-bind, is
`internal/promptattach/testdata/visibility_restore.yaml`.

`internal/digest/testdata/restrict.yaml` pins `digest.Restrict`, the per-viewer
narrowing the page applies: no item or text of a removed transcript, prompts
renumbered from one, and, except for a commit two transcripts recorded, the
same chain a fresh build over the kept transcripts produces.

`attachment_auto_attach_integration_test.go` +
`testdata/github_webhook/auto-attach.yaml` dispatch a `pull_request` `opened`
event through the production dispatcher for each case of the author's
`auto_attach_pull_requests` choice: opted in, opted out, no Village account, an
unlinked repository, an author outside the linking collective, a fork, a
redelivery that must not post a second comment, and a pull request that waits
until a later publish completes it. The setting itself is written by
`PATCH /users/me/settings`, pinned field by field in
`testdata/user-settings-patch.yaml` and read back through PostgreSQL by
`TestUserSettingsRoundTrip`.

Three single-scenario races sit beside the fixtures: an owner narrowing a
transcript while its attach is posting (`TestAnAttachReconcilesANarrowingDuringItsPost_RealPostgres`,
through a fake GitHub hook that runs mid-post), a webhook request cancelled
mid-post (`TestAutoAttachSurvivesTheWebhookGivingUp_RealPostgres`), and a page
binding two transcripts with different audiences
(`TestThePageShowsEachReaderOnlyWhatTheyCanRead_RealPostgres`).

### Contributing a whole project: refusals are asserted on the LEDGER

`internal/handler/testdata/groups-batch-share.yaml` +
`groups-contributable.yaml`, driven by
`group_shares_integration_test.go` against real Postgres, cover
`POST /groups/{id}/shares` and `GET /groups/{id}/contributable`. Every case -
including every refusal - declares `expect_attempts`, the number of ledger rows
each transcript should have afterwards, and the loader REFUSES a case that omits
it: "nothing was written" is the promise this route exists to keep, and a status
code alone cannot show it. Cases also pin the derived row, the transcripts'
visibility, and `check_transcript_shares_drift()` = 0.

`mid_tx_conflict_rolls_back_then_retry_succeeds` is the one case that can fail if
the single share path's continue-on-conflict pattern is ever copied into the
batch transaction. It holds the publish advisory lock for one transcript on its
own connection (the key comes from the production helper
`sessionPublishLockKey`, so a change to the key shape cannot leave the test
holding a lock nothing contends for), starts the batch in a goroutine, waits for
`pg_locks` to show a real waiter, inserts a competing `pending` attempt, releases
the lock, and then asserts 409 naming that transcript, ZERO rows for the batch's
other transcript, and a 200 retry reporting the conflicting one as already
contributed. Its collective is CURATED on purpose: `uq_share_attempt_open` is
partial over `status = 'pending'`, so that is the only state in which the
database itself can refuse a second submission.

`event_num_conflict_rolls_back_then_retry_succeeds` covers the OTHER conflict the
ledger can raise. It gates the batch on the advisory lock the same way, then
appends an ACCEPTED event for the same pair from an UNCOMMITTED transaction of
its own, releases the lock, waits until `pg_locks` shows the batch blocked on
that transaction inside the unique index, and only then commits - so the
`UNIQUE (transcript_id, group_id, event_num)` violation is produced
deterministically rather than by a hopeful sleep. The competing event is ACCEPTED
so `uq_share_attempt_open` cannot fire and the answer can only have come from the
ordering branch. Its twin for the single share path is
`competing_event_ordinal_answers_409_not_an_unexplained_failure` in
`share-attempts.yaml` (step `competing_event_ordinal`). Both assert the
distinguishing wording, not just the 409: a duplicate is cleared by withdrawing
the live submission and an ordering conflict by asking again, so one message for
both tells half the callers the wrong thing.

The acceptance-mode rule both share paths share has its own database-free corpus,
`testdata/share-status-modes.yaml` + `group_shares_test.go`.

**`transcripts.project_hash` is NOT NULL**, so every fixture that inserts a
transcript with raw SQL must name one. Fixtures for the same project share a
hash; unrelated fixtures must not collide.

### The contribute page: one frontend fixture for the tree, the run, and the preview

`frontend/src/testdata/groups-contribute-tree.yaml` +
`frontend/src/test/groupsContributeTreeFixtures.ts` hold every case for the
`/groups/{id}/contribute` surface that consumes the two endpoints above. A case
declares its `kind`, which decides both the fields it must carry and the test
that consumes it: `tree` (the pure tree/selection/filter modules), `post` (the
sequential one-request-per-project run, always asserting the parsed request
BODY - the project hash and the exact id set - never a call count alone), `page`
(the REAL mounted route with `fetch` stubbed on the frozen JSON), and `preview`
(the read-only preview variant). Every case carries a non-empty `why`, and the
loader guards deletion with a required-NAME list, never a row count. Run it with
`pnpm exec vitest run` from `frontend/`.

The list itself is rendered to match the local tool's own share picker: a title
line, one mono metadata line, filled tri-state parent checkboxes, and a single
connector traced through the mounted checkbox anchors. The narrow (single
column) layout and that connector are proven by
`frontend/scripts/visual/probe-contribute-narrow.mjs` plus the
`manage-contribute` captures, not in jsdom, because both are computed geometry.

### The home page, the sign-in route and the explore route: one frontend fixture

`frontend/src/testdata/home-page.yaml` +
`frontend/src/test/homePageFixtures.ts` hold every case for the root of the
app and the routes beside it: `/` is the signed-in person's home page and, for
everybody else, a hand-off to the marketing site's log-in popup; `/login` is
the address the app's sign-in links use and hands the visitor on to that popup;
and the discovery list is at `/discover?view=transcripts` for both (`/explore`, its old
address, redirects there). The
file carries five groups.
`routeCases` pin WHICH surface each (path, visitor) pair lands on, and are
consumed by `frontend/src/homePage.test.tsx`, which mounts the REAL routes
inside the real `AuthProvider` with `fetch` stubbed, so the session decides the
answer rather than a stubbed hook. Leaving the app is the boundary stubbed:
`leaveForSignIn` for the pop-up and `startSignIn` for the provider, because
each navigates the document away. `homeCases` pin what
the home surface renders for a given owner-scoped transcript list - the rows in
order, their project, readers, agent and pull request cells, the totals, and
what is waiting for a collective's approval - and are consumed by the same
file, which reads the table as one flat list with every column (the view a
person who chose "group by: nothing" sees). How grouping, open groups, the
column picker and the projects filter arrange those rows, and what this
browser remembers of them, is its own corpus: `frontend/src/testdata/home-view.yaml`
with `frontend/src/homeView.test.tsx`, which also checks that arranging the
table asks the server nothing. `sortCases` pin the exported
recent-first sort on its own, including timestamps that do not parse, which the
mounted corpus rejects by design and so cannot reach. `viewerChangeCases` pin
that a remembered failure belongs to the handle it came from: the session query
refetches on focus, so the handle can change while the page stays mounted, and
at that moment the next person's list has no rows of its own, so the memory's
clear condition cannot fire. Only the owner-keyed read stops the previous
person's failure being shown over a request that has not failed - and when the
new handle's own request fails with the same words, that failure is its own and
must still be announced. `navCases` pin what the signed-in sidebar offers at
each address: which navigation it draws (the sections and the person's
collectives, a collective's settings sections with a way back, or none for a
signed-out reader, who gets the public bar), which entry it marks current, and
where the way back leads. They are consumed by `frontend/src/sidebar.test.tsx`,
which mounts the REAL app chrome (`AppFrame` around fairtrade's `AppSidebar`) at
each address and reads the rendered links and their `aria-current`.
`accountMenuCases` are the account menu's whole item set, each with the effect
choosing it must have (`navigate` to a pushed route, or `sign-out`, a
`POST /auth/logout`); the same test clicks each item and asserts the effect,
because the menu is the only way to one's own profile and the chrome's only way
to sign out.

The server half of the front door is `frontend/src/testdata/sign-in-route.yaml`
with `frontend/src/signInRoute.test.ts`: the proxy's answer to a page load (a
visitor with no session cookie is redirected to the marketing site's log-in
popup before any page is served, carrying the page and its query as `next`; an
in-app fetch is served the app; a stale cookie is the frame's to catch; a
transcript page is passed through to its own decision), which pages are served
signed out (`/privacy`, `/auth/start`, `/auth/callback`), and the return
addresses a sign-in follows from `/login?next=` and `/auth/start?next=` through
`/auth/callback` (only a path on this site, never another host, never a step of
the sign-in itself). Its `transcriptPageCases` are the transcript page's own
server decision (`decideTranscriptPage`): without a session it reads the
transcript as an anonymous visitor, serves a public one marked open, and sends
anything else (private, shared, missing, a failed read, no API configured) to
the same sign-in destination. `frontend/src/app/transcripts/[id]/page.test.tsx`
pins how the route wires that decision, including that a public transcript's
metadata stays noindex.

The browser half of a signed-out transcript is
`frontend/src/testdata/signed-out-transcript.yaml` with
`frontend/src/signedOutTranscript.test.tsx`: the real app frame keeps a
signed-out visitor on a transcript page the server marked public and leaves for
sign-in otherwise, and the real transcript page signed out asks for nobody's
collectives, links to no page that needs a session, offers no owner or member
action, and keeps an owner the server serves as anonymous anonymous: no project
crumb, no link to a person, and no repository text.

### The front door: sign-in, hidden surfaces, and lowercase chrome

Three frontend fixtures hold what the village front door offers, each with a
required-NAME loader in `frontend/src/test/` and a mounted test in
`frontend/src/`:

- `sign-in-page.yaml` (`signInPage.test.tsx`): where each step of signing in
  sends the visitor. The GitHub button and the terminal sign-in now live on the
  marketing site's log-in popup; in this app `/login` hands the visitor to that
  popup with the page to return to, and `/auth/start` remembers a safe `next`
  and leaves for the provider (`startSignIn` and `leaveForSignIn` are the two
  boundaries stubbed, because each navigates the document away). The corpus's
  `offeredProviders` is the closed set, asserted as exact membership against
  `SIGN_IN_PROVIDERS`; a signed-out reader of any other page is sent to the
  popup, and the public privacy notice keeps the chrome's one "sign in" link
  that returns to it. The journey harness asserts the app's side of the same
  hand-off at the production routes -- scheme, host, `login`, `next`, the
  provider start and the callback landing -- and keeps the public privacy
  notice's theme and accessibility checks; the popup's own UI is the marketing
  site's and is not covered from this repository.
- `hidden-surfaces.yaml` (`hiddenSurfaces.test.tsx`): controls hidden while
  publishing is for collectives only, on the real routes that drew them. The
  collective settings page offers every read policy (`public` included, since
  the "public can read" decision un-hid it), and saving writes only
  `data_access`; the transcript page draws no
  `attest` control for a signed-in viewer with a visible org, and does not read
  the orgs at all.
- `lowercase-chrome.yaml` (`lowercaseChrome.test.tsx`): cases per surface and
  state (the loader requires every surface in its closed set, and each state
  is a named case). The test reads each element's own text plus its `title`,
  `placeholder` and `aria-label`; text under an `uppercase` class is read as it
  renders. It sets aside, each by exact match, the case's user content, the
  initials drawn from that content and fairtrade `Avatar` tiles' initials,
  fairtrade's brand-case provider names, and formatted dates, and requires no
  capital to remain, while the user content (a mixed-case collective name
  among it) must still be on screen verbatim.

The backend decision behind the handle step is
`backend/internal/handler/testdata/sign-in-handle.yaml`
(`sign_in_handle_test.go`). Every case drives the REAL, mounted
`GitHubCallback` with GitHub replaced by a fake transport passed through the
request context (`oauth2.HTTPClient`, where both the token exchange and the
authenticated client take their transport from), over a mocked user table.
`flow` picks the callback's branch: `web` follows the session token in the
frontend redirect, `cli` follows the loopback redirect into the REAL CLI
exchange. Both read the account back through the REAL `Me` handler, whose
`username_chosen` is all the frontend's handle gate acts on.
`sign_in_handle_integration_test.go` runs the same cases through the same
callback against migrated PostgreSQL and reads the real rows: a returning
account's upsert keeps its handle and chosen flag, and a free login's confirm
lands on the real row. The two unit-only cases (a failed confirm, and a handle
chosen in another tab between the upsert and the confirm) are left out of that
run rather than skipped, because the integration gate rejects skips. A
sign-in can reach a row the confirm's guard refuses when it races the handle
step, or when overlapping sign-ins both try to confirm the same unchosen
account. The unit corpus stages the handle-step interleaving, so the
guard is pinned on its own: `testdata/confirm-own-handle.yaml` runs the real
`ConfirmOwnHandle` on real rows and expects it to confirm only this account's
own approved handle, only while unchosen, and to leave every refused row
exactly as it was, including another account that now holds the approved
handle. The statement writes only `username_chosen` (and `updated_at`), never
the handle.

The loader guards deletion with required-NAME lists, never a row count, and it
derives every consistency rule from the fixture's OWN data rather than from the
page's constants: the expected recent order is the case's own rows sorted by
their own timestamps, and the corpus is rejected unless at least one case
supplies more sessions than its recent list shows (so dropping the cap fails)
and at least one supplies its rows in an order that is not already
most-recent-first (so never sorting fails).

Three `homeCases` fields describe the REQUEST rather than the rows, and each is
written on every case so none is silently read as the happy path.
`usernameChosen` says whether the account claims a chosen handle;
`requestFailure` is `never`, `always`, or `after-first-answer`; and
`expectHomeSurface` names which of the page's six answers the case must land on
(`rows`, `empty`, `failure`, `stale`, `skeleton`, `no-handle`).

The loader DERIVES the surface a case's own inputs entail and rejects any case
whose written expectation disagrees, so a case cannot be edited into agreement
with a broken page. That derivation mirrors the page's branch order on purpose;
the mounted assertions are what catch a mismatch between the two.

The corpus is rejected unless a case lands on each of `failure`, `stale`,
`skeleton` and `no-handle`, and the loader names what each absence would let
through: a failed request rendered as the teaching empty state (telling a person
with a full library they have published nothing); a failed REFRESH replacing
rows the app already holds; a blank owner filter issued while the handle is
still being chosen (which the list handler drops, so the whole commons arrives
under a heading that says "your"); and an endless skeleton for an account whose
chosen handle is blank. `expectHomeSurface: empty` is therefore legal only when
the case supplies no rows AND its request succeeds AND the handle is known.

The failure case asserts the shared failure panel, the absence of the empty
state, the whole message (the endpoint, the sentence saying a failure is not an
emptiness, and the server's own reported cause), and that clicking retry
re-issues the same owner-scoped request. It then holds the retry open and
asserts what the surface owes while it runs: the panel survives its own retry
with no skeleton in its place, the control reads "retrying" and carries
`aria-disabled` but never a real `disabled` (which would hand focus back to the
document), focus is kept, the polite region announces, a second press is
refused rather than stacking a request, and the surface clears once the server
answers. The discovery route's two failure surfaces carry the same assertions
through `session-page-orchestration.yaml`'s `retryLabel` / `retryBusy` fields,
and `a-new-key-does-not-inherit-the-previous-key-failure` holds the same
request-keyed rule there: a first fetch of a new key retains nothing of its own,
so the clear cannot fire and the keyed read is the only thing stopping a
previous filter's failure from being announced over a request in flight. A step
that declares a filter change fails if the rendered surface offers no filter
control, so such a step can never pass without delivering its change. The stale case drives a real
`visibilitychange` so TanStack's focus manager refetches, then asserts the rows
survive, the notice appears, its retry re-issues the request, and the notice
clears once the server answers again. `frontend/src/providers/queryDefaults.test.tsx`
holds the production side of that path: the app's own client must not disable
refetch-on-focus, or the surface could never be reached outside the tests.

The malformed-project notice is shared by the home and profile pages, and both
call sites are held: `homePage.test.tsx` through the `home-malformed-notice`
case, and `profileCollectives.test.tsx` through a mounted profile route serving
rows without a project identity. It is shared BECAUSE the two had drifted (one
announced the violation, the other did not), so neither call site is left
uncovered.

`frontend/src/test/transcriptRowFixture.ts` builds one complete `Transcript`
wire row with every column filled in, so a fixture states only the fields its
case is about. Both mounted-route harnesses use it; a new wire column is added
there once.

The mounted captures are `frontend/scripts/visual/mock-rest-home.mjs` (set
`MOCK_SIGNED_OUT=1` for the signed-out arm) plus
`frontend/scripts/visual/home-shoot.mjs`, which asserts build provenance - the
two sections in order and hash-keyed project links - before it writes a PNG.
Take that capture against the served production build (`pnpm build` then the
standalone server), never `pnpm dev`, whose overlay bubbles land on the surface
under review.

`HOME_SHOOT_MODE` selects the arm: `home` (default), `failure`
(with `MOCK_OWNER_LIST_FAILS=1`), or `no-handle` (with `MOCK_BLANK_HANDLE=1`).
Each arm refuses to write a PNG from a build that does not render its surface -
the failure arm requires the panel, the reassurance sentence, a retry, and no
empty state or rows; the no-handle arm requires a terminated surface with no
shimmer left. All three assert computed styles through one shared helper, so a
surface that ships unstyled cannot produce a plausible-looking capture. The two
sparse arms gate the non-empty check on their PANEL rather than the page, whose
emptiness is the intended design.

### Sessions started by another session: one corpus, three mounted routes

A harness can start a session from inside another session. The started session
is published as its own transcript naming its starter in `parent_session_id`,
so without a fold a list shows a person's session and everything it spawned as
equal neighbours. Three routes answer that differently, and ONE corpus holds
every case for all three: `frontend/src/testdata/child-session-grouping.yaml`
with `frontend/src/test/childSessionGroupingFixtures.ts`, driven by
`frontend/src/mountedChildSessionGrouping.test.tsx`.

Each case names the `surfaces` it is asserted on, from a closed set:

- `explore` - discovery folds a started session away and the grid keeps the
  parent card alone. It offers NO control to reveal what was folded: a browse
  card names no parent, so a count hanging off one would ask a visitor to guess
  which card it belonged to. Every explore case asserts that absence, whether or
  not it folded anything.
- `home` - the signed-in root, whose recent-sessions list hangs an expandable
  chip off the row that started them.
- `project` - `/users/{username}/projects/{projectHash}`, the same chip.

All three are mounted as the app mounts them, with only `fetch` stubbed, reusing
the existing route harnesses (`mountedHomeRoute.tsx`, `mountedProjectRoute.tsx`)
rather than rendering components with hand-built props.

The loader is the corpus's own guard, and every rule is derived from the fixture
data rather than from a production constant:

- a required-NAME manifest, never a tally, so a deleted case fails by name;
- strict key checks on cases, rows and groups;
- `UNIQUE (owner_id, local_id)` respected per case, because a fixture that broke
  it would describe a response the server cannot return;
- the expectations must PARTITION the rows: every row is a list row or is folded
  under exactly one parent, and no row is left out;
- an owner-scoped case (`home` or `project`) must carry rows from one owner and
  no discovery-only agent sessions;
- each of the three surfaces must be covered by at least one case, and by at
  least one case where a session started another - the fold itself on discovery,
  the chip on the other two;
- the header count is checked against the rule it must follow: corrected to the
  rows on screen only when the response holds the whole result set, and the
  server's own total otherwise, because the same number drives the pager;
- all three reasons a named parent can be absent from a response (another page,
  a filter, the viewer may not read it) must be covered, since the page cannot
  tell them apart and all three must leave the row in the list;
- a `home` case states `expectedHomeRows`: the ordered rows home shows. Home
  caps its list and ranks a group by the NEWEST row in it - a person's newest
  session is often one their last run started, and that row lives inside its
  parent's chip, so ranking parents by their own timestamps alone could cut the
  whole group off the page and leave that session reachable from nowhere. The
  corpus must therefore hold one case with more rows than home shows, and one
  whose first shown row is not the first row the server sent. Both guards were
  proven able to fire, not merely present.

The chip's spacing is guarded in two places, because neither alone is enough.
The mounted tests assert the WIRING - the row that carries a chip closes up
underneath it, and a row that carries none keeps an ordinary row's rhythm - since
jsdom applies no stylesheet and cannot measure a rendered distance. The served
build asserts the DISTANCE, as computed style, in
`frontend/scripts/visual/child-session-shoot.mjs`.

Group labels are written out in the YAML rather than derived from the code that
renders them, so a change to the wording fails here instead of quietly agreeing
with itself, and they are asserted as the EXACT text of the label element rather
than as a substring of the whole control. The two collapsed groups word
themselves differently -- the agent group announces itself with a leading `+`,
and the chip of sessions one row started announces a bare count, because it
hangs off its own parent's row where the count reads as part of that row -- so a
containment check could not tell one group's wording from the other's, and would
not notice one taking on the other's.

### Project identity: five fixture families

A project is identified by its hash, never by its name, and five fixtures hold
that line:

- **`handler/testdata/publish-project-hash.yaml`** drives the publish boundary's
  identity guard. Its only non-vacuous case is a payload that omits the
  `project` object ENTIRELY - the one hole the published contract still permits,
  since its top level requires only `model`. A present-but-hash-less project was
  already refused by the contract, so that case is there to prove the older
  rejection still holds, not to prove the guard works. The refusal is asserted
  by its six actionable elements, not by its status code alone.
- **`handler/testdata/project-overrides-validation.yaml`** drives the owner
  correction routes (`PATCH /users/me/projects/{projectHash}` and
  `DELETE .../display-name`). It asserts what each write was KEYED on, because
  the endpoint these replaced was keyed on the stored project name and therefore
  matched zero rows whenever the rendered name differed from it. It also covers
  the malformed-key cases, which are the only thing standing between a bad key
  and an untyped `TEXT` column.
- **`handler/testdata/project-page-visibility.yaml`** drives
  `GET /users/{username}/projects/{projectHash}` against real Postgres. It keeps
  two answers apart: 404 (the owner is not discoverable, so Village will not
  confirm the page exists) and 200-with-an-empty-list (the owner is
  discoverable; the viewer simply may see none of their transcripts). This
  boundary is asserted here in its own right - it does NOT inherit coverage from
  the public profile route, whose own boundary has no fixture behind it.
- **`projectname/testdata/path-tier.yaml`** drives the tier that names a project
  from the redacted local path its publisher recorded, when there is no owner
  rename, no disclosed project name and no usable git remote. Its rows pin the
  order `override > consented > remote > path > privacy` and the rule that a
  stored path is rendered VERBATIM: the value arrives already redacted, so the
  village neither re-derives nor masks it.
- **`handler/testdata/project-name-viewers.yaml`** drives every viewer (owner, a
  different signed-in user, signed out) across every surface that renders a
  project name (the project page, the profile list, a transcript's detail, the
  public explore list, and the answer the correction routes send back) against
  real Postgres, and requires ONE string from all of them. Because the village
  stores a single redacted form with no raw column beside it and no render-time
  mask, a name that differs by viewer or by page is a defect, not a policy; the
  viewers and surfaces are fixture rows so deleting one shrinks the matrix
  loudly rather than silently. Most cases store their evidence as one row,
  because what they vary is what the database holds. The case that sets
  `seed_through_publish` instead sends a real publish through the mounted
  publish route and then reads the column back before any surface renders, so
  it also covers the step a seeded row has to assume: that the redacted path a
  contributor sends reaches storage unchanged. That case needs object storage
  like every other mounted publish test, so it runs under the encrypted
  aggregate.

### Showing a person to another viewer

`internal/handler/testdata/public-owner-visibility.yaml` drives every route that
shows a transcript owner, member, contributor or annotation author (detail,
flat and grouped lists and their `owner=`/`org=` filters, flat and grouped
collective detail, the review queue, my-shares, web and pull annotations, the
pull envelope under every served version (0.2.0 without the header, 0.3.0 by
request), the web and pull content routes, and the profile and project
pages) for a discoverable and a
hidden owner against five viewers: signed out, an unrelated signed-in user, a
plain member, the owner, and the owner of the collective the owner joined. Each
route asserts the exact owner object, and when the case expects anonymous the
owner's username, id, display name, avatar, organization, project hash and
project name (the fixture gives the owner's transcripts a git remote that names
them) must appear nowhere in the response bytes. The rule lives in SQL, so this runs against real
PostgreSQL through the production handlers.

The `relation_owner` cases relate the hidden owner to another owner's
collective one way each: a legacy membership the other owner created
(`force_add`), a join request, the owner's own join (`self_join`), an
invitation that is pending, accepted, declined or revoked, and a legacy member
who then accepts an invitation. Only the consented ones (`self_join`,
`invitation_accepted`, `legacy_accepts_invitation`) and the join request show
the owner's profile. Mutation check: counting `legacy` as consent in
`ListPublicOwnersForViewer` fails `hidden_owner_force_added_by_unrelated_owner`.

### The requestable pull envelope

Two unit fixtures drive the production pull handlers with the owner read
mocked. `internal/handler/testdata/pull-contract-negotiation.yaml` maps each
`Peasant-Pull-Contract` request (none, repeated, malformed, an exact or patch
version of either envelope, a newer version, and one below the minimum) to the
envelope served or the 406, on all four pull reads; each malformed or
well-formed value is checked against the header pattern the served contract
declares. `internal/handler/testdata/pull-envelope-people.yaml` requires that
neither envelope leaks a hidden owner's id, username, display name, avatar,
project name, project hash or content repository, and that the schema module's
`Validate` accepts each body.

`internal/handler/testdata/pull_list_failure_log.yaml` fails each read of the
pullable listing in turn, with and without the collectives filter. It pins the
log line an operator reads (the stage, the page, the SQLSTATE and whether the
caller had gone), the unchanged 500 body, and that the line names no person.

`pull_list_parity.yaml` holds one library and the lists each kind of reader
pulls from it: the author, a collective owner, a member, a contributor to
curated collectives, someone who asked to join, an outsider, and another author.
`TestPullListsMatchTheReferenceStatements` runs every pull list, count and the
by-ids read beside the plain statements in `pull_list_reference.sql`, on every
page of several sizes, and requires the same rows, order, annotation counts and
totals from both and from the fixture. The reference statements are slow by
design and nothing serves them. A change to what the lists return changes the
reference and the fixture together.

`pull_list_work.yaml` protects their speed without a timer.
`TestPullListsHandleABoundedNumberOfRows` seeds a library whose list of shares
does not fit in a small `work_mem`, asks PostgreSQL how it carried out each
generated statement, and bounds the rows all steps of the plan handled. Mutation
checks: counting annotations before the page is cut fails every page; one `OR`
over owned and shared transcripts fails `last_page` and `total`; reading every
share for a few ids fails `few_ids`. All of it runs in one transaction that is
rolled back.

### Collective invitations and the notification address

Four fixtures drive the production handlers against real PostgreSQL:

- `testdata/collective-invitations.yaml`: what the invite route answers and
  writes for an unknown handle, a hidden and a discoverable account, members
  of each origin, and an earlier pending, declined or expired invitation.
  Every 202 must be the same bytes, and every invitable name must leave
  exactly one open row, linked to the account only when one holds the handle.
  The `prior_holder` cases re-invite a handle whose open invitation names
  nobody (the person signed up later) or another account (the handle changed
  hands): the row is pointed at the current holder, pending again for a new
  holder, and a linked pending row must be in that account's own list. The
  handler runs the same reads in the same order whether or not an account
  holds the handle. Mutation checks: answering 202 for an unknown handle
  without writing a row fails `unknown_name_is_invited`; skipping the relink
  on a repeat invite fails `reinvite_after_signup_links_the_account`.
- `testdata/invitation-answers.yaml`: accept and decline by the invitee and by
  someone else, for each acceptance mode (an invitation admits through
  `curated` and `verified_only`), for legacy and consented members, and after
  a decline, expiry or revocation. It asserts the membership's role and origin
  and what is left of the invitation.
- `testdata/invitation-emails.yaml`: whether an invitation is emailed (only to
  a verified address whose owner keeps invitation emails on) and how the
  email names the inviting owner, through a fake sender
  (`newMailServiceWith`). Wait for the post-response send with
  `waitForNotices` before asserting.
- `testdata/membership-origin-transitions.yaml` (database package): every
  origin change the write-once trigger decides.

The daily limits live in `user_daily_quotas`, so `TestInvitationLimits`,
`TestInvitationEmailsPerRecipientCap` and `TestVerificationEmailsPerDayCap`
take the last slot through a fresh handler on the same database
(`invitationWorld.restart`), as a restart or a second instance would. A limit
kept in process memory fails all three. `testdata/email-configuration.yaml`
proves email stays off unless every `EMAIL_*` variable is set.

`testdata/creator-membership.yaml` pins the creator invariant through the
role, remove, collective-delete and account-delete handlers: neither another
owner nor the creator can demote or remove the creator, an owner can still
change or remove anyone else, and deleting the collective or the creator's
account still removes the creator's row through the cascade. Mutation check:
dropping the creator guard in `removeGroupMemberLocked` fails
`co_owner_cannot_remove_the_creator` and `creator_cannot_leave`.

`TestNotificationEmailLifecycleAndUnsubscribe` sets, verifies and removes an
address, follows the emailed unsubscribe link signed out, and walks every
read in `testdata/notification-address-reads.yaml` (the owner's invitation
list, the collective detail, the profile as each viewer, and the invitee's
own invitation list), failing if any of them carries the address. Mutation
check: putting the caller's address into their own invitation list fails it.
`TestSettingTheSameAddressAgain` proves setting the verified address again
keeps it verified and sends and counts no email, while a different address
is unverified and an unverified one can be set again for a new code.
`TestDrainNoticesWaitsForEmailsInFlight` (unit) proves a shutdown waits, up
to its deadline, for an invitation email still being sent.

### Collectives surfaces: who may see a membership, and what the counters mean

The three collectives queries in `queries/groups.sql` carry a COPY of
`SearchCollectives`'s visibility predicate, and copies drift. The corpus in
`internal/handler/testdata/collective-visibility.yaml` therefore asks the shipped
`SearchCollectives` the same question about the same world and treats it as an
ORACLE: a case where a new surface and the oracle disagree about a collective is
a failure, unless the contributor opt-in - which the oracle does not carry - is
the declared reason. Cases run through the real HTTP handlers with a real viewer
session, because both gates live in SQL and asserting them against a Go
re-implementation would prove only that the re-implementation agrees with itself.

The second corpus, `internal/handler/testdata/contributor-optin.yaml`, is the
opt-in matrix on BOTH viewer-facing surfaces. Its shape assertion matters as much
as its filtering: withholding memberships is answered with 200 and an EMPTY LIST,
never 403, because a refusal would itself confirm that hidden memberships exist.
The loader refuses any case that declares a non-200 status.

Three things the corpora pin that are easy to get wrong later:

- A collective holding only submissions awaiting review IS listed among a
  person's contributions, with `approved_count` zero. The counters do the
  filtering; a join that filtered on approved status would drop the row.
- `approved_count` and `pending_count` count DISTINCT TRANSCRIPTS;
  `rejected_attempt_count` and `withdrawn_attempt_count` count EVENTS. The one
  case where those genuinely diverge is a transcript accepted, withdrawn and
  accepted again, and it is named
  `approved_count_counts_transcripts_not_attempts`.
- `withdrawn_attempt_count` counts withdrawals by the owner (`retracted`) and
  removals by the collective (`revoked`) TOGETHER. The two statuses stay
  distinct in the ledger and the per-submission surfaces still name the actor;
  only this profile-level total adds them up, which is why
  `collective_with_retracted_and_revoked_shares` exists - a counter matching
  only one of the two passes every single-status case and still hides half the
  withdrawals. Before this counter existed those events were counted in none of
  the others, and an acceptance test found the consequence: a contribution that
  was submitted, refused three times and then withdrawn reported three refusals
  on the profile and nothing at all when opened.

`collectives_batch_test.go` is the no-N+1 guard: both surfaces answer a page of
several collectives with exactly one query, counted through the mock querier. A
single-collective case cannot tell one query from a query per collective, so
every case in `testdata/collectives_batch/batch_cases.yaml` names several.

### Owner submissions in one collective: the ledger-pairs read

`internal/handler/collective_submissions_integration_test.go` +
`testdata/owner-collective-submissions.yaml` cover
`GET /api/v1/users/me/collectives/{groupId}/submissions`, the owner-only
listing of EVERY (transcript, collective) pair a person has offered to one
collective. Its whole reason to exist is a pair with NO current-state row: the
derived row is a fold that keeps only live states, so a pair whose last event
was a retraction or a revocation has none, and the surface this replaces - which
read the derived row - answered "no submissions of yours are on record in this
collective" to a person its own profile had just told about three refusals. The
corpus therefore drives a live pair, a retracted pair, a revoked pair, the exact
refused-three-times-then-withdrawn history the acceptance test found, an open
submission, and a mixed case holding a live pair and a withdrawn pair at once.
That mixed case is the one a projection-backed read cannot survive quietly: it
SHORTENS the answer rather than emptying it, which looks like a working endpoint
until somebody counts.

It reuses `collectiveWorld` from `collectives_visibility_integration_test.go`,
so the ledger is built by the shipped share handlers rather than written behind
them, and it has to run against a real database because the distinction it
asserts is produced by the derivation trigger. Every collective in the corpus is
CURATED, so a submission opens an attempt the case can then decide or withdraw,
and `event_num` is the ordinal of the ATTEMPT, not of the step: a decision
closes the same attempt in place, while withdrawing an ACCEPTED contribution
appends a further one. The loader refuses any history the write paths could not
produce - a second open attempt, a decision with nothing open, a removal of
something never accepted - because a case describing an unreachable state cannot
fail for a reason a real regression would.

The owner boundary is a property of the ROUTE, not of a predicate: there is no
username segment anywhere on the path, and the three non-contributor shapes - a
signed-in member of the same collective, a signed-in caller outside it, and no
authenticated caller at all - all come back `404`, never `403`, so the answer
never confirms that a history exists. A caller whose listing is empty gets the
same `404`, which is why the query itself is the boundary. Rows are matched by
transcript rather than by position, because the response is ordered by
`recorded_at` and two events recorded in one clock tick would make a positional
assertion flake without saying anything about the endpoint.

### Share-event history: the owner-facing read over the same ledger

`internal/handler/share_event_history_integration_test.go` +
`testdata/share-event-history.yaml` cover
`GET /api/v1/users/me/collectives/{groupId}/transcripts/{transcriptId}/events`,
the owner-only endpoint that reads `ListShareAttempts` back out as a numbered
history. It reuses `shareWorld` from `share_attempts_integration_test.go` to
drive the same submit/decide/unshare/remove steps and build a genuine attempt
ledger, then calls `ListShareEventHistory` directly as three viewers: the
transcript's owner, a different signed-in member of the same collective, and no
authenticated caller at all. The fixture asserts a mixed five-state history
returns in `event_num` ascending order, that a still-pending event carries no
`decided_at` and no actor, that `decided_by_actor` renders only the closed class
`owner | collective | moderator` and never a raw user id, and that both
non-owner shapes come back `404` rather than `403` so the response never
confirms the transcript exists. Like the share-attempt lattice above, this has
to run against a real database: the actor class and the ordering both come from
data the derivation and the ledger's own `ORDER BY` produce, not from anything
the Go test computes itself. It carries `//go:build integration` and runs
under `make backend-encrypted-test` alongside the rest of this file's real-Postgres
suites.

### Pull request reads: one rule, four surfaces

`GET /transcripts/{id}/pulls`, the `pull_requests` summary on list rows,
`stats.pull_request_count` on the collective reads, and `GET /users/me/stats`
all start from one candidate read per page or scope
(`ListPullRequestCandidatesByTranscripts` and its owner and collective twins in
`queries/pull_request_attachments.sql`) and filter it with one Go function,
`pullRequestReadable`. The rule has one copy on purpose, and the tests are split
along the same line:

- `internal/handler/testdata/pull-request-visibility.yaml` +
  `pull_request_reads_test.go` pin the rule one attachment at a time through the
  production route with the candidate read mocked: public repository to anyone,
  private repository to its author and the linking collective's members, and
  nobody else - including a signed-in reader GitHub would admit to the
  repository. Every case also asserts GitHub was never asked a permission
  question.
- `transcript-pulls.yaml`, `personal-stats.yaml`, and
  `pull-request-summaries.yaml` run against real PostgreSQL through a declared
  world (`pull_request_reads_world_integration_test.go`) that writes shares
  through the attempt ledger and attachment states through
  `promptattach.Transition`, detaching last so a pull request can be attached
  early and detached late. Between them they prove, for the transcript
  statement and the collective statement alike, what only the database
  decides: the state filter, the repository link join scoped to the
  attachment's own collective (an unlinked repository's attachment is omitted,
  and another collective linking the same repository as public changes
  nothing), membership from `group_members` (a pending join request is not
  membership), approved shares only in the collective count, zero for a viewer
  the collective does not let read its transcripts, 404 for a caller who cannot
  read the transcript (byte-identical to a transcript that does not exist),
  distinct counts, and newest first by the later of attached and detached. Each
  summary case lists every row its surface returns, so a row that appears or
  vanishes fails. The helper-member expansion's summaries are asserted in
  `collective_grouped_integration_test.go`.
- `pull-request-read-failures.yaml` makes exactly one read fail on each of the
  list, flat and grouped collective, transcript, stats, and picker surfaces (the rest are real)
  and requires a 500 naming it, so no surface serves a failed read as zero pull
  requests; the helper-member expansion's failure case is in
  `collective_grouped_integration_test.go`.
- The list summaries cases require `[]` tags on untagged rows.
- The title and head branch reads have their own unit tests in
  `pull_request_reads_test.go`: views of one pull request share one read, a
  read and a list each stop at the deadline, a list starts no read after it or
  after its caller leaves (counted from the cache's own tables against a
  GitHub that holds reads, with explicit failure bounds), a
  read one caller started still answers the next caller, each outcome is
  remembered for its window at explicit instants, the table stays bounded, and
  the shipped bounds themselves are pinned.
- `router/transcript_pulls_route_integration_test.go` drives the production
  router: a signed-in owner reads their private transcript's pull requests (200)
  and a caller with no session gets 404, which the anonymous rows in
  `router/testdata/attachment_route_auth.yaml` cannot tell from a route that
  ignores the session. The anonymous response is byte-identical to a missing
  transcript's response.
- `repo-publishers.yaml` pins `publisher_count`: distinct owners of transcripts
  with an APPROVED share to the collective whose remote `schema.RemoteLabel`
  reads as that github.com repository. An unshared transcript, a submission
  awaiting review, a share to another collective, and a remote on another host
  all count nothing.
- `pull-request-list-queries.yaml` is the no-N+1 guard. It counts every
  statement at the pool (a pgx tracer) while the flat transcript list, the flat
  collective read, and the grouped collective read answer a page of one row and
  a page of fifty, and fails when the two differ. Every row must carry a summary
  of two, its own owner and its own tag, and the collective count twice the page
  size, so the guard cannot pass on empty or misplaced reads. (The helper-member
  expansion fills its page through the same function as the grouped read.)

Titles and head branches come from GitHub through the pull request fake in
`pull_request_reads_github_fake_test.go`; a pull request it does not describe is
served with both null.

### The collective policy: one matrix, one router proof, one plan check

The policy of a collective is one table of actions and facts in
[`backend/internal/collectiveaccess`](backend/internal/collectiveaccess/collectiveaccess.go);
its doc comment and `docs/database-invariants.md` show the table, and
`TestPolicyTableIsDocumented` holds both copies equal to it. The matrix
`backend/internal/collectiveaccess/testdata/collective-read-matrix.yaml` gives
each action's answer cell by cell; the Go policy and the SQL row functions of
migration 062 must give it, and
`backend/internal/collectiveaccess/testdata/collective-facts.yaml` tests each
fact alone in Go and in SQL. Change a row in the matrix first. The fact
functions of migration 062 are temporary: village#516 replaces them and
rewrites the bodies of the row functions.

- **Router proof.** `TestReaderSurfacesThroughProductionRouter`
  (`handler/reader_surfaces_integration_test.go`, fixture
  `handler/testdata/reader-surfaces.yaml`) seeds each world on one migrated
  database and reads every surface (each transcript route, the page of ids, the
  collective page and its counts, the global lists, the pull, the repository
  reads) as each of seven viewers through `router.New`. The fixture is the one
  source of the expected answers; the driver fails on a missing world, viewer or
  surface by name, and computes the derived checks from the server's answers.
  Set `READER_SURFACES_FAILURES_TSV=<file>` to write each failing
  world, viewer and surface as one line.
- **Public collective cases.** `TestPublicCollectiveReads`
  (`handler/testdata/public-collective-reads.yaml`) keeps one named case per
  answer; its required-name list is `requiredPublicCollectiveReads`.
- **Which statements ask the policy.** The key `action` (`read_transcript`,
  `pull_transcript`, `list_transcript_globally`) and the key `facts_for` of
  `database/queries/testdata/transcript-shares-statements.yaml`, and
  `policy_statements` of `handler/testdata/typed-access-files.yaml` (for SQL built
  in Go), list them. `TestPolicyStatementsAreDeclared` and
  `TestPolicyStatementsBuiltInGo` fail when a statement names a function of
  the policy without a line, names a fact function, or when any other place
  names `share_opens_to_every_reader`.
- **Each handler file asks its one action.** `TestEachHandlerFileAsksItsOneAction`
  holds each production file of the handler package to the one constructor of
  package `collectiveaccess` that `action_files` of
  `handler/testdata/typed-access-files.yaml` names for it. Equal rows give equal
  answers today, so only this guard sees a wrong constructor at a call site.
- **The row is inlined.** `TestPolicyStatementsInlineTheirRows` (generated
  package) and `TestGoBuiltPolicyStatementsInlineTheirRows` (handler) prepare
  each listed statement on a migrated database and read its generic plan: no
  call of a function of 062 (row or fact) may show, and each statement (of the
  three actions, and each `facts_for` statement) shows the call of
  `share_opens_to_every_reader`. A
  probe function with a `SET` clause is the control. Both need the integration
  tag and a migrated database (`go run ./cmd/server -migrate-only` first for the
  generated package); both plan in well under a second. When PostgreSQL cannot
  infer a parameter type, give the types in `param_types` of the manifest line.
  Both read plans through `backend/internal/database/queryplan`, the one plan
  reader of these tests.
- **Closed-set literals.** `TestNoPlainStringForAClosedSet` reads every
  production file of the handler package; `excluded_files` of
  `handler/testdata/typed-access-files.yaml` lists a file it skips, with the
  reason. `samples` prove the closed-set check (`TestNoPlainStringForAClosedSet`)
  can fail; `policy_samples` prove the row-function literal check
  (`TestPolicyStatementsBuiltInGo`) can fail; and
  `database/testdata/visibility-filter-samples.yaml` proves the visibility
  filter check (`TestStatementFiltersFollowTheirRows`) can fail.
- **The gate requires these tests by name.** The `access` group of
  `scripts/gate-required-tests.yaml` (handler package) and the `policy-plan`
  group (generated package) fail the integration gate when one of them did not
  run and pass, so a renamed or deleted access test cannot drop out silently.

### Pull, skip-gate, publish-idempotency, and explicit-backfill families

Newer real-Postgres families worth knowing when touching those paths:

- **Skip-gate** (`pull_skip_gate_integration_test.go`), the batch currency probe:
  `TestPullSkipGate_CurrencyMatrix` (fixture-driven `contentCurrent` /
  `annotationsCurrent` pos+neg), `TestPullSkipGate_PullScopingOmission` (a
  non-pullable other-owner id is absent from the response `Results`; the
  byte-level shape non-leak is the schema module's own test),
  `TestPullSkipGate_OwnerScopedAnnotations` (another owner's annotations for the
  same session never move the answer), and `TestPullSkipGate_CrossOwnerNoOracle`
  (a caller's answer is byte-identical whether or not another owner published
  identical content).
- **Source-keyed publish idempotency**
  (`publish_idempotency_regression_integration_test.go`): publish identity is the
  SOURCE (owner + `local_id`, enforced by `UNIQUE(owner_id, local_id)`);
  `content_hash` is a value-only column and never an identity key.
  `TestPublishSourceKeyedIdempotency` (same `local_id` re-push reuses the row; a
  distinct `local_id` with identical content is a separate fork) and
  `TestPublishForksSurvive_NoContentKeyedIdempotency` (two byte-identical
  publishes under distinct `local_id`s both persist as separate rows carrying the
  same non-null `content_hash`, proving the ABSENCE of content-keyed dedup). These
  are a regression lock on source-keyed identity, not a constraint test.
- **Explicit content identity repair** (`internal/backfill`): the listener-free
  `-backfill-content-identity` mode composes the real encrypted blob store and
  processes pending rows. Normal startup never launches this job.
- **Explicit title repair core** (`internal/backfill`): strict `dry-run` and
  `apply` modes use bounded UUID keyset pages. Dry-run executes the complete
  sanitation and legacy-content decision path without issuing an update. Apply
  changes both title fields atomically only when both prior values and
  `updated_at` still match; a concurrent owner edit wins. The integration suite
  uses real PostgreSQL and the production migrator and title pipeline while
  controlling only encrypted object-storage reads. Row failures continue and
  produce a final nonzero result without logging title, object, path, remote, or
  identity content.

  Operators run the listener-free maintenance path explicitly:

  ```bash
  cd backend
  go run ./cmd/server -backfill-titles=dry-run
  go run ./cmd/server -backfill-titles=apply
  ```

  Run dry-run first and inspect the seven safe summary counters: `scanned`,
  `unchanged`, `would_update`, `updated`, `derived`, `sanitized`, and `failed`.
  Apply has no count acknowledgement or manifest. A failed row remains unchanged,
  later rows still run, and the process exits nonzero only after the full scan.
  Correct the stage named by the safe row log and rerun. Neither mode rewrites S3;
  both require the normal PostgreSQL, encrypted-blob, and KEK authority needed to
  authenticate historical content.

- **Session-origin resolution and scope** (`internal/sessionorigin`,
  `internal/backfill`, `internal/handler`): the producer declares who drove a
  session when it can, one classifier decides when it cannot, and every surface
  derives from the single stored value.
  - `internal/sessionorigin/testdata/classification/cases.yaml` is the rule
    itself: a real user prompt; a command invocation on the system role, on the
    user role, and carrying attributes; the teammate-driven worker shape; a
    system-only session; a command-only session; an empty payload; unreadable
    content; a whitespace-only user turn; a prompt found late in the turn order;
    tool work with no assistant turns; a command wrapper quoted mid-turn; and an
    unlisted wrapper whose name merely starts with a recognized one. The loader
    pins the row count and requires every named arm. The two long production
    shapes differ only in the one turn that says who started the session, so the
    row that classifies `user` cannot pass for another reason.
  - `internal/handler/testdata/session_origin_publish/cases.yaml` pins what
    publish stores, including the fail-safe value for content that cannot be
    decoded, plus a re-publish that replaces the class when the content changes.
    It also pins the declared-first resolution: a declared `agent` stored over a
    payload this server would call `user`, a declared `user` stored over a
    payload it would call `agent`, a declared `unknown` that returns the
    decision here and stores the classified answer, and an out-of-menu
    declaration refused with `400` that writes nothing. These run against the
    real handler with a mocked querier, so the assertion is the exact value
    passed to `CreateTranscript` / `UpdateTranscriptByOwnerAndLocalID`, and the
    refusal row additionally asserts `CreateTranscript` was never called.
    Every row states what this server's own classifier answers for the same
    turns, and the test recomputes that answer from the published bytes: a
    declared row whose classifier agrees with the declaration is rejected by the
    loader, because such a row passes whether or not the declaration was
    honoured. The declared-`unknown` row carries the same requirement one step
    further - its payload must be one the classifier resolves to `agent`, or the
    row would also pass for an implementation that stored the publisher's word
    verbatim. The refusal needles are authored in the corpus rather than taken
    from the production message, and the loader requires the refusal row to
    carry the named clause subset in `requiredPublishOriginRefusalNeedles` plus
    an echo of its own `declared_origin`; extra needles are allowed, and
    `loader_cases.yaml` proves each guard by mutating a fresh corpus. The
    loader's deletion guard is the required-arm name list; it pins no row
    count, so adding an arm is one edit to the corpus.
  - `internal/handler/testdata/session_origin_discovery/cases.yaml` pins the
    discovery scope over real PostgreSQL: the default list hides agent-driven
    sessions for anonymous and owner callers, an explicit `origin` returns
    exactly that class, unclassified rows list like user rows, `agent_total`
    follows the same filters, and an unsupported value is a 400. A companion
    test opens a hidden agent transcript by direct link and requires 200 — the
    scope is discovery, never access control.
  - `internal/handler/testdata/discovery_pagination/token_order.yaml` pins
    `sort=tokens` over real PostgreSQL: rows order by the token total
    (`token_count`, else `tokens_in` plus `tokens_out`, else last), one row per
    arm, including a sum past the BIGINT range. `requiredTokenOrderArms` is the
    deletion guard, and the frontend's `transcript-token-total.yaml` proves the
    same arms for the total Explore shows.
  - `internal/backfill/testdata/origin_backfill/cases.yaml` runs
    `-backfill-origins` end to end: dry-run writes nothing, apply installs the
    decision, a rerun is a no-op, a read failure leaves the row untouched, and a
    concurrent write wins the compare-and-set.
  - `frontend/src/testdata/agent-session-grouping.yaml` is the mounted proof
    that a declared origin and a classified one are indistinguishable
    downstream. It drives the REAL Explore and profile routes with REST mocked
    and asserts the collapsed group, its count, the expanded rows, and the row
    badge, over cases tagged `classified` and cases tagged `declared`; the
    loader requires at least one of each and guards deletion by case name rather
    than by a row count. Run it with `pnpm test` from `frontend/`.

  ```bash
  cd backend
  go run ./cmd/server -backfill-origins=dry-run
  go run ./cmd/server -backfill-origins=apply
  ```

  Inspect the five safe summary counters: `scanned`, `unchanged`,
  `would_update`, `updated`, and `failed`. A failed row remains unchanged and
  stays fully visible, later rows still run, and the process exits nonzero only
  after the full scan.

### Migrate first, then run

Each integration test calls `database.RunMigrations(pool)` itself and migrations
are idempotent, but some tests assume an already-migrated DB. So migrate once up
front, exactly as CI does:

```bash
export TEST_DATABASE_URL="postgres://test:test@localhost:5432/village_test?sslmode=disable"

cd backend && DATABASE_URL="$TEST_DATABASE_URL" go run ./cmd/server -migrate-only

cd backend && go test -tags=integration -race ./...
```

`-migrate-only` applies every registered migration and exits without starting the
HTTP listener (`cmd/server/main.go`). Migrate-only requires database authority,
not JWT, S3, or KEK authority. A local database that applied an earlier text
of migration 062 must be created again: the runner skips a recorded version.

### Skip-when-unreachable

Some individual integration tests skip when Postgres is absent, which keeps
focused laptop runs possible. The aggregate `make backend-encrypted-test` rejects
every skip event, so unavailable PostgreSQL or RustFS cannot appear green.
The pool-based tests skip on both pool creation and ping failure:

```go
pool, err := pgxpool.New(ctx, pullTestDatabaseURL(t))
if err != nil {
    t.Skipf("cannot create pool (%v); set TEST_DATABASE_URL", err)
}
defer pool.Close()
if err := pool.Ping(ctx); err != nil {
    t.Skipf("cannot reach test database (%v); set TEST_DATABASE_URL", err)
}
```

(`internal/database/sqlc/cli_sessions_test.go` opens a single connection with
`pgx.Connect` instead of a pool, so it skips only on the connect failure - there
is no separate ping there.) Tests that gate on `-short` also `t.Skip` in short
mode.

### Hermetic cleanup via FK cascade

Tests insert real rows with hardcoded identities (e.g. fixed GitHub IDs like
`980001`, `690001`, `924001`) and clean up by **deleting the owning user** -
`ON DELETE CASCADE` then removes every dependent row (transcripts → shares,
commits; groups → members; api_keys; annotations). The cascade chain is rooted at
`users(id)`:

```
users
 ├─ transcripts (owner_id … ON DELETE CASCADE)
 │   ├─ transcript_shares            (cascade only; the writer fence lets it through)
 │   ├─ transcript_share_attempts
 │   └─ transcript_commits
 ├─ groups (created_by …)
 │   ├─ group_members
 │   ├─ transcript_shares (group_id …)
 │   └─ transcript_share_attempts (group_id …)
 ├─ api_keys
 └─ annotations
```

```go
defer func() {
    _, _ = pool.Exec(ctx, `DELETE FROM users WHERE github_id = $1`, testGitHubID)
    // cascades clean shares / commits / groups / members / keys / annotations
}()
```

Two cleanup styles are in use, both hermetic:

- **Delete-owning-user-in-defer** - e.g. `annotations_push`,
  `setup_integration` (owners with no transcripts). Suites whose fixtures own
  transcripts use the `cleanupOwners` variant instead (`pull`,
  `commit_atomicity`, `groups_counts`, `license_roundtrip`,
  `list_license_parity`, the governance suites) - see the migration-026
  cleanup requirements below.
- **Transaction rollback** - `migration_024_content_hash_integration_test.go`
  and `internal/database/sqlc/cli_sessions_test.go` wrap each test in a
  transaction and roll back on `t.Cleanup`, so nothing ever commits:

```go
func newTestQueries(t *testing.T) (*Queries, pgx.Tx) {
    // ... conn, _ := pgx.Connect(ctx, testDatabaseURL(t)) ...
    tx, err := conn.Begin(ctx)
    // ...
    t.Cleanup(func() {
        _ = tx.Rollback(ctx)
        conn.Close(ctx)
    })
    return New(tx), tx
}
```

These suites are **not** idempotent across runs against an un-cleaned DB: the
hardcoded identities collide on `UNIQUE` constraints (e.g. `github_id`). The
cleanup is what keeps reruns green - don't remove it, and don't disable it.

**Migration-026 cleanup requirement - deleting only the owning user is no longer enough** for
tests that own transcripts, for two reasons: the `BEFORE DELETE` retract trigger
is **fail-closed** (a bare `DELETE FROM users` whose cascade touches transcripts
aborts without `app.actor_id`), and the audit table has **no FK** (cascades never
clean it) while being **append-only** (a bare `DELETE` on it is blocked). The
canonical order lives in `internal/handler/integration_helpers_test.go`:

```go
defer cleanupOwners(t, ctx, pool, owner)
// = collect the owners' transcript ids
//   → delete transcripts AS THE SYSTEM ACTOR (execAsSystem: one txn, SET LOCAL app.actor_id)
//   → delete users (no transcripts remain ⇒ the cascade fires no trigger)
//   → purgeAuditRows LAST (the deletes above just re-appended 'retracted' rows;
//     single txn with SET LOCAL app.audit_maintenance='on'; errors are t.Errorf-loud)
```

A test that deletes all its transcripts in-body must still purge the audit rows
for the ids it captured (`defer purgeAuditRows(t, ctx, pool, ids)`) - the
cleanup helper finds nothing left to collect and orphan audit rows accumulate.

## Transcript integrity and the scry fake

Village asks a separate service, scry, whether a readable transcript carries
suspect turns, stores the answer, and shows a notice to every reader of a
flagged transcript. The check is off unless `SCRY_URL` and `SCRY_SHARED_SECRET`
are both valid (see [`docs/environment.md`](docs/environment.md)). The data rules
are in [`docs/database-invariants.md`](docs/database-invariants.md), "Transcript
integrity (migration 049)". Tests never reach a real service.

### The fake: `scry.Fake`

`backend/internal/scry/fake.go` is an in-process `httptest` server that speaks
the contract's health and check routes. Production code never imports it.

- `NewFake(t, version)` starts it and stops it with the test; `Settings()` gives
  the client settings that reach it, with `FakeSecret` as the bearer secret.
- `/healthz` needs no secret, as on the real service; a wrong or missing bearer
  gets 401 only on the check route. A test that sends a wrong secret therefore
  sees health succeed and every check refused.
- `Answer(HashOf(sessionDetail), response)` scripts an answer. The key is the hash
  of the session detail the fake receives, NOT the stored `content_hash`. A key
  from the wrong source matches nothing and the request gets the default
  unflagged reply, so every test that answers by key also asserts
  **`Unanswered() == 0`**. Without that assertion a mistyped key passes as
  "nothing flagged".
- `Fail(status)` fails every call, health included. `FailCheck(status)` fails only
  check, so health keeps answering. Zero restores both. `SetVersion` changes the
  reported checker version.
- `Requests()` lists the check requests the fake answered, oldest first. It leaves
  out checks refused for their secret, forced to fail, or not valid requests; a
  test that must count those wraps the client in its own counting checker.

### Calling the worker: `integrityTick`

`integrityTick(ctx)` is one pass of the background worker with no timers: ask
health, list candidates under the held checker version, and check each in turn.
Tests call it directly (`TestIntegrityTriggers` drives it with `tick` steps), so
there is no sleep and no goroutine to race. The pass pauses between two calls
only when the service has a spacing set, so a test that does not want the pause sets it to zero.

- **The held version.** The worker holds the highest checker version it has seen,
  from health or from an answer, and only moves it forward. Every pass lists and
  records under the held version. An answer from a newer checker moves it, and the
  rest of the same pass lists again under the new version, so a sweep starts
  without waiting for the next health call. Versions compare as numbers, never as
  text (`1.10.0` is later than `1.9.0`). `integrity-versions.yaml` holds the
  table; a rollback to an older checker is picked up only at restart.
- **Nothing is written when health fails.** The pass ends before it touches the
  database.
- **A refused secret is the operator's fault, not the content's.** A 401 or 403
  on check gives the attempt back uncounted and ends the pass; only a check the
  service answered with 200, or failed with another status, re-arms the one
  warning.
- Only `NewWithDrain` starts the worker, because only it hands back the drain that
  stops it (`TestOnlyNewWithDrainStartsTheIntegrityCheck`), and `DrainIntegrity`
  waits for a check in flight to be recorded
  (`TestDrainIntegrityWaitsForACheckInFlight`).

### Fixtures

Every case table is a YAML fixture with a required-name manifest, never a bare
count. Names that start with `integrity`, `scry`, `migration-048`, `migration-049`,
`publish-evidence` or `pull-publish-metadata`:

| Fixture | Test | What it pins |
|---|---|---|
| `scry/testdata/scry-client.yaml` | `TestScryClient` | the client against a scripted server: round trips, redirects not followed, bounded bodies, closed error classes; error text never carries the secret, the URL or response content |
| `handler/testdata/scry-configuration.yaml` | `TestScryConfiguration` | the feature is on only for an http or https URL plus a secret of the required length; each failure logs one line naming only variables |
| `handler/testdata/integrity-request.yaml` | `TestBuildScryRequest` | the request carries the served session detail and village's own times, and nothing the row copied from the publisher |
| `handler/testdata/integrity-versions.yaml` | `TestIntegrityVersionTracking` | how the held version moves, from health and from answers |
| `handler/testdata/integrity-triggers.yaml` | `TestIntegrityTriggers` (integration) | what the worker sends and records as transcripts enter and leave the checked set, through production routes, real PostgreSQL and RustFS and the fake: exact requests, ledger rows, results and nudges |
| `handler/testdata/integrity-sticky.yaml` | `TestIntegrityStickyHistory` (integration) | flags through publish, republish, audience changes, results and deletion; the post-deletion record and its inheritance |
| `handler/testdata/integrity-served-status.yaml` | `TestServedIntegrityStatus` (integration) | what the content route serves as `integrity` to each kind of viewer |
| `handler/testdata/publish-evidence.yaml` | `TestPublishEvidenceLifecycle` (integration) | the encrypted publish-metadata object through publish, republish, rewrite and delete |
| `handler/testdata/pull-publish-metadata.yaml` | `TestPullPublishMetadata` (integration) | who may read the stored metadata through the pull route, and the uniform 404 |
| `database/testdata/migration-048-checks.yaml`, `migration-049-checks.yaml` | `TestMigration048_*`, `TestMigration049_Checks` (integration) | each CHECK and trigger of the migrations, one rolled-back statement per case |

Conventions the fixtures share:

- Steps drive the production publish, PATCH, share, review, contribution and
  content routes. Only the steps no route can reach write rows directly, and the
  fixture header says why (a seeded post-deletion record, a recorded legacy
  rewrite).
- A pre-case guard in the trigger test fails if a transcript outside the case is
  in the checked set, so a leftover cannot crowd a pass.
- The trigger test asserts the exact multiset (or order) of requests the fake
  received, that no request contains an absent content's sentinel text, the exact
  ledger and results, and that `Unanswered()` is zero.
- `assert_served` compares the content route's served session detail with the
  last request: flagged turn positions index the payload the reader sees.
- Faults (a failing result store, a failing lineage read, a wrong secret, a
  withdrawn share between listing and reading) are injected by step, through a
  `Querier` wrapper or the fake, never by sleeping.
- Hold and backoff times are computed by the database, so the ledger assertions
  read `due_in` from rows and no test moves an application clock.

### The checked set equals the non-owner edge of `transcriptViewAccess`

A transcript is checked when it is public or has any `transcript_shares` row
(`ListIntegrityCandidates`; `IsInIntegrityCheckedSet` holds the same predicate
text, and `TestCheckedSetPredicateIsShared` keeps the two equal). That covers
every transcript someone other than the owner can read, which is the non-owner
part of `transcriptViewAccess`, and also the rejected and the made-private ones
nobody else reads any more:

- a public transcript is readable by anyone;
- a shared transcript is readable by a member of a collective holding an approved
  share row;
- the owners of a collective where a submission waits for a decision can read
  it, to review it, unless it is private (`ListGroupOwnersForTranscript`);
- a withdrawn or revoked share has no row (the derivation deletes it), and then a
  private transcript is the owner's alone.

`integrity-triggers.yaml` walks each edge (public, shared, pending, rejected,
withdrawn, made private) and `integrity-served-status.yaml` checks that the served
flag follows the reader, not the visibility. Leaving the set never removes a
stored result or flag: the check was asked for while others could read the copy.

### Mutation checks

Each of these was run against the tests above and killed, with the failing case
named. Reproduce one by making the edit, running the focused test with
`-tags=integration -race -count=1`, and reverting (regenerate with the pinned
sqlc after changing a query).

| Edit | Fails |
|---|---|
| `recordIntegrityResult` skips the write unless the transcript is still in the checked set | `TestIntegrityStickyHistory`: `flag_written_after_share_withdrawn_mid_check`, `flag_written_after_made_private_mid_check` |
| open-flag view compares `scry_version` as text instead of numeric arrays (needs a fresh migrated database) | `version_order_is_numeric`, `earlier_version_checked_empty_does_not_void` |
| `RecordIntegrityTombstone` conflict clause takes `EXCLUDED.flagged_at` instead of the earlier date | `record_over_an_earlier_record_keeps_its_date` |
| `servedIntegrity` returns nothing unless the transcript is public | `TestServedIntegrityStatus`: `private_shared_flagged_present_for_owner`, `shared_flagged_present_for_member`, `pending_reviewer_sees_flag` and others |
| `canReadPublishMetadata` reads `ListGroupOwnersForTranscript` (waiting submissions only) instead of the pending-or-approved list | `TestPullPublishMetadata`: `collective_owner_approved_reads_it` |
| no checked-set test before the read | `TestIntegrityTriggers`: `left_set_between_list_and_read_sends_nothing` |
| no legacy-lineage skip | `legacy_rewrite_is_skipped_without_a_call` |
| no six-attempt cap | `six_failures_is_failed`, `store_failure_backs_off_and_caps` |
| a refused secret does not end the pass | `rejected_secret_burns_no_attempts` |
| a too-large answer is retried instead of skipped | `too_large_is_terminal` |

## Migration & sqlc test conventions

### Migrations

Migrations are embedded SQL (`//go:embed migrations/*.sql`) in
`internal/database/migrate.go`, registered in an ordered slice of
`{version, file}` and applied by `RunMigrations(pool *pgxpool.Pool) error`. Each
migration acquires the Village advisory transaction lock, checks its exact
version, executes its body, and inserts its registry row in one bounded pgx
transaction. A commit error is treated as ambiguous and a retry rechecks the
exact version under the same lock; migration files never provide their own
transaction control. A
`schema_migrations(version INTEGER PRIMARY KEY, applied_at TIMESTAMPTZ)` table
tracks what has run; each migration is checked before exec, so `RunMigrations`
is idempotent. Files are paired `NNN_name.up.sql` / `NNN_name.down.sql`. The
latest registered version is the one `wantLatestMigration` in
`migrations_registry_test.go` pins; read it there rather than from this file,
and number the next migration one above it. Versions 19 and 25 are intentionally absent
from the registry and must not be reused. See `docs/database-invariants.md` §1.

**Registry-wide invariants live in ONE central test** -
`migrations_registry_test.go` pins strictly-increasing versions and
`highest == wantLatestMigration`; bump that const in the same commit as a new
migration. This is deliberate: making each newest migration's test assert "I am
the highest" forced editing the PRIOR migration's test on
every new migration, violating the no-retrofit rule and dropping an assertion
in transit once.

A new migration `NNN` gets its **own** `migration_NNN_*_test.go`. Do not retrofit
prior migration tests. Migration 024 illustrates the two-file pattern:

- `migration_024_content_hash_test.go` - **no build tag**, runs in the unit
  suite. It reads the embedded `.up.sql` / `.down.sql` from `migrationsFS` and
  asserts structure with string checks (`ADD COLUMN content_hash`,
  `DROP COLUMN content_hash`), and asserts its own registration (version 024
  present - the registry-wide strictly-increasing/highest checks live in the
  central `migrations_registry_test.go`, per above). These need no DB.
- `migration_024_content_hash_integration_test.go` - `//go:build integration`.
  It calls `RunMigrations(pool)`, opens a transaction, and asserts real schema
  state (column present, `is_nullable = YES`, insert-NULL default, update/read
  round-trip).

The structure-test/integration-test split lets the cheap registration + SQL-shape
checks run on every `go test` while the live-DB assertions stay behind the tag.
Migration 023's integration test additionally proves a full up/down round-trip,
idempotence, and value backfill (`claude` → `claude-code`, `gemini` → `gemini-cli`).

### sqlc

Queries are authored in `internal/database/queries/*.sql` (with
`-- name: Fn :one|:many|:exec` markers) and generated into
`internal/database/sqlc/` per `backend/sqlc.yaml` (`package sqlc`, `pgx/v5`,
`emit_json_tags`, `emit_db_tags`, `emit_empty_slices`). Regenerate with `sqlc generate` from
`backend/` (where `sqlc.yaml` resolves) after editing a query or a migration the
queries read. **Never hand-edit the generated files** (`*.sql.go`, `models.go`,
`db.go` - each carries `// Code generated by sqlc. DO NOT EDIT.`).

The generated query layer is exercised through `internal/database/sqlc`'s own
`//go:build integration` tests (e.g. `cli_sessions_test.go`), which use the
transaction-rollback helper above and assert nullable columns via the `pgtype`
`.Valid` field.

## Governance testing (migration 026)

Migration 026 made the audit **trigger-written, fail-closed, and append-only**.
That changes how tests must be written; the rules below are load-bearing.

### Fixture writes need an actor

Every `INSERT` into `transcripts` fires the publish trigger (it has **no WHEN
clause**), and every `DELETE` fires retract - both fail-closed on
`app.actor_id`. Fixture helpers declare the SYSTEM actor:

- `internal/database`: `insertTranscript` issues
  `SELECT set_config('app.actor_id', SystemActorID, true)` **on the caller's
  transaction** - never a helper-owned Begin/Commit, because migration tests
  run one rolled-back outer tx for isolation (a self-contained txn would leak
  rows and FK-fail against the uncommitted owner).
- `internal/handler`: `govStore` (publish path via `inTxAs`),
  `pullInsertTranscript` / `countsInsertTranscript` (own txn + system actor),
  `execAsSystem` (teardown).

`UPDATE`s only need an actor when they MOVE a governance axis
(license/visibility): title-only and content_hash-only updates are WHEN-false
and fire nothing.

### Must-fail statements go in savepoints

An expected error aborts the whole Postgres transaction, so wrap it:
`sp, _ := tx.Begin(ctx); _, err = sp.Exec(ctx, …); sp.Rollback(ctx)` - then
assert on `err`. And a fail-closed **UPDATE** test must actually change the
axis: new transcripts default to `visibility='private'`, so a
`SET visibility='private'` is WHEN-false and would pass for the wrong reason.

### Append-only means teardown uses the escape

`purgeAuditRows` is the ONLY sanctioned audit cleaner: one explicit transaction
carrying `SET LOCAL app.audit_maintenance = 'on'` + the `DELETE` - `SET LOCAL`
outside a transaction is a no-op, and pgxpool routes separate `Exec`s to
arbitrary connections, so the GUC and the statement MUST share a tx. It doubles
as the escape's positive test; the negative test asserts a bare `DELETE` fails
with the append-only error.

### Drift guards: DB seed + the module's single byte-source

Post-swap the license menu is enforced on TWO surfaces, not three: the **DB seed**
(village-owned; pinned by the migration-026 integration test) and the **contract
module's single byte-source** - served via `schema.VillageAPISpecJSON()` and enforced
via `schema.ValidatePublishRequest`, which read the SAME in-module bytes, so served
vs enforced cannot drift and no vendored-bytes guard is needed. Obligation columns
still get full-row pinning with a length check against `schema.AllLicenses`, so a new
license FORCES a new expected row. The module surface is watched by
`internal/handler/openapi_license_guard_test.go`
(`TestValidatePublish_BadLicense_ErrorBodyPinsMenu` - the verbatim cross-repo 422
menu body) and `openapi_test.go`'s `TestServeOpenAPI_ServesModuleSpec` (served bytes
== `VillageAPISpecJSON()`, menu == `AllLicenses`) +
`TestPinnedContractVersion_MatchesExpected` (the consumer-side contract-version pin).

### The convergence test is the compensating control

Guarded DDL (`IF NOT EXISTS`) silently skips existing objects, so
`TestMigration026_ConvergesAllEnvClasses` diffs three environment classes
(fresh / gen-1 025 / gen-2 025, byte-frozen fixtures in
`internal/database/testdata/`) at **catalog granularity** - columns+defaults,
named constraints, indexes, triggers, function bodies. Weaker checks miss real
bugs: the schema-wide index-name collision was invisible to
`information_schema`-only diffs. Requires `CREATEDB` (skips with guidance
otherwise; CI's service-container superuser has it).

## Test performance (measured)

Village's integration suite is fast (~4s wall for the whole `-race` run against
a local container); the one structurally expensive test is the convergence
guard, which was profiled and optimized:

| Stage | `-race` time | Lever |
|-------|--------------|-------|
| baseline | 2.85s | serial: 3 scratch DBs, each replaying migrations from scratch |
| template clone + parallel classes | 2.83s | `CREATE DATABASE … TEMPLATE` clones a shared 001–024 base; per-class work in parallel goroutines (error-returning helpers - `t.*` stays on the test goroutine); creation stays serial (concurrent CREATE from one template errors). No win yet: the base rebuild dominated |
| fresh-from-template | ~2.8s cold | the fresh class clones the base too (same embedded prefix SQL either way) |
| **content-addressed base cache** | **1.90s warm** (0.88s test-only) | `village_conv_base` persists across runs, keyed by a sha256 of the embedded 001–024 SQL (`conv_base_meta`); a prefix change rebuilds. The ONE sanctioned scratch-DB survivor |

Rules this bought us:

1. **Measure before optimizing** - the first two levers moved nothing because
   the base rebuild, not the class work, dominated.
2. **Parallel test goroutines must be error-returning** - collect results under
   a mutex, `wg.Wait()`, then assert on the test goroutine.
3. **Caches must be content-addressed and self-invalidating** - never trust a
   leftover DB without verifying what built it. The test tampers with the
   stamped hash and requires a rebuild.
4. **The zero-orphan audit invariant is a committed post-suite gate.** A
   `TestMain` in the `internal/handler` integration build runs
   `assertNoOrphanAuditRows()` after `m.Run()`, so an orphan left by a test of
   ANY ordering fails a SINGLE integration run (exit 1) even though every test
   passed - it no longer depends on running the suite twice back-to-back. The
   gate is fail-closed (only an unreachable DB returns clean; a migrate/query
   error or an actual orphan forces exit 1). `backend-tests.yml` stays at one
   integration run. Other leftover-state failures may still surface only on a
   second run, so a re-run remains a useful spot-check.

## Publish-validation tests - three distinct rejection paths

`POST /api/v1/transcripts/publish` (`internal/handler/transcripts.go`,
`PublishTranscript`) rejects in three ways that callers and cross-repo verdicts
must keep straight. **All three checks run before anything is persisted** - the
secret scan in particular is a hard gate, not best-effort (the transcript and
blob are written only after it passes; the *content-hash write* later in the
handler is the best-effort step, not the scan).

| Path | Status | Trigger | Body asserts on |
|------|--------|---------|-----------------|
| Handler field check | **400** | malformed multipart, invalid metadata JSON, non-object JSON, missing `sessionId`, missing `model` | `"Invalid multipart form"`, `"Missing metadata field"`, `"Invalid metadata JSON"`, `"sessionId is required"`, `"model is required"` |
| Schema validation | **422** | `ValidatePublish` delegates to `schema.ValidatePublishRequest` (the contract module's single byte-source schema) - type/enum violations (e.g. unknown `model.harness` not in the `BestiaryHarness` enum; `source.format` not in `{jsonl, json}`; off-menu `license`) | `"metadata failed schema validation: …"` (for an enum miss, also `"value must be one of …"`) |
| Secret scan | **422** | `scanner.ScanForSecrets` finds a planted secret in the transcript body | `scanner.FormatScanErrors(...)` → starts `"Redaction check failed. Potential secrets detected:"` |

The two **422s are different bodies for the same status**. A test (or a peasant
verdict) that asserts only `422` cannot tell a schema rejection from a secret-scan
rejection - a regression that returns the *wrong* 422 would still pass. **Assert
the body, not just the status.**

Harness keys are normalized *before* schema validation:
`normalizeMetadataHarnessKey` (`internal/handler/migrator.go`) folds legacy
`model.modelHarness` / `model.provider` and pre-rename entry harness values
(`claude` → `claude-code`, `gemini` → `gemini-cli`) into canonical
`bestiary` values. So a *legacy-but-known* harness is accepted via normalization,
while *garbage* still trips the schema enum. An omitted `model.harness` is also
rejected by the schema module's required-field rule; the handler does not carry
a separate required-field guard.

### Publish harness acceptance

`handler/testdata/publish_harness_acceptance.yaml` and its required-name
manifest drive the publish routes with one minimal strict content envelope and
authoritative metadata. Each request carries a real session token and goes
through `RegisterPublishRoutes`, the method the production router mounts
publishing with, so the session check and the route are the ones a client
reaches. They vary only the harness and the content
hash derived from it. The new Antigravity identities, the two archived values,
and a harvestable value must succeed; an unknown value must return the
schema-validation 422 before either a row or an object is written. The frozen
legacy compatibility menu is not widened by the backend module re-pin.

`TestPublishHarnessAcceptance` checks the write passed to the mock database,
including the owner the session names, and the publish receipt. `TestPublishHarnessAcceptanceRealPostgres` runs the same
cases through a migrated PostgreSQL database and checks the stored
`model_provider`; only object storage is faked. Each case owns its account and
uses the standard audited teardown. This extra database check is needed because
a direct schema test or a mocked query cannot show what the mounted transaction
stores. No subprocess or external object service is started by the test.

Mutation checks: reverting the Schema pin fails both new-harness cases, forcing the handler to store `claude-code` fails the new CLI case, and a session check that ignores the bearer token (401) or names another user fails both tests.

### Worked example - assert the body

```go
// openapi_test.go - an unknown harness must reject as a SCHEMA enum 422,
// distinguishable from a secret-scan 422 by its body.
func TestPublishTranscript_UnknownHarnessRejectsAsSchemaEnum422(t *testing.T) {
    // Fail-closed: the embedded OpenAPI validator IS the enforcement here, so a
    // nil validator fails loudly (t.Fatal), never t.Skip - see lesson 2 below.
    if payloadValidator() == nil {
        t.Fatal("OpenAPI validator unavailable - harness enum 422 cannot be exercised")
    }

    mq := &mockQuerier{
        getTranscriptByOwnerAndLocalID: func(context.Context, sqlc.GetTranscriptByOwnerAndLocalIDParams) (sqlc.Transcript, error) {
            return sqlc.Transcript{}, errFakeNotFound
        },
        createTranscript: func(context.Context, sqlc.CreateTranscriptParams) (sqlc.Transcript, error) {
            return sqlc.Transcript{}, nil
        },
    }
    h := newTestHandler(mq, &mockTranscriptBlobStore{})

    metadata := map[string]any{
        "identity":  map[string]any{"sessionId": "550e8400-e29b-41d4-a716-446655440000", "schemaVersion": 2},
        "model":     map[string]any{"harness": "totally-made-up", "model": "claude-opus-4-5"}, // not in BestiaryHarness
        "timestamp": map[string]any{"start": 1700000000000, "end": 1700000060000},
        "source":    map[string]any{"filePath": "/p/t.jsonl", "format": "jsonl"},
        "project":   map[string]any{"hash": testProjectHash, "name": "repo"},
    }
    metaJSON, _ := json.Marshal(metadata)
    body, boundary := multipartBody(t, map[string]string{"metadata": string(metaJSON)},
        `{"contractVersion":"0.1.0","kind":"session_detail","sessionDetail":{"id":"s","harness":"claude-code","turns":[]}}`)

    r := httptest.NewRequest(http.MethodPost, "/api/v1/transcripts/publish", body)
    r.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
    r = r.WithContext(withTestUser(r.Context()))
    w := httptest.NewRecorder()

    h.PublishTranscript(w, r)

    if w.Code != http.StatusUnprocessableEntity {
        t.Fatalf("status = %d, want 422; body = %q", w.Code, w.Body.String())
    }
    // BOTH substrings: proves it's the SCHEMA path (not the scanner 422),
    // and proves the enum rule specifically fired.
    if b := w.Body.String(); !strings.Contains(b, "metadata failed schema validation") ||
        !strings.Contains(b, "value must be one of") {
        t.Fatalf("want schema-enum rejection body, got %q", b)
    }
}
```

The publish-validation behavior is fuzz-covered too: `FuzzPublishTranscriptMetadata`
(`transcripts_fuzz_test.go`) feeds valid, malformed, and adversarial metadata and
asserts the handler never panics (a 500 is tolerated; a panic is not).

### Test fixtures for publish payloads

Shared, declarative fixtures live in `internal/handler/testfixtures/`. YAML
fixtures (`testdata/fixtures/{sessions,timestamps,models,stats,quality,adversarial}.yaml`)
load via typed loaders (`LoadAdversarialFixtures`, `LoadValidPayloads`,
`LoadInvalidPayloads`, …), and `combinatorial.go` crosses fixture domains
(session × timestamp × provider × model × …) via `CartesianProduct*` /
`GenerateCombinatorialPayloads` to exhaust the cross-product test space. Generated
valid payloads are validated against `testfixtures/testdata/schema.json` (a
draft-07 schema used *only by the fixtures* - distinct from the production schema
`schema.ValidatePublishRequest` compiles from the contract module, which is JSON
Schema 2020-12); invalid payloads assert both schema rejection and an
`expectedError` substring.

Separately, `internal/handler/testdata/contract/` holds **byte-level contract
corpora** for wire back-compat - `current`, `legacy-provider-keyed`,
`legacy-raw-jsonl`, `legacy-metadata-field` - each with `{valid,invalid}/`
`{metadata,content,annotations}.json`. These prove the migrator accepts old
peasant wire shapes (key folding, value canonicalization) while still rejecting
genuinely-invalid ones.

Prefer these fixtures over inline literals: a single contract change should update
one fixture, not N tests.

### Enriched transcript preservation gate

`internal/handler/testdata/retained_unknown.yaml` holds the six-harness unknown
record/block corpus. Strict YAML loading and required-name and harness membership
guards protect it. `TestRetainedUnknownEncryptedPublicationReadPull` publishes
each case through the authoritative handler into real PostgreSQL and encrypted
RustFS, then compares initial raw pull, canonical rewrite, repeated content reads,
and subsequent pull. Complete JSON-text payloads retain whitespace, arbitrary
number literals, pointers and ordering, including a payload larger than 64 KiB.
The existing outer 8 MiB and depth limits still apply to content that carries
retained evidence; no payload is shortened.
The test also checks the persisted partial mirror, private access and deletion.

`retained_unknown_receiver.yaml` extends that real-service proof with HTML-heavy
and Unicode-separator payloads that fit the actual 8 MiB wire budget but would
exceed it if reserialized with additional escaping. Canonical JSON responses do
not request optional HTML escaping. The encoder checks its actual emitted size;
when mandatory Go string escaping would still exceed the cap, read repair keeps
the validated original envelope and performs no database or object mutation.
Bare details can be wrapped without re-encoding their payload strings. The test
compares retained fields to an independent original-wire oracle and requires the
capability after each read, not just equality between two Schema decodes.
Case-fold aliases beside canonical evidence, in both orders and at the envelope,
are rejected before side effects; replacement refusals also compare audit state.
Alias-only evidence with a missing harness or a legacy provider label is also a
strict rejection marker, including Unicode folding and empty/null members. The
real-service suite installs such invalid historical bytes through the encrypted
writer fence and requires both display and pull to refuse them without mutations.
Native message/tool data remains opaque to public-root discovery, as pinned by
`retained_unknown_dispatch.yaml`.

The receiver corpus also constructs and measures final envelopes of exactly
8,388,607, 8,388,608 and 8,388,609 bytes. Accepted envelopes preserve every retained
byte on publish/read/pull. The above-limit replacement leaves prior storage
unchanged. Every successful no-write fallback read, including repeats, compares
the complete row, governance audit, object write/delete counters and authenticated
original bytes, not just a write count.

`retained_unknown_size_limit.yaml` pins which envelope limit applies. The 8 MiB
limit follows the retained parts themselves: a non-empty `retainedUnknown` member
at any depth, with or without `diagnostics.partial`. An upload that only declares
`diagnostics.partial` and carries no part keeps the general 128 MiB limit. Each
case runs through the publish and stored-read boundaries on the same bytes, and
the cases marked `publish` also run through the publish handler, where a refused
one states the whole answer a person gets. `publish_size_text.yaml` pins how that
answer writes a size: one that is over the limit never reads as the limit.
A transcript over the general limit is refused before its unread parts are found,
so the handler looks for them in the whole file and says to update Peasant when
it finds one (`publish_multipart_limits.yaml`).

`retained_unknown_boundaries.yaml` covers malformed/null evidence, source-order
and pointer errors, metadata partial disagreement, document limits and escaped
secrets. The scanner inspects decoded payload strings and key/value pairs without
rewriting the stored JSON text. Contract refusals and secret-scan refusals assert
their distinct bodies, and rejected replacements preserve the prior row and blob.
Complete JSON embedded inside string values is inspected recursively with
`UseNumber`; key/value inspection uses assignment form so existing AWS rules apply.
Inspection is bounded to 16 embedded-string layers, 64 MiB of cumulative decoded
JSON candidate bytes and 1,048,576 visited nodes. Each decoded document retains the
8 MiB/depth-64 scanner bounds. Exhaustion or ambiguous embedded JSON refuses the
publish with a payload-free remediation message; it never means scanning succeeded.
These are fail-closed inspection budgets, not storage truncation or new wire limits.
Scanner findings and outward messages contain allowlisted rule names only, never
matches, decoded values, native keys or paths. Required fixtures assert private
sentinels absent from complete HTTP responses and captured logs for direct,
escaped and embedded secrets on both retained and whole-upload scan paths.
The boot-time base preservation proof includes the same corpus; a lossy canonical
encoder withholds capabilities and refuses enriched publication before writes.

The current backend module pin, its Village API version and the frontend
package pin are stated once, in AGENTS.md "Shared wire contract and licensing";
this file does not repeat them. Mounted contract bytes are pinned against the independently downloaded GitHub release asset in
`backend/internal/router/testdata/published_schema.yaml`; the body validator uses
that same module's embedded document. The grouped contribution transition
preserves `groupId` on deprecated `/groups` and requires `group_id` on canonical
`/collectives`, with the same authorized `transcriptList`. The raw mounted
PostgreSQL test can write its exact response bytes to a test-owned
`COLLECTIVE_WIRE_EVIDENCE_DIR`; run
`node frontend/scripts/verify-published-collective-wire.mjs <evidence-dir> <old-package-root>`
to test them against the installed current npm validator and an independently
installed published Schema0.25.0 package. This is a producer/parser proof, not
hand-authored response normalization or a source-workspace substitute.

The served/enforced contract retains optional
session and turn `thinkingLevel` / `thinkingLevelRaw` evidence and the
`thinking_level_v1` preservation capability. That addition, introduced in
Village API0.25.0 compared with0.24.0, added the two thinking-level types and
optional properties and extended the capability description without changing
the existing menus, required arrays or manifest shapes. The current contract retains the
pull request reads (a transcript's pull requests as the narrow
`VillageTranscriptPullRequest` row, the caller's totals, list-row summaries, and
the collective and repository counts), retained unknown evidence, and the
preceding head-remote prompt-request contract. Consumer
release still requires a published Schema tag and the corresponding module pin.
For a pre-release contract prototype only, the encrypted aggregate accepts an
explicit absolute `GOWORK` pointing outside the repository; its default remains
`GOWORK=off`. Never commit a local `replace` or ship with an unpublished module.

`internal/handler/testdata/session_graph_publication.yaml` drives the canonical
raw-decoder rejection tests and typed migration/rewrite equality tests. It keeps
input-count absence, measured zero, positive values, and invalid lexical values
distinct; the full graph case retains separate source/starter targets, public
anchor refs, folded tool provenance, and earlier-history bodies beyond preview
limits. Required case names guard deletion independently of the fixture size.

`TestSessionGraphEncryptedPublicationAndPull` uses real PostgreSQL and the real
encrypted RustFS store through mounted publish, metadata, content, and pull
handlers. It exercises explicit replacement and exact retry on one owner/local
identity, the production immutable rewrite, and compares refused requests against
the complete owner-scoped transcript/audit/share state plus observed writes to
the real encrypted store. The migration's separate database fixture verifies
historical NULL preservation, SQL shape constraints, and down migration.
These tests require the released canonical graph APIs and run under the same
no-skip encrypted aggregate as other preservation proofs; source-level fixtures
are not proof of a deployed receiver's capability.

`internal/handler/testdata/provenance_preservation/cases.yaml` is the canonical
corpus for the production provenance-preservation proof. Provenance preservation
means durable session-relationship evidence survives unchanged — relationships
and their public anchors, the root session identity, the submission count
including a measured zero and the safe-integer maximum, every nonempty purpose
including an unknown one, retained earlier history, and per-block plus folded
tool provenance. It is durable evidence, not a rendered graph. The corpus
declares each case's exact capability inventory; a required-name inventory guards
it against deletion or silent renaming, and known-field decoding rejects unknown
members.

The production proof runs `NewContentMigrator` and the same typed canonical
rewrite boundary used by `GetTranscriptContent`, migrates the re-emitted bytes
again, and compares the full durable payload plus the re-derived capability of
every case, uncached, through an injectable encoder. `GET
/api/v1/schema/version` advertises the sealed `session_graph_provenance_v1`
token only while that proof passes, and the publish gate refuses a
provenance-bearing transcript before secret scan or storage when it does not.
The withholding is fail-closed and per proof: a failing base enriched-content
proof withholds the whole advertisement, while a failing provenance proof
withholds only the provenance token and keeps the shared evidence tokens for
content that carries no relationship evidence. The returned list is always the
closed inventory in canonical lexicographic order, so it always satisfies
`schema.ValidateContentCapabilityAdvertisements`.

The negative is executed, not descriptive metadata: a substitute encoder at the
real typed rewrite boundary deletes relationships, root identity, submission
count, purpose, retained history, and per-block provenance. It must make the
proof fail, hide only the provenance token, and make the provenance publish
precondition refuse with a no-write explanation. Keep this production-point
negative when the canonical rewrite code moves.

Batch transcript upload is still unimplemented. The registered route is guarded
by `internal/router/testdata/publish_batch_refusal.yaml`: anonymous requests keep
their authentication refusal, and authenticated requests keep HTTP 501 regardless
of body shape. Tests mount the real router and authentication middleware, assert
no object write, and compare transcript, governance-audit, share-attempt, and
derived-share rows against real PostgreSQL. This is not a successful batch-upload
contract and does not change the implemented collective batch share/review flows.

The database-only `grouped_query_projection.yaml` fixture executes generated
global candidate, cycle, owner-local probe, and collective candidate queries on
PostgreSQL independently of frontend or wire-package adoption. It protects the
nullable count projection and the JSONB lateral-edge/cycle query's actual SQL
execution, not merely whether sqlc can parse the source.

The same family also contains `pi.yaml`, `pi_boundaries.yaml`, and
`pi_field_loss.yaml`. These synthetic public fixtures cover all five native
metadata attachment kinds, assistant/tool/summary owners, partial and absent
token fields, exact zero, distinct equal-valued owners, recorded cost strings,
image placeholders, and metadata-local numeric/string limits. Required-name
inventories guard the corpora against accidental deletion.

`TestPiEncryptedPublishRewriteReadPull` runs the real multipart handlers over
PostgreSQL and the production encrypted RustFS store. It compares publication,
display, canonical rewrite, and pull values. Refusals compare the complete
transcript row, audit and relationship ledgers, authenticated stored bytes, and
object-write/delete counters. Stored-invalid cases install an encrypted historic
generation through the actual database writer fence, then assert that read and
pull refuse it without changing storage. Run it under `make backend-encrypted-test`;
the aggregate must remain non-skipping.

The frontend's `transcriptContent.test.tsx` reuses these public fixtures through
the mounted `useTranscriptContent` fetch hook. Its fake network response exposes
`text()` only, so a regression to lossy `response.json()` fails. Additional named
legacy JSON/JSONL cases live in `frontend/src/testdata/transcript-content-raw.yaml`.

`legacy_dispatch.yaml` exercises the compatibility boundary before typed
decoding. Sparse historical detail, JSONL, arrays, and opaque raw publication/pull
retain their original paths. Pi identity, trusted publish/stored harness context,
or structural presence of detailed usage, refs, or native metadata requires the
strict Schema public root; null and empty members count as present. Strict
failures cannot retry through legacy migration. Older observed-model-only
content retains its distinct publication and historical-read policies.

`TestLegacyDispatchEncryptedPublicationAndReads` mounts every routing case over
real PostgreSQL and encrypted RustFS, compares rejection snapshots and raw pull
hashes, and verifies repeated legacy display reads are no-ops. The same named
corpus participates in capability evaluation. `dispatch_mutations.yaml` proves
that removing a discriminator, bypassing strict parsing or trusted context, or
falling back after strict failure withholds capabilities and refuses enriched
publication. With the namespace-preserving contract pinned, public tool
`namespace` presence—including an empty string—selects strict parsing and
requires `tool_namespace_v1`. The preservation proof withholds every advertised
capability if either empty or nonempty namespace evidence changes on rewrite.

Provider message content, parts, and recognized tool argument/result bodies are
opaque to public-root discovery, not to the recursive JSON syntax scanner.
Benign `turns`, `sessionDetail`, and `contractVersion` application-data keys are
paired with genuine mixed-public-root refusals in the routing corpus. A mutation
that wrongly refuses opaque tool data also withholds preservation capabilities.

`legacy_rendered.yaml` is shared by the Go mounted read-handler tests and the
browser fetch-hook/production-route tests. The Go tests assert the exact first
rendered response and second-read no-op; the browser tests consume those same
responses, including empty harness and Go-zero timestamps, rather than testing
only source JSONL. Legacy data reaches the existing shared viewer unchanged.
Pi identity or new structural evidence still selects strict Schema parsing
without error fallback. The full route and contribution preview wait for their
same-ID metadata and pass its known harness to the content hook; the cache key
includes that context so a legacy-validated result cannot satisfy a Pi read.
The shared strict corpus also covers absent, empty, mixed-case nonempty, null,
non-string, and escaped-duplicate namespace forms. Real encrypted tests compare
the accepted value after publication, canonical rewrite, rendered read, and raw
pull, while rejected forms preserve the database, blob, audit, relationship,
and object-counter snapshots. Selected metadata strings accept a synthetic
51,175-byte value; 65,537-byte values still fail the independent 64-KiB limit.

`internal/handler/testdata/observed_model_preservation/` is the strict corpus for
the optional `TurnDetail.observedModel` evidence introduced by the released
Schema module. The loader uses known-field decoding, one-document enforcement,
an exact case count, an independent required-name inventory, and uniqueness
checks. The enriched case contains repeated A, changed B, and an omission; the
legacy case contains no observations and must never gain one.

The production proof runs `NewContentMigrator` over the stored envelope, encodes
through the same typed canonical rewrite boundary used by `GetTranscriptContent`,
then migrates and compares the re-emitted turns. `GET /api/v1/schema/version`
advertises the schema-owned flat `observed_model_v1` capability token only when that proof
passes. Publish remains backward compatible for content without observations.
Content carrying `observedModel` fails closed before scan/storage if the proof is
unavailable, with a response explaining that nothing was written and that the
client must retry against a Village advertising the capability.

The negative is executed, not descriptive metadata: the test substitutes an
encoder at the real typed rewrite boundary that deletes `observedModel`. It must
make the preservation proof fail, produce an empty capability set, and make the
enriched publish precondition refuse. The same failing evaluator must still let
the no-observation legacy fixture through. Keep this production-point negative
when the canonical rewrite code moves; a synthetic standalone marshal test does
not replace it.

### Thinking-level preservation gate

`internal/handler/testdata/thinking_level_preservation/` is the strict corpus for
the optional session-level `thinkingLevel` seed, its bounded native
`thinkingLevelRaw` spelling, the in-session `thinkingLevelHistory` change list,
and the same per-turn pair on assistant turns.
`cases.yaml` is loaded by production code
(`thinking_level_preservation.go`) with known-field decoding, one-document
enforcement, an exact case count, an independent required-name inventory, and
uniqueness checks. It holds an enriched case (session seed plus history plus
per-turn canonical and raw values, including `ultra`/`custom`, `off`/`none`, a
raw-only spelling and a multibyte raw), a history-only case whose token
requirement comes solely from a non-empty history, a legacy-contract case
carrying levels, and a legacy case without levels whose absence must stay absent
(absence is never the canonical `off`).

`executeThinkingLevelPreservationProof` runs `NewContentMigrator().Migrate`, the
injected canonical rewrite encoder, and `Migrate` again, then compares the exact
re-emitted JSON of every session, history, and turn member and requires the
re-emitted payload to need `thinking_level_v1` exactly when evidence is expected.
Boot caches it as the third verdict of `EvaluatePreservationProofs`. `GET
/api/v1/schema/version` advertises `thinking_level_v1` only while it passes; a
failing thinking-level proof withholds only that token, and a failing base proof
still withholds the whole advertisement. The publish gate validates level
evidence (canonical set, raw bounds, assistant-only turns, and each history
entry's canonical/raw rule) before secret scan or storage, and refuses
level-bearing content while the proof fails with a no-write message naming the
token and the negotiation endpoint. Level-free legacy publishes stay accepted.
Any `thinkingLevel`/`thinkingLevelRaw`/`thinkingLevelHistory` member, under any
casing, selects strict public-root decoding so a legacy projection cannot drop
it. The read path runs `validateThinkingLevelValues` after migrate-on-read and
refuses invalid stored session, history, or turn values without rewriting.

The negative is executed, not descriptive: `negative.yaml` dispatches each
registered operation to a real encoder, and the field-drop encoder strips every
thinking-level member (seed, raw, and history) after the production canonical
encoder. It must fail exactly the three level-bearing cases, withhold only
`thinking_level_v1`, refuse the enriched publish on the mounted handler with no
scan, probe, row, or blob write, and still accept the legacy publish.
`publish_gate.yaml` and `read_evidence.yaml` drive the mounted publish and read
handlers; mutation tests prove each loader rejects a count-preserving name,
operation, or fragment substitution. `thinking_level_lifecycle_integration_test.go`
publishes the enriched case through real PostgreSQL and encrypted object storage
and asserts the exact values on the display read and the pull. Keep the
field-drop negative at the production rewrite boundary when the canonical rewrite
code moves.

## Cross-repo contract tests & gate-faithful expectations

The publish/pull wire format is a contract owned jointly by the
`github.com/peasant-labs/schema` module (source of truth), the peasant client
(producer), and village (the enforcer that validates via
`schema.ValidatePublishRequest` and serves `schema.VillageAPISpecJSON()` - one
module byte-source, no vendored copy). See
[`AGENTS.md`](AGENTS.md#shared-wire-contract-and-licensing) for
the ownership rules. Tests that cross this boundary must match the **system's real
policy** and **couple the two repos so they can't drift**. Lessons distilled from
these systems:

- **Pin the error body so verdicts and behavior can't drift.** Two rejections can
  share a status (the secret-scan 422 vs a schema/enum 422 are both `422`). A
  peasant verdict that asserts only `http_status: 422` cannot tell them apart, so
  a regression returning the *wrong* 422 still passes. Pin the verdict's
  `error_contains` to the **exact** body string village returns (e.g.
  `"value must be one of"` for an enum miss, or the
  `"Redaction check failed. Potential secrets detected:"` prefix for the scanner)
  - that one string is what keeps the producer test and the server behavior coupled.

- **Don't `t.Skip` the safety net - fail closed.** A test that `t.Skip`s when its
  validator/dependency is missing **self-disables exactly when the protection is
  gone**, and the skip reads as green. The publish validator is backed by the
  contract module's schema, always compiled into the test binary, so if it ever
  fails the test should `t.Fatal` (fail-closed), not skip. (Skipping is
  correct only for genuinely-external dependencies that are *expected* to be
  absent - e.g. the integration suite's `t.Skipf` when Postgres is unreachable.
  An always-present in-binary validator is not that case.)

- **Pin expectations to the real policy - never fake data to hit a number.** If a
  test needs an N, derive N from the system's actual gate, not from doctored
  inputs. (Cross-repo example: fixtures that legitimately lack a `model` are
  *held* by the client's no-model gate; giving them a placeholder model to force a
  higher count would *circumvent* the very gate the test should prove.) Encode the
  expected value as a **named constant** and assert the *reason* a row was
  accepted or rejected, not merely that a count changed.

- **Validation belongs in the schema, not an ad-hoc handler guard.** Strengthening
  a field rule means change it in the schema module → regen → tag → **re-pin
  `go.mod`** here → let `ValidatePublish` (`schema.ValidatePublishRequest`) enforce
  it. A handler guard that rejects something the schema doesn't declare makes the
  server enforce an **undocumented** rule with a dishonest message (a real example: a
  guard returned `"metadata failed schema validation: model.harness is required"` while
  the schema declared no `required` fields). If an interim guard is truly
  unavoidable, give it an honest message and a tracking issue.

- **Prove the test goes RED on the pre-fix tree.** An assertion can guard a
  *different* invariant than the bug you think it covers. Revert the fix locally
  and confirm the new test actually fails before trusting it.

- **Reuse the fixture structure.** Add new expected values as named constants /
  fixture entries (`internal/handler/testfixtures/`, the contract corpora); the
  loaders and generic tests pick them up without new assertion helpers. Don't
  inline literals across test files.

### Attachment grants and deletion

`attachment-grants.yaml` drives mounted collective approval, batch approval,
rejection, removal, member-departure and accepted membership routes against real PostgreSQL, asserting
both the actual posted check and unchanged visibility. It also revokes a shared
read grant during the real GitHub post and observes reconciliation.

`attachment-deletion.yaml` drives the mounted transcript deletion route from
preview, attached, detached and posting states. It checks durable digest bytes,
owner-page privacy, empty remote reposts, a late artifact write, historical
preview reads and failed remote edits. Production row locks serialize derived
copies with deletion; fixtures execute that boundary rather than copying it.
Tests purge their captured deletion-surviving governance audit rows explicitly.

Two of its cases delete the session that started the attached one, and expect
the same.

`delete-subagents.yaml` states which transcripts one deletion takes: the subagents
of the same owner at every depth, also when they are shared or public on their
own, and nothing else. Each case checks the row, the stored content and the
recorded deletion of every session, those that must stay included, and repeats
the request. These are tests of their own in
`delete_subagents_integration_test.go`: a failure half way, an object store that
refuses, two deletions at once, a subagent that appears while the deletion waits
for its locks, a publish that is still running, a stranger refused by each of the
three owner checks on its own, a client that hangs up before the content is
removed, and the content cache. `attachment-deletion.yaml` also checks in every
case that the attachment of someone else is left alone.

`attachment-legacy-operations.yaml` protects release-under-publish-lock, a stale
already-released binding and the older marked binding cleared by a reattach,
including the second pull request's actual repost. `attachment-actor-lookup.yaml`
separates missing accounts from retryable database errors at the lookup boundary.
All corpora use strict decoding and required-name manifests.

`attachment-refresh-budget.yaml` observes the real batch helper's query contexts
and exact shared deadline, including a canceled caller and a failing first read.
It needs no real-time sleep or external service: the invariant is the completion
budget, not database lock timing.

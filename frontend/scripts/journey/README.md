# Village journey harness (Playwright)

Scripted, agent-runnable **feature flows** that produce motion evidence and
machine-readable validation. This is the interaction/motion arm the screenshot
harness in `scripts/visual/` does not cover; it does not replace that harness or
its pixel/provenance gates.

A journey boots the app and a **composed** mock REST backend, drives a real
feature, and asserts the semantic surface (ARIA roles), the design-system
contract (computed tokens), routes, and WCAG. A failing run keeps its trace and
video; every run records the ARIA tree and axe report.

## Run

```sh
# both themes, artifacts under scripts/journey/.artifacts
pnpm journey

# CI shape: JSON report + screenshots, no HTML report copy
pnpm journey:ci

# a still frame per test is captured by default; disable with:
JOURNEY_SCREENSHOT=off pnpm journey

# a trace per test (openable inline from the report); failures always keep one
JOURNEY_TRACE=1 pnpm journey
# equivalent CLI override: pnpm exec playwright test --config playwright.journey.config.mjs --trace on

# a video per test (the heavy one; opt-in)
JOURNEY_VIDEO=1 pnpm journey

# capture viewport (default 720p); raise it to match the Puppeteer gates
JOURNEY_VIEWPORT=1396x939 pnpm journey

# open the HTML report
pnpm journey:report
```

Note: `--trace <mode>` is the only artifact flag on the Playwright CLI;
screenshots and video are `use` config options, controlled here by the
`JOURNEY_SCREENSHOT` / `JOURNEY_VIDEO` env switches.

The harness starts the app and a single composed mock itself (`webServer` in
`playwright.journey.config.mjs`) on ports `3010` (app) and `8799` (mock), so no
manual setup is needed. The composed mock (`scripts/journey/mock.mjs`) serves the
browse fixtures in-process and the transcript-detail fixtures from
`scripts/visual/mock-rest.mjs` behind an internal port: one command, no mock
selection and no port matrix. Override ports with `JOURNEY_APP_PORT` /
`JOURNEY_MOCK_PORT` if they collide.

A journey declares the world it needs with `setScenario(request, 'empty')`
(`lib/scenario.mjs`), which calls the mock's `POST /__mock/scenario`; reset it to
`'default'` when done. `'transcript-owner'` serves the owner's collectives on
`GET /collectives` for the transcript page's `manage access` popup, and every
scenario change restores the owned transcript's audience.

Chrome is the NixOS-packaged browser: set `CHROME_PATH`, or accept the default
profile path. No Playwright browser download is required, which is why this works
on NixOS without `playwright install`.

## Long transcript preview

For a hands-on preview, start the composed mock with `MOCK_DEMO_ATTACHMENTS=1`
and point the frontend at that mock's `/api/v1` address. Open
`/transcripts/long-demo` (or `/transcripts/5d625d28-937e-4d9f-bd1a-1a44890d6112`).
The regular production transcript route renders an 84-turn synthetic export
implementation with 28 tool calls, edit diffs, touched files, a reproduced cursor
failure, and saved review labels. The final assistant response includes the export
flow as a Mermaid fence; choose `view diagram` to render it, or `view source` to
read the original. Labels added in the preview live in memory;
changing the mock scenario restores the initial labels. The endpoint is absent
when the opt-in flag is off. The landing example stays separate.

The narrative lives in `testdata/long-transcript-demo.yaml`. Its fixtures pass
through the schema parser and the existing transcript/owner fixture makers.
Fairtrade derives phases, diffs and files from the actual tools rather than
from a second presentation model.

`longDemoClaudeRecords(cwd)`, exported by `lib/long-transcript-demo.mjs`, produces
the same narrative as 112 native Claude Code JSONL records for a disposable
Peasant database. The local producer determines how those records fold into
rendered turns:

```sh
mkdir -p /tmp/long-demo-recordings /tmp/activity-export-demo
node --input-type=module <<'JS' > /tmp/long-demo-recordings/5d625d28-937e-4d9f-bd1a-1a44890d6112.jsonl
import { longDemoClaudeRecords } from './scripts/journey/lib/long-transcript-demo.mjs'
for (const row of longDemoClaudeRecords('/tmp/activity-export-demo')) console.log(JSON.stringify(row))
JS
```

Ingest only that session with Peasant's `harvest --source-harness claude-code
--source-path /tmp/long-demo-recordings --session
5d625d28-937e-4d9f-bd1a-1a44890d6112
--output /tmp/long-demo-data/peasant/peasant-sync --detect-commits=false`, using explicit disposable
`--data-dir`, `--config-dir`, `--state-dir`, and a config with `selection.mode: all`.
The explicit disposable `--output` is mandatory: `--data-dir` relocates the
database but does not relocate the harvest command's default normalized output.
Do not point a preview generator or ingestion run at a personal recording tree.
The displayed command outputs are synthetic fixture content, not evidence that
this sample project was built or tested.

## Artifacts

| Path | What |
|---|---|
| `report.json` | Machine-readable per-test results for agents |
| `html/` | Human report (`pnpm journey:report`) |
| `results/<test>/trace.zip` | Deterministic filmstrip + DOM snapshots (open with `npx playwright show-trace <zip>`) |
| `results/<test>/video.webm` | Live clip (failures, or `JOURNEY_VIDEO=1`) |
| `results/<test>/attachments/` | The ARIA tree (`explore-aria.yml`) and axe report (`axe.json`) |

## Size

Playwright's HTML reporter copies every attachment into `html/data/` (that is
builtin; `attachmentsBaseURL` changes only the link, not the copy), so a run's
media exists twice: under `results/<test>/` and inside the report. Measured for
the 14-test, two-theme catalog at 1280x720 with screenshots and video:

| Part | Size |
|---|---|
| report bundle (`html/`) | ~3.3 MB |
| raw results (`results/`) | ~2.9 MB |
| whole `.artifacts/` | ~6.5 MB |
| screenshots (14 PNG) | ~1.34 MB |
| video (18 webm at 800x450) | ~1.34 MB |
| `index.html` (test/step metadata) | ~0.5 MB |

Traces dominate when forced on: one trace is several MB, so keep `JOURNEY_TRACE`
off for a full-catalog run. Agents do not need the HTML report (`report.json`
plus the persisted `axe.json`/ARIA files are ~1 KB), so a CI run can drop the
HTML reporter, or `JOURNEY_SCREENSHOT=off`, to avoid the duplicated media.

## CI and PR evidence

`.github/workflows/journey.yml` runs `pnpm journey:ci` on every pull request,
uploads `scripts/journey/.artifacts/` as a workflow artifact, and posts the
evidence as a comment per run through `scripts/journey/ci-post-evidence.mjs`:

- a title and the workflow run / commit ids;
- one sticky comment: the newest run expanded, each previous run appended and
  collapsed so the history stays in one place;
- one collapsible block per journey, headed with **passed** or **failed**; failed
  journeys render expanded and passing journeys collapse. Inside are the dark
  image, dark clip, light image and light clip, each alone in its own paragraph.

Media is uploaded to GitHub's user-attachments endpoint to get URLs, so a single
comment carries all images and clips without hitting `gh`'s 50-file cap. GitHub
renders a video player only when the video link is alone in its paragraph or
cell; any text sharing the line turns it into a plain link. Clips are converted
to H.264 mp4 where Playwright's bundled ffmpeg or system `ffmpeg` on `PATH` is
available, and full traces stay in the workflow artifact.

The journey job runs inside the Playwright container, so `report.json` records
container paths (`/__w/...`). The `evidence` job runs outside the container on
`ubuntu-latest`, checks out the default branch into `reviewed/`, downloads the
`journey-artifacts` upload into `notes/` (`EVIDENCE_DIR: notes`), and runs
`node reviewed/frontend/scripts/journey/ci-post-evidence.mjs`. `evidence-paths.mjs`
re-roots container `/.artifacts/` paths (after the last `/.artifacts/` or local
directory segment) into `EVIDENCE_DIR`, and confines direct, re-rooted, and
symlinked paths strictly inside `artifactsDir` via `realpathSync`, rejecting any
recorded path or symlink target outside it without probing outside paths.
Each journey selects its final attempt (so passing retries report as passed),
posts its first screenshot and the clip of its own page (`video.webm`) rather
than the blank page axe opens (`video-1.webm`) — falling back to the first other
clip that resolves only when `video.webm` is absent — and converts clips with
Playwright's bundled ffmpeg or system `ffmpeg` on `PATH`. When the report lists
screenshots or clips and none of them is on disk, the step emits an `::error::`
annotation and the comment says so. The cases live in `testdata/evidence-paths.yaml`
and run under `pnpm test`.

**Inline media:** `gh --attach` rejects GitHub App installation tokens ("unsupported authentication type"; gh allows OAuth/PAT/fine-grained-PAT only, and the endpoint needs repo write access). Set the **`JOURNEY_GITHUB_USER_PAT`** org secret to a machine-account fine-grained PAT (Issues: Read and write, Pull requests: Read) and the posting step uses it, so the comment carries inline screenshots and video and is authored by that account. Without it the step falls back to the App token and posts a text comment linking the artifact.

Required organization setup (once): a GitHub App with **Issues: Read and write**
and **Pull requests: Read and write** (Metadata: Read is implicit), installed on the
organization with access to this repository. Store the App's client id in the
`JOURNEY_APP_CLIENT_ID` org **variable** and its private key in the
`JOURNEY_APP_PRIVATE_KEY` org **secret**. Using an
App (not the default `GITHUB_TOKEN`) gives a stable bot identity instead of
`github-actions[bot]`. Pull request workflows from forks do not receive
repository secrets, so fork PRs would need `pull_request_target` or
`workflow_run` instead. Because `evidence-paths.mjs` confines direct, re-rooted,
and symlinked paths inside `artifactsDir` via `realpathSync`, untrusted paths in
`report.json` cannot read or attach files outside `EVIDENCE_DIR`.

## Layout

| File | Role |
|---|---|
| `playwright.journey.config.mjs` | Two theme projects, `webServer`, reporters, artifact dir |
| `lib/determinism.mjs`, `lib/determinism-constants.mjs` | Frozen clock + seeded PRNG (vendored from fairtrade) |
| `lib/assertions.mjs` | axe, computed-token, and theme assertions (vendored from fairtrade) |
| `lib/fixtures.mjs` | Authenticated, theme-pinned, deterministic context (app-specific) |
| `lib/vendor-guard.test.mjs` | Fails when a vendored body drifts from the fairtrade canonical copy |
| `mock.mjs` | Composed backend: browse + project in-process, transcript detail proxied, scenario control |
| `lib/project-fixtures.mjs` | The project page's orphan-sessions fixtures (app-specific) |
| `lib/transcript-fixtures.mjs` | A transcript the signed-in viewer owns: its audience, share routes and pull requests (app-specific) |
| `lib/scenario.mjs` | Sets the composed mock's scenario from a journey |
| `*.journey.mjs` | One file per fundamental feature |
| `ci-post-evidence.mjs` | Posts the sticky evidence comment on a pull request |
| `evidence-paths.mjs` | Confines and resolves recorded media paths (`resolveAttachmentPath`, `collectMedia`), selects final attempts (`walkTests`), locates ffmpeg (`findFfmpeg`), and formats run blocks (`buildRunContent`) |

## Adding a journey

Add `<feature>.journey.mjs` next to `explore.journey.mjs` using the shared
`test`/`expect` from `lib/fixtures.mjs`, assert roles and computed tokens rather
than class strings, and keep every case in fixtures/data, not inline tables.

## Status and next steps

Covers Explore, the project page's orphan-sessions group, and the transcript
viewer. The app-agnostic modules in `lib/`
(`determinism-constants.mjs`, `determinism.mjs`, `assertions.mjs`) are vendored
byte-faithfully from `fairtrade-design-system/scripts/journey/lib/`;
`pnpm check:journey-vendoring` always compares each vendored body against its
committed SHA-256 pin in `lib/vendor-digests.testdata.yaml`. Setting
`FAIRTRADE_CHECKOUT` adds a comparison against the live canonical body. Every
file in `lib/` is classified in that fixture, so new app helpers must be added
as `app-local` and guard files as `guard`; shared copies remain `vendored`. `lib/fixtures.mjs` and `lib/scenario.mjs` stay
app-specific. The composed mock currently serves explore + project + transcript
+ auth; the home and collective surfaces can be folded in the same way. Served-bytes
build provenance, as the production shoots assert, is a later slice, since a dev
server cannot provide it.

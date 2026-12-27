/* Journey: the transcript page over the positioned reader.
 *
 * The real Next route and the real browser request log, against the composed mock's positioned
 * scenarios (lib/positioned-transcript-fixtures.mjs). Every positioned body comes from the one shared
 * builder (lib/positioned-bodies.mjs), so each is one Schema's parsers accept. The window and
 * numbering semantics are proved against the real handler in the backend; these journeys prove the
 * page handles contract-valid answers: which reads it makes, what it never reads, and what it shows.
 */
import { readFileSync } from 'node:fs'
import { test, expect } from './lib/fixtures.mjs'
import { setScenario } from './lib/scenario.mjs'
import { POSITIONED } from './lib/positioned-transcript-fixtures.mjs'
import { JOURNEY_COLLECTIVES } from './lib/collective-fixtures.mjs'
import { OWNED_TRANSCRIPT } from './lib/transcript-fixtures.mjs'
import { RelationshipNavigationStatus, SessionRelationshipKind, TranscriptSegmentPartitionKind } from '@peasant-labs/schema'
import { SessionDetailV2TestId } from '../../src/components/session-detail/v2/readModeTestIds.ts'
import { FLOW_GRAPH, TranscriptView, ViewerLabel, viewName } from '../../src/test/transcriptViewerNames.ts'
import { TranscriptHeaderActionsLabel, TranscriptHeaderActionsTestId } from '../../src/components/transcript/transcriptHeaderActionsNames.ts'

// The header's actions sit in the header row at a desktop width.
const DESKTOP = { width: 1440, height: 900 }
const MAIN = POSITIONED.main
const PREVIEW = POSITIONED.preview
const SNAPPED = POSITIONED.snapped
const SHORT = POSITIONED.short
const page_ = (search = '') => `/transcripts/${MAIN.transcriptId}${search}`
const MOCK_PORT = String(process.env.JOURNEY_MOCK_PORT || 8799)
const POSITIONED_TESTID = SessionDetailV2TestId.ModePositioned.wire
const HEADER_ACTIONS = TranscriptHeaderActionsTestId.Root.wire
const MORE = { name: TranscriptHeaderActionsLabel.More.wire, exact: true }
const DOWNLOAD_JSON = { name: TranscriptHeaderActionsLabel.DownloadJSON.wire, exact: true }
const POSITIONED_PATH = /\/api\/v1\/transcripts\/([^/]+)\/(header|window|segments(?:\/locate|\/\d+)?)$/

/** Every API request the page makes, in order, as URL objects. */
function recordRequests(page) {
  const log = []
  page.on('request', (request) => {
    const url = new URL(request.url())
    if (url.port === MOCK_PORT) log.push({ url, referer: request.headers().referer ?? null })
  })
  return log
}
const contentReads = (log) => log.filter(({ url }) => url.pathname.endsWith('/content'))
const positionedReads = (log, id = MAIN.transcriptId) => log.filter(({ url }) => url.pathname.match(POSITIONED_PATH)?.[1] === id)
/** One positioned read as a comparable key: its route and the query that selects what it reads. */
const readKey = ({ url }) => {
  const route = url.pathname.match(POSITIONED_PATH)[2]
  const keep = ['partition', 'section', 'page', 'anchor'].filter((key) => url.searchParams.has(key)).map((key) => `${key}=${url.searchParams.get(key)}`)
  return [route, ...keep].join(' ')
}

const stream = (page) => page.locator('.txn-stream')
const rowText = (position) => {
  const step = Math.floor(position / 2)
  const pool = position % 2 === 0 ? MAIN.prompts : MAIN.replies
  return `${pool[step % pool.length]} [step ${step + 1}]`
}
const segmentOf = (recorded) => Math.floor(recorded / MAIN.rowsPerSegment)

/** Route one positioned read of the main transcript through `answer`, once or every time. */
async function failRead(page, matches, answer, { once = true } = {}) {
  let used = false
  await page.route((url) => POSITIONED_PATH.test(url.pathname), async (route) => {
    const url = new URL(route.request().url())
    if (!(once && used) && url.pathname.includes(MAIN.transcriptId) && matches(url)) {
      used = true
      return route.fulfill({ ...answer, headers: { 'access-control-allow-origin': '*', 'access-control-expose-headers': 'Retry-After', ...(answer.headers ?? {}) } })
    }
    return route.continue()
  })
}

const openView = (page, view) => page.getByRole('tablist', { name: ViewerLabel.Views.wire }).getByRole('tab', { name: viewName(view) }).click()

/** Opens one graph the way a reader does: by its tab, or from the menu that holds the rest. */
async function openGraph(page, name) {
  await openView(page, TranscriptView.Graphs)
  const tab = page.getByRole('tablist', { name: ViewerLabel.GraphTabs.wire }).getByRole('tab', { name, exact: true })
  const more = page.getByRole('button', { name: ViewerLabel.MoreGraphs.wire, exact: true })
  await expect(more).toBeVisible()
  if (await tab.count()) await tab.click()
  else {
    await more.click()
    await page.getByRole('menuitem', { name, exact: true }).click()
  }
  await expect(tab).toHaveAttribute('aria-selected', 'true')
}

/** Opens the flow graph, and waits for it to be drawn. */
async function openFlow(page) {
  await openGraph(page, FLOW_GRAPH.wire)
  await expect(page.locator('.react-flow')).toBeVisible()
}

test.describe('positioned transcript reader', () => {
  test.beforeEach(async ({ page, request }) => {
    await page.setViewportSize(DESKTOP)
    await setScenario(request, 'positioned')
  })
  test.afterEach(async ({ request }) => { await setScenario(request, 'default') })

  test('journey-deeplink-request-set', async ({ page }) => {
    const log = recordRequests(page)
    await page.goto(page_(`?turn=${MAIN.farTurn}`))
    await expect(page.getByTestId(POSITIONED_TESTID)).toBeVisible()
    await expect(stream(page).getByText(rowText(MAIN.farTurn))).toBeVisible()
    await expect(stream(page).getByText(rowText(0))).toBeVisible()
    // The request log is exactly the open's reads: the header, the first directory page, the
    // default and the deep link's windows, and the two runs' segments, never one between them.
    const far = segmentOf(MAIN.farTurn)
    expect(new Set(positionedReads(log).map(readKey))).toEqual(new Set([
      'header',
      'segments partition=main page=1',
      'window partition=main',
      `window partition=main anchor=${MAIN.farTurn}`,
      `segments/${far} partition=main`,
      'segments/0 partition=main',
    ]))
    expect(contentReads(log)).toEqual([])
    // Opening the graphs is a reader action that reads the whole stored copy, exactly once.
    await openFlow(page)
    await expect.poll(() => contentReads(log).length).toBe(1)
    await openView(page, TranscriptView.Trace)
    await openFlow(page)
    expect(contentReads(log)).toHaveLength(1)
  })

  test('journey-short-transcript-flow', async ({ page }) => {
    // The page already holds every part, so the graph itself starts the one read it is drawn from.
    const log = recordRequests(page)
    await page.goto(`/transcripts/${SHORT.transcriptId}`)
    await expect(page.getByTestId(POSITIONED_TESTID)).toBeVisible()
    await expect(stream(page).getByText(`${SHORT.replies[0]} [step 2]`)).toBeVisible()
    expect(contentReads(log)).toEqual([])
    await openFlow(page)
    await expect(page.locator('.react-flow__node-turn')).toHaveCount(SHORT.rowsPerSegment)
    await expect(page.getByTestId(SessionDetailV2TestId.GraphLoading.wire)).toHaveCount(0)
    expect(contentReads(log)).toHaveLength(1)
  })

  test('journey-counts-the-turns-that-are-loading', async ({ page }) => {
    // The far run is held, so the page has one run and is waiting for the other.
    let release
    const held = new Promise((resolve) => { release = resolve })
    await page.route((url) => url.pathname.endsWith(`/segments/${segmentOf(MAIN.farTurn)}`), async (route) => {
      await held
      await route.continue()
    })
    await page.goto(page_(`?turn=${MAIN.farTurn}`))
    const total = MAIN.rowsPerSegment * MAIN.segments
    const bar = page.getByRole('progressbar', { name: POSITIONED.loadingBar, exact: true })
    await expect(bar).toHaveAttribute('aria-valuetext', `${MAIN.rowsPerSegment} of ${total} turns`)
    await expect(page.getByRole('status').filter({ hasText: `loading turns ${MAIN.rowsPerSegment} of ${total}` })).toBeVisible()
    release()
    await expect(stream(page).getByText(rowText(MAIN.farTurn))).toBeVisible()
    await expect(bar).toHaveCount(0)
    // The count is the first line of the conversation.
    await stream(page).evaluate((node) => { node.scrollTop = 0 })
    await expect(page.getByText(`${MAIN.rowsPerSegment * 2} of ${total} turns are loaded.`)).toBeVisible()
  })

  test('journey-graph-lists-the-picked-turns', async ({ page }) => {
    await page.goto(page_())
    await expect(stream(page).getByText(rowText(0))).toBeVisible()
    await openGraph(page, POSITIONED.pickTab)
    const drawing = page.getByRole('tabpanel', { name: POSITIONED.pickTab, exact: true })
    await drawing.locator('[data-mark]').first().click()
    const list = page.getByRole('region', { name: POSITIONED.pickedList, exact: true })
    await expect(list.getByRole('listitem').first()).toBeVisible()
    // The list and the reading switch each have their own place, so neither covers the drawing.
    const apart = (a, b) => a.x + a.width <= b.x || b.x + b.width <= a.x || a.y + a.height <= b.y || b.y + b.height <= a.y
    const [drawn, listed, zen] = await Promise.all([drawing, list, page.getByRole('button', { name: POSITIONED.zenSwitch, exact: true })].map((part) => part.boundingBox()))
    expect(apart(drawn, listed), JSON.stringify({ drawn, listed })).toBe(true)
    expect(apart(drawn, zen), JSON.stringify({ drawn, zen })).toBe(true)
    // A turn in the list opens the transcript at that turn.
    await list.getByRole('listitem').first().getByRole('button').click()
    await expect(stream(page).locator('.txn-turn.txn-active')).toBeVisible()
  })

  test('journey-v2-failure-no-content-request', async ({ page }) => {
    const log = recordRequests(page)
    await failRead(page, (url) => /\/segments\/\d+$/.test(url.pathname), { status: 500, json: { error: 'failed' } }, { once: false })
    await page.goto(page_())
    await expect(page.locator('[data-read-failure="failed"]')).toBeVisible()
    await page.getByRole('button', { name: POSITIONED.failureActions.retry }).click()
    await expect(page.locator('[data-read-failure="failed"]')).toBeVisible()
    // Nothing reads the whole document until the reader asks for a download.
    expect(contentReads(log)).toEqual([])
    const download = page.waitForEvent('download')
    await page.getByTestId(HEADER_ACTIONS).getByRole('button', MORE).click()
    await page.getByRole('menuitem', DOWNLOAD_JSON).click()
    await download
    expect(contentReads(log)).toHaveLength(1)
  })

  test('journey-number-far-target', async ({ page }) => {
    await page.goto(page_(`?turn=${MAIN.farTurn}`))
    const target = stream(page).locator('.txn-turn', { hasText: rowText(MAIN.farTurn) })
    // The served number, not a count of the rows in hand.
    await expect(target).toContainText(`turn ${MAIN.farTurn + 1}`)
    await expect(target).toHaveClass(/txn-active/)
    // The two runs are apart, and the boundary between them names what it skips.
    const gap = stream(page).locator('.txn-segboundary-between')
    await expect(gap).toContainText(`turns ${MAIN.rowsPerSegment + 1}–${segmentOf(MAIN.farTurn) * MAIN.rowsPerSegment}`)
    await expect(stream(page).locator('.txn-turn', { hasText: rowText(MAIN.numberAbsent[0]) })).toContainText('number not served')
  })

  test('journey-number-history-section', async ({ page }) => {
    const log = recordRequests(page)
    await page.goto(page_())
    const toggle = page.locator('.txn-earlier-toggle')
    await expect(toggle).toContainText(`${MAIN.history[0].turns.length} recorded turns`)
    expect(positionedReads(log).filter(({ url }) => url.searchParams.get('partition') === TranscriptSegmentPartitionKind.History)).toEqual([])
    await toggle.click()
    const section = page.locator('.txn-earlier')
    await expect(section.getByText(MAIN.history[0].turns[0].content)).toBeVisible()
    // The section numbers its own rows from its own first turn.
    await expect(section.locator('.txn-turn').first()).toContainText('turn 1')
    expect(positionedReads(log).some(({ url }) => url.searchParams.get('partition') === TranscriptSegmentPartitionKind.History && url.searchParams.get('section') === '0')).toBe(true)
  })

  test('journey-turn-requested-row-filtered', async ({ page }) => {
    // The line names the opened row by the label that row shows, which differs from its recorded index.
    await page.goto(`/transcripts/${SNAPPED.transcriptId}?turn=${SNAPPED.unservedTurn}`)
    await expect(page.getByTestId(SessionDetailV2TestId.SnappedTurn.wire)).toHaveText(
      `?turn=${SNAPPED.unservedTurn} is not in this transcript's served view, so the viewer opened ${SNAPPED.openedLabel}.`,
    )
    const opened = stream(page).locator('.txn-turn', { hasText: `${SNAPPED.prompts[0]} [step 1]` })
    await expect(opened).toHaveClass(/txn-active/)
    await expect(opened.locator('.txn-turnnum')).toHaveText(SNAPPED.openedLabel)
  })

  test('journey-opens-at-the-top-with-its-source', async ({ page }) => {
    // Another session started this one, and this viewer cannot open it: the server says so without
    // naming it. The row sits above the first turn, so the page has to open at its top.
    await page.route((url) => url.port === MOCK_PORT && url.pathname.endsWith(page_()), async (route) => {
      const response = await route.fetch()
      await route.fulfill({ response, json: { ...(await response.json()), relationshipNavigation: [{ kind: SessionRelationshipKind.StartedBy, status: RelationshipNavigationStatus.Inaccessible }] } })
    })
    await page.goto(page_())
    const source = stream(page).locator('.txn-context-source')
    await expect(source).toHaveCount(1)
    await expect(stream(page).getByText(rowText(0))).toBeVisible()
    await expect(source).toBeInViewport({ ratio: 1 })
    expect(await stream(page).evaluate((element) => element.scrollTop)).toBe(0)
    // A link to a turn still opens on that turn.
    await page.goto(page_(`?turn=${MAIN.farTurn}`))
    await expect(stream(page).locator('.txn-turn', { hasText: rowText(MAIN.farTurn) })).toHaveClass(/txn-active/)
    await expect(source).not.toBeInViewport()
  })

  test('journey-restore-reading-position', async ({ page }) => {
    // A reader reads the far run with the earlier history open, leaves for another page, and comes
    // back to the transcript's plain address.
    await page.goto(page_(`?turn=${MAIN.farTurn}`))
    const far = stream(page).locator('.txn-turn', { hasText: rowText(MAIN.farTurn) })
    await expect(far).toHaveClass(/txn-active/)
    await page.locator('.txn-earlier-toggle').click()
    await expect(page.locator('.txn-earlier').getByText(MAIN.history[0].turns[0].content)).toBeVisible()
    // The reader brings the far row to the top and scrolls back a little, so it sits lower in the
    // stream than a landing would put it.
    await far.evaluate((row) => row.scrollIntoView({ block: 'start' }))
    await stream(page).evaluate((element) => element.scrollBy(0, -60))
    await expect(far).toHaveClass(/txn-active/)
    const offset = async () => {
      const [row, box] = await Promise.all([far.boundingBox(), stream(page).boundingBox()])
      return Math.round(row.y - box.y)
    }
    const saved = await offset()
    await page.goto('/')
    const log = recordRequests(page)
    await page.goto(page_())
    // The saved turn is the reader's target, asked for by its recorded index, as a deep link is.
    await expect.poll(() => positionedReads(log).some(({ url }) => url.pathname.endsWith('/window') && url.searchParams.get('anchor') === String(MAIN.farTurn))).toBe(true)
    await expect(far).toHaveClass(/txn-active/)
    await expect(page.locator('.txn-earlier').getByText(MAIN.history[0].turns[0].content)).toBeVisible()
    // The active row is back where it sat in the stream.
    await expect.poll(async () => Math.abs((await offset()) - saved)).toBeLessThanOrEqual(2)
    await expect(page.getByTestId(SessionDetailV2TestId.SnappedTurn.wire)).toHaveCount(0)
    expect(contentReads(log)).toEqual([])
  })

  test('journey-download-after-segment-failure', async ({ page }) => {
    const log = recordRequests(page)
    await failRead(page, (url) => url.pathname.endsWith(`/segments/${segmentOf(MAIN.farTurn)}`), { status: 409, json: { error: 'changed' } }, { once: false })
    await page.goto(page_(`?turn=${MAIN.farTurn}`))
    await expect(page.locator('[data-read-failure="stale"]')).toBeVisible()
    expect(contentReads(log)).toEqual([])
    const download = page.waitForEvent('download')
    await page.getByTestId(HEADER_ACTIONS).getByRole('button', MORE).click()
    await page.getByRole('menuitem', DOWNLOAD_JSON).click()
    const file = JSON.parse(readFileSync(await (await download).path(), 'utf8'))
    // The whole stored copy, though the page holds none of it.
    expect(file.turns).toHaveLength(MAIN.rowsPerSegment * MAIN.segments)
    expect(contentReads(log)).toHaveLength(1)
  })

  test('journey-preview-readonly', async ({ page }) => {
    const log = recordRequests(page)
    await page.goto(`/collectives/${JOURNEY_COLLECTIVES.owner.id}/review`)
    await page.getByRole('button', { name: PREVIEW.title, exact: true }).click()
    const preview = page.locator('.on-contribute-preview')
    await expect(preview.getByTestId(POSITIONED_TESTID)).toBeVisible()
    await expect(preview.locator('.txn-stream').getByText(`${PREVIEW.prompts[0]} [step 1]`)).toBeVisible()
    await expect(preview.getByTestId(HEADER_ACTIONS)).toHaveCount(0)
    await expect(preview.getByRole('button', MORE)).toHaveCount(0)
    expect(positionedReads(log, PREVIEW.transcriptId).length).toBeGreaterThan(0)
    expect(contentReads(log)).toEqual([])
  })

  test('journey-referrer-policy-and-no-id-in-logs', async ({ page }) => {
    const log = recordRequests(page)
    const messages = []
    page.on('console', (message) => messages.push(message.text()))
    const entry = 'positioned-entry-21'
    const response = await page.goto(page_(`?entry=${entry}&entryKind=before_redacted_entry&entryRevision=${'c'.repeat(64)}`))
    expect(response.headers()['referrer-policy']).toBe('no-referrer')
    await expect(stream(page).getByText(rowText(21))).toBeVisible()
    expect(positionedReads(log).some(({ url }) => url.pathname.endsWith('/segments/locate'))).toBe(true)
    // No request names the page it came from, and nothing the page logs names the transcript.
    expect(log.filter(({ referer }) => referer).map(({ url, referer }) => `${url.pathname} <- ${referer}`)).toEqual([])
    expect(messages.filter((text) => text.includes(MAIN.transcriptId) || text.includes(entry))).toEqual([])
  })

  test('browser-revalidation-then-revoked', async ({ page, request }) => {
    // The far run answers busy once; while the reader waits, access is revoked, so its own
    // revalidation is answered 404.
    await failRead(page, (url) => url.pathname.endsWith(`/segments/${segmentOf(MAIN.farTurn)}`), { status: 503, json: { error: 'busy' }, headers: { 'Retry-After': '2' } })
    await page.goto(page_(`?turn=${MAIN.farTurn}`))
    await expect(stream(page).getByText(rowText(0))).toBeVisible()
    await expect(page.locator('[data-read-failure="busy"]')).toBeVisible()
    await setScenario(request, 'positioned-revoked')
    await expect(page.locator('[data-read-failure="denied"]')).toBeVisible({ timeout: 15_000 })
    // The denied state keeps nothing from the earlier read.
    await expect(stream(page).locator('.txn-turn')).toHaveCount(0)
    await expect(page.getByText(rowText(0))).toHaveCount(0)
  })

  test('withheld-fields-not-rendered', async ({ page, request }) => {
    // Served, the page names the project, so its absence below is the projection's doing.
    await page.goto(page_())
    await expect(stream(page).getByText(rowText(0))).toBeVisible()
    await expect(page.locator('body')).toContainText(MAIN.session.project)
    await setScenario(request, 'positioned-withheld')
    await page.goto(page_())
    await expect(stream(page).getByText(rowText(0))).toBeVisible()
    // Nothing the server withheld is rendered, and nothing is derived to replace it.
    for (const value of [MAIN.session.project, MAIN.session.gitBranch, MAIN.owner]) {
      await expect(page.locator('body')).not.toContainText(value)
    }
  })
})

test('journey-capability-absent-content-page', async ({ page }) => {
  const log = recordRequests(page)
  await page.goto(`/transcripts/${OWNED_TRANSCRIPT.id}`)
  await expect(page.getByTestId(SessionDetailV2TestId.ModeContent.wire)).toBeVisible()
  await expect(page.locator('.txn-stream')).toBeVisible()
  expect(log.filter(({ url }) => POSITIONED_PATH.test(url.pathname))).toEqual([])
  expect(contentReads(log).length).toBeGreaterThan(0)
})

test('journey-content-page-shows-its-loading-blocks', async ({ page }) => {
  // A server without part-by-part reading sends the whole transcript at once,
  // so the blocks are all a reader sees until it arrives.
  let release
  const held = new Promise((resolve) => { release = resolve })
  await page.route((url) => url.pathname.endsWith(`/transcripts/${OWNED_TRANSCRIPT.id}/content`), async (route) => {
    await held
    await route.continue()
  })
  await page.goto(`/transcripts/${OWNED_TRANSCRIPT.id}`)
  const blocks = page.locator('main .animate-shimmer')
  await expect(blocks).toHaveCount(4)
  const widths = await blocks.evaluateAll((all) => all.map((block) => block.getBoundingClientRect().width / block.closest('main').clientWidth))
  expect(Math.min(...widths)).toBeGreaterThan(0.2)
  release()
  await expect(page.locator('.txn-stream')).toBeVisible()
})

/* Journey: a list can be read to its end, at every width.
 *
 * A profile reaches every transcript it counts; what a person offered to a
 * collective, and the collectives they belong to, fit the screen with every
 * name whole.
 */
import { readFileSync } from 'node:fs'
import { parse } from 'yaml'
import { test, expect } from './lib/fixtures.mjs'
import { setScenario } from './lib/scenario.mjs'
import { scanAxe, seriousViolations, expectTheme } from './lib/assertions.mjs'
import { answerJson, apiPath, expectInReach, expectNoSidewaysScroll, hideDevelopmentButtons } from './lib/reach.mjs'
import { FROZEN_EPOCH_MS } from './lib/determinism-constants.mjs'
import { HOME_VIEWER } from './lib/home-fixtures.mjs'
import { allShownLabel, ProfileLibraryTestId, showMoreLabel, shownOfLabel } from '../../src/components/profile/profileLibraryLabel.ts'
import { deleteQuestionLabel, openTranscriptLabel, subagentsDeletedToo, TranscriptRowLabel, TranscriptRowTestId } from '../../src/components/transcript/transcriptRowLabel.ts'
import { AGENT_ORIGIN } from '../../src/lib/sessionOrigin.ts'
import { MembershipsLabel } from '../../src/components/collectives/membershipsLabel.ts'
import { ProfileCollectivesLabel, ProfileCollectivesTestId } from '../../src/components/collective/profileCollectivesLabel.ts'
import { testdataPath } from '../../src/test/testdataPath.ts'

const lists = parse(readFileSync(testdataPath('whole-lists.yaml'), 'utf8'))
const REQUIRED_VIEWPORTS = ['desktop', 'phone-390', 'phone-360', 'phone-320']
if (JSON.stringify(lists.viewports.map((row) => row.name)) !== JSON.stringify(REQUIRED_VIEWPORTS)) {
  throw new Error('whole-lists viewports differ from the required names')
}

const PROFILE = `/users/${HOME_VIEWER}`
const LISTS = '.on-tbl, .on-contribution-list, .on-submissions-list, .on-history-events, .on-library-end'
const when = new Date(FROZEN_EPOCH_MS - 60 * 60 * 1000).toISOString()

/** The nth transcript's title in the served library. */
const libraryTitle = (n) => `library row ${n}`

/** Answer the list reads from the fixture; everything else stays the mock's. */
async function serveLists(page) {
  const served = { subagents: 0 }
  await page.route((url) => apiPath(url) !== null, async (route) => {
    const url = new URL(route.request().url())
    const path = apiPath(url)
    if (path === '/transcripts' && url.searchParams.get('owner') === HOME_VIEWER && !url.searchParams.has('view')) {
      // The mock holds one page of rows; every page here is built from its first row.
      const firstPage = new URL(url)
      firstPage.searchParams.set('page', '1')
      const response = await route.fetch({ url: firstPage.href })
      const { transcripts: [sample], ...rest } = await response.json()
      const page = Number(url.searchParams.get('page') ?? 1)
      const size = Number(url.searchParams.get('per_page') ?? 25)
      const row = (id, title, parent) => ({
        ...sample,
        transcript: { ...sample.transcript, id, local_id: id, parent_session_id: parent, parent_transcript_id: parent, title },
      })
      // The first row's subagents: the plain list leaves them out and counts them.
      const rows = url.searchParams.get('origin') === AGENT_ORIGIN
        ? Array.from({ length: served.subagents }, (_, index) => row(`subagent-${index}`, `subagent ${index + 1}`, 'row-0'))
        : Array.from({ length: lists.library.total }, (_, index) => row(`row-${index}`, libraryTitle(index + 1), null))
      const from = (page - 1) * size
      return route.fulfill({ response, json: { ...rest, page, per_page: size, total: rows.length, agent_total: served.subagents, transcripts: rows.slice(from, from + size), next_items: rows.slice(from + size, from + 2 * size) } })
    }
    if (path === '/users/me/collectives/contributions') {
      return answerJson(route, { collectives: [{ ...lists.collective, description: null, linked_github_org: null, approved_count: 1, pending_count: 1, rejected_attempt_count: 0, withdrawn_attempt_count: 1 }] })
    }
    if (path === `/users/me/collectives/${lists.collective.id}/submissions`) {
      return answerJson(route, lists.submissions.map((row) => ({ transcript_id: row.id, title: row.title, status: row.status, event_num: 1, recorded_at: when })))
    }
    if (path.startsWith(`/users/me/collectives/${lists.collective.id}/transcripts/`)) {
      return answerJson(route, [{ event_num: 1, status: 'pending', decided_by_actor: 'owner', recorded_at: when, decided_at: null }])
    }
    if (path === '/collectives/visible') {
      return answerJson(route, lists.memberships.map((row) => ({
        id: row.id, name: row.name, description: null, acceptance_mode: row.mode, data_access: 'members_only', linked_github_org: row.org,
        role: row.role, member_count: row.members, transcript_count: row.transcripts, created_at: when, updated_at: when,
      })))
    }
    return route.fallback()
  })
  return served
}

/** Every character of the element's own text is inside its box. */
async function expectWhole(locator) {
  const cut = await locator.evaluate((element) => element.scrollWidth - element.clientWidth)
  expect(cut, `${await locator.textContent()} is cut`).toBeLessThanOrEqual(0)
}

async function still(page, testInfo, name) {
  const path = testInfo.outputPath(`${name}.png`)
  await page.screenshot({ path })
  await testInfo.attach(`${name}.png`, { path, contentType: 'image/png' })
}

async function axe(page) {
  const blocking = seriousViolations(await scanAxe(page))
  expect(blocking, JSON.stringify(blocking, null, 2)).toEqual([])
}

for (const viewport of lists.viewports) {
  test.describe(`whole lists, ${viewport.name}`, () => {
    test.use({ viewport: { width: viewport.width, height: viewport.height }, hasTouch: viewport.touch })
    const press = (locator) => (viewport.touch ? locator.tap() : locator.click())

    let served
    test.beforeEach(async ({ request, page }) => {
      await setScenario(request, 'default')
      await hideDevelopmentButtons(page)
      served = await serveLists(page)
    })

    test('a profile reaches every transcript it counts', async ({ page, theme }, testInfo) => {
      const { first, total } = lists.library
      const lastTitle = libraryTitle(total)
      await page.goto(PROFILE)
      await expectTheme(page, theme)
      const end = page.getByTestId(ProfileLibraryTestId.End.wire)
      await expect(end).toContainText(shownOfLabel(first, total))
      await expect(page.getByRole('link', { name: openTranscriptLabel(lastTitle), exact: true })).toHaveCount(0)
      const more = end.getByRole('button', { name: showMoreLabel(total - first), exact: true })
      await expectInReach(more, viewport)
      await expectNoSidewaysScroll(page, LISTS)
      await still(page, testInfo, 'library-end')
      await press(more)
      await expect(end).toContainText(allShownLabel(total))
      await expect(end.getByText(allShownLabel(total))).toBeFocused()
      await expect(page.getByRole('link', { name: openTranscriptLabel(lastTitle), exact: true })).toHaveCount(1)
      await expectNoSidewaysScroll(page, LISTS)
      await axe(page)
    })

    test('a profile row says who can read it, and asks about deleting in its place', async ({ page, theme }, testInfo) => {
      await page.goto(PROFILE)
      await expectTheme(page, theme)
      const open = page.getByRole('link', { name: openTranscriptLabel(libraryTitle(1)), exact: true })
      const row = page.locator('.on-transcript-list-row').filter({ has: open })
      const title = row.getByText(libraryTitle(1), { exact: true })
      const readers = row.getByTestId(TranscriptRowTestId.Readers.wire)
      const remove = row.getByRole('button', { name: TranscriptRowLabel.Delete.wire })
      // Both boxes in one read: pressing `delete` scrolls the page to the question.
      const sharesLine = async (a, b) => a.evaluate((one, other) => {
        const [first, second] = [one.getBoundingClientRect(), other.getBoundingClientRect()]
        return first.top < second.bottom && second.top < first.bottom
      }, await b.elementHandle())
      expect(await sharesLine(title, remove)).toBe(true)
      if (viewport.touch) {
        await expect(readers).toBeVisible()
        expect(await sharesLine(title, readers)).toBe(false)
        // Two lines, and nothing under them. A collective's name can take one more on the narrowest screen.
        if (viewport.width >= 360) expect((await row.boundingBox()).height).toBeLessThanOrEqual(2 * 28 + 24)
      } else await expect(readers).toBeHidden()

      served.subagents = 12
      await press(remove)
      const question = row.getByRole('group', { name: deleteQuestionLabel(libraryTitle(1)) })
      await expect(question).toBeFocused()
      await expect(question.getByRole('status')).toHaveText(subagentsDeletedToo(served.subagents))
      await expect(question.getByRole('button', { name: TranscriptRowLabel.Confirm.wire })).toBeEnabled()
      if (viewport.touch) expect(await sharesLine(title, question)).toBe(false)
      await expectNoSidewaysScroll(page, LISTS)
      await row.scrollIntoViewIfNeeded()
      await still(page, testInfo, 'delete-question')
      await axe(page)
      await press(question.getByRole('button', { name: TranscriptRowLabel.Cancel.wire }))
      await expect(remove).toBeFocused()
    })

    test('what was offered to a collective fits, with every title whole', async ({ page, theme }, testInfo) => {
      await page.goto(PROFILE)
      await expectTheme(page, theme)
      const section = page.getByTestId(ProfileCollectivesTestId.Section.wire)
      const open = section.getByRole('button', { name: ProfileCollectivesLabel.Submissions.wire })
      await expectInReach(open, viewport)
      const edges = await open.evaluate((button) => ({
        button: button.getBoundingClientRect().top,
        chevron: button.querySelector('svg').getBoundingClientRect().left,
        numbers: button.previousElementSibling.getBoundingClientRect(),
      }))
      if (edges.button >= edges.numbers.bottom) {
        expect(Math.abs(edges.chevron - edges.numbers.left), 'on its own line it starts where the numbers start').toBeLessThanOrEqual(1)
      }
      await press(open)
      const rows = section.getByTestId(ProfileCollectivesTestId.Submission.wire)
      await expect(rows).toHaveCount(lists.submissions.length)
      await expectNoSidewaysScroll(page, LISTS)
      for (const [index, submission] of lists.submissions.entries()) {
        const row = rows.nth(index)
        const title = row.getByRole('link', { name: submission.title, exact: true })
        await expectWhole(title)
        await expectInReach(title, { touch: false })
        const history = row.getByRole('button', { name: ProfileCollectivesLabel.History.wire })
        await expectInReach(history, viewport)
        await press(history)
        await expect(row.getByTestId(ProfileCollectivesTestId.Event.wire)).toHaveCount(1)
        await expectNoSidewaysScroll(page, LISTS)
      }
      await rows.first().scrollIntoViewIfNeeded()
      await still(page, testInfo, 'submissions')
      await axe(page)
    })

    test('the collectives a person belongs to fit, with every fact named', async ({ page, theme }, testInfo) => {
      await page.goto('/collectives')
      await expectTheme(page, theme)
      const table = page.getByRole('table', { name: MembershipsLabel.Table.wire })
      for (const membership of lists.memberships) {
        const row = table.getByRole('row').filter({ has: page.getByRole('link', { name: membership.name, exact: true }) })
        const name = row.getByRole('link', { name: membership.name, exact: true })
        await expectWhole(name)
        await expectInReach(name, { touch: false })
        await expect(row.getByRole('cell')).toHaveCount(5)
        for (const fact of membership.stacked) {
          if (viewport.touch) expect((await row.innerText()).replace(/\s+/g, ' ')).toContain(fact)
          else expect((await row.innerText()).replace(/\s+/g, ' ')).not.toContain(fact)
        }
      }
      await expectNoSidewaysScroll(page, LISTS)
      await still(page, testInfo, 'memberships')
      await axe(page)
    })
  })
}

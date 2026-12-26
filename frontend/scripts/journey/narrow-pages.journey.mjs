/* Journey: nothing scrolls sideways on a narrow phone, and a long title can be
 * read whole.
 */
import { readFileSync } from 'node:fs'
import { parse } from 'yaml'
import { test, expect } from './lib/fixtures.mjs'
import { setScenario } from './lib/scenario.mjs'
import { scanAxe, seriousViolations, expectTheme } from './lib/assertions.mjs'
import { answerJson, apiPath, expectInReach, expectNoSidewaysScroll, hideDevelopmentButtons } from './lib/reach.mjs'
import { JOURNEY_COLLECTIVES } from './lib/collective-fixtures.mjs'
import { HOME_VIEWER } from './lib/home-fixtures.mjs'
import { JOURNEY_PROJECT } from './lib/project-fixtures.mjs'
import { OWNED_TRANSCRIPT } from './lib/transcript-fixtures.mjs'
import { TitleLinkLabel } from '../../src/components/online/titleLinkLabel.ts'
import { HomeTestId } from '../../src/app/homeTestId.ts'
import { testdataPath } from '../../src/test/testdataPath.ts'

const cases = parse(readFileSync(testdataPath('narrow-pages.yaml'), 'utf8'))
const REQUIRED_WIDTHS = [320, 360, 390]
const REQUIRED_PAGES = [
  'home', 'home-loading', 'discover-transcripts', 'discover-transcripts-loading', 'discover-collectives',
  'discover-collectives-loading', 'collectives', 'collective', 'collective-repositories', 'collective-settings',
  'collective-members', 'publish', 'review', 'pull-requests', 'pull-request', 'profile', 'project', 'settings',
  'transcript', 'privacy', 'not-found',
]
if (JSON.stringify(cases.widths) !== JSON.stringify(REQUIRED_WIDTHS)
  || JSON.stringify(cases.pages.map((row) => row.name)) !== JSON.stringify(REQUIRED_PAGES)) {
  throw new Error('narrow-pages widths or pages differ from the required names')
}

const REQUIRED_COLLECTIVE_LISTS = ["everyone's transcripts", "the viewer's own"]
if (JSON.stringify(cases.collectiveLists.map((row) => row.name)) !== JSON.stringify(REQUIRED_COLLECTIVE_LISTS)) {
  throw new Error('the collective lists differ from the required names')
}

// the button of fairtrade's row title, whose name ends in the title it belongs to
const SHOW_ANY_FULL_TITLE = 'show full title'
const SHOW_FULL_TITLE = `${SHOW_ANY_FULL_TITLE}: ${cases.longTitle}`
const SHORTEN_TITLE = `shorten title: ${cases.longTitle}`

const PLACES = {
  viewer: HOME_VIEWER,
  owned: JOURNEY_COLLECTIVES.owner.id,
  transcript: OWNED_TRANSCRIPT.id,
  projectOwner: JOURNEY_PROJECT.owner,
  project: JOURNEY_PROJECT.hash,
}
const address = (path) => path.replace(/\{(\w+)\}/g, (_, place) => PLACES[place])

for (const width of cases.widths) {
  test.describe(`narrow pages, ${width}`, () => {
    test.use({ viewport: { width, height: cases.height }, hasTouch: true })
    for (const row of cases.pages) {
      test(row.name, async ({ page, request, theme }, testInfo) => {
        await setScenario(request, row.scenario ?? 'default')
        await hideDevelopmentButtons(page)
        // A held request never answers, so the page keeps its loading state.
        if (row.held) await page.route((url) => apiPath(url) === row.held, () => {})
        await page.goto(address(row.path))
        await expectTheme(page, theme)
        await expect(page.locator(row.ready).first()).toBeVisible()
        await expectNoSidewaysScroll(page, 'main')
        const path = testInfo.outputPath(`${row.name}.png`)
        await page.screenshot({ path })
        await testInfo.attach(`${row.name}.png`, { path, contentType: 'image/png' })
      })
    }
  })
}

/** Home, with its first row given a title no column can hold in two lines. */
async function openHomeWithLongTitle(page) {
  await hideDevelopmentButtons(page)
  await page.route((url) => apiPath(url) === '/transcripts' && !url.searchParams.has('view'), async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    const [first, ...rest] = body.transcripts
    await answerJson(route, { ...body, transcripts: [{ ...first, transcript: { ...first.transcript, title: cases.longTitle } }, ...rest] })
  })
  await page.goto('/')
}

for (const viewport of [{ width: 1440, height: 900 }, { width: 390, height: 844 }]) {
  test.describe(`a long title on home, ${viewport.width}`, () => {
    const touch = viewport.width < 768
    test.use({ viewport, hasTouch: touch })

    test('takes two lines, and opens in place', async ({ page, request, theme }, testInfo) => {
      await setScenario(request, 'default')
      await openHomeWithLongTitle(page)
      await expectTheme(page, theme)
      const row = page.getByTestId(HomeTestId.TranscriptRow.wire).first()
      const title = row.getByRole('link', { name: cases.longTitle, exact: true })
      const lines = () => title.evaluate((element) => Math.round(element.clientHeight / parseFloat(getComputedStyle(element).lineHeight)))
      expect(await lines()).toBe(2)
      const more = row.getByRole('button', { name: TitleLinkLabel.Open.wire })
      await expect(more).toHaveCount(1)
      await expect(page.getByRole('button', { name: TitleLinkLabel.Open.wire })).toHaveCount(1)
      await expectInReach(more, { touch })
      const path = testInfo.outputPath('long-title.png')
      await page.screenshot({ path })
      await testInfo.attach('long-title.png', { path, contentType: 'image/png' })

      if (touch) await more.tap()
      else {
        await title.focus()
        await page.keyboard.press('Tab')
        await expect(more).toBeFocused()
        await page.keyboard.press('Enter')
      }
      expect(await lines()).toBeGreaterThan(2)
      expect(await title.evaluate((element) => element.scrollHeight - element.clientHeight)).toBeLessThanOrEqual(1)
      const less = row.getByRole('button', { name: TitleLinkLabel.Close.wire })
      await expect(less).toHaveAttribute('aria-expanded', 'true')
      const blocking = seriousViolations(await scanAxe(page))
      expect(blocking, JSON.stringify(blocking, null, 2)).toEqual([])
      await less.press('Enter')
      expect(await lines()).toBe(2)
    })
  })
}

for (const viewport of [{ width: 1024, height: 800 }, { width: 390, height: 844 }]) {
  test.describe(`a long title on a collective's page, ${viewport.width}`, () => {
    const touch = viewport.width < 768
    test.use({ viewport, hasTouch: touch })
    for (const list of cases.collectiveLists) {
      test(list.name, async ({ page, request, theme }, testInfo) => {
        await setScenario(request, 'default')
        await hideDevelopmentButtons(page)
        await page.route((url) => apiPath(url) === `/collectives/${PLACES.owned}${list.answer}` && !url.searchParams.has('view'), async (route) => {
          const response = await route.fetch()
          const body = await response.json()
          const [first, ...rest] = body.transcripts ?? body
          const rows = [{ ...first, title: cases.longTitle }, ...rest]
          // the demo's viewer has one transcript here, so a second one, with its own short title, stands under it
          await answerJson(route, body.transcripts ? { ...body, transcripts: rows } : [...rows, { ...first, id: cases.secondOwn, local_id: cases.secondOwn }])
        })
        await page.goto(address('/collectives/{owned}'))
        await expectTheme(page, theme)
        if (list.show) {
          await page.getByRole('button', { name: list.menu }).click()
          await page.getByRole('radio', { name: list.show, exact: true }).click()
          await page.keyboard.press('Escape')
        }
        const row = page.locator(list.row).filter({ has: page.getByRole('link', { name: cases.longTitle, exact: true }) })
        const title = row.getByRole('link', { name: cases.longTitle, exact: true })
        await expect(title).toBeVisible()
        await page.evaluate(() => document.fonts.ready)
        const lines = () => title.evaluate((element) => Math.round(element.getBoundingClientRect().height / parseFloat(getComputedStyle(element).lineHeight)))
        await expect.poll(lines).toBe(2)
        // only the title that needs the button has one, and there is a title that doesn't need it
        expect(await page.locator(list.row).count()).toBeGreaterThan(1)
        await expect(page.getByRole('button', { name: SHOW_ANY_FULL_TITLE })).toHaveCount(1)
        // the title starts where the titles under it start
        const starts = await page.locator(`${list.row} .trow-title`).evaluateAll((titles) => titles.map((element) => Math.round(element.getBoundingClientRect().left)))
        expect(new Set(starts).size, `the titles start at ${starts}`).toBe(1)
        await expectNoSidewaysScroll(page, 'main')
        const path = testInfo.outputPath('long-title.png')
        await page.screenshot({ path })
        await testInfo.attach('long-title.png', { path, contentType: 'image/png' })

        const more = row.getByRole('button', { name: SHOW_FULL_TITLE })
        await expectInReach(more, { touch })
        await more.press('Enter')
        expect(await lines()).toBeGreaterThan(2)
        const blocking = seriousViolations(await scanAxe(page))
        expect(blocking, JSON.stringify(blocking, null, 2)).toEqual([])
        await row.getByRole('button', { name: SHORTEN_TITLE }).press('Enter')
        expect(await lines()).toBe(2)
      })
    }
  })
}

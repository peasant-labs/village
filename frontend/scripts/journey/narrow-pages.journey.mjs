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
import { CollectiveHeadLabel, CollectivePageTestId } from '../../src/components/collective/page/collectiveHeadLabel.ts'
import { HomeTestId } from '../../src/app/homeTestId.ts'
import { SearchPaletteLabel } from '../../src/components/shell/searchPaletteNames.ts'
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

const REQUIRED_COLLECTIVE_COLUMNS = ['a tablet with the sidebar open', 'a small desktop with the sidebar open', 'a small desktop with the sidebar closed', 'a desktop']
const REQUIRED_COLLECTIVE_HEADS = ['owner', 'owner without a github org', 'member', 'somebody who can join']
if (JSON.stringify(cases.collectiveColumns.map((row) => row.name)) !== JSON.stringify(REQUIRED_COLLECTIVE_COLUMNS)
  || JSON.stringify(cases.collectiveHeads.map((row) => row.name)) !== JSON.stringify(REQUIRED_COLLECTIVE_HEADS)) {
  throw new Error('the collective columns or heads differ from the required names')
}

const REQUIRED_SEARCH_SCREENS = ['a phone', 'a phone held sideways', 'a desktop']
if (JSON.stringify(cases.searchKeys.map((row) => row.name)) !== JSON.stringify(REQUIRED_SEARCH_SCREENS)) {
  throw new Error('the screens of the search box differ from the required names')
}

// the button of fairtrade's row title, whose name ends in the title it belongs to
const SHOW_ANY_FULL_TITLE = 'show full title'
const SHOW_FULL_TITLE = `${SHOW_ANY_FULL_TITLE}: ${cases.longTitle}`
const SHORTEN_TITLE = `shorten title: ${cases.longTitle}`

const COLLAPSE_SIDEBAR = 'collapse the sidebar'
const EXPAND_SIDEBAR = 'expand the sidebar'

/** The words of a heading that are drawn on more than one line. */
const brokenWords = (heading) => heading.evaluate((element) => {
  const broken = []
  const texts = document.createTreeWalker(element, NodeFilter.SHOW_TEXT)
  while (texts.nextNode()) {
    for (const word of texts.currentNode.data.matchAll(/\S+/g)) {
      const range = document.createRange()
      range.setStart(texts.currentNode, word.index)
      range.setEnd(texts.currentNode, word.index + word[0].length)
      if (new Set([...range.getClientRects()].map((line) => Math.round(line.top))).size > 1) broken.push(word[0])
    }
  }
  return broken
})

const PLACES = {
  viewer: HOME_VIEWER,
  owned: JOURNEY_COLLECTIVES.owner.id,
  joined: JOURNEY_COLLECTIVES.member.id,
  visited: JOURNEY_COLLECTIVES.visitor.id,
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

for (const screen of cases.searchKeys) {
  test.describe(`the keys in the search box, ${screen.name}`, () => {
    test.use({ viewport: { width: screen.width, height: screen.height }, hasTouch: screen.touch })
    test(screen.keys ? 'are named' : 'are not named', async ({ page, request, theme }, testInfo) => {
      await setScenario(request, 'default')
      await hideDevelopmentButtons(page)
      await page.goto('/')
      await expectTheme(page, theme)
      await expect(page.locator('main h1').first()).toBeVisible()
      await page.keyboard.press('Control+k')
      const palette = page.getByRole('dialog', { name: SearchPaletteLabel.Dialog.wire })
      await expect(palette).toBeVisible()
      // every key the box draws, by the word on it
      const named = await palette.locator('.kbd').evaluateAll((keys) => keys
        .filter((key) => key.checkVisibility())
        .map((key) => key.innerText.trim())
        .filter((word) => word !== ''))
      if (screen.keys) expect(named).toEqual(['esc', '↑', '↓', '↵', '⌘k'])
      else expect(named).toEqual([])
      const path = testInfo.outputPath('search-box.png')
      await page.screenshot({ path })
      await testInfo.attach('search-box.png', { path, contentType: 'image/png' })
    })
  })
}

/** Home, with its first row given a title no column can hold in two lines. */
async function openHomeWithLongTitle(page, path = '/') {
  await hideDevelopmentButtons(page)
  await page.route((url) => apiPath(url) === '/transcripts' && !url.searchParams.has('view'), async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    const [first, ...rest] = body.transcripts
    await answerJson(route, { ...body, transcripts: [{ ...first, transcript: { ...first.transcript, title: cases.longTitle } }, ...rest] })
  })
  await page.goto(path)
}

/** Every other row keeps its one line, or a title and one line of facts on a phone. */
async function expectShortNeighbours(page, touch) {
  const others = page.locator('[data-row-kind="row"]').filter({ hasNot: page.getByRole('link', { name: cases.longTitle, exact: true }) })
  const heights = await others.evaluateAll((rows) => rows.map((element) => element.getBoundingClientRect().height))
  expect(heights.length).toBeGreaterThan(1)
  expect(Math.max(...heights)).toBeLessThan(touch ? 88 : 56)
}

for (const viewport of [{ width: 1440, height: 900 }, { width: 390, height: 844 }]) {
  test.describe(`a long title on home, ${viewport.width}`, () => {
    const touch = viewport.width < 768
    test.use({ viewport, hasTouch: touch })

    // a phone has no columns: its facts wrap under the title
    if (!touch) {
      test('takes no room from the project names beside it', async ({ page, request, theme }) => {
        await setScenario(request, 'default')
        await openHomeWithLongTitle(page, '/?groupBy=none')
        await expectTheme(page, theme)
        await expect(page.getByRole('link', { name: cases.longTitle, exact: true })).toBeVisible()
        await page.evaluate(() => document.fonts.ready)
        await expectShortNeighbours(page, touch)
      })
    }

    test('takes two lines, and opens in place', async ({ page, request, theme }, testInfo) => {
      await setScenario(request, 'default')
      await openHomeWithLongTitle(page)
      await expectTheme(page, theme)
      const row = page.getByTestId(HomeTestId.TranscriptRow.wire).first()
      const title = row.getByRole('link', { name: cases.longTitle, exact: true })
      const lines = () => title.evaluate((element) => Math.round(element.getBoundingClientRect().height / parseFloat(getComputedStyle(element).lineHeight)))
      expect(await lines()).toBe(2)
      await expectShortNeighbours(page, touch)
      const more = row.getByRole('button', { name: SHOW_FULL_TITLE })
      await expect(more).toHaveCount(1)
      await expect(page.getByRole('button', { name: SHOW_ANY_FULL_TITLE })).toHaveCount(1)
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
      const less = row.getByRole('button', { name: SHORTEN_TITLE })
      if (touch) await expect(less).toBeVisible()
      else await expect(less).toBeFocused()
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

for (const layout of cases.collectiveColumns) {
  test.describe(`a collective's page on ${layout.name}, ${layout.width}`, () => {
    test.use({ viewport: { width: layout.width, height: 1024 } })
    for (const head of cases.collectiveHeads) {
      test(head.name, async ({ page, request, theme }, testInfo) => {
        await setScenario(request, 'default')
        await hideDevelopmentButtons(page)
        await page.route((url) => apiPath(url) === `/collectives/${PLACES[head.collective]}` && !url.searchParams.has('view'), async (route) => {
          const body = await (await route.fetch()).json()
          await answerJson(route, head.unlinked ? { ...body, group: { ...body.group, linked_github_org: null } } : body)
        })
        await page.goto(address(`/collectives/{${head.collective}}`))
        await expectTheme(page, theme)
        const heading = page.locator('main').getByRole('heading', { level: 1 })
        await expect(heading).toBeVisible()
        if (layout.collapsed) await page.getByRole('button', { name: COLLAPSE_SIDEBAR }).click()
        await expect(page.getByRole('button', { name: layout.collapsed ? EXPAND_SIDEBAR : COLLAPSE_SIDEBAR })).toBeVisible()

        if (head.closed) await expect(page.getByTestId(CollectivePageTestId.Restricted.wire)).toBeVisible()
        else {
          const row = page.locator('[data-collective-family] > tr').first()
          await expect(row.locator('.on-handle-cell')).toBeVisible({ visible: layout.columns })
          await expect(row.getByTestId(CollectivePageTestId.RowFacts.wire)).toBeVisible({ visible: !layout.columns })
          await expect(row.locator('.trow-title')).toBeVisible()
        }
        const actions = page.getByTestId(CollectivePageTestId.HeadActions.wire)
        if (head.unlinked) await expect(actions.getByRole('button', { name: CollectiveHeadLabel.ConnectGithub.wire })).toBeVisible({ visible: layout.columns })

        await page.evaluate(() => document.fonts.ready)
        expect(await brokenWords(heading), 'a word of the name is on two lines').toEqual([])
        // the description stands under the name and its actions, on a line of its own
        const [name, buttons, lede] = await Promise.all([heading.boundingBox(), actions.locator('a, button').first().boundingBox(), page.locator('main .on-lede').boundingBox()])
        expect(lede.y).toBeGreaterThanOrEqual(Math.max(name.y + name.height, buttons.y + buttons.height))
        expect(Math.round(lede.x)).toBe(Math.round(name.x))
        await expectNoSidewaysScroll(page, 'main, main .on-tbl')
        for (const action of await actions.locator('a, button').all()) await expectInReach(action, { touch: false })
        const path = testInfo.outputPath('collective-columns.png')
        await page.screenshot({ path })
        await testInfo.attach('collective-columns.png', { path, contentType: 'image/png' })
        const blocking = seriousViolations(await scanAxe(page))
        expect(blocking, JSON.stringify(blocking, null, 2)).toEqual([])
      })
    }

    test('the show menu and the list by repository', async ({ page, request, theme }, testInfo) => {
      await setScenario(request, 'default')
      await hideDevelopmentButtons(page)
      await page.goto(address('/collectives/{owned}'))
      await expectTheme(page, theme)
      await expect(page.locator('[data-collective-family]').first()).toBeVisible()
      if (layout.collapsed) await page.getByRole('button', { name: COLLAPSE_SIDEBAR }).click()
      await page.getByRole('button', { name: cases.showMenu.button }).click()
      // the menu opens over the list, never over the sidebar
      const choice = page.getByRole('radio', { name: cases.showMenu.group, exact: true })
      await expect(choice).toBeVisible()
      const [menu, column] = await Promise.all([page.getByRole('group', { name: cases.showMenu.panel, exact: true }).boundingBox(), page.getByRole('tablist').boundingBox()])
      expect(Math.round(menu.x)).toBeGreaterThanOrEqual(Math.round(column.x))
      expect(Math.round(menu.x + menu.width)).toBeLessThanOrEqual(Math.round(column.x + column.width))
      await choice.click()
      await page.keyboard.press('Escape')
      const names = page.getByText(cases.showMenu.repository, { exact: true }).filter({ visible: true })
      await expect(names).toHaveCount(1)
      await page.evaluate(() => document.fonts.ready)
      expect(await names.evaluate((element) => Math.round(element.getClientRects().length)), 'the repository name is on one line').toBe(1)
      await expectNoSidewaysScroll(page, 'main')
      const path = testInfo.outputPath('collective-by-repository.png')
      await page.screenshot({ path })
      await testInfo.attach('collective-by-repository.png', { path, contentType: 'image/png' })
    })
  })
}

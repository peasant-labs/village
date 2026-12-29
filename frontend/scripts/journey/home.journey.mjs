/* Journey: the signed-in home.
 *
 * Lands on `/` as a signed-in person and checks what the home page owes them:
 * what is waiting for a collective's approval, and their transcripts one line
 * each, grouped and with the columns they choose in the one view menu,
 * remembered on this device. Then it searches, fits a
 * phone, and opens the page for a person who has published nothing. Each test
 * records its still frame, the accessible tree and an axe report.
 */
import { writeFileSync } from 'node:fs'
import { test, expect } from './lib/fixtures.mjs'
import { setScenario } from './lib/scenario.mjs'
import { scanAxe, seriousViolations, expectTheme, expectComputedTokens } from './lib/assertions.mjs'
import { HomeTestId } from '../../src/app/homeTestId.ts'
import { HomeFirstRunLabel, HomeFirstRunTestId } from '../../src/components/home/homeFirstRunNames.ts'
import { HomeWaitingLabel } from '../../src/components/home/homeWaitingNames.ts'
import { CollectivePageTestId } from '../../src/components/collective/page/collectiveHeadLabel.ts'
import { WithdrawLabel } from '../../src/components/collective/page/withdrawLabel.ts'
import { HOME_ROWS } from './lib/home-fixtures.mjs'
import { JOURNEY_LEFT } from './lib/collective-fixtures.mjs'

async function evidence(page, testInfo, name, locator) {
  const aria = await locator.ariaSnapshot()
  writeFileSync(testInfo.outputPath(`${name}-aria.yml`), aria)
  await testInfo.attach(`${name}-aria.yml`, { path: testInfo.outputPath(`${name}-aria.yml`), contentType: 'text/yaml' })
  await page.evaluate(() => window.scrollTo(0, 0))
  await page.screenshot({ path: testInfo.outputPath(`${name}.png`), fullPage: true })
  await testInfo.attach(`${name}.png`, { path: testInfo.outputPath(`${name}.png`), contentType: 'image/png' })
}

async function expectNoSeriousAxe(page, testInfo) {
  const axe = await scanAxe(page)
  writeFileSync(testInfo.outputPath('axe.json'), JSON.stringify(axe, null, 2))
  await testInfo.attach('axe.json', { path: testInfo.outputPath('axe.json'), contentType: 'application/json' })
  const blocking = seriousViolations(axe)
  expect(blocking, JSON.stringify(blocking, null, 2)).toEqual([])
}

/** The button that opens the view menu: grouping, projects and columns. */
const viewButton = (page) => page.getByTestId('home-page').getByRole('button', { name: /^view/ })

/** Shows every row as one flat list, the way a person who chose it sees it. */
async function groupByNothing(page) {
  await viewButton(page).click()
  await page.getByRole('radio', { name: 'nothing' }).click()
  await page.keyboard.press('Escape')
}

/** One row's cell for a column, by the header order the reader sees. */
function cellOf(row, headers, name) {
  const index = headers.indexOf(name)
  if (index < 0) throw new Error(`the table draws no ${name} column`)
  return row.locator('td').nth(index)
}

test.describe('home', () => {
  test('lists what is waiting and each of your transcripts on one line', async ({ page, theme }, testInfo) => {
    await page.goto('/')
    const home = page.getByTestId('home-page')
    await expect(home).toBeVisible()
    await expectTheme(page, theme)

    await expect(page.getByRole('heading', { level: 1, name: 'your transcripts' })).toBeVisible()

    // The totals are on the profile; home opens with the work.
    await expect(page.getByRole('list', { name: 'your transcripts in numbers' })).toHaveCount(0)

    await expect(page.getByTestId('home-recent')).toHaveCount(0)
    await expect(page.locator('.on-home-library')).toHaveCount(1)

    // The shared table opens grouped by project, every group open, and every
    // host column the default saved view shows.
    const groupToggles = page.locator('[data-row-kind="group"] .libt-group-toggle')
    await expect(groupToggles).not.toHaveCount(0)
    await expect(groupToggles.first()).toHaveAttribute('aria-expanded', 'true')
    const rows = page.getByTestId(HomeTestId.TranscriptRow.wire)
    await expect(rows).toHaveCount(HOME_ROWS.length)
    for (const row of HOME_ROWS) {
      await expect(page.getByTestId(HomeTestId.Transcripts.wire).getByRole('link', { name: row.title, exact: true })).toHaveAttribute(
        'href',
        `/transcripts/${row.id}?in=home`,
      )
    }

    // The harness is the mark in front of the title. The project is the heading
    // each group already has.
    const headers = await page.locator('[data-testid="home-transcripts"] thead th').allInnerTexts()
    expect(headers).toEqual(['transcript', 'who can read', 'when'])
    const firstRow = page.locator('[data-row-kind="row"]').first()
    await expect(firstRow.getByTestId(HomeTestId.TranscriptRow.wire).getByRole('img', { name: 'Claude Code' })).toHaveAttribute('data-brand', 'claude')

    // One line each: the row is as tall as one line of its title.
    const lines = await firstRow.getByRole('link').first().evaluate((link) => link.closest('tr').offsetHeight / parseFloat(getComputedStyle(link).lineHeight))
    expect(lines).toBeLessThan(2)

    // The pull requests column is one the person turns on: two numbers, then
    // the true count of the rest.
    await viewButton(page).click()
    await page.getByRole('checkbox', { name: 'pull requests' }).click()
    await page.keyboard.press('Escape')
    const withPullRequests = await page.locator('[data-testid="home-transcripts"] thead th').allInnerTexts()
    const first = cellOf(page.locator('[data-row-kind="row"]').first(), withPullRequests, 'pull requests')
    await expect(first.getByRole('list', { name: 'pull requests' })).toContainText('#45')
    await expect(first.getByRole('link', { name: '2 more pull requests on the transcript page' })).toHaveText('+2')

    // What is waiting for a collective's approval.
    await expect(page.getByTestId(HomeTestId.CollectiveLines.wire)).toContainText('ML Reading Group')
    await expect(page.getByTestId(HomeTestId.CollectiveLines.wire)).toContainText('1 transcript waiting for the owner\'s approval in ML Reading Group')

    await expectComputedTokens(page, '[data-testid="home-page"]', {
      fontFamilyIncludes: 'atkinson',
      borderRadius: '0px',
      minFontSize: 16,
    })
    await expectNoSeriousAxe(page, testInfo)
    await evidence(page, testInfo, 'home-rows', home)
  })

  test('remembers how the table is arranged', async ({ page, theme }) => {
    await page.goto('/')
    await expect(page.getByTestId('home-page')).toBeVisible()
    await expectTheme(page, theme)
    await groupByNothing(page)
    await expect(page.getByTestId(HomeTestId.TranscriptRow.wire)).toHaveCount(HOME_ROWS.length)
    await page.reload()
    await expect(page.getByTestId(HomeTestId.TranscriptRow.wire)).toHaveCount(HOME_ROWS.length)
    await viewButton(page).click()
    await expect(page.getByRole('radio', { name: 'nothing' })).toBeChecked()
  })

  // An address saved before the view menu existed names the same grouping.
  test('opens a saved address with its grouping', async ({ page, theme }) => {
    await page.goto('/?groupBy=none')
    await expect(page.getByTestId(HomeTestId.TranscriptRow.wire)).toHaveCount(HOME_ROWS.length)
    await expectTheme(page, theme)
    await expect(page.locator('[data-row-kind="group"]')).toHaveCount(0)
  })

  test('searches your transcripts', async ({ page, theme }, testInfo) => {
    await page.goto('/')
    await expect(page.getByTestId('home-page')).toBeVisible()
    await expectTheme(page, theme)
    await groupByNothing(page)
    await expect(page.getByTestId(HomeTestId.TranscriptRow.wire)).toHaveCount(HOME_ROWS.length)

    const search = page.getByRole('searchbox', { name: 'search your transcripts' })
    await search.fill('fix')
    await expect(page.getByTestId(HomeTestId.TranscriptRow.wire)).toHaveCount(1)
    await expect(page.getByTestId(HomeTestId.Transcripts.wire).getByRole('link', { name: 'Fix flaky ingest test', exact: true })).toBeVisible()

    await expectNoSeriousAxe(page, testInfo)
    await evidence(page, testInfo, 'home-search', page.getByTestId('home-page'))

    // A search that matches nothing says so, and clearing it brings every row back.
    await search.fill('nothing like this')
    await expect(page.getByTestId('home-no-match')).toContainText('nothing like this')
    await page.getByRole('button', { name: 'clear search' }).click()
    await expect(page.getByTestId(HomeTestId.TranscriptRow.wire)).toHaveCount(HOME_ROWS.length)
  })

  test('fits a phone, each transcript a title and a line of facts', async ({ page, theme }) => {
    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto('/')
    await expect(page.getByTestId('home-page')).toBeVisible()
    await expectTheme(page, theme)
    await expect(page.getByTestId(HomeTestId.TranscriptRow.wire)).toHaveCount(HOME_ROWS.length)
    // Nothing scrolls sideways: neither the page nor the table's own box.
    const tableBox = page.locator('[data-testid="home-transcripts"] .tbl-scroll')
    await expect(tableBox).toBeVisible()
    expect(await tableBox.evaluate((box) => box.scrollWidth - box.clientWidth)).toBeLessThanOrEqual(0)
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)
    expect(overflow).toBeLessThanOrEqual(0)
  })

  test('leads from transcripts left in a collective to taking one back, and puts the line away', async ({ page, request, theme }, testInfo) => {
    await setScenario(request, 'transcripts-left')
    try {
      const line = page.getByTestId(HomeTestId.LeftLine.wire)
      await page.goto('/')
      await expectTheme(page, theme)
      await expect(line).toHaveText(`you are not a member of ${JOURNEY_LEFT.name}. 3 of your transcripts are still there. ${HomeWaitingLabel.Hide.wire}`)
      // A collective the viewer is in keeps its own line.
      await expect(page.getByTestId(HomeTestId.WaitingLine.wire)).toHaveCount(1)
      await expectNoSeriousAxe(page, testInfo)
      await evidence(page, testInfo, 'home-transcripts-left', page.getByRole('main'))

      // On a phone every gap between two lines is the same, and nothing scrolls sideways.
      await page.setViewportSize({ width: 390, height: 844 })
      const phone = await page.getByTestId(HomeTestId.CollectiveLines.wire).evaluate((list) => {
        const lines = [...list.children].map((item) => item.getBoundingClientRect())
        return {
          between: lines.slice(1).map((box, i) => box.top - lines[i].bottom),
          sideways: document.documentElement.scrollWidth - document.documentElement.clientWidth,
        }
      })
      expect(new Set(phone.between).size).toBe(1)
      expect(phone.sideways).toBeLessThanOrEqual(0)
      await page.screenshot({ path: testInfo.outputPath('home-transcripts-left-phone.png') })

      // The link opens the collective, which lists the viewer's own with a way to take each back.
      // The first one is on the screen without scrolling, in the height a phone's browser leaves.
      await page.setViewportSize({ width: 390, height: 664 })
      await line.getByRole('link').click()
      await expect(page).toHaveURL(`/collectives/${JOURNEY_LEFT.id}`)
      const yours = page.getByTestId(CollectivePageTestId.Yours.wire)
      const taken = JOURNEY_LEFT.transcripts[0].title
      const withdraw = yours.getByRole('button', { name: `${WithdrawLabel.Action.wire} ${taken}` })
      await expect(withdraw).toBeInViewport({ ratio: 1 })
      expect(await page.evaluate(() => window.scrollY)).toBe(0)
      await page.screenshot({ path: testInfo.outputPath('collective-transcripts-left-phone.png') })
      await page.setViewportSize({ width: 1440, height: 900 })
      await withdraw.click()
      await yours.getByRole('button', { name: WithdrawLabel.Yes.wire, exact: true }).click()
      await expect(yours.getByRole('link', { name: taken })).toHaveCount(0)

      await page.goBack()
      await expect(line).toContainText('2 of your transcripts are still there.')

      // Hidden with the keyboard, which stays where the line was, and still hidden after a reload.
      await line.getByRole('button').focus()
      await page.keyboard.press('Enter')
      await expect(line).toHaveCount(0)
      await expect(page.getByText(HomeWaitingLabel.Hidden.wire)).toBeFocused()
      await page.reload()
      await expect(page.getByTestId(HomeTestId.WaitingLine.wire)).toHaveCount(1)
      await expect(line).toHaveCount(0)
    } finally {
      await setScenario(request, 'default')
    }
  })

  test('opens from the address the publishing page had', async ({ page, request }) => {
    await setScenario(request, 'default')
    await page.goto('/publish')
    await expect(page).toHaveURL('/')
    await expect(page.getByRole('main')).toBeVisible()
  })

  test('teaches publishing when nothing is published yet', async ({ page, request, theme }, testInfo) => {
    await setScenario(request, 'empty')
    try {
      await page.goto('/')
      const empty = page.getByTestId(HomeFirstRunTestId.Root.wire)
      await expect(empty).toBeVisible()
      await expectTheme(page, theme)
      await expect(empty.getByRole('heading', { name: HomeFirstRunLabel.Title.wire, exact: true })).toBeVisible()
      await expect(empty).toContainText('only you can read it until you add a collective.')
      await expect(empty).toContainText('/peasant')
      // Installing lives in the docs; the app links there in a new tab, with no
      // window handle back.
      const install = empty.getByRole('link', { name: HomeFirstRunLabel.Install.wire })
      await expect(install).toHaveAttribute('href', 'https://peasantlabs.org/docs#install')
      await expect(install).toHaveAttribute('target', '_blank')
      await expect(install).toHaveAttribute('rel', /noopener/)
      await expect(empty.getByRole('link', { name: HomeFirstRunLabel.Collectives.wire, exact: true })).toHaveAttribute('href', '/discover')
      await expect(page.getByTestId(HomeTestId.TranscriptRow.wire)).toHaveCount(0)
      await expect(page.getByRole('searchbox')).toHaveCount(0)

      await expectNoSeriousAxe(page, testInfo)
      await evidence(page, testInfo, 'home-empty', page.getByTestId('home-page'))
    } finally {
      // The scenario persists for the rest of the run; restore the default.
      await setScenario(request, 'default')
    }
  })
})

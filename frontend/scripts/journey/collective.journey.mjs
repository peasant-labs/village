/* Journey: the collectives list and a collective.
 *
 * Opens the collectives list (the collectives the viewer belongs to), a
 * collective as its owner, as a member, as the owner of a curated collective
 * with sessions waiting, as a signed-out reader of a public one (sent to log
 * in) and a signed-in non-member of it (and one of its transcripts), and the
 * repo picker behind the page's menu, all through the real routes
 * against the composed mock's collective fixtures (lib/collective-fixtures.mjs).
 * It asserts roles, names and computed tokens rather than class strings,
 * records the accessible tree and the axe report, and attaches the still a
 * reviewer reads first.
 */
import { writeFileSync } from 'node:fs'
import { test, expect } from './lib/fixtures.mjs'
import { setScenario } from './lib/scenario.mjs'
import { scanAxe, seriousViolations, expectTheme, expectComputedTokens } from './lib/assertions.mjs'
import { expectFairtradeDisabledButton } from './lib/disabled-button.mjs'
import { HttpMethod } from '../visual/httpMethod.mjs'
import { CollectivePolicyLabel } from '../../src/lib/collectivePolicyLabel.ts'
import { CollectivePageTestId } from '../../src/components/collective/page/collectiveHeadLabel.ts'
import { WithdrawLabel } from '../../src/components/collective/page/withdrawLabel.ts'
import { CollectiveStatsLabel, collectiveTotalsLabel } from '../../src/components/collective/page/collectiveStatsLabel.ts'
import { JOURNEY_COLLECTIVES, JOURNEY_PENDING, RETAINED_CONTRIBUTIONS, RETAINED_GROUPED } from './lib/collective-fixtures.mjs'

const OWNER = JOURNEY_COLLECTIVES.owner
const MEMBER = JOURNEY_COLLECTIVES.member
const VISITOR = JOURNEY_COLLECTIVES.visitor
// The owner's collective states 248 transcripts; one of the rows it serves was
// started by another row it serves, so the table counts 247 roots and 1 child.
const TRANSCRIPTS_TABLE = 'transcripts 247 sessions, 1 child session'

/**
 * At a short viewport, the last transcript row must scroll into view: a shell
 * bound to the viewport would clip the page below the first screen.
 */
async function expectLastRowReachable(page, rows) {
  const size = page.viewportSize()
  await page.setViewportSize({ width: size.width, height: 400 })
  try {
    await rows.last().scrollIntoViewIfNeeded()
    await expect(rows.last()).toBeInViewport()
    expect(await page.evaluate(() => window.scrollY), 'the document itself scrolls').toBeGreaterThan(0)
  } finally {
    await page.evaluate(() => window.scrollTo(0, 0))
    await page.setViewportSize(size)
  }
}

/** The body of the transcript-detail mock's transcript, which every collective row opens. */
const DEMO_FIRST_PROMPT = 'Verify sticky model attribution on the mounted Village transcript route.'

/** Opens a tab by its label and returns its panel, which must then be shown. */
async function openTab(page, label) {
  const tab = page.getByRole('tab', { name: new RegExp(`^${label}`) })
  await tab.click()
  await expect(tab).toHaveAttribute('aria-selected', 'true')
  const panel = page.locator(`#${await tab.getAttribute('aria-controls')}`)
  await expect(panel).toBeVisible()
  return panel
}

async function still(page, testInfo, name) {
  const path = testInfo.outputPath(`${name}.png`)
  await page.screenshot({ path, fullPage: true })
  await testInfo.attach(`${name}.png`, { path, contentType: 'image/png' })
}

async function record(page, testInfo, locator, name) {
  writeFileSync(testInfo.outputPath(`${name}-aria.yml`), await locator.ariaSnapshot())
  await testInfo.attach(`${name}-aria.yml`, { path: testInfo.outputPath(`${name}-aria.yml`), contentType: 'text/yaml' })
  const axe = await scanAxe(page)
  writeFileSync(testInfo.outputPath('axe.json'), JSON.stringify(axe, null, 2))
  await testInfo.attach('axe.json', { path: testInfo.outputPath('axe.json'), contentType: 'application/json' })
  const blocking = seriousViolations(axe)
  expect(blocking, JSON.stringify(blocking, null, 2)).toEqual([])
}

/** Opens the head's menu and picks one of its items. */
async function pick(page, label) {
  await page.getByTestId(CollectivePageTestId.HeadActions.wire).getByRole('button', { name: 'more', exact: true }).click()
  await page.getByRole('menuitem', { name: label, exact: true }).click()
}

/** Picks one choice in the list's "show" menu, and closes it. */
async function show(page, choice) {
  await page.getByTestId(CollectivePageTestId.List.wire).getByRole('button', { name: /^show/ }).click()
  await page.getByRole('radio', { name: choice, exact: true }).check()
  await page.keyboard.press('Escape')
}

test.describe('collectives', () => {
  test.beforeEach(async ({ request }) => {
    // A fresh world: no earlier journey's link or settings write carries over.
    await setScenario(request, 'default')
  })

  test('lists the collectives the viewer belongs to in a table', async ({ page, theme }, testInfo) => {
    await page.goto('/collectives')
    await expectTheme(page, theme)

    // The list holds memberships; a collective the viewer only sees is on
    // /discover (scripts/journey/discover.journey.mjs).
    const table = page.getByRole('table', { name: 'collectives you belong to' })
    await expect(table).toBeVisible()
    for (const { name } of [OWNER, MEMBER]) {
      await expect(table.getByRole('link', { name, exact: true })).toBeVisible()
    }
    await expect(table.getByRole('link', { name: JOURNEY_COLLECTIVES.visitor.name })).toHaveCount(0)
    await expectComputedTokens(page, '[data-testid="collectives-page"]', { fontFamilyIncludes: 'atkinson', borderRadius: '0px', minFontSize: 16 })
    await still(page, testInfo, 'collectives-list')
    await record(page, testInfo, table, 'collectives-list')

    await expect(page.getByTestId('collectives-page').getByRole('link', { name: 'discover', exact: true })).toHaveAttribute('href', '/discover')
    await table.getByRole('link', { name: OWNER.name, exact: true }).click()
    await expect(page).toHaveURL(new RegExp(`/collectives/${OWNER.id}$`))
  })

  test('shows the owner how it works, the tabs, the table and the menu', async ({ page, theme }, testInfo) => {
    await page.goto(`/collectives/${OWNER.id}`)
    await expectTheme(page, theme)

    await expect(page.getByRole('heading', { level: 1, name: OWNER.name })).toBeVisible()
    // The name is user content: it keeps its case although headings are lowercase chrome.
    expect(await page.getByRole('heading', { level: 1 }).evaluate((h1) => h1.innerText.trim())).toBe(OWNER.name)
    const chips = page.getByRole('list', { name: 'how this collective works' })
    await expect(chips.getByRole('listitem')).toHaveText([
      /^you are the owner/,
      /^members read/,
      /^public can join and publish/,
    ])
    // An invite in an earlier journey adds to the member list the mock's reset starts from, so the tab counts whoever is there.
    await expect(page.getByRole('tab')).toHaveText([/^transcripts\s*247 \| 1/, /^members \d+$/, 'stats'])
    await expect(page.getByRole('table', { name: TRANSCRIPTS_TABLE })).toContainText('Fix flaky ingest test')
    await expect(page.getByRole('link', { name: 'invite people' })).toHaveAttribute('href', `/collectives/${OWNER.id}/settings?section=members`)
    await expectComputedTokens(page, '.on-page', { fontFamilyIncludes: 'atkinson', borderRadius: '0px', minFontSize: 16 })

    await expect(page.getByTestId(CollectivePageTestId.HeadActions.wire).getByRole('link', { name: 'publish' })).toHaveAttribute('href', `/collectives/${OWNER.id}/contribute`)

    await page.getByRole('button', { name: 'more', exact: true }).click()
    await expect(page.getByRole('menuitem')).toHaveText(['repositories', 'settings', 'remove transcripts'])
    await expect(page.getByRole('menuitem').first()).toBeFocused()
    await page.keyboard.press('Escape')
    await expect(page.getByRole('menu')).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'more', exact: true })).toBeFocused()

    await still(page, testInfo, 'collective-owner')
    await record(page, testInfo, page.getByRole('main'), 'collective-owner')

    // The arrow keys move along the tablist, and the address keeps the tab.
    await page.getByRole('tab', { name: /^transcripts/ }).focus()
    await page.keyboard.press('ArrowRight')
    await expect(page.getByRole('tab', { name: /^members/ })).toHaveAttribute('aria-selected', 'true')
    await expect(page.getByRole('tab', { name: /^members/ })).toBeFocused()
    await expect(page).toHaveURL(new RegExp(`/collectives/${OWNER.id}\\?tab=members$`))
    await expect(page.getByRole('list', { name: 'members' })).toContainText('@bob-ai')

    const stats = await openTab(page, 'stats')
    await expect(stats.getByTestId('collective-org-line')).toHaveCount(0)
    await expect(stats.getByRole('list', { name: collectiveTotalsLabel(OWNER.name) }).getByRole('listitem').first()).toHaveText('248 transcripts')
    // Twelve weeks, the empty one too, and the arrow keys read them one by one.
    const weeks = stats.getByRole('region', { name: CollectiveStatsLabel.Weekly.wire }).getByRole('img')
    await expect(weeks).toHaveCount(12)
    await weeks.last().focus()
    await page.keyboard.press('ArrowLeft')
    await expect(weeks.nth(10)).toBeFocused()
    await expect(stats.getByRole('region', { name: CollectiveStatsLabel.Contributor.wire })).toContainText(CollectiveStatsLabel.NotListed.wire)
    await still(page, testInfo, 'collective-owner-stats')
  })

  test('shows the owner of a curated collective what waits for approval', async ({ page, request, theme }, testInfo) => {
    await setScenario(request, 'curated-owner')
    await page.goto(`/collectives/${OWNER.id}`)
    await expectTheme(page, theme)

    await expect(page.getByRole('list', { name: 'how this collective works' })).toContainText('you approve each session')
    // The table lists only approved transcripts. What still waits is one line
    // above the tabs, and it leads to the page that decides it.
    const table = page.getByRole('table', { name: TRANSCRIPTS_TABLE })
    await expect(table.getByRole('columnheader')).toHaveText(['transcript', 'contributor', 'harness', 'turns', 'when'])
    const waiting = page.getByTestId(CollectivePageTestId.Waiting.wire)
    await expect(waiting).toContainText(`${JOURNEY_PENDING.length} transcripts waiting for your approval`)
    await expect(waiting.getByRole('link', { name: 'review' })).toHaveAttribute('href', `/collectives/${OWNER.id}/review`)
    await still(page, testInfo, 'collective-waiting')

    // A phone states who published a row and when under its title, once.
    await page.setViewportSize({ width: 390, height: 844 })
    const row = table.locator('[data-collective-family] > tr').first()
    await expect(row.getByTestId(CollectivePageTestId.RowFacts.wire)).toBeVisible()
    await expect(row.locator('.on-handle-cell')).toBeHidden()

    // A link saved to the tab that used to list them opens the review page.
    await page.goto(`/collectives/${OWNER.id}?tab=waiting`)
    await expect(page).toHaveURL(new RegExp(`/collectives/${OWNER.id}/review$`))
  })

  test('narrows the list to one person and removes transcripts from it', async ({ page, theme }, testInfo) => {
    await page.goto(`/collectives/${OWNER.id}`)
    await expectTheme(page, theme)
    const list = page.getByTestId(CollectivePageTestId.List.wire)
    await show(page, '@bob-ai')
    await expect(list.getByRole('status')).toHaveText(/^\d+ by @bob-ai on this page$/)
    const handles = list.locator('.on-handle-cell').filter({ visible: true })
    expect(new Set(await handles.allTextContents())).toEqual(new Set(['@bob-ai']))
    await show(page, 'everyone')

    await pick(page, 'remove transcripts')
    const boxes = list.getByRole('checkbox', { name: /^select (?!all)/ })
    const before = await boxes.count()
    const name = (await boxes.first().getAttribute('aria-label')).replace('select ', '')
    await boxes.first().check()
    await still(page, testInfo, 'collective-remove')
    await record(page, testInfo, list, 'collective-remove')
    await list.getByRole('button', { name: 'remove 1 from here' }).click()
    await list.getByRole('button', { name: 'yes' }).click()
    await expect(list.getByRole('link', { name, exact: true })).toHaveCount(0)
    // The removal ends on its own, back at the list.
    await expect(list.getByRole('checkbox')).toHaveCount(0)
    expect(before).toBeGreaterThan(1)
  })

  test('shows the viewer their own transcripts, those that wait included, and takes one back', async ({ page, theme }, testInfo) => {
    await page.goto(`/collectives/${OWNER.id}`)
    await expectTheme(page, theme)
    const list = page.getByTestId(CollectivePageTestId.List.wire)
    await show(page, 'you')
    const contribution = page.getByTestId(CollectivePageTestId.Yours.wire)
    await expect(contribution).toContainText(RETAINED_CONTRIBUTIONS[0].title)
    await expect(contribution).toContainText('waits for approval')
    await contribution.getByTestId('child-session-disclosure-toggle').click()
    await expect(contribution.getByRole('link', { name: RETAINED_CONTRIBUTIONS[1].title })).toBeVisible()
    await expect(list.getByRole('alert')).toHaveCount(0)
    const continuation = contribution.getByTestId('grouped-helper-continuation')
    const laterPage = page.waitForResponse((response) => response.url().includes(`/collectives/${OWNER.id}/my-shares?`) && new URL(response.url()).searchParams.get('page') === '2')
    await continuation.getByRole('button', { name: /load/ }).click()
    expect((await laterPage).ok()).toBe(true)
    const helpers = contribution.locator(`[data-group-id="${RETAINED_GROUPED.groupID}"]`)
    await helpers.getByTestId('helper-group-toggle').click()
    await expect(helpers.getByRole('link', { name: RETAINED_GROUPED.title })).toBeVisible()
    await expect(list.getByRole('alert')).toHaveCount(0)
    await page.evaluate(() => window.scrollTo(0, 0))
    await still(page, testInfo, 'collective-yours')
    await record(page, testInfo, list, 'collective-yours')
    // The withdrawal is held open so the control is read while it is pending:
    // it disables and takes fairtrade's disabled state.
    let pendingWithdrawal
    const withdrawal = `**/transcripts/${RETAINED_CONTRIBUTIONS[1].id}/share/${OWNER.id}`
    await page.route(withdrawal, (route) => {
      if (route.request().method() !== HttpMethod.Delete) return route.fallback()
      pendingWithdrawal = route
    })
    const started = contribution.getByTestId('child-session-disclosure-rows')
    await started.getByRole('button', { name: `withdraw ${RETAINED_CONTRIBUTIONS[1].title}` }).click()
    // The first click only asks.
    const question = started.getByRole('group', { name: WithdrawLabel.Question.wire })
    await expect(question).toBeVisible()
    expect(pendingWithdrawal).toBeUndefined()
    await still(page, testInfo, 'collective-withdraw-question')
    await question.getByRole('button', { name: WithdrawLabel.Yes.wire }).click()
    await expect.poll(() => pendingWithdrawal !== undefined).toBe(true)
    await expect(question.getByRole('button', { name: WithdrawLabel.Pending.wire })).toBeDisabled()
    const request = page.waitForResponse((response) => response.request().method() === HttpMethod.Delete && response.url().endsWith(`/transcripts/${RETAINED_CONTRIBUTIONS[1].id}/share/${OWNER.id}`))
    await pendingWithdrawal.fallback()
    expect((await request).ok()).toBe(true)
    await page.unroute(withdrawal)
    await expect(contribution.getByRole('link', { name: RETAINED_CONTRIBUTIONS[1].title })).toHaveCount(0)
  })

  test('groups the list by repository', async ({ page, theme }, testInfo) => {
    await page.goto(`/collectives/${OWNER.id}`)
    await expectTheme(page, theme)
    const list = page.getByTestId(CollectivePageTestId.List.wire)
    await show(page, 'repository')
    await expect(list).toContainText('repositories')
    const rowStyles = await list.locator('.group.relative').evaluateAll((rows) => rows.map((row) => {
      const title = row.querySelector('span.font-medium')
      const facts = title?.nextElementSibling
      const handle = [...row.querySelectorAll('span')].find((span) => span.textContent === 'alice-dev' || span.textContent === 'bob-ai' || span.textContent === 'carol-ml')
      const probe = (element) => element ? { text: element.textContent, fontSize: getComputedStyle(element).fontSize, fontFamily: getComputedStyle(element).fontFamily } : null
      return { title: probe(title), facts: probe(facts), handle: probe(handle) }
    }))
    expect(rowStyles.length).toBeGreaterThan(0)
    for (const row of rowStyles) {
      expect(parseFloat(row.title.fontSize)).toBeGreaterThanOrEqual(16)
      expect(parseFloat(row.facts.fontSize)).toBeGreaterThanOrEqual(14)
      expect(row.facts.fontFamily.toLowerCase()).toContain('mono')
      if (row.handle) {
        expect(parseFloat(row.handle.fontSize)).toBeGreaterThanOrEqual(14)
        expect(row.handle.fontFamily.toLowerCase()).toContain('mono')
      }
    }
    writeFileSync(testInfo.outputPath('retained-row-computed-styles.json'), JSON.stringify(rowStyles, null, 2))
    await testInfo.attach('retained-row-computed-styles.json', { path: testInfo.outputPath('retained-row-computed-styles.json'), contentType: 'application/json' })
    const repositoryLinks = list.getByRole('link', { name: 'open repository', exact: true })
    await expect(repositoryLinks).toHaveCount(2)
    expect(await repositoryLinks.evaluateAll((links) => links.every((link) => !link.closest('button, [role="button"]')))).toBe(true)
    await page.evaluate(() => window.scrollTo(0, 0))
    await still(page, testInfo, 'collective-by-repository')
    await record(page, testInfo, list, 'collective-by-repository')
  })

  test('shows a member the org without manage, and leave', async ({ page, theme }, testInfo) => {
    await page.goto(`/collectives/${MEMBER.id}`)
    await expectTheme(page, theme)

    await expect(page.getByRole('heading', { level: 1, name: MEMBER.name })).toBeVisible()
    await expect(page.getByRole('list', { name: 'how this collective works' })).toContainText('you are a member')
    await expect(page.getByRole('link', { name: 'invite people' })).toHaveCount(0)
    await page.getByRole('button', { name: 'more', exact: true }).click()
    await expect(page.getByRole('menuitem')).toHaveText(['repositories', 'leave'])
    await page.keyboard.press('Escape')

    await still(page, testInfo, 'collective-member')
    await record(page, testInfo, page.getByRole('main'), 'collective-member')

    await pick(page, 'repositories')
    const repositories = page.getByRole('dialog', { name: 'repositories' })
    await expect(repositories.locator('.on-orgline-text')).toHaveText('acme')
    await expect(repositories.getByRole('searchbox')).toHaveCount(0)
    await repositories.getByRole('button', { name: 'done' }).click()
    await expect(page.getByRole('dialog')).toHaveCount(0)

    await pick(page, 'leave')
    const dialog = page.getByRole('dialog')
    await expect(dialog).toContainText(`leave ${MEMBER.name}?`)
    await expectFairtradeDisabledButton(dialog.getByRole('button', { name: 'leave collective' }))
    await dialog.getByRole('button', { name: 'cancel' }).click()
    await expect(dialog).toHaveCount(0)
  })

  test('sends a signed-out reader of a public collective to the marketing log-in, coming back to it', async ({ page, request }) => {
    await setScenario(request, 'signed-out-public-collective')
    try {
      // The app keeps no signed-out collective view: a page load is sent to the
      // marketing site's log-in popup, carrying this collective as where to
      // come back to. Its transcripts open signed out only by their own link.
      await page.route('https://peasantlabs.org/**', (route) =>
        route.fulfill({ status: 200, contentType: 'text/html', body: '<title>marketing</title>' }),
      )
      await page.goto(`/collectives/${VISITOR.id}`)
      await expect(page).toHaveURL(`https://peasantlabs.org/?login&next=${encodeURIComponent(`/collectives/${VISITOR.id}`)}`)
      const destination = new URL(page.url())
      expect(destination.protocol).toBe('https:')
      expect(destination.host).toBe('peasantlabs.org')
      expect(destination.pathname).toBe('/')
      expect(destination.searchParams.has('login')).toBe(true)
      expect(destination.searchParams.get('next')).toBe(`/collectives/${VISITOR.id}`)
      // The collective page never mounts for a reader without a session.
      await expect(page.getByTestId(CollectivePageTestId.Page.wire)).toHaveCount(0)
    } finally {
      await setScenario(request, 'default')
    }
  })

  test('opens a public collective to a signed-in non-member', async ({ page, request, theme }, testInfo) => {
    await setScenario(request, 'public-collective-nonmember')
    try {
      await page.goto(`/collectives/${VISITOR.id}`)
      await expectTheme(page, theme)
      const chips = page.getByRole('list', { name: CollectivePolicyLabel.Chips.wire })
      await expect(chips).toContainText('public can read')
      await expect(chips).toContainText('you are not a member')
      const rows = page.locator('tbody tr a.is-title')
      await expect(rows).toHaveCount(3)
      await expectLastRowReachable(page, rows)
      await still(page, testInfo, 'public-collective-nonmember')
      await record(page, testInfo, page.getByRole('main'), 'public-collective-nonmember')

      const title = (await rows.first().textContent()).trim()
      await rows.first().click()
      await expect(page.getByRole('heading', { level: 1 })).toContainText(title)
      await expect(page.getByRole('main')).toContainText(DEMO_FIRST_PROMPT)
      await still(page, testInfo, 'public-collective-transcript-nonmember')
    } finally {
      await setScenario(request, 'default')
    }
  })

  test('opens the repo picker from an older link, links a repository and says what it saved', async ({ page, theme }, testInfo) => {
    await page.goto(`/collectives/${OWNER.id}?tab=repositories`)
    await expectTheme(page, theme)

    const picker = page.getByRole('dialog', { name: 'link repositories from acme' })
    await expect(picker).toBeVisible()
    await expect(picker).toContainText('2 of 14 selected')
    await expect(picker).toContainText('3 members publish from it')

    // The row sits under its owner's heading, so it names the repository alone.
    // The inner locator is re-rooted into each row; naming the picker again
    // would nest it inside the row and never match.
    const cliRow = picker.locator('.rpk-repo-row').filter({ has: page.locator('.rpk-repo-name', { hasText: /^cli$/ }) })
    await cliRow.getByRole('checkbox').check()
    await expect(picker).toContainText('3 of 14 selected')
    await expect(picker.getByRole('button', { name: 'save: link 1 repository' })).toBeEnabled()
    await still(page, testInfo, 'repo-picker')
    await record(page, testInfo, picker, 'repo-picker')

    await picker.getByRole('button', { name: 'save: link 1 repository' }).click()
    await expect(page.getByTestId('collective-notice').getByRole('status').filter({ hasText: 'repositories saved' })).toContainText('linked acme/cli.')
    await expect(page.getByRole('dialog')).toHaveCount(0)
    await expect(page).toHaveURL(new RegExp(`/collectives/${OWNER.id}$`))
    await pick(page, 'repositories')
    await expect(picker).toContainText('3 of 14 selected')
  })
})

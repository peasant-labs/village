/* Journey: the collectives list and a collective.
 *
 * Opens the collectives list (the collectives the viewer belongs to), a
 * collective as its owner, as a member, as the owner of a curated collective
 * with sessions waiting, as a signed-out reader and a signed-in non-member of
 * a public one (and one of its transcripts), and the
 * inline repo picker in the repositories tab, all through the real routes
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
import { CollectivePolicyLabel, RoleChipLabel } from '../../src/lib/collectivePolicyLabel.ts'
import { CollectiveRepositoriesLabel, CollectiveRepositoriesTestId } from '../../src/components/collective/page/collectiveRepositoriesLabel.ts'
import { CollectiveHeadLabel, CollectivePageTestId } from '../../src/components/collective/page/collectiveHeadLabel.ts'
import { AppFrameTestId, PublicTopBarLabel } from '../../src/components/shell/shellNames.ts'
import { PublicReadEmpty, PublicReadTestId } from '../../src/components/collective/publicReadNotice.ts'
import { JOURNEY_COLLECTIVES, JOURNEY_PENDING, RETAINED_CONTRIBUTIONS, RETAINED_GROUPED } from './lib/collective-fixtures.mjs'

const OWNER = JOURNEY_COLLECTIVES.owner
const MEMBER = JOURNEY_COLLECTIVES.member
const VISITOR = JOURNEY_COLLECTIVES.visitor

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

/**
 * One waiting row states its status and contributor exactly once, whichever
 * representation is on screen: the wide columns or the row's facts line. Both
 * are real status tags; only one is visible at a time, so a lost stylesheet that
 * showed both fails the visible count instead of being counted twice.
 */
async function expectOneVisibleWaitingRow(row, pending) {
  const status = row.locator('.on-tag').filter({ visible: true })
  await expect(status).toHaveCount(1)
  await expect(status).toHaveText('waiting')
  await expect(row.getByText(`@${pending.login}`, { exact: true }).filter({ visible: true })).toHaveCount(1)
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

  test('shows the owner the chips, the tabs, the table and the github org', async ({ page, theme }, testInfo) => {
    await page.goto(`/collectives/${OWNER.id}`)
    await expectTheme(page, theme)

    await expect(page.getByRole('heading', { level: 1, name: OWNER.name })).toBeVisible()
    // The name is user content: it keeps its case although headings are lowercase chrome.
    expect(await page.getByRole('heading', { level: 1 }).evaluate((h1) => h1.innerText.trim())).toBe(OWNER.name)
    const chips = page.getByRole('list', { name: 'how this collective works' })
    await expect(chips.getByRole('listitem')).toHaveText([
      /who can publish:\s*public can join and publish/,
      /who can read:\s*members read/,
      /your role:\s*you are the owner/,
    ])
    // An invite in an earlier journey adds to the member list the mock's reset starts from, so the tab counts whoever is there.
    await expect(page.getByRole('tab')).toHaveText(['transcripts 248', /^members \d+$/, 'repositories', 'stats'])
    await expect(page.getByRole('table', { name: 'transcripts 248' })).toContainText('Fix flaky ingest test')
    // The app sidebar carries a settings gear of its own, so the collective's
    // own control is read inside the collective's header actions.
    await expect(page.getByTestId('collective-header-actions').getByRole('link', { name: 'settings' })).toHaveAttribute('href', `/collectives/${OWNER.id}/settings`)
    await expect(page.getByRole('link', { name: 'invite people' })).toHaveAttribute('href', `/collectives/${OWNER.id}/settings?section=members`)
    await expectComputedTokens(page, '.on-page', { fontFamilyIncludes: 'atkinson', borderRadius: '0px', minFontSize: 16 })

    await page.getByRole('button', { name: 'more', exact: true }).click()
    await expect(page.getByRole('menuitem')).toHaveText(['contribute transcripts'])
    await expect(page.getByRole('menuitem')).toBeFocused()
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
    await still(page, testInfo, 'collective-owner-stats')
    const repositories = await openTab(page, 'repositories')
    await expect(repositories.getByTestId('collective-org-line')).toContainText('acme: 2 of 14 repos linked')
    await expect(repositories.getByRole('region', { name: 'repositories' })).toBeVisible()
  })

  test('shows the owner of a curated collective what waits for approval', async ({ page, request, theme }, testInfo) => {
    await setScenario(request, 'curated-owner')
    await page.goto(`/collectives/${OWNER.id}`)
    await expectTheme(page, theme)

    await expect(page.getByRole('list', { name: 'how this collective works' })).toContainText('you approve each session')
    // The table lists only approved transcripts, so it draws no status column:
    // what still waits is the waiting tab's own table.
    const table = page.getByRole('table', { name: 'transcripts 248' })
    await expect(table.getByRole('columnheader')).toHaveText(['transcript', 'contributor', 'agent', 'turns', 'when'])
    await page.getByRole('button', { name: 'more', exact: true }).click()
    await expect(page.getByRole('menuitem')).toHaveText(['contribute transcripts', 'review transcripts'])
    await page.keyboard.press('Escape')

    const waiting = await openTab(page, 'waiting for approval')
    await expect(page.getByRole('tab', { name: /^waiting/ })).toHaveText(`waiting for approval ${JOURNEY_PENDING.length}`)
    const queue = waiting.getByRole('table', { name: `waiting for approval ${JOURNEY_PENDING.length}` })
    const queueRows = queue.locator('tbody tr')
    await expect(queueRows).toHaveCount(JOURNEY_PENDING.length)
    await expect(queue.locator('tbody a.is-title')).toHaveText(JOURNEY_PENDING.map((row) => row.title))
    await expect(queue.locator('tbody .on-handle-cell')).toHaveText(JOURNEY_PENDING.map((row) => `@${row.login}`))
    for (const [index, pending] of JOURNEY_PENDING.entries()) {
      const row = queueRows.nth(index)
      await expectOneVisibleWaitingRow(row, pending)
      // A wide page draws the columns and not the facts line.
      await expect(row.getByTestId('collective-row-facts')).toBeHidden()
      await expect(row.locator('.on-handle-cell')).toBeVisible()
      await expect(row.locator('.is-wide .on-tag')).toBeVisible()
    }
    await expect(waiting.getByRole('link', { name: 'review transcripts' })).toHaveAttribute('href', `/collectives/${OWNER.id}/review`)
    await expect(page).toHaveURL(new RegExp(`\\?tab=waiting$`))
    await still(page, testInfo, 'collective-waiting')
    await record(page, testInfo, waiting, 'collective-waiting')

    // A phone drops the wide columns and states the same row under its title.
    // The status and handle must stay visible exactly once in that form.
    await page.setViewportSize({ width: 390, height: 844 })
    for (const [index, pending] of JOURNEY_PENDING.entries()) {
      const row = queueRows.nth(index)
      await expect(row.getByTestId('collective-row-facts')).toBeVisible()
      await expect(row.locator('.on-handle-cell')).toBeHidden()
      await expect(row.locator('.is-wide .on-tag')).toBeHidden()
      await expectOneVisibleWaitingRow(row, pending)
    }
  })

  test('retains transcript grouping and private contribution withdrawal on the mounted detail page', async ({ page, theme }, testInfo) => {
    await page.goto(`/collectives/${OWNER.id}`)
    await expectTheme(page, theme)
    const library = page.getByTestId('collective-transcript-library')
    await library.getByTestId('collective-library-disclosure-toggle').click()
    await expect(library.getByRole('combobox', { name: 'filter transcripts by contributor' })).toBeVisible()
    await expect(library.getByRole('checkbox', { name: 'select all' })).toBeVisible()
    const contribution = page.getByTestId('my-contributions-panel')
    await expect(contribution).toContainText(RETAINED_CONTRIBUTIONS[0].title)
    await expect(contribution).toContainText('pending')
    await contribution.getByTestId('child-session-disclosure-toggle').click()
    await expect(contribution.getByRole('link', { name: RETAINED_CONTRIBUTIONS[1].title })).toBeVisible()
    await expect(library.getByRole('alert')).toHaveCount(0)
    const continuation = contribution.getByTestId('grouped-helper-continuation')
    const laterPage = page.waitForResponse((response) => response.url().includes(`/collectives/${OWNER.id}/my-shares?`) && new URL(response.url()).searchParams.get('page') === '2')
    await continuation.getByRole('button', { name: /load/ }).click()
    expect((await laterPage).ok()).toBe(true)
    const helpers = contribution.locator(`[data-group-id="${RETAINED_GROUPED.groupID}"]`)
    await helpers.getByTestId('helper-group-toggle').click()
    await expect(helpers.getByRole('link', { name: RETAINED_GROUPED.title })).toBeVisible()
    await expect(library.getByRole('alert')).toHaveCount(0)
    await library.getByRole('button', { name: 'repos', exact: true }).click()
    await expect(library).toContainText('repositories')
    const rowStyles = await library.locator('.group.relative').evaluateAll((rows) => rows.map((row) => {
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
    const repositoryLinks = library.getByRole('link', { name: 'open repository', exact: true })
    await expect(repositoryLinks).toHaveCount(2)
    expect(await repositoryLinks.evaluateAll((links) => links.every((link) => !link.closest('button, [role="button"]')))).toBe(true)
    await page.evaluate(() => window.scrollTo(0, 0))
    await still(page, testInfo, 'collective-retained-flows')
    await record(page, testInfo, library, 'collective-retained-flows')
    // The withdrawal is held open so the control is read while it is pending:
    // it disables and takes fairtrade's disabled state.
    let pendingWithdrawal
    const withdrawal = `**/transcripts/${RETAINED_CONTRIBUTIONS[1].id}/share/${OWNER.id}`
    await page.route(withdrawal, (route) => {
      if (route.request().method() !== HttpMethod.Delete) return route.fallback()
      pendingWithdrawal = route
    })
    const withdraw = contribution.getByTestId('child-session-disclosure-rows').getByTitle('withdraw contribution')
    await withdraw.click()
    await expect.poll(() => pendingWithdrawal !== undefined).toBe(true)
    await expectFairtradeDisabledButton(withdraw)
    const request = page.waitForResponse((response) => response.request().method() === HttpMethod.Delete && response.url().endsWith(`/transcripts/${RETAINED_CONTRIBUTIONS[1].id}/share/${OWNER.id}`))
    await pendingWithdrawal.fallback()
    expect((await request).ok()).toBe(true)
    await page.unroute(withdrawal)
    await expect(contribution.getByRole('link', { name: RETAINED_CONTRIBUTIONS[1].title })).toHaveCount(0)
  })

  test('shows a member the org without manage, and leave', async ({ page, theme }, testInfo) => {
    await page.goto(`/collectives/${MEMBER.id}`)
    await expectTheme(page, theme)

    await expect(page.getByRole('heading', { level: 1, name: MEMBER.name })).toBeVisible()
    await expect(page.getByRole('list', { name: 'how this collective works' })).toContainText('you are a member')
    await expect(page.getByTestId('collective-header-actions').getByRole('link', { name: 'settings' })).toHaveCount(0)
    await expect(page.getByRole('link', { name: 'invite people' })).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'leave' })).toBeVisible()

    await still(page, testInfo, 'collective-member')
    await record(page, testInfo, page.getByRole('main'), 'collective-member')

    const repositories = await openTab(page, 'repositories')
    await expect(repositories.locator('.on-orgline-text')).toHaveText('acme')
    await expect(repositories.getByRole('region', { name: 'repositories' })).toHaveCount(0)

    await page.getByRole('button', { name: 'leave' }).click()
    const dialog = page.getByRole('dialog')
    await expect(dialog).toContainText(`leave ${MEMBER.name}?`)
    await expectFairtradeDisabledButton(dialog.getByRole('button', { name: 'leave collective' }))
    await dialog.getByRole('button', { name: 'cancel' }).click()
    await expect(dialog).toHaveCount(0)
  })

  test('opens a public collective and its transcripts to a signed-out reader', async ({ page, request, theme }, testInfo) => {
    // The mock models the API's read policy for this collective; the server's
    // own authorization and revocation are proven by the backend suites. This
    // proves the mounted pages a signed-out reader is served.
    await setScenario(request, 'signed-out-public-collective')
    try {
      await page.route('https://peasantlabs.org/**', (route) =>
        route.fulfill({ status: 200, contentType: 'text/html', body: '<title>marketing</title>' }),
      )
      await page.goto(`/collectives/${VISITOR.id}`)
      await expectTheme(page, theme)
      await expect(page.getByTestId(CollectivePageTestId.Page.wire)).toBeVisible()
      await expect(page.getByRole('heading', { level: 1, name: VISITOR.name })).toBeVisible()
      const chips = page.getByRole('list', { name: CollectivePolicyLabel.Chips.wire })
      await expect(chips).toContainText('public can read')
      // A visitor with no session is told so, not that they lack a membership.
      await expect(chips).toContainText(RoleChipLabel.NotSignedIn.wire)
      await expect(chips).not.toContainText(RoleChipLabel.NotMember.wire)
      await chips.screenshot({ path: testInfo.outputPath('chips-signed-out.png') })
      // The public bar, with its way to sign in; joining asks for an account.
      const signIn = page.getByRole('link', { name: PublicTopBarLabel.SignIn.wire, exact: true })
      await expect(signIn).toBeVisible()
      await expect(page.getByRole('link', { name: CollectiveHeadLabel.SignInToJoin.wire })).toBeVisible()
      const rows = page.locator('tbody tr a.is-title')
      await expect(rows).toHaveCount(3)
      // The count is the server's answer: exactly the rows it sent.
      await expect(page.getByRole('tab', { selected: true }).locator('.on-k')).toHaveText('3')
      await expect(page.getByTestId(PublicReadTestId.CollectiveEmpty.wire)).toHaveCount(0)
      await expect(page).toHaveURL(new RegExp(`/collectives/${VISITOR.id}$`))
      await expectLastRowReachable(page, rows)
      await still(page, testInfo, 'public-collective-signed-out')
      await record(page, testInfo, page.getByRole('main'), 'public-collective-signed-out')

      // The repositories tab: the page read no links for a visitor, so it says
      // who sees them, never that none are linked.
      const repositories = await openTab(page, 'repositories')
      await expect(repositories.getByTestId(CollectiveRepositoriesTestId.MembersOnly.wire)).toBeVisible()
      await expect(repositories.getByRole('heading', { name: CollectiveRepositoriesLabel.MembersOnly.wire })).toBeVisible()
      await expect(repositories).not.toContainText('no repositories linked yet')
      await expect(repositories).not.toContainText('nothing linked')
      await still(page, testInfo, 'public-collective-signed-out-repositories')
      await openTab(page, 'transcripts')

      const title = (await rows.first().textContent()).trim()
      const leaving = page.getByTestId(AppFrameTestId.LeavingForSignIn.wire)
      await rows.first().click()
      await expect(page).toHaveURL(/\/transcripts\/[^/?]+(\?.*)?$/)
      await expect(page.getByRole('heading', { level: 1 })).toContainText(title)
      await expect(page.getByRole('main')).toContainText(DEMO_FIRST_PROMPT)
      await expect(leaving).toHaveCount(0)
      await expect(signIn).toBeVisible()
      await still(page, testInfo, 'public-collective-transcript-signed-out')

      // Loaded fresh, the transcript page is served and stays open too.
      await page.reload()
      await expect(page.getByRole('heading', { level: 1 })).toContainText(title)
      await expect(leaving).toHaveCount(0)

      // The collective's settings stay behind sign-in.
      await page.goto(`/collectives/${VISITOR.id}/settings`)
      await expect(page).toHaveURL(
        `https://peasantlabs.org/?login&next=${encodeURIComponent(`/collectives/${VISITOR.id}/settings`)}`,
      )
    } finally {
      await setScenario(request, 'default')
    }
  })

  test('keeps a public collective with no open row open and empty to a signed-out reader', async ({ page, request, theme }, testInfo) => {
    // Every row of this collective was contributed before it was public, so
    // the server's answer to a reader with no account holds no row and counts
    // of 0. The page stays open and restates the server's rule.
    await setScenario(request, 'signed-out-public-collective-empty')
    try {
      await page.route('https://peasantlabs.org/**', (route) =>
        route.fulfill({ status: 200, contentType: 'text/html', body: '<title>marketing</title>' }),
      )
      await page.goto(`/collectives/${VISITOR.id}`)
      await expectTheme(page, theme)
      await expect(page.getByRole('heading', { level: 1, name: VISITOR.name })).toBeVisible()
      await expect(page.getByRole('link', { name: CollectiveHeadLabel.SignInToJoin.wire })).toBeVisible()
      const empty = page.getByTestId(PublicReadTestId.CollectiveEmpty.wire)
      await expect(empty.getByRole('heading', { name: PublicReadEmpty.Title.wire })).toBeVisible()
      await expect(empty).toContainText(PublicReadEmpty.Body.wire)
      await expect(page.locator('tbody tr a.is-title')).toHaveCount(0)
      await expect(page.getByRole('tab', { selected: true }).locator('.on-k')).toHaveText('0')
      await expect(page).toHaveURL(new RegExp(`/collectives/${VISITOR.id}$`))
      expect(seriousViolations(await scanAxe(page))).toEqual([])
      await still(page, testInfo, 'public-collective-signed-out-empty')

      // Joining needs an account: the way in returns to this collective.
      await page.getByRole('link', { name: CollectiveHeadLabel.SignInToJoin.wire }).click()
      await expect(page).toHaveURL(new RegExp(`[?&]next=${encodeURIComponent(`/collectives/${VISITOR.id}`)}`))
    } finally {
      await setScenario(request, 'default')
    }
  })

  test('sends a signed-out reader of a members-only collective to sign in, coming back to it', async ({ page, request }, testInfo) => {
    // The default world's collective is members-only: the server answers
    // can_read false to a reader with no account, so no row is drawn.
    await setScenario(request, 'signed-out')
    try {
      // The stand-in for the marketing site names the address it was sent to,
      // so the capture shows where the visitor landed.
      await page.route('https://peasantlabs.org/**', (route) =>
        route.fulfill({
          status: 200,
          contentType: 'text/html',
          body: `<title>marketing</title><p>marketing log-in stand-in: ${route.request().url().replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')}</p>`,
        }),
      )
      await page.goto(`/collectives/${VISITOR.id}`)
      await expect(page).toHaveURL(`https://peasantlabs.org/?login&next=${encodeURIComponent(`/collectives/${VISITOR.id}`)}`)
      await expect(page.getByTestId(CollectivePageTestId.Page.wire)).toHaveCount(0)
      await still(page, testInfo, 'members-collective-signed-out')
    } finally {
      await setScenario(request, 'default')
    }
  })

  test('shows the total the server sent beside transcripts, not a count of the rows it drew', async ({ page, request, theme }) => {
    // The server's total can differ from the rows of one page. The page shows
    // what the server sent; it never counts the rows itself.
    await setScenario(request, 'signed-out-public-collective-paged')
    try {
      await page.goto(`/collectives/${VISITOR.id}`)
      await expectTheme(page, theme)
      await expect(page.locator('tbody tr a.is-title')).toHaveCount(3)
      await expect(page.getByRole('tab', { selected: true }).locator('.on-k')).toHaveText('54')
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
      await expect(chips).toContainText(RoleChipLabel.NotMember.wire)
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

  test('uses the inline repo picker, links a repository and says what it saved', async ({ page, theme }, testInfo) => {
    await page.goto(`/collectives/${OWNER.id}?tab=repositories`)
    await expectTheme(page, theme)

    const repositories = page.getByRole('tabpanel')
    const picker = repositories.getByRole('region', { name: 'repositories' })
    await expect(page.getByRole('dialog')).toHaveCount(0)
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
    await expect(repositories.getByTestId('collective-org-line')).toContainText('acme: 3 of 14 repos linked')
  })
})

/* Journey: village Explore browse.
 *
 * The first fundamental-feature journey: land on discover's transcripts, validate the semantic
 * surface and the design-system contract in both themes, run a WCAG scan, then
 * search and open a transcript through the real route. A failing run keeps its
 * trace and video; a passing run still records the ARIA tree and axe report as
 * evidence for agent review.
 */
import { writeFileSync } from 'node:fs'
import { test, expect } from './lib/fixtures.mjs'
import { setScenario } from './lib/scenario.mjs'
import { DiscoverLabel } from '../../src/app/explore/discoverLabel.ts'
import {
  scanAxe,
  seriousViolations,
  expectTheme,
  expectComputedTokens,
} from './lib/assertions.mjs'

const TRANSCRIPTS = '/discover?view=transcripts'
const LIST = '.cex-discover'
const TITLES = `${LIST} tbody a[href^="/transcripts/"]`

test.describe('explore', () => {
  test('browses, searches, and opens a transcript', async ({ page, theme }, testInfo) => {
    await page.goto(TRANSCRIPTS)

    const body = page.locator(LIST).first()
    await expect(body).toBeVisible()
    await expect(page).toHaveTitle(/peasant/i)
    await expectTheme(page, theme)

    // Semantic surface: roles and names a screen reader exposes, not class strings.
    await expect(page.getByRole('table', { name: DiscoverLabel.List.wire })).toBeVisible()
    await expect(page.getByRole('button', { name: DiscoverLabel.Filters.wire })).toBeVisible()
    await expect(page.getByRole('heading', { name: 'discover', level: 1 })).toBeVisible()

    // Record the full accessibility tree as an agent-reviewable artifact.
    const aria = await body.ariaSnapshot()
    writeFileSync(testInfo.outputPath('explore-aria.yml'), aria)
    await testInfo.attach('explore-aria.yml', {
      path: testInfo.outputPath('explore-aria.yml'),
      contentType: 'text/yaml',
    })

    // Element design-system contract, asserted on computed values.
    await expectComputedTokens(page, LIST, {
      fontFamilyIncludes: 'atkinson',
      borderRadius: '0px',
      minFontSize: 16,
    })

    // WCAG: no critical or serious violations; the full report is written for agents.
    const axe = await scanAxe(page)
    writeFileSync(testInfo.outputPath('axe.json'), JSON.stringify(axe, null, 2))
    await testInfo.attach('axe.json', {
      path: testInfo.outputPath('axe.json'),
      contentType: 'application/json',
    })
    const blocking = seriousViolations(axe)
    expect(blocking, JSON.stringify(blocking, null, 2)).toEqual([])

    // Search narrows the browse to the matching collective.
    const search = page.getByRole('searchbox', { name: DiscoverLabel.Search.wire })
    await search.fill('ai')
    await expect(page.getByText('AI Research Team').first()).toBeVisible()

    // Open the first result through the real client route.
    const first = page.locator(TITLES).first()
    const href = await first.getAttribute('href')
    await first.click()
    await expect(page).toHaveURL(
      new RegExp(href.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')),
    )
  })

  test('filters the list by harness', async ({ page }) => {
    await page.goto(TRANSCRIPTS)
    await expect(page.locator(LIST).first()).toBeVisible()

    await page.getByRole('button', { name: DiscoverLabel.Filters.wire }).click()
    await page.getByRole('radiogroup', { name: DiscoverLabel.Harness.wire }).getByRole('radio', { name: 'opencode' }).check()
    await expect(page.getByRole('button', { name: DiscoverLabel.OneFilterOn.wire })).toBeVisible()

    // The claude-code row leaves the list once the server-side filter applies...
    await expect(
      page.getByRole('link', { name: 'Building a REST API from scratch' }),
    ).toHaveCount(0)
    // ...and both opencode rows remain.
    await expect(page.getByRole('link', { name: 'Greenfield React app setup' })).toBeVisible()
    await expect(
      page.getByRole('link', { name: 'Started by a session this response does not carry' }),
    ).toBeVisible()
  })

  test('reorders the list by turn count', async ({ page }) => {
    await page.goto(TRANSCRIPTS)
    await expect(page.locator(LIST).first()).toBeVisible()

    // Recent order puts the newest session first.
    const firstTitle = page.locator(TITLES).first()
    await expect(firstTitle).toContainText('Building a REST API from scratch')

    await page.getByRole('button', { name: DiscoverLabel.Filters.wire }).click()
    await page.getByRole('radio', { name: DiscoverLabel.MostTurns.wire }).check()

    // Highest turn count wins: "Multi-agent debugging session" has 203 turns.
    await expect(firstTitle).toContainText('Multi-agent debugging session')
  })

  test('search surfaces a matching collective and opens it', async ({ page }) => {
    await page.goto(TRANSCRIPTS)
    await expect(page.locator(LIST).first()).toBeVisible()

    await page.getByRole('searchbox', { name: DiscoverLabel.Search.wire }).fill('ai')

    const collective = page
      .getByRole('region', { name: DiscoverLabel.Collectives.wire })
      .getByRole('link', { name: /AI Research Team/ })
    await expect(collective).toBeVisible()
    await expect(collective).toHaveAttribute('href', '/collectives/ai-research-team')

    await collective.click()
    await expect(page).toHaveURL(/\/collectives\/ai-research-team/)
  })

  test('renders no rows when the server returns an empty list', async ({ page, request }) => {
    await setScenario(request, 'empty')
    try {
      await page.goto(TRANSCRIPTS)
      await expect(page.locator(LIST).first()).toBeVisible()
      await expect(page.locator(TITLES)).toHaveCount(0)
    } finally {
      // The scenario persists for the rest of the run; restore the default.
      await setScenario(request, 'default')
    }
  })

  test('the address the list used to have opens it, with its query kept', async ({ page }) => {
    await page.goto('/explore?from=mail&page=2')
    await expect(page.locator(LIST).first()).toBeVisible()
    const address = new URL(page.url())
    expect(address.pathname).toBe('/discover')
    expect(Object.fromEntries(address.searchParams)).toEqual({ view: 'transcripts', from: 'mail', page: '2' })
  })
})

/* Journey: village transcript viewer.
 *
 * Opens a stored transcript through the real route (REST list/detail/content ->
 * the SessionDetailV2 adapter -> Fairtrade's TranscriptViewer), which also
 * exercises the composed mock's transcript proxy. Records the viewer's
 * accessibility tree and axe report for agent review.
 *
 * The owner's header is its own group: a transcript the signed-in viewer owns
 * (lib/transcript-fixtures.mjs), its link, copy button and `more` menu, who can
 * read it, the `manage access` popup, and its pull requests.
 * Each test ends on the state its screenshot shows.
 */
import { readFileSync, writeFileSync } from 'node:fs'
import { parse } from 'yaml'
import { VillagePullRequestAttachmentState, VillageTranscriptVisibility } from '@peasant-labs/schema'
import { test, expect } from './lib/fixtures.mjs'
import { setScenario } from './lib/scenario.mjs'
import { OWNED_TRANSCRIPT, OWNED_PULL_REQUESTS } from './lib/transcript-fixtures.mjs'
import { AudienceLabel, AudienceTestId } from '../../src/components/transcript/audienceState.ts'
import { confirmLabel, consentLabel } from '../../src/components/transcript/confirmContributeLabel.ts'
import { EditTranscriptLabel } from '../../src/components/transcript/editTranscriptLabel.ts'
import { ManageAccessLabel, TranscriptHeaderActionsLabel, TranscriptHeaderActionsTestId } from '../../src/components/transcript/transcriptHeaderActionsNames.ts'
import { TranscriptView, VIEWS_BEHIND_MORE, ViewerLabel, viewName } from '../../src/test/transcriptViewerNames.ts'
import { HttpMethod } from '../visual/httpMethod.mjs'
import { scanAxe, seriousViolations, expectTheme, expectComputedTokens } from './lib/assertions.mjs'

const parity = parse(readFileSync(new URL('./testdata/transcript-context-parity.yaml', import.meta.url), 'utf8'))
const evidence = parse(readFileSync(new URL('../../../backend/internal/handler/testdata/transcript-unverified-pulls.yaml', import.meta.url), 'utf8'))
const expectedContexts = ['home-control', 'direct-collective', 'inferred-collective', 'collective-with-pending-notice']
if (parity.contexts.map((c) => c.name).sort().join('|') !== expectedContexts.sort().join('|')) {
  throw new Error('transcript context parity fixture has missing or duplicate required case names')
}
const expectedMobileCases = ['home-short', 'home-long', 'collective-short', 'collective-long-pending', 'home-compact-laptop', 'home-clipboard-denied']
if (parity.mobile_cases.map((c) => c.name).sort().join('|') !== expectedMobileCases.sort().join('|')) {
  throw new Error('mobile transcript fixture has missing or duplicate required case names')
}

const requiredCompactCases = ['compact-home', 'compact-pending-collective']
if (parity.compact_cases.map((c) => c.name).sort().join('|') !== requiredCompactCases.sort().join('|')) {
  throw new Error('compact transcript fixture has missing or duplicate required case names')
}

const requiredFirstScreens = ['desktop', 'laptop', 'tablet', 'phone']
if (parity.first_screens.map((c) => c.name).sort().join('|') !== requiredFirstScreens.sort().join('|')) {
  throw new Error('first screen fixture has missing or duplicate required case names')
}

/** Who can read the transcript, in the header: the control its owner opens. */
const audienceOf = (page) => page.getByTestId(AudienceTestId.Root.wire).locator('[aria-haspopup="menu"]')

test.describe('transcript context parity', () => {
  test.beforeEach(async ({ page, request }, testInfo) => {
    await setScenario(request, 'transcript-owner')
    const hasNotice = testInfo.title.includes('pending')
    const shortContent = testInfo.title.includes('short') || testInfo.title.includes('clipboard-denied')
    const base = `/api/v1/transcripts/${OWNED_TRANSCRIPT.id}`
    await page.route('**/api/v1/collectives', async (route) => {
      const response = await route.fetch()
      const data = await response.json()
      if (hasNotice) {
        const group = data.find((g) => g.id === parity.pending_group.id)
        if (group) group.role = 'owner'
        else data.push(parity.pending_group)
      }
      await route.fulfill({ response, json: data })
    })
    await page.route(`**${base}`, async (route) => {
      const response = await route.fetch()
      const data = await response.json()
      const shares = data.enriched_shares
      data.enriched_shares = shares.slice(0, 1)
      if (hasNotice) data.enriched_shares.push({ ...shares[1], status: 'pending' })
      await route.fulfill({ response, json: data })
    })
    await page.route(`**${base}/content`, async (route) => {
      const data = JSON.parse(evidence.content.current)
      const session = data.sessionDetail
      const source = session.turns[0]
      const turnCount = shortContent ? 1 : parity.turn_count
      session.turns = Array.from({ length: turnCount }, (_, index) => ({
        ...source, index, content: `synthetic turn ${index}`, toolCalls: index === 42 ? source.toolCalls : [],
      }))
      session.turnCount = session.turns.length
      session.toolCallCount = turnCount > 42 ? 2 : 0
      await route.fulfill({ json: data, headers: { 'access-control-allow-origin': '*' } })
    })
    await page.route(`**${base}/pulls`, async (route) => {
      const response = await route.fetch()
      const data = await response.json()
      data.unverified_pull_requests = [parity.source]
      await route.fulfill({ response, json: data })
    })
  })
  test.afterEach(async ({ request }) => { await setScenario(request, 'default') })

  for (const c of parity.contexts) {
    test(`${c.name}: full root, header and zen`, async ({ page }) => {
      await page.setViewportSize(parity.desktop_viewport)
      await page.goto(`/transcripts/${OWNED_TRANSCRIPT.id}${c.search}`)
      await expect(page.locator('.txn-stream')).toBeVisible()
      // The title is on the page once: big at the top, and in the trail after that has scrolled away.
      const trail = page.getByRole('navigation', { name: 'breadcrumb' })
      await expect(page.getByRole('heading', { level: 1 })).toHaveText(OWNED_TRANSCRIPT.title)
      await expect(trail).not.toContainText(OWNED_TRANSCRIPT.title)
      await expect(audienceOf(page)).toHaveText(c.audience)
      if (c.expected === 'collective') await expect(page).toHaveURL(/in=collective/)
      else await expect(page).toHaveURL(/in=home/)
      const sidebar = page.getByRole('complementary', { name: 'peasant' })
      await expect(sidebar).toBeVisible()
      const zen = page.getByRole('button', { name: 'zen mode' })
      await zen.click()
      await expect(sidebar).toBeHidden()
      await zen.click()
      await expect(sidebar).toBeVisible()
      const stream = page.locator('.txn-stream')
      // Reduced motion is configured by the runner: state should follow the
      // actual stream scroll by the next painted frames, not a timer.
      const condensed = await stream.evaluate(async (el) => {
        el.scrollTop = 500
        await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)))
        return !!document.querySelector('.txn-app-condensed')
      })
      expect(condensed).toBe(true)
      await expect(trail).toContainText(OWNED_TRANSCRIPT.title)
      await expect(audienceOf(page)).toBeInViewport({ ratio: 1 })
      const restored = await stream.evaluate(async (el) => {
        el.scrollTop = 0
        await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)))
        return !document.querySelector('.txn-app-condensed')
      })
      expect(restored).toBe(true)
      const box = await page.locator('.txn-app').boundingBox()
      expect(box.y + box.height).toBeLessThanOrEqual(page.viewportSize().height + 1)
    })
  }

  for (const c of parity.compact_cases) {
    test(`${c.name}: native controls and footer focus`, async ({ page }) => {
      await page.setViewportSize(c.viewport)
      await page.goto(`/transcripts/${OWNED_TRANSCRIPT.id}${c.search}`)
      const viewer = page.locator('.txn-app')
      await expect(viewer).toHaveClass(/txn-compact/)
      const tools = viewer.getByRole('button', { name: 'transcript tools', exact: true })
      const openFilters = async () => {
        await tools.click()
        await viewer.locator('.txn-mobile-controls').getByRole('button', { name: 'filters', exact: true }).click()
        const dialog = page.getByRole('dialog', { name: 'filters', exact: true })
        await expect(dialog).toBeVisible()
        return dialog
      }
      let dialog = await openFilters()
      await dialog.getByRole('switch', { name: 'compact mode', exact: true }).click()
      await page.keyboard.press('Escape')
      await expect(tools).toBeFocused()
      dialog = await openFilters()
      await expect(dialog.getByRole('switch', { name: 'compact mode', exact: true })).toHaveAttribute('aria-checked', 'true')
      await dialog.getByRole('switch', { name: 'compact mode', exact: true }).click()
      await page.keyboard.press('Escape')
      await expect(tools).toBeFocused()
      expect(await viewer.locator('.txn-body:visible').first().evaluate((e) => e.getBoundingClientRect().width)).toBeGreaterThanOrEqual(c.min_prose_width)
      const tabs = viewer.getByRole('tablist', { name: ViewerLabel.Views.wire })
      await tabs.getByRole('tab').first().evaluate((e) => e.focus({ preventScroll: true }))
      const position = await page.evaluate(() => ({ x: scrollX, y: scrollY }))
      await page.keyboard.press('End')
      await expect(tabs.getByRole('tab').last()).toBeFocused()
      await expect.poll(() => tabs.evaluate((e) => {
        const tab = document.activeElement, b = tab.getBoundingClientRect(), clip = e.getBoundingClientRect(), style = getComputedStyle(tab)
        const ring = Math.max(0, parseFloat(style.outlineOffset) + parseFloat(style.outlineWidth))
        return tab.matches(':focus-visible') && b.left - ring >= clip.left - 1 && b.right + ring <= clip.right + 1 && b.top - ring >= clip.top - 1 && b.bottom + ring <= clip.bottom + 1
      })).toBe(true)
      expect(await page.evaluate(() => ({ x: scrollX, y: scrollY }))).toEqual(position)
      await page.keyboard.press('Home')
      await expect(tabs.getByRole('tab').first()).toBeFocused()
      expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(1)
    })
  }

  test('an unverified pull request leads to the original call from another tab', async ({ page }) => {
    await page.goto(`/transcripts/${OWNED_TRANSCRIPT.id}?in=home`)
    await expect(page.locator('.txn-stream')).toBeVisible()
    await page.getByRole('button', { name: ViewerLabel.MoreViews.wire }).click()
    await page.getByRole('menuitem', { name: viewName(TranscriptView.Files) }).click()
    await expect(page.locator('.txn-stream')).toHaveCount(0)
    await page.getByRole('button', { name: ViewerLabel.NotVerified.wire }).click()
    await page.getByRole('menuitem', { name: ViewerLabel.ShowSource.wire }).click()
    const stream = page.locator('.txn-stream')
    await expect(stream.getByRole('button', { name: `Bash ${parity.command}` })).toHaveAttribute('aria-expanded', 'true')
    await expect(stream.getByText(parity.result, { exact: false })).toBeVisible()
  })

  for (const c of parity.mobile_cases) {
    test(`${c.name}: mobile utilities and exits`, async ({ page }) => {
      await page.setViewportSize(c.viewport ?? parity.mobile_viewport)
      await page.addInitScript(({ rejected }) => {
        window.__transcriptCopies = []
        Object.defineProperty(navigator, 'clipboard', { configurable: true, value: {
          writeText: async (value) => {
            window.__transcriptCopies.push(value)
            if (rejected) throw new Error('clipboard permission denied')
          },
        } })
      }, { rejected: !!c.copy_rejected })
      await page.goto(`/transcripts/${OWNED_TRANSCRIPT.id}${c.search}`)
      await expect(page.locator('.txn-stream')).toBeVisible()
      // Who can read it is not behind the tools: it is in view from the start.
      await expect(audienceOf(page)).toBeInViewport({ ratio: 1 })
      await page.getByRole('button', { name: 'transcript tools' }).click()
      const actions = page.getByTestId('transcript-header-actions')
      const footer = page.locator('.txn-footer')
      await expect(actions).toHaveCount(1)
      await expect(footer.getByTestId('transcript-header-actions')).toBeVisible()
      await expect(page.getByRole('button', { name: 'more', exact: true })).toHaveCount(1)
      await actions.getByRole('button', { name: 'more', exact: true }).click()
      await page.getByRole('menuitem', { name: 'copy link' }).click()
      await expect.poll(() => page.evaluate(() => window.__transcriptCopies)).toEqual([
        `${new URL(page.url()).origin}/transcripts/${OWNED_TRANSCRIPT.id}`,
      ])
      const toast = page.locator('.tsx-host .fb-toast')
      if (c.copy_rejected) {
        await expect(toast).toContainText('could not copy the link')
      } else {
        await expect(toast).toContainText('transcript link copied.')
        await expect(page.locator('.txn-header .fb-toast')).toHaveCount(0)
      }
      await actions.getByRole('button', { name: 'more', exact: true }).click()
      const menu = page.getByRole('menu')
      await expect(menu.getByRole('menuitem')).toHaveText(['copy link', 'manage access', 'edit title', 'download markdown', 'download json', 'download jsonl'])
      await menu.getByRole('menuitem', { name: ManageAccessLabel.Title.wire }).click()
      await expect(page.getByRole('dialog', { name: ManageAccessLabel.Title.wire })).toBeVisible()
      await page.keyboard.press('Escape')
      await expect(page.getByRole('dialog', { name: ManageAccessLabel.Title.wire })).toBeHidden()
      if (c.pending) {
        await expect(page.getByRole('button', { name: 'approve' })).toBeVisible()
        await expect(page.getByRole('button', { name: 'reject' })).toBeVisible()
        let approval = null
        await page.route(`**/api/v1/collectives/*/shares/${OWNED_TRANSCRIPT.id}`, async (route) => {
          approval = { method: route.request().method(), body: route.request().postDataJSON() }
          await route.fulfill({ json: {}, headers: { 'access-control-allow-origin': '*' } })
        })
        await page.getByRole('button', { name: 'approve' }).click()
        await expect.poll(() => approval).toEqual({ method: 'PATCH', body: { status: 'approved' } })
        await expect(page.getByText('Acme Company — approved')).toBeVisible()
      }
      // the turn itself: the overview card at the top may repeat its words
      const last = page.locator(`#turn-${c.last_turn}`).getByText(`synthetic turn ${c.last_turn}`, { exact: true })
      await last.scrollIntoViewIfNeeded()
      await expect(last).toBeVisible()
      const geometry = await page.evaluate(() => ({
        width: document.documentElement.scrollWidth,
        viewport: window.innerWidth,
        footerBottom: document.querySelector('.txn-footer').getBoundingClientRect().bottom,
        viewportBottom: window.innerHeight,
      }))
      expect(geometry.width).toBeLessThanOrEqual(geometry.viewport)
      expect(geometry.footerBottom).toBeLessThanOrEqual(geometry.viewportBottom + 1)
    })
  }
})

test.describe('transcript viewer', () => {
  test('opens a stored transcript', async ({ page, theme }, testInfo) => {
    await page.goto('/transcripts/demo')

    const viewer = page.locator('.txn-app')
    await expect(viewer).toBeVisible()
    await expectTheme(page, theme)

    // Turns render from the proxied detail + content payloads.
    await expect(page.locator('.txn-turnwrap').first()).toBeVisible()

    const aria = await viewer.ariaSnapshot()
    writeFileSync(testInfo.outputPath('transcript-aria.yml'), aria)
    await testInfo.attach('transcript-aria.yml', {
      path: testInfo.outputPath('transcript-aria.yml'),
      contentType: 'text/yaml',
    })

    await expectComputedTokens(page, '.txn-body', {
      fontFamilyIncludes: 'atkinson',
      minFontSize: 16,
    })

    const axe = await scanAxe(page)
    writeFileSync(testInfo.outputPath('axe.json'), JSON.stringify(axe, null, 2))
    await testInfo.attach('axe.json', {
      path: testInfo.outputPath('axe.json'),
      contentType: 'application/json',
    })
    const blocking = seriousViolations(axe)
    expect(blocking, JSON.stringify(blocking, null, 2)).toEqual([])
  })
})

async function recordAxe(page, testInfo) {
  const axe = await scanAxe(page)
  writeFileSync(testInfo.outputPath('axe.json'), JSON.stringify(axe, null, 2))
  await testInfo.attach('axe.json', { path: testInfo.outputPath('axe.json'), contentType: 'application/json' })
  const blocking = seriousViolations(axe)
  expect(blocking, JSON.stringify(blocking, null, 2)).toEqual([])
}

test.describe('transcript page, as its owner', () => {
  test.beforeEach(async ({ page, request, theme }) => {
    await page.setViewportSize(parity.desktop_viewport)
    await setScenario(request, 'transcript-owner')
    await page.goto(`/transcripts/${OWNED_TRANSCRIPT.id}`)
    await expect(page.locator('.txn-app')).toBeVisible()
    await expectTheme(page, theme)
    // The owner's rows arrive once the session names the owner.
    await expect(page.getByRole('button', { name: 'more', exact: true })).toBeVisible()
  })

  test.afterEach(async ({ request }) => {
    await setScenario(request, 'default')
  })

  test('the header copies the address and keeps more', async ({ page }, testInfo) => {
    // The clipboard is the host's, not the app's: record what the control
    // writes, so this asserts the real click callback instead of a dormant
    // button. The app itself is untouched.
    await page.addInitScript(() => {
      window.__copiedFromTranscriptHeader = []
      const write = async (value) => { window.__copiedFromTranscriptHeader.push(value) }
      try {
        // The host owns the clipboard; stand one in that records the write.
        Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: write } })
      } catch {
        // A browser that will not let the instance be shadowed: patch the
        // shared Clipboard prototype instead, which every call goes through.
        Object.defineProperty(Object.getPrototypeOf(navigator.clipboard), 'writeText', { configurable: true, value: write })
      }
    })
    await page.reload()
    await expect(page.locator('.txn-app')).toBeVisible()
    await expect(page.getByRole('button', { name: 'more', exact: true })).toBeVisible()

    const actions = page.getByTestId('transcript-header-actions')
    // The address is copied, never spelled out in the header.
    await expect(actions.locator('a')).toHaveCount(0)
    const more = actions.getByRole('button', { name: 'more', exact: true })
    await expect(more).toBeVisible()

    const expected = `${new URL(page.url()).origin}/transcripts/${OWNED_TRANSCRIPT.id}`
    await more.click()
    await page.getByRole('menuitem', { name: 'copy link' }).click()
    await expect.poll(() => page.evaluate(() => window.__copiedFromTranscriptHeader)).toEqual([expected])
    await expect(page.locator('.tsx-host .fb-toast')).toContainText('transcript link copied.')

    // The composite's own share/more tail and the outcome chip are off.
    await expect(page.locator('.txn-actions').getByRole('button', { name: /share|more actions/ })).toHaveCount(0)

    await expectComputedTokens(page, '[data-testid="transcript-header-actions"] .btn', { borderRadius: '0px' })

    const aria = await page.locator('.txn-header').ariaSnapshot()
    writeFileSync(testInfo.outputPath('transcript-header-aria.yml'), aria)
    await testInfo.attach('transcript-header-aria.yml', {
      path: testInfo.outputPath('transcript-header-aria.yml'),
      contentType: 'text/yaml',
    })
    await recordAxe(page, testInfo)
  })

  test('the more menu, open', async ({ page }, testInfo) => {
    await page.getByRole('button', { name: 'more', exact: true }).click()
    const menu = page.getByRole('menu')
    await expect(menu.getByRole('menuitem')).toHaveText(['copy link', 'manage access', 'edit title', 'download markdown', 'download json', 'download jsonl'])
    await recordAxe(page, testInfo)
  })

  for (const c of parity.first_screens) {
    test(`the conversation starts on the first screen: ${c.name}`, async ({ page }) => {
      await page.setViewportSize(c.viewport)
      const first = page.locator('.txn-stream .txn-turnwrap').first()
      await expect(first).toBeVisible()
      await expect(audienceOf(page)).toBeInViewport({ ratio: 1 })
      // In the upper half of the window, so its words are read without scrolling.
      const top = async () => (await first.boundingBox()).y
      await expect.poll(top).toBeLessThan(c.viewport.height / 2)
      expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(1)
    })
  }

  test('who can read it, open', async ({ page }, testInfo) => {
    const audience = audienceOf(page)
    await expect(audience).toHaveText('2 collectives')
    await audience.click()
    const rows = page.getByRole('menu').getByRole('menuitem')
    await expect(rows).toHaveText(['Acme Platform', 'Acme Company', 'manage access'])
    // The names are user content, so they keep their own case.
    await expect(rows.first().locator('.menu-text')).toHaveCSS('text-transform', 'none')
    await recordAxe(page, testInfo)
  })

  test('who can read it, on every tab', async ({ page }) => {
    const tabs = page.getByRole('tablist', { name: ViewerLabel.Views.wire }).getByRole('tab')
    const stays = async () => {
      await expect(audienceOf(page)).toHaveText('2 collectives')
      await expect(audienceOf(page)).toBeInViewport({ ratio: 1 })
    }
    for (const tab of await tabs.all()) {
      await tab.click()
      await stays()
    }
    for (const view of VIEWS_BEHIND_MORE) {
      await page.getByRole('button', { name: ViewerLabel.MoreViews.wire }).click()
      await page.getByRole('menuitem', { name: viewName(view) }).click()
      await expect(page.getByRole('tab', { name: viewName(view) })).toHaveAttribute('aria-selected', 'true')
      await stays()
    }
  })

  test('who can read it, from the keyboard', async ({ page }) => {
    const audience = audienceOf(page)
    await audience.focus()
    await page.keyboard.press('Enter')
    const rows = page.getByRole('menu').getByRole('menuitem')
    await expect(rows.first()).toBeFocused()
    await page.keyboard.press('Escape')
    await expect(audience).toBeFocused()
    await page.keyboard.press('ArrowUp')
    await expect(rows.last()).toBeFocused()
    await page.keyboard.press('Enter')
    await expect(page.getByRole('dialog', { name: ManageAccessLabel.Title.wire })).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(page.getByRole('dialog', { name: ManageAccessLabel.Title.wire })).toBeHidden()
    await expect(audience).toBeFocused()
  })

  test('edit the title, from the keyboard', async ({ page }) => {
    const more = page.getByTestId(TranscriptHeaderActionsTestId.Root.wire).getByRole('button', { name: TranscriptHeaderActionsLabel.More.wire, exact: true })
    await more.focus()
    await page.keyboard.press('Enter')
    await page.getByRole('menuitem', { name: EditTranscriptLabel.Open.wire }).press('Enter')
    const dialog = page.getByRole('dialog', { name: EditTranscriptLabel.Dialog.wire })
    const title = dialog.getByRole('textbox', { name: EditTranscriptLabel.Title.wire })
    await expect(title).toBeFocused()
    const focusInside = () => dialog.evaluate((node) => node.contains(document.activeElement))
    // Once around in each direction ends on the title again, and never outside.
    for (const key of ['Tab', 'Shift+Tab']) {
      const stops = []
      do {
        await page.keyboard.press(key)
        expect(await focusInside(), `${key}, stop ${stops.length + 1}`).toBe(true)
        stops.push(key)
      } while (stops.length < 20 && !(await title.evaluate((node) => node === document.activeElement)))
      await expect(title).toBeFocused()
    }
    await page.keyboard.press('Escape')
    await expect(dialog).toBeHidden()
    await expect(more).toBeFocused()
  })

  test('a private transcript is shared again only after consent', async ({ page }) => {
    // The author made it private while two collectives held it. A share opens it to both again.
    let shared = null
    const base = `**/api/v1/transcripts/${OWNED_TRANSCRIPT.id}`
    await page.route(base, async (route) => {
      const response = await route.fetch()
      const data = await response.json()
      if (!shared) data.transcript.visibility = VillageTranscriptVisibility.Private
      await route.fulfill({ response, json: data })
    })
    await page.route(`${base}/share`, async (route) => {
      if (route.request().method() === HttpMethod.Post) shared = route.request().postDataJSON()
      await route.continue()
    })
    await page.reload()
    const audience = audienceOf(page)
    await expect(audience).toHaveText(AudienceLabel.OnlyYou.wire)
    await audience.focus()
    await page.keyboard.press('Enter')
    await page.getByRole('menuitem', { name: AudienceLabel.ShareAgain.wire }).click()
    const confirm = page.getByRole('dialog', { name: 'publish 1 transcript to Acme Platform?' })
    await expect(confirm).toContainText('Acme Company')
    const publish = confirm.getByRole('button', { name: confirmLabel(1) })
    await expect(publish).toBeDisabled()
    // Leaving the question sends nothing and changes nothing.
    await page.keyboard.press('Escape')
    await expect(confirm).toBeHidden()
    await expect(audience).toBeFocused()
    await expect(audience).toHaveText(AudienceLabel.OnlyYou.wire)
    expect(shared).toBeNull()

    await page.keyboard.press('Enter')
    await page.getByRole('menuitem', { name: AudienceLabel.ShareAgain.wire }).click()
    await confirm.getByRole('checkbox', { name: consentLabel(1) }).check()
    await publish.click()
    await expect(audience).toHaveText('2 collectives')
    expect(shared).toEqual({ group_ids: ['11111111-1111-4111-8111-111111111111'] })
    await expect(audience).toBeFocused()
  })

  test('manage access, open', async ({ page }, testInfo) => {
    await page.getByRole('button', { name: 'more', exact: true }).click()
    await page.getByRole('menuitem', { name: ManageAccessLabel.Title.wire }).click()
    const dialog = page.getByRole('dialog', { name: ManageAccessLabel.Title.wire })
    await expect(dialog).toBeVisible()
    await expect.poll(() => dialog.evaluate((node) => node.contains(document.activeElement))).toBe(true)
    const readers = dialog.getByRole('list', { name: 'who can read it' })
    await expect(readers.getByRole('listitem')).toHaveCount(2)
    await expect(readers).toContainText('Acme Platform')
    await expect(readers).toContainText('Acme Company')
    await expect(dialog.getByRole('button', { name: 'remove Acme Company' })).toBeVisible()
    await expect(dialog.getByRole('button', { name: 'add ML Reading Group' })).toBeVisible()
    await recordAxe(page, testInfo)
  })

  test('pull requests, open', async ({ page }, testInfo) => {
    const facts = page.getByTestId('transcript-pull-requests')
    await facts.getByRole('button', { name: `${OWNED_PULL_REQUESTS.length} pull requests` }).click()
    const rows = page.getByRole('menu').getByRole('menuitem')
    await expect(rows).toHaveText(OWNED_PULL_REQUESTS.map((pr) => `${pr.owner}/${pr.name}#${pr.number}${pr.state === VillagePullRequestAttachmentState.Detached ? ', detached' : ''}`))
    await recordAxe(page, testInfo)
    await rows.nth(1).click()
    const [, second] = OWNED_PULL_REQUESTS
    await expect(page).toHaveURL(new RegExp(`/pulls/${second.owner}/${second.name}/${second.number}$`))
  })
})

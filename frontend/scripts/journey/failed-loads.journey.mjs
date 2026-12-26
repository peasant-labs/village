/* Journey: a load that failed looks the same on every page.
 *
 * With the server answering nothing but who is signed in, each page shows one
 * notice: what could not be loaded, what to do about it, and one `retry` that
 * asks for everything that failed.
 */
import { readFileSync } from 'node:fs'
import { parse } from 'yaml'
import { test, expect } from './lib/fixtures.mjs'
import { setScenario } from './lib/scenario.mjs'
import { scanAxe, seriousViolations, expectTheme } from './lib/assertions.mjs'
import { apiPath, expectNoSidewaysScroll, hideDevelopmentButtons } from './lib/reach.mjs'
import { HOME_VIEWER } from './lib/home-fixtures.mjs'
import { RequestFailureLabel } from '../../src/components/requestFailureLabel.ts'
import { testdataPath } from '../../src/test/testdataPath.ts'

const cases = parse(readFileSync(testdataPath('failed-loads.yaml'), 'utf8'))
const REQUIRED_PAGES = [
  'home', 'discover-transcripts', 'discover-collectives', 'collectives', 'collective', 'collective-settings', 'publish',
  'review', 'pull-requests', 'pull-request', 'own-profile', 'profile', 'project', 'settings', 'transcript',
]
if (JSON.stringify(cases.pages.map((row) => row.name)) !== JSON.stringify(REQUIRED_PAGES)) {
  throw new Error('failed-loads pages differ from the required names')
}

/** Any way a page has said "ask again". */
const RETRIES = new RegExp(cases.retries.join('|'))

const PLACES = {
  viewer: HOME_VIEWER,
  person: 'someone-else',
  collective: 'c011ec71-0000-4000-8000-000000000001',
  project: 'a'.repeat(64),
  transcript: '11111111-1111-4111-8111-111111111111',
}
const address = (path) => path.replace(/\{(\w+)\}/g, (_, place) => PLACES[place])

/** The session answers; every other read fails, until the returned call. */
async function takeServerDown(page) {
  let down = true
  await page.route((url) => apiPath(url) !== null && apiPath(url) !== '/auth/me', (route) =>
    down
      ? route.fulfill({
          status: 503,
          headers: { 'access-control-allow-origin': route.request().headers().origin ?? '*', 'access-control-allow-credentials': 'true' },
          json: { error: 'the mock is down' },
        })
      : route.fallback())
  return () => { down = false }
}

for (const viewport of cases.viewports) {
  test.describe(`failed loads, ${viewport.name}`, () => {
    test.use({ viewport: { width: viewport.width, height: viewport.height } })

    for (const row of cases.pages) {
      test(row.name, async ({ page, request, theme }, testInfo) => {
        await setScenario(request, 'default')
        await hideDevelopmentButtons(page)
        const bringServerUp = await takeServerDown(page)
        await page.goto(address(row.path))
        await expectTheme(page, theme)

        const notice = page.locator('[data-failure-panel]')
        await expect(notice.getByRole('alert')).toContainText(row.says, { timeout: 20_000 })
        await expect(notice).toHaveCount(1)
        await expect(page.getByRole('main').getByRole('button', { name: RETRIES })).toHaveCount(1)
        await expect(page.getByRole('main').getByRole('alert')).toHaveCount(1)
        const words = (await page.getByRole('main').innerText()).toLowerCase()
        for (const word of cases.never) expect(words).not.toContain(word)
        await expectNoSidewaysScroll(page, '[data-failure-panel]')
        const path = testInfo.outputPath(`${row.name}.png`)
        await page.screenshot({ path })
        await testInfo.attach(`${row.name}.png`, { path, contentType: 'image/png' })
        const blocking = seriousViolations(await scanAxe(page))
        expect(blocking, JSON.stringify(blocking, null, 2)).toEqual([])

        if (row.after === null) return
        bringServerUp()
        await notice.getByRole('button', { name: RequestFailureLabel.Retry.wire }).click()
        await expect(page.getByText(row.after).first()).toBeVisible()
        await expect(notice).toHaveCount(0)
      })
    }
  })
}

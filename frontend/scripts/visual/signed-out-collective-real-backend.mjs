/* One recorded run: the built frontend against a REAL backend, read with no
 * session, on the page of a public collective.
 *
 * The journeys drive the page against a mock of the server's answer. This
 * script is what shows the real rows: it asserts that a signed-out visitor
 * sees exactly the rows the server opens to every reader (a row submitted
 * while the collective was public, and a public transcript), that the count
 * the page shows equals them, that each row link opens its transcript, and
 * that a row approved before the collective was public does not open by its
 * direct link. CI does not run it.
 *
 * Seed (a disposable database only; never a shared one):
 *   The backend's acceptance seed for the read rule provides the world
 *   `public-consent-mixed`: one public collective with three approved rows,
 *     consented      - a shared transcript submitted while the collective was public
 *     public-row     - a public transcript
 *     before-switch  - a shared transcript approved before the collective was public
 *   That seed lands with the backend change that decides every collective read
 *   through one rule; run this script only on a backend that includes it.
 *   Start the backend on that database, then build and start the frontend
 *   against it:
 *     cd frontend
 *     NEXT_PUBLIC_API_URL=$API VILLAGE_INTERNAL_API_URL=$API VILLAGE_PUBLIC_ORIGIN=$APP pnpm build
 *     NEXT_PUBLIC_API_URL=$API VILLAGE_INTERNAL_API_URL=$API VILLAGE_PUBLIC_ORIGIN=$APP pnpm exec next start --port 3030
 *
 * Run:
 *   APP=http://localhost:3030 \
 *   COLLECTIVE_ID=<id of the seeded collective> \
 *   OPEN_TITLES='<title of consented>|<title of public-row>' \
 *   BEFORE_SWITCH_ID=<transcript id of before-switch> \
 *   OUT=<directory for the captures> \
 *   node scripts/visual/signed-out-collective-real-backend.mjs
 *
 * Optional: CHROME_PATH names a platform browser. The script writes one
 * capture per theme and a result.json to OUT, and exits non-zero on the first
 * assertion that fails.
 */
import { mkdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { chromium } from '@playwright/test'

function required(name) {
  const value = process.env[name]
  if (!value) {
    console.error(`signed-out-collective-real-backend: ${name} is not set. Set it as the header of this script describes, then run it again.`)
    process.exit(2)
  }
  return value
}

const app = required('APP').replace(/\/+$/, '')
const collectiveID = required('COLLECTIVE_ID')
const openTitles = required('OPEN_TITLES').split('|').map((t) => t.trim()).filter(Boolean)
const beforeSwitchID = required('BEFORE_SWITCH_ID')
const out = required('OUT')
mkdirSync(out, { recursive: true })

function check(ok, what) {
  if (!ok) throw new Error(`signed-out-collective-real-backend: ${what}`)
}

const browser = await chromium.launch({ executablePath: process.env.CHROME_PATH || undefined })
const result = { app, collectiveID, themes: {} }
try {
  for (const theme of ['dark', 'light']) {
    // A fresh context per theme: no cookie, so no session.
    const context = await browser.newContext({ colorScheme: theme, viewport: { width: 1280, height: 720 } })
    await context.addInitScript((value) => localStorage.setItem('peasant-theme', value), theme)
    const page = await context.newPage()
    await page.goto(`${app}/collectives/${collectiveID}`)
    await page.waitForSelector('tbody tr a.is-title', { timeout: 20_000 })
    check(new URL(page.url()).pathname === `/collectives/${collectiveID}`, `the page did not stay open; it went to ${page.url()}`)

    const titles = (await page.locator('tbody tr a.is-title').allTextContents()).map((t) => t.trim())
    check(
      titles.length === openTitles.length && openTitles.every((t) => titles.includes(t)),
      `the rows are ${JSON.stringify(titles)}, not exactly ${JSON.stringify(openTitles)}`,
    )
    const count = (await page.getByRole('tab', { selected: true }).locator('.on-k').textContent())?.trim()
    check(count === String(openTitles.length), `the transcripts count is ${count}, not ${openTitles.length}`)
    await page.screenshot({ path: join(out, `real-backend-public-collective-${theme}.png`), fullPage: true })

    const hrefs = await page.locator('tbody tr a.is-title').evaluateAll((links) => links.map((a) => a.getAttribute('href')))
    for (const href of hrefs) {
      const response = await page.goto(`${app}${href}`)
      check(new URL(page.url()).pathname === href.split('?')[0], `the row link ${href} did not open; it went to ${page.url()}`)
      check(response?.ok(), `the row link ${href} answered ${response?.status()}`)
    }

    // The row approved before the switch does not open by its own link: the
    // transcript page sends a reader with no session to sign in.
    await page.route('https://peasantlabs.org/**', (route) => route.fulfill({ status: 200, contentType: 'text/html', body: '<title>marketing</title>' }))
    await page.goto(`${app}/transcripts/${beforeSwitchID}`)
    await page.waitForLoadState('networkidle')
    check(
      !page.url().startsWith(`${app}/transcripts/${beforeSwitchID}`),
      `the transcript approved before the switch opened to a reader with no session (${page.url()})`,
    )
    result.themes[theme] = { titles, count, landedFor: page.url() }
    await context.close()
  }
  writeFileSync(join(out, 'result.json'), JSON.stringify({ ...result, ok: true }, null, 2))
  console.log(`signed-out-collective-real-backend: ok; captures and result.json in ${out}`)
} catch (error) {
  writeFileSync(join(out, 'result.json'), JSON.stringify({ ...result, ok: false, error: String(error?.message ?? error) }, null, 2))
  console.error(error?.message ?? error)
  process.exitCode = 1
} finally {
  await browser.close()
}

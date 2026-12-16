/* One recorded run: the built frontend against a REAL backend, read with no
 * session, on the page of a public collective.
 *
 * The journeys drive the page against a mock of the server's answer. This
 * script is what shows the real rows. It asserts, for each theme:
 *   - the served build is this change (a string only it adds is in the served
 *     JavaScript), before any capture is trusted;
 *   - the theme attribute of the document is the theme under test;
 *   - a signed-out visitor stays on the page and sees exactly the rows the
 *     server opens to every reader (a row submitted while the collective was
 *     public, and a public transcript), with a count equal to them;
 *   - each row link opens its transcript, and its heading names the row;
 *   - the row approved before the collective was public EXISTS (it opens for a
 *     member, with a second, configured session), and a visitor with no
 *     session who follows its direct link is sent to the marketing log-in
 *     with that transcript as the return path, the app's exact answer for a
 *     transcript it does not open.
 * CI does not run it.
 *
 * Exit condition: delete this script, or replace it, once CI has a journey
 * mode that drives the built app against a real seeded backend and covers
 * these assertions; until then it is the only check that joins the page to
 * the real server.
 *
 * Seed (a disposable database only; never a shared one):
 *   The backend's acceptance seed for the read rule provides the world
 *   `public-consent-mixed`: one public collective with three approved rows,
 *     consented      - a shared transcript submitted while the collective was public
 *     public-row     - a public transcript
 *     before-switch  - a shared transcript approved before the collective was public
 *   and one member of that collective. That seed lands with the backend change
 *   that decides every collective read through one rule; run this script only
 *   on a backend that includes it. Sign in as the member once and copy the
 *   value of the `peasant_token` cookie. Start the backend on that database,
 *   then build and start the frontend against it:
 *     cd frontend
 *     NEXT_PUBLIC_API_URL=$API VILLAGE_INTERNAL_API_URL=$API VILLAGE_PUBLIC_ORIGIN=$APP pnpm build
 *     NEXT_PUBLIC_API_URL=$API VILLAGE_INTERNAL_API_URL=$API VILLAGE_PUBLIC_ORIGIN=$APP pnpm exec next start --port 3030
 *
 * Run:
 *   APP=http://localhost:3030 \
 *   COLLECTIVE_ID=<id of the seeded collective> \
 *   OPEN_TITLES='<title of consented>|<title of public-row>' \
 *   BEFORE_SWITCH_ID=<transcript id of before-switch> \
 *   MEMBER_TOKEN=<the member's peasant_token cookie value> \
 *   OUT=<directory for the captures> \
 *   node scripts/visual/signed-out-collective-real-backend.mjs
 *
 * Optional: CHROME_PATH names a platform browser; MARKETING_URL the marketing
 * origin the build was made with (default https://peasantlabs.org). The script
 * writes one capture per theme and a result.json to OUT, and exits non-zero on
 * the first assertion that fails (2 when a setting is missing).
 */
import { mkdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { chromium } from '@playwright/test'
import { PublicReadEmpty } from '../../src/components/collective/publicReadNotice.ts'
import { CollectiveRepositoriesLabel } from '../../src/components/collective/page/collectiveRepositoriesLabel.ts'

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
const memberToken = required('MEMBER_TOKEN')
const out = required('OUT')
const marketing = (process.env.MARKETING_URL || 'https://peasantlabs.org').replace(/\/+$/, '')
mkdirSync(out, { recursive: true })

/** Strings only this change adds to the built frontend: their presence names the build under test. */
const PROVENANCE_MARKERS = [PublicReadEmpty.Title.wire, CollectiveRepositoriesLabel.MembersOnly.wire]

function check(ok, what) {
  if (!ok) throw new Error(`signed-out-collective-real-backend: ${what}`)
}

/** Reads the served page and every script it loads; true when all markers are in the served JavaScript. */
async function servedBuildHasMarkers() {
  const html = await (await fetch(`${app}/collectives/${collectiveID}`)).text()
  const scripts = [...new Set(html.match(/\/_next\/static\/[^"'\s]+\.js/g) ?? [])]
  const found = new Set()
  for (const src of scripts) {
    const body = await (await fetch(`${app}${src}`)).text()
    for (const marker of PROVENANCE_MARKERS) if (body.includes(marker)) found.add(marker)
  }
  return PROVENANCE_MARKERS.every((marker) => found.has(marker))
}

const browser = await chromium.launch({ executablePath: process.env.CHROME_PATH || undefined })
const result = { app, collectiveID, themes: {} }
try {
  check(await servedBuildHasMarkers(), `the build served at ${app} does not carry this change (${PROVENANCE_MARKERS.join('; ')}); rebuild from this branch`)

  // The configured closed row must exist: a member opens it. A wrong id fails here.
  const member = await browser.newContext()
  await member.addCookies([{ name: 'peasant_token', value: memberToken, url: app }])
  const memberPage = await member.newPage()
  await memberPage.goto(`${app}/transcripts/${beforeSwitchID}`)
  await memberPage.waitForLoadState('networkidle')
  check(memberPage.url().startsWith(`${app}/transcripts/${beforeSwitchID}`), `the member was not served transcript ${beforeSwitchID} (landed on ${memberPage.url()}); check BEFORE_SWITCH_ID and MEMBER_TOKEN`)
  check((await memberPage.locator('h1').count()) > 0, `transcript ${beforeSwitchID} drew no heading for the member; check BEFORE_SWITCH_ID`)
  await member.close()

  for (const theme of ['dark', 'light']) {
    // A fresh context per theme: no cookie, so no session.
    const context = await browser.newContext({ colorScheme: theme, viewport: { width: 1280, height: 720 } })
    await context.addInitScript((value) => localStorage.setItem('peasant-theme', value), theme)
    await context.route(`${marketing}/**`, (route) => route.fulfill({ status: 200, contentType: 'text/html', body: '<title>marketing</title>' }))
    const page = await context.newPage()
    await page.goto(`${app}/collectives/${collectiveID}`)
    await page.waitForSelector('tbody tr a.is-title', { timeout: 20_000 })
    check(new URL(page.url()).pathname === `/collectives/${collectiveID}`, `the page did not stay open; it went to ${page.url()}`)
    check((await page.locator('html').getAttribute('data-theme')) === theme, `the document's theme is not ${theme}`)

    const titles = (await page.locator('tbody tr a.is-title').allTextContents()).map((t) => t.trim())
    check(
      titles.length === openTitles.length && openTitles.every((t) => titles.includes(t)),
      `the rows are ${JSON.stringify(titles)}, not exactly ${JSON.stringify(openTitles)}`,
    )
    const count = (await page.getByRole('tab', { selected: true }).locator('.on-k').textContent())?.trim()
    check(count === String(openTitles.length), `the transcripts count is ${count}, not ${openTitles.length}`)
    await page.screenshot({ path: join(out, `real-backend-public-collective-${theme}.png`), fullPage: true })

    const links = await page.locator('tbody tr a.is-title').evaluateAll((all) => all.map((a) => ({ href: a.getAttribute('href'), title: a.textContent.trim() })))
    for (const { href, title } of links) {
      await page.goto(`${app}${href}`)
      check(new URL(page.url()).pathname === href.split('?')[0], `the row link ${href} did not open; it went to ${page.url()}`)
      const heading = (await page.locator('h1').first().textContent({ timeout: 20_000 }))?.trim() ?? ''
      check(heading.includes(title), `the row link ${href} opened a page headed "${heading}", not "${title}"`)
    }

    // The row approved before the switch does not open by its own link: the
    // app sends a visitor with no session to the marketing log-in, coming back
    // to that transcript.
    await page.goto(`${app}/transcripts/${beforeSwitchID}`)
    await page.waitForLoadState('networkidle')
    const refused = `${marketing}/?login&next=${encodeURIComponent(`/transcripts/${beforeSwitchID}`)}`
    check(page.url() === refused, `the transcript approved before the switch answered ${page.url()}, not ${refused}`)
    result.themes[theme] = { titles, count, refusedTo: page.url() }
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

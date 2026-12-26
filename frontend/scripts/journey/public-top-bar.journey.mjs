/* The signed-out top bar stays one row on a phone: the name on the left, the
 * theme toggle and the way in on the right. The privacy link shows only where
 * there is room for it. */
import { readFileSync } from 'node:fs'
import { parse } from 'yaml'
import { test, expect } from './lib/fixtures.mjs'
import { setScenario } from './lib/scenario.mjs'
import { AppFrameTestId, PublicTopBarLabel } from '../../src/components/shell/shellNames.ts'

// unstring-allow: data-path-literal — the one fixture file this journey reads
const { viewports } = parse(readFileSync(new URL('./testdata/public-top-bar-viewports.yaml', import.meta.url), 'utf8'), { strict: true })
const REQUIRED = ['desktop', 'narrow-phone', 'phone']
const FIELDS = { name: 'string', why: 'string', width: 'number', height: 'number', privacyVisible: 'boolean', maxHeight: 'number' }
const names = viewports.map((v) => v.name).sort()
if (REQUIRED.some((n) => !names.includes(n))) throw new Error(`public top bar fixture must name ${REQUIRED.join(', ')}; it names ${names.join(', ')}`)
for (const [i, row] of viewports.entries()) {
  const keys = Object.keys(row).sort().join()
  if (keys !== Object.keys(FIELDS).sort().join()) throw new Error(`public-top-bar-viewports.yaml viewports[${i}] must have exactly ${Object.keys(FIELDS).join(', ')}; it has ${keys}`)
  for (const [field, type] of Object.entries(FIELDS)) {
    if (typeof row[field] !== type) throw new Error(`public-top-bar-viewports.yaml viewports[${i}].${field} must be a ${type}; it is ${JSON.stringify(row[field])}`)
  }
}

test.describe('the signed-out top bar', () => {
  for (const vp of viewports) {
    test(`is one row at ${vp.name} width (${vp.width}px)`, async ({ page, request }) => {
      await setScenario(request, 'signed-out')
      try {
        await page.setViewportSize({ width: vp.width, height: vp.height })
        await page.goto('/privacy')
        const bar = page.getByTestId(AppFrameTestId.PublicTopBar.wire)
        const home = bar.getByRole('link', { name: PublicTopBarLabel.Home.wire })
        const theme = bar.getByRole('button') // the bar's one button: the theme toggle
        const logIn = bar.getByRole('link', { name: PublicTopBarLabel.SignIn.wire })
        await expect(logIn).toBeVisible()
        await expect(home).toBeVisible()
        await expect(theme).toBeVisible()
        // Select by address, not by name: a role query skips a hidden link, so it
        // could not tell a hidden link from a missing one.
        const privacy = bar.locator('a[href="/privacy"]')
        await expect(privacy).toHaveCount(1)
        await expect(privacy).toHaveText(PublicTopBarLabel.Privacy.wire)
        if (vp.privacyVisible) await expect(privacy).toBeVisible()
        else await expect(privacy).toBeHidden()

        const box = await bar.boundingBox()
        expect(box.height).toBeLessThanOrEqual(vp.maxHeight)
        // One row: every control shares the bar's row, the name on the left
        // and the controls on the right, and nothing runs past the screen.
        const [h, t, l] = await Promise.all([home.boundingBox(), theme.boundingBox(), logIn.boundingBox()])
        for (const b of [h, t, l]) {
          expect(b.y).toBeGreaterThanOrEqual(box.y)
          expect(b.y + b.height).toBeLessThanOrEqual(box.y + box.height)
          expect(b.x + b.width).toBeLessThanOrEqual(vp.width)
        }
        expect(h.x + h.width).toBeLessThan(t.x)
        expect(t.x + t.width).toBeLessThanOrEqual(l.x)
      } finally {
        await setScenario(request, 'default')
      }
    })
  }
})

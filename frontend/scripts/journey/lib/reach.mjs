/* What a person can see and touch, for journeys that run on narrow screens.
 *
 * Playwright scrolls a control into view before it presses it, sideways too, so
 * a plain click passes on an action a person can't see. These checks read the
 * control's place first.
 */
import { expect } from './fixtures.mjs'

const TOUCH_TARGET = 44

/** The API path a request asks for, or null when it isn't the API's. */
// unstring-allow: endpoint-literal — the one place a journey names the API's prefix; every route it answers goes through here
export const apiPath = (url) => url.pathname.split('/api/v1')[1] ?? null

/** Answer one API request from the test itself. */
export const answerJson = (route, json) => route.fulfill({
  headers: { 'access-control-allow-origin': route.request().headers().origin ?? '*', 'access-control-allow-credentials': 'true' },
  json,
})

/** The development server's own buttons float over the page; no build ships them. */
export async function hideDevelopmentButtons(page) {
  await page.addInitScript(() => {
    document.addEventListener('DOMContentLoaded', () => {
      const style = document.createElement('style')
      style.textContent = 'nextjs-portal, [data-dev-overlay] { display: none !important }'
      document.head.append(style)
    })
  })
}

/** Neither the page nor any of the `lists` on it scrolls sideways. */
export async function expectNoSidewaysScroll(page, lists) {
  const wide = await page.evaluate((selector) =>
    [document.documentElement, ...document.querySelectorAll(selector)]
      .filter((element) => element.scrollWidth > element.clientWidth)
      .map((element) => `${element.className || element.tagName}: ${element.scrollWidth} in ${element.clientWidth}`), lists)
  expect(wide).toEqual([])
}

/**
 * The control is whole and uncovered where a person sees it, once the page or
 * its dialog is scrolled down to it and never sideways.
 */
export async function expectInReach(locator, { touch }) {
  await scrollDownTo(locator)
  await expectInView(locator, { touch })
}

async function scrollDownTo(locator) {
  await locator.evaluate((element) => {
    for (let frame = element.parentElement; frame; frame = frame.parentElement) {
      const root = frame === document.documentElement
      if (!root && !(frame.scrollHeight > frame.clientHeight && /auto|scroll/.test(getComputedStyle(frame).overflowY))) continue
      const box = element.getBoundingClientRect()
      const view = root ? { top: 0, bottom: innerHeight } : frame.getBoundingClientRect()
      if (box.top < view.top || box.bottom > view.bottom) {
        frame.scrollBy({ top: (box.top + box.bottom - view.top - view.bottom) / 2, behavior: 'instant' })
      }
    }
  })
}

/** The control is whole and uncovered right where it is. */
export async function expectInView(locator, { touch }) {
  const seen = await locator.evaluate((element) => {
    const box = element.getBoundingClientRect()
    const inset = 3
    const points = [
      [box.left + inset, box.top + inset],
      [box.right - inset, box.top + inset],
      [box.left + inset, box.bottom - inset],
      [box.right - inset, box.bottom - inset],
      [box.left + box.width / 2, box.top + box.height / 2],
    ]
    return {
      height: box.height,
      uncovered: points.filter(([x, y]) => element.contains(document.elementFromPoint(x, y))).length,
      points: points.length,
      box: `${Math.round(box.left)},${Math.round(box.top)} to ${Math.round(box.right)},${Math.round(box.bottom)} in ${innerWidth}x${innerHeight}`,
    }
  })
  expect(seen.uncovered, `not fully in view at ${seen.box}`).toBe(seen.points)
  if (touch) expect(seen.height, `too short to touch at ${seen.box}`).toBeGreaterThanOrEqual(TOUCH_TARGET)
}

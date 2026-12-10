/* A disabled button as it renders: fairtrade's disabled state, not a fade.
 *
 * fairtrade builds a disabled button from tokens (its DESIGN.md, Buttons >
 * Disabled): the label takes --ink-4 and nothing fades it. `toBeDisabled()`
 * alone passes for a button that is disabled but faded to half strength, the
 * state that still reads as available in the dark theme. This reads the
 * computed values instead, so a fade restored by a Village rule, a Tailwind
 * utility or a wrapper fails here. */
import { expect } from '@playwright/test'

/**
 * Assert a button is disabled and renders fairtrade's disabled state: neither
 * it nor any ancestor is faded by opacity or a filter, and its label is the
 * theme's --ink-4.
 * @param {import('@playwright/test').Locator} button
 */
export async function expectFairtradeDisabledButton(button) {
  await expect(button).toBeDisabled()
  await expect(async () => {
    const state = await button.evaluate(readDisabledState)
    expect(state.fades, 'nothing fades a disabled button or its ancestors').toEqual([])
    expect(state.label, 'a disabled button\'s label is --ink-4').toBe(state.ink4)
  }).toPass({ timeout: 10_000 })
}

/** Runs in the page. Resolves --ink-4 where the button sits, so the theme the
 *  page renders is the one read. */
function readDisabledState(button) {
  if (getComputedStyle(button).getPropertyValue('--ink-4').trim() === '') {
    throw new Error('--ink-4 does not resolve at this button, so fairtrade\'s tokens are not loaded')
  }
  const probe = document.createElement('span')
  probe.style.color = 'var(--ink-4)'
  button.parentElement.append(probe)
  const ink4 = getComputedStyle(probe).color
  probe.remove()

  const fades = []
  for (let node = button; node instanceof Element; node = node.parentElement) {
    const style = getComputedStyle(node)
    if (style.opacity !== '1' || style.filter !== 'none') {
      fades.push(`${node.tagName.toLowerCase()}.${[...node.classList].join('.')}: opacity ${style.opacity}, filter ${style.filter}`)
    }
  }
  return { fades, label: getComputedStyle(button).color, ink4 }
}

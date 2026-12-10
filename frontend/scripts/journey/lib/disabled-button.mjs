/* A disabled button as it renders: fairtrade's disabled state, not a fade.
 *
 * fairtrade builds a disabled button from tokens (its DESIGN.md, Buttons >
 * Disabled): the label takes --ink-4 and nothing fades it. `toBeDisabled()`
 * alone passes for a button that is disabled but faded to half strength, the
 * state that still reads as available in the dark theme. This reads the
 * computed values instead, so a fade restored by a Village rule, a Tailwind
 * utility, a wrapper or the button's own icon fails here. */
import { expect } from '@playwright/test'

/**
 * Assert a button is disabled and renders fairtrade's disabled state: nothing
 * from the page root down to the button's innermost element is faded by
 * opacity or a filter, and its label, and every icon in it, is the theme's
 * --ink-4.
 * @param {import('@playwright/test').Locator} button
 */
export async function expectFairtradeDisabledButton(button) {
  await expect(button).toBeDisabled()
  await expect(async () => {
    const state = await button.evaluate(readDisabledState)
    expect(state.fades, 'nothing fades a disabled button, its ancestors or its contents').toEqual([])
    expect(state.label, 'a disabled button\'s label is --ink-4').toBe(state.ink4)
    expect(state.icons, 'a disabled button\'s icons are --ink-4').toEqual(state.icons.map(() => state.ink4))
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

  const ancestors = []
  for (let node = button.parentElement; node instanceof Element; node = node.parentElement) ancestors.push(node)
  const fades = []
  for (const node of [...ancestors, button, ...button.querySelectorAll('*')]) {
    const style = getComputedStyle(node)
    if (style.opacity !== '1' || style.filter !== 'none') {
      fades.push(`${node.tagName.toLowerCase()}.${[...node.classList].join('.')}: opacity ${style.opacity}, filter ${style.filter}`)
    }
  }
  const icons = [...button.querySelectorAll('svg')].map((icon) => getComputedStyle(icon).color)
  return { fades, label: getComputedStyle(button).color, icons, ink4 }
}

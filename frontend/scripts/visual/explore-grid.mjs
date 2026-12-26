/* The transcript list lives in discover and opens as rows. The captures compare
   it with the design system's card grid, so they switch to cards first. */

/** Where the transcript list is. */
export const EXPLORE_PATH = '/discover?view=transcripts'

/** Switch the open list to cards. False when the list never appeared. */
export async function showExploreCards(page, timeout = 12000) {
  const toggle = await page.waitForSelector('.cex-root button[aria-label="grid view"]', { timeout }).catch(() => null)
  if (!toggle) return false
  await toggle.click()
  return true
}

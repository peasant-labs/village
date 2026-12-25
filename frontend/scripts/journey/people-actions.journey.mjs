/* Journey: acting on people, at every width.
 *
 * An owner finds a github user and invites them, revokes an invitation and
 * removes a member; a person accepts and declines their own invitations. Each
 * action is on screen without scrolling sideways, is big enough to touch on a
 * phone, and is really pressed: the journey checks the request it sends.
 *
 * Playwright scrolls a control into view before it presses it, sideways too, so
 * a plain click passes on an action a person can't see. `expectInReach` checks
 * the place first.
 */
import { readFileSync } from 'node:fs'
import { parse } from 'yaml'
import { test, expect } from './lib/fixtures.mjs'
import { setScenario } from './lib/scenario.mjs'
import { scanAxe, seriousViolations, expectTheme } from './lib/assertions.mjs'
import { FROZEN_EPOCH_MS } from './lib/determinism-constants.mjs'
import { JOURNEY_COLLECTIVES } from './lib/collective-fixtures.mjs'
import {
  acceptInvitationLabel, declineInvitationLabel, InvitationTestId, memberRoleLabel, PeopleActionLabel, removeMemberLabel, revokeInvitationLabel,
} from '../../src/lib/peopleActionLabel.ts'
import { testdataPath } from '../../src/test/testdataPath.ts'
import { profileOwner } from '../../src/test/publicOwnerFixture.ts'
import { HttpMethod } from '../visual/httpMethod.mjs'

const people = parse(readFileSync(testdataPath('people-actions.yaml'), 'utf8'))
const REQUIRED_VIEWPORTS = ['desktop', 'phone-390', 'phone-360', 'phone-320']
if (JSON.stringify(people.viewports.map((row) => row.name)) !== JSON.stringify(REQUIRED_VIEWPORTS)) {
  throw new Error('people-actions viewports differ from the required names')
}

const OWNER = JOURNEY_COLLECTIVES.owner
const MEMBERS = `/collectives/${OWNER.id}/settings?section=members`
const TOUCH_TARGET = 44
const DAY_MS = 24 * 60 * 60 * 1000
const AVATAR = "data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='24' height='24'%3E%3Crect width='24' height='24' fill='%23888'/%3E%3C/svg%3E"

const owner = (id, handle, name = null) => profileOwner({ id, github_username: handle, display_name: name })
const expires = (days) => new Date(FROZEN_EPOCH_MS + days * DAY_MS).toISOString()
const created = new Date(FROZEN_EPOCH_MS - DAY_MS).toISOString()

/** The API path a request asks for, or null when it isn't the API's. */
// unstring-allow: endpoint-literal — the one place this journey names the API's prefix; every route it answers goes through here
const apiPath = (url) => url.pathname.split('/api/v1')[1] ?? null

/** Answer the people reads from the fixture and record every write the page sends. */
async function servePeople(page) {
  const writes = []
  let { members, sent, received } = people
  const collective = `/collectives/${OWNER.id}`

  await page.route('https://api.github.com/search/users*', (route) =>
    route.fulfill({ headers: { 'access-control-allow-origin': '*' }, json: { items: people.search.results.map((login) => ({ login, avatar_url: AVATAR })) } }))

  await page.route((url) => apiPath(url) !== null, async (route) => {
    const request = route.request()
    const path = apiPath(new URL(request.url()))
    const reading = request.method() === HttpMethod.Get
    const answer = (json) => route.fulfill({
      headers: { 'access-control-allow-origin': request.headers().origin ?? '*', 'access-control-allow-credentials': 'true' },
      json,
    })
    const write = (json) => {
      writes.push(`${request.method()} ${path}`)
      return answer(json)
    }
    if (reading && path === collective) {
      const response = await route.fetch()
      const detail = await response.json()
      const [viewer] = detail.members
      return route.fulfill({
        response,
        json: { ...detail, members: [viewer, ...members.map((row) => ({ ...viewer, role: row.role, member: owner(row.id, row.handle, row.name) }))] },
      })
    }
    if (reading && path === `${collective}/invitations`) {
      return answer({ invitations: sent.map((row) => ({ id: row.id, invited_username: row.handle, invited_by: owner(people.members[0].id, people.members[0].handle), created_at: created, expires_at: expires(row.days) })) })
    }
    if (reading && path === '/users/me/invitations') {
      return answer({
        invitations: received.map((row) => ({
          id: row.id,
          collective: { id: row.id, name: row.collective, description: null, acceptance_mode: row.mode },
          invited_by: owner(`user-${row.by}`, row.by),
          created_at: created,
          expires_at: expires(row.days),
        })),
      })
    }
    const member = members.find((row) => path === `${collective}/members/${row.id}`)
    if (member) {
      members = members.filter((row) => row !== member)
      return write({ status: 'removed' })
    }
    const invitation = sent.find((row) => path === `${collective}/invitations/${row.id}`)
    if (invitation) {
      sent = sent.filter((row) => row !== invitation)
      return write({ status: 'revoked' })
    }
    const answered = received.find((row) => path.startsWith(`/users/me/invitations/${row.id}/`))
    if (answered) {
      received = received.filter((row) => row !== answered)
      return write(path.endsWith('/accept') ? { status: 'joined', role: 'contributor' } : { status: 'declined' })
    }
    return route.fallback()
  })
  return writes
}

/** The page, and the lists of people and invitations on it, are no wider than the screen. */
async function expectNoSidewaysScroll(page) {
  const wide = await page.evaluate(() =>
    [document.documentElement, ...document.querySelectorAll('.on-invitations .on-tbl, .on-invited, .on-mem-list, .dlg-body')]
      .filter((element) => element.scrollWidth > element.clientWidth)
      .map((element) => `${element.className || element.tagName}: ${element.scrollWidth} in ${element.clientWidth}`))
  expect(wide).toEqual([])
}

/**
 * The control is whole and uncovered where a person sees it, once the page or
 * its dialog is scrolled down to it and never sideways.
 */
async function expectInReach(locator, { touch }) {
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
async function expectInView(locator, { touch }) {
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

async function still(page, testInfo, name) {
  const path = testInfo.outputPath(`${name}.png`)
  await page.screenshot({ path })
  await testInfo.attach(`${name}.png`, { path, contentType: 'image/png' })
}

async function axe(page) {
  const blocking = seriousViolations(await scanAxe(page))
  expect(blocking, JSON.stringify(blocking, null, 2)).toEqual([])
}

for (const viewport of people.viewports) {
  test.describe(`people actions, ${viewport.name}`, () => {
    test.use({ viewport: { width: viewport.width, height: viewport.height }, hasTouch: viewport.touch })
    const press = (locator) => (viewport.touch ? locator.tap() : locator.click())

    test.beforeEach(async ({ request, page }) => {
      await setScenario(request, 'default')
      // The development server's own buttons float over the page; no build ships them.
      await page.addInitScript(() => {
        document.addEventListener('DOMContentLoaded', () => {
          const style = document.createElement('style')
          style.textContent = 'nextjs-portal, [data-dev-overlay] { display: none !important }'
          document.head.append(style)
        })
      })
    })

    test('finds a github user, and invites only somebody who was chosen', async ({ page, theme }, testInfo) => {
      await servePeople(page)
      await page.goto(MEMBERS)
      await expectTheme(page, theme)
      await press(page.getByRole('button', { name: PeopleActionLabel.FindUser.wire }))
      const dialog = page.getByRole('dialog', { name: PeopleActionLabel.InviteDialog.wire })
      const field = dialog.getByRole('combobox', { name: PeopleActionLabel.UserField.wire })
      const invite = dialog.getByRole('button', { name: PeopleActionLabel.Invite.wire, exact: true })
      await expect(invite).toBeDisabled()

      await field.fill(people.search.query)
      const results = dialog.getByRole('menuitem')
      await expect(results).toHaveText(people.search.results)
      // Typing a name is not choosing a person.
      await expect(invite).toBeDisabled()
      await expectNoSidewaysScroll(page)
      const above = viewport.height - viewport.keyboard
      let inView = 0
      for (const result of await results.all()) {
        const box = await result.boundingBox()
        if (box.y + box.height > above) break
        await expectInView(result, viewport)
        inView += 1
      }
      expect(inView, 'results in view above the keyboard').toBeGreaterThanOrEqual(viewport.results_above_keyboard)
      for (const result of await results.all()) await expectInReach(result, viewport)
      await still(page, testInfo, 'invite-results')
      await axe(page)

      // escape closes the results, not the dialog, and keeps the typed text
      await field.press('ArrowDown')
      await expect(results.first()).toBeFocused()
      await page.keyboard.press('Escape')
      await expect(results).toHaveCount(0)
      await expect(field).toBeFocused()
      await expect(field).toHaveValue(people.search.query)

      // by keyboard
      await field.fill(`${people.search.query}-`)
      await expect(results).toHaveCount(people.search.results.length)
      await field.press('ArrowDown')
      await page.keyboard.press('Enter')
      await expect(field).toHaveValue(people.search.results[0])
      await expect(invite).toBeEnabled()
      await expect(invite).toBeFocused()

      // editing the name takes the choice back
      await field.fill(people.search.query)
      await expect(invite).toBeDisabled()

      // by mouse or touch
      await press(results.filter({ hasText: new RegExp(`^${people.search.choose}$`) }))
      await expect(field).toHaveValue(people.search.choose)
      await expect(results).toHaveCount(0)
      await expectInReach(invite, viewport)
      await still(page, testInfo, 'invite-chosen')
      const invited = page.waitForRequest((request) => request.method() === HttpMethod.Post && request.url().endsWith('/invitations'))
      await press(invite)
      expect((await invited).postDataJSON()).toEqual({ username: people.search.choose })
      await expect(dialog).toHaveCount(0)
    })

    test('accepts and declines an invitation', async ({ page, theme }, testInfo) => {
      const writes = await servePeople(page)
      await page.goto('/collectives')
      await expectTheme(page, theme)
      const block = page.getByTestId(InvitationTestId.Received.wire)
      const named = (id) => people.received.find((row) => row.id === id)
      await expect(block).toContainText(named(people.accept).collective)
      await expectNoSidewaysScroll(page)
      for (const button of await block.getByRole('button').all()) await expectInReach(button, viewport)
      await still(page, testInfo, 'invitations')
      await axe(page)

      await press(block.getByRole('button', { name: acceptInvitationLabel(named(people.accept).collective) }))
      const join = page.getByRole('dialog')
      await expect(join).toContainText(named(people.accept).collective)
      expect(writes).toEqual([])
      const confirm = join.getByRole('button', { name: PeopleActionLabel.Join.wire, exact: true })
      await expectInReach(confirm, viewport)
      await press(confirm)
      await expect(page.getByTestId(InvitationTestId.Notice.wire)).toContainText('joined')

      await press(block.getByRole('button', { name: declineInvitationLabel(named(people.decline).collective) }))
      await expect(page.getByTestId(InvitationTestId.Notice.wire)).toContainText('declined')
      expect(writes).toEqual([`POST /users/me/invitations/${people.accept}/accept`, `POST /users/me/invitations/${people.decline}/decline`])
    })

    test('shows when a sent invitation expires, and revokes it', async ({ page, theme }, testInfo) => {
      const writes = await servePeople(page)
      await page.goto(MEMBERS)
      await expectTheme(page, theme)
      const list = page.getByTestId(InvitationTestId.Sent.wire)
      const row = list.locator(`[data-invitation-id="${people.revoke}"]`)
      await expect(row).toContainText(`@${people.sent.find((entry) => entry.id === people.revoke).handle}`)
      await expectNoSidewaysScroll(page)
      await expect(row.locator('time')).toHaveText('expires in 30 days')
      await expectInReach(row.getByRole('cell').filter({ has: page.locator('time') }), { touch: false })
      const revoke = row.getByRole('button', { name: revokeInvitationLabel(`@${people.sent.find((entry) => entry.id === people.revoke).handle}`) })
      await expectInReach(revoke, viewport)
      await still(page, testInfo, 'sent-invitations')
      await press(revoke)
      await expect(row).toHaveCount(0)
      expect(writes).toEqual([`DELETE /collectives/${OWNER.id}/invitations/${people.revoke}`])
    })

    test('names each member in full beside a remove that says so', async ({ page, theme }, testInfo) => {
      const writes = await servePeople(page)
      await page.goto(MEMBERS)
      await expectTheme(page, theme)
      const roster = page.getByRole('list', { name: PeopleActionLabel.Members.wire })
      await expectNoSidewaysScroll(page)
      for (const member of people.members) {
        const row = roster.getByRole('listitem').filter({ has: page.getByText(`@${member.handle}`, { exact: true }) })
        const handle = row.getByText(`@${member.handle}`, { exact: true })
        const cut = await handle.evaluate((element) => element.scrollWidth - element.clientWidth)
        expect(cut, `@${member.handle} is cut`).toBeLessThanOrEqual(0)
        const remove = row.getByRole('button', { name: removeMemberLabel(`@${member.handle}`), exact: true })
        await expectInReach(remove, viewport)
        const word = await remove.getByText(PeopleActionLabel.Remove.wire, { exact: true }).boundingBox()
        expect(word.width, 'remove shows its word').toBeGreaterThan(20)
        const role = row.getByRole('combobox', { name: memberRoleLabel(`@${member.handle}`) })
        await expectInReach(role, viewport)
        const short = await role.evaluate((element) => {
          const whole = element.cloneNode(true)
          whole.style.cssText = 'position: absolute; width: max-content'
          element.parentElement.append(whole)
          const missing = whole.offsetWidth - element.offsetWidth
          whole.remove()
          return missing
        })
        expect(short, `pixels missing for the role of @${member.handle}`).toBeLessThanOrEqual(0)
      }
      await still(page, testInfo, 'members')
      await axe(page)

      const target = people.members.find((member) => member.id === people.remove)
      await press(roster.getByRole('button', { name: removeMemberLabel(`@${target.handle}`), exact: true }))
      const confirm = page.getByRole('dialog', { name: `${removeMemberLabel(`@${target.handle}`)}?` })
      const named = confirm.getByText(`@${target.handle}`, { exact: true })
      expect(await named.evaluate((element) => element.scrollWidth - element.clientWidth)).toBeLessThanOrEqual(0)
      await expectNoSidewaysScroll(page)
      await still(page, testInfo, 'remove-confirm')
      const act = confirm.getByRole('button', { name: PeopleActionLabel.Remove.wire, exact: true })
      await expectInReach(act, viewport)
      await press(act)
      await expect(roster.getByRole('button', { name: removeMemberLabel(`@${target.handle}`), exact: true })).toHaveCount(0)
      expect(writes).toEqual([`DELETE /collectives/${OWNER.id}/members/${people.remove}`])
    })
  })
}

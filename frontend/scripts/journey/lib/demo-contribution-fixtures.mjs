/* Opt-in, disposable contribution data for a hands-on local preview.
 * Normal journey scenarios never claim these routes through this handler.
 *
 * It serves every read and write the mounted app makes of a collective's
 * contributions: the flat and grouped contributable lists, the contribute
 * page's project list, paged project view and select-all snapshot, the
 * whole-project and exact-selection offers, and the owner's review queue and
 * decisions. Every answer is parsed with the contract's own schema.
 */
import {
  VillageContributableView, VillageContributionErrorCode, VillageShareStatus, VillageTranscriptVisibility,
  zVillageBatchReviewRequest, zVillageBatchReviewResponse,
  zVillageBatchShareRequest, zVillageBatchShareResponse, zVillageBatchShareSelectionRequest,
  zVillageContributableResponse, zVillageContributableTranscript,
  zVillageContributionErrorResponse, zVillageContributionPageResponse,
  zVillageContributionProjectPage, zVillageContributionSnapshotResponse,
  zVillageGroupedContributableResponse, zVillagePendingShare,
  zVillageSessionListPayload, zVillageTranscriptMetadataResponse,
} from '@peasant-labs/schema'
import { makeTranscriptFixture } from '../../../src/test/transcriptRowFixture.ts'
import { profileOwner } from '../../../src/test/publicOwnerFixture.ts'
import { HOME_ROWS } from './home-fixtures.mjs'
import { fixtureUUID, JOURNEY_COLLECTIVES, JOURNEY_PENDING, RETAINED_CONTRIBUTIONS } from './collective-fixtures.mjs'
import { FROZEN_EPOCH_MS } from './determinism-constants.mjs'
import { HttpMethod } from '../../visual/httpMethod.mjs'

// The view value the pending read takes for its grouped envelope; the contract
// names no enum for it (only the contributable read's view is closed).
const GROUPED_VIEW = 'grouped'
const enabled = () => process.env.MOCK_DEMO_ATTACHMENTS === '1'
const at = (minutes) => new Date(FROZEN_EPOCH_MS - minutes * 60_000).toISOString()
const viewer = profileOwner({ id: fixtureUUID('user-demo'), github_username: 'alice-dev' })
const ownerID = JOURNEY_COLLECTIVES.owner.id
const memberID = JOURNEY_COLLECTIVES.member.id
const PROVIDER = 'claude-code'
const live = (status) => status === VillageShareStatus.Approved || status === VillageShareStatus.Pending
const ownRows = [
  ...HOME_ROWS.map((row) => ({
    id: fixtureUUID(row.id), alias: row.id, localID: fixtureUUID(`local-${row.id}`),
    title: row.title, project: row.project, branch: row.branch,
    visibility: row.sharedWith.length ? VillageTranscriptVisibility.Shared : VillageTranscriptVisibility.Private, minutes: row.minutesAgo,
    sharedWith: row.sharedWith,
  })),
  ...RETAINED_CONTRIBUTIONS.map((row) => ({
    id: row.id, alias: row.id, localID: fixtureUUID(row.localID), parentSessionID: row.parentSessionID ? fixtureUUID(row.parentSessionID) : null,
    title: row.title, project: ['ingest-api', 'a'.repeat(64)], branch: 'main',
    visibility: VillageTranscriptVisibility.Private, minutes: 30, sharedWith: [JOURNEY_COLLECTIVES.owner.name],
  })),
]
const pendingSamples = JOURNEY_PENDING.map((row) => zVillagePendingShare.parse({
  transcript_id: row.transcript_id, title: row.title, model_provider: row.provider,
  owner: profileOwner({ id: fixtureUUID(row.owner), github_username: row.login }),
  local_id: row.transcript_id, parent_session_id: null,
  parent_transcript_id: null, project_hash: 'b'.repeat(64), project_name: row.project,
  branch: row.branch, shared_at: at(row.minutes),
}))
let shared
let pending
export function resetDemoContributions() {
  shared = new Map([ownerID, memberID].map((id) => [id, new Map(ownRows
    .filter((row) => row.sharedWith.includes(id === ownerID ? JOURNEY_COLLECTIVES.owner.name : JOURNEY_COLLECTIVES.member.name))
    .map((row) => [row.id, RETAINED_CONTRIBUTIONS.find((item) => item.id === row.id)?.status ?? VillageShareStatus.Approved]))]))
  pending = new Map(pendingSamples.map((row) => [row.transcript_id, row]))
}
resetDemoContributions()

function contribution(row, groupID) {
  return zVillageContributableTranscript.parse({
    id: row.id, local_id: row.localID, title: row.title, visibility: row.visibility,
    project_hash: row.project[1], project_display_name: row.project[0], project_name_source: 'consented',
    git_branch: row.branch, parent_session_id: row.parentSessionID ?? null,
    session_origin: 'user', model_provider: PROVIDER, published_at: at(row.minutes),
    already_shared: live(shared.get(groupID)?.get(row.id)),
  })
}
function session(row) {
  return makeTranscriptFixture({
    id: row.id, local_id: row.localID, title: row.title, visibility: row.visibility,
    project_hash: row.project[1], project_name: row.project[0], project_display_name: row.project[0],
    git_branch: row.branch, parent_session_id: row.parentSessionID ?? null, published_at: at(row.minutes),
  })
}
function grouped(url, items) {
  const page = Number(url.searchParams.get('page') || 1)
  const limit = Number(url.searchParams.get('limit') || 20)
  return zVillageSessionListPayload.parse({
    items: items.slice((page - 1) * limit, page * limit), page, limit,
    totalItems: items.length, ordinarySessionTotal: items.length, helperThreadTotal: 0,
  })
}
const preview = (id) => {
  const own = ownRows.find((row) => row.id === id || row.alias === id)
  if (own) return { transcript: session(own), owner: viewer }
  const queued = pendingSamples.find((row) => row.transcript_id === id)
  if (!queued) return null
  return {
    transcript: makeTranscriptFixture({ id, title: queued.title, local_id: queued.local_id,
      project_hash: queued.project_hash, project_name: queued.project_name,
      project_display_name: queued.project_name, git_branch: queued.branch, model_provider: queued.model_provider }),
    owner: queued.owner,
  }
}
/** Whether a contributable row matches the contribute page's search (q, on the title, case-insensitive). */
function matchesSearch(row, url) {
  const q = (url.searchParams.get('q') || '').toLowerCase()
  return !q || (row.title ?? '').toLowerCase().includes(q)
}
/** Whether a contributable row matches the contribute page's provider filter, when one is set. */
function matchesProvider(row, url) {
  const provider = url.searchParams.get('provider')
  return !provider || row.model_provider === provider
}
const matches = (row, url) => matchesSearch(row, url) && matchesProvider(row, url)
/** The project list: one summary per project with a matching row, and the
 *  provider facet counted over the searched rows before the provider filter,
 *  so choosing one provider still lists the others to switch to. */
function projectPage(rows, url) {
  const searched = rows.filter((row) => matchesSearch(row, url))
  const matching = searched.filter((row) => matchesProvider(row, url))
  const byProject = new Map()
  for (const row of matching) {
    const entry = byProject.get(row.project_hash) ?? {
      project_hash: row.project_hash, project_display_name: row.project_display_name,
      project_name_source: row.project_name_source, matching_count: 0, selectable_count: 0,
    }
    entry.matching_count += 1
    if (!row.already_shared) entry.selectable_count += 1
    byProject.set(row.project_hash, entry)
  }
  const providers = new Map()
  for (const row of searched) providers.set(row.model_provider, (providers.get(row.model_provider) ?? 0) + 1)
  const projects = [...byProject.values()]
  return zVillageContributionProjectPage.parse({
    has_more: false, matching_total: matching.length,
    selectable_total: projects.reduce((sum, entry) => sum + entry.selectable_count, 0),
    providers: [...providers].map(([provider, count]) => ({ provider, count })), projects,
  })
}
/** One project's families: each session whose parent is in the same project
 *  hangs under that parent as a helper; every other session is a root. */
function familyPage(groupID, rows, url) {
  const inProject = rows.filter((row) => row.project_hash === url.searchParams.get('project_hash'))
  const localIDs = new Set(inProject.map((row) => row.local_id))
  const roots = inProject.filter((row) => !row.parent_session_id || !localIDs.has(row.parent_session_id))
  const items = roots.map((root) => {
    const helpers = inProject.filter((row) => row.parent_session_id === root.local_id)
    return {
      root: { transcript: root, matched: matches(root, url) },
      helpers: helpers.map((row) => ({ transcript: row, matched: matches(row, url) })),
    }
  }).filter((item) => item.root.matched || item.helpers.some((helper) => helper.matched))
  return zVillageContributionPageResponse.parse({ group_id: groupID, has_more: false, items })
}
/** The select-all snapshot: every selectable (not live) matching session of one project. */
function snapshot(groupID, rows, url) {
  const projectHash = url.searchParams.get('project_hash')
  const records = rows
    .filter((row) => row.project_hash === projectHash && !row.already_shared && matches(row, url))
    .map((row) => ({
      id: row.id, title: row.title, project_hash: row.project_hash, visibility: row.visibility,
      ...(shared.get(groupID).has(row.id) ? { latest_status: shared.get(groupID).get(row.id) } : {}),
    }))
  return zVillageContributionSnapshotResponse.parse({ group_id: groupID, project_hash: projectHash, count: records.length, records })
}
/** Offer own rows to a collective: a live row is reported as already shared,
 *  every other row is submitted (pending for the owner's moderated
 *  collective, approved for the member's open one). */
function offer(groupID, rows, projectHash) {
  const already_shared = rows.filter((row) => live(shared.get(groupID).get(row.id))).map((row) => row.id)
  const status = groupID === ownerID ? VillageShareStatus.Pending : VillageShareStatus.Approved
  const added = rows.filter((row) => !already_shared.includes(row.id))
  for (const row of added) {
    shared.get(groupID).set(row.id, status)
    if (status === VillageShareStatus.Pending) pending.set(row.id, zVillagePendingShare.parse({
      transcript_id: row.id, title: row.title, model_provider: PROVIDER, owner: viewer,
      local_id: row.localID, parent_session_id: row.parentSessionID ?? null, parent_transcript_id: null,
      project_hash: row.project[1], project_name: row.project[0], branch: row.branch, shared_at: at(0),
    }))
  }
  return zVillageBatchShareResponse.parse({ project_hash: projectHash, shared: added.map((row) => ({ transcript_id: row.id, status })), already_shared })
}
/** Existing synthetic transcript content, served by the composed mock's proxy. */
export function demoContributionContentPath(path) {
  const match = path.match(/^\/transcripts\/([^/]+)\/content$/)
  return enabled() && match && preview(match[1]) ? `/api/v1/transcripts/${process.env.MOCK_TRANSCRIPT_ID || 'demo'}/content` : null
}
const answer = (res, status, body) => {
  res.writeHead(status, { 'content-type': 'application/json', 'access-control-allow-origin': '*' })
  res.end(JSON.stringify(body))
}
const readJSON = async (req) => {
  let body = ''
  for await (const chunk of req) body += chunk
  return JSON.parse(body || '{}')
}

/** Same flat/grouped reads and explicit batch mutations as the mounted app. */
export async function handleDemoContributionRequest(req, res) {
  if (!enabled()) return false
  const url = new URL(req.url, 'http://fixture')
  const path = url.pathname.replace(/^\/api\/v1/, '')
  const metadata = path.match(/^\/transcripts\/([^/]+)(\/(?:annotations|pull-requests|collectives))?$/)
  if (metadata && req.method === HttpMethod.Get) {
    const row = preview(metadata[1])
    if (!row) return false
    const suffix = metadata[2]
    if (suffix === '/annotations') answer(res, 200, [])
    else if (suffix === '/pull-requests') answer(res, 200, { pull_requests: [], unverified_pull_requests: [] })
    else if (suffix === '/collectives') answer(res, 200, { collectives: [] })
    else answer(res, 200, zVillageTranscriptMetadataResponse.parse({ ...row, tags: [], shares: [], enriched_shares: [], attestations: [], owner_orgs: [] }))
    return true
  }
  const match = path.match(/^\/collectives\/([^/]+)\/(contributable|contributable\/projects|pending|shares|shares\/selection)$/)
  if (!match) return false
  const [, groupID, action] = match
  if (![ownerID, memberID].includes(groupID)) {
    answer(res, 403, { error: 'membership required for this preview collective' }); return true
  }
  if (action === 'contributable/projects' && req.method === HttpMethod.Get) {
    answer(res, 200, projectPage(ownRows.map((row) => contribution(row, groupID)), url))
    return true
  }
  if (action === 'contributable' && req.method === HttpMethod.Get) {
    const rows = ownRows.map((row) => contribution(row, groupID))
    const view = url.searchParams.get('view')
    if (view === VillageContributableView.Paged) answer(res, 200, familyPage(groupID, rows, url))
    else if (view === VillageContributableView.Snapshot) answer(res, 200, snapshot(groupID, rows, url))
    else if (view === VillageContributableView.Grouped) {
      const items = rows.map((row, index) => ({ kind: 'transcript', transcript: { owner: viewer, session: session(ownRows[index]), contributable: row } }))
      answer(res, 200, zVillageGroupedContributableResponse.parse({ group_id: groupID, transcriptList: grouped(url, items) }))
    } else answer(res, 200, zVillageContributableResponse.parse({ group_id: groupID, transcripts: rows }))
    return true
  }
  if (action === 'pending' && req.method === HttpMethod.Get) {
    if (groupID !== ownerID) { answer(res, 403, { error: 'owner access required' }); return true }
    const rows = [...pending.values()]
    const items = rows.map((row) => ({ kind: 'transcript', transcript: { owner: row.owner, session: preview(row.transcript_id)?.transcript ?? session(ownRows.find((item) => item.id === row.transcript_id)), pending: row } }))
    answer(res, 200, url.searchParams.get('view') === GROUPED_VIEW ? grouped(url, items) : rows)
    return true
  }
  const write = action === 'shares/selection' ? [HttpMethod.Post] : action === 'shares' ? [HttpMethod.Post, HttpMethod.Patch] : []
  if (!write.includes(req.method)) return false
  try {
    if (action === 'shares/selection') {
      const body = zVillageBatchShareSelectionRequest.parse(await readJSON(req))
      const rows = body.transcript_ids.map((id) => ownRows.find((row) => row.id === id && row.project[1] === body.project_hash))
      if (rows.some((row) => !row)) { answer(res, 400, { error: 'select your own transcripts from one project' }); return true }
      const unapproved = rows.filter((row) => row.visibility === VillageTranscriptVisibility.Private && !live(shared.get(groupID).get(row.id)) && !body.private_approvals.includes(row.id))
      if (unapproved.length) {
        const code = VillageContributionErrorCode.PrivateUnapproved
        answer(res, 409, zVillageContributionErrorResponse.parse({
          error: 'approve each private session before contributing it', code,
          details: unapproved.map((row) => ({ code, transcript_id: row.id })),
        }))
        return true
      }
      answer(res, 200, offer(groupID, rows, body.project_hash))
    } else if (req.method === HttpMethod.Post) {
      const body = zVillageBatchShareRequest.parse(await readJSON(req))
      const rows = body.transcript_ids.map((id) => ownRows.find((row) => row.id === id && row.project[1] === body.project_hash))
      if (rows.some((row) => !row)) { answer(res, 400, { error: 'select your own transcripts from one project' }); return true }
      if (rows.some((row) => row.visibility === VillageTranscriptVisibility.Private) && !body.visibility_confirmed) { answer(res, 409, { error: 'confirm visibility before contributing private transcripts' }); return true }
      answer(res, 200, offer(groupID, rows, body.project_hash))
    } else {
      if (groupID !== ownerID) { answer(res, 403, { error: 'owner access required' }); return true }
      const body = zVillageBatchReviewRequest.parse(await readJSON(req))
      const decided = body.transcript_ids.filter((id) => pending.has(id))
      const already_decided = body.transcript_ids.filter((id) => !pending.has(id))
      for (const id of decided) { pending.delete(id); if (shared.get(groupID).has(id)) shared.get(groupID).set(id, body.status) }
      answer(res, 200, zVillageBatchReviewResponse.parse({ decided, already_decided }))
    }
  } catch { answer(res, 400, { error: 'invalid preview contribution request' }) }
  return true
}

/* REST mock for the collective grouped-helper capture.

   The real routes under capture are:
     GET /api/v1/collectives/{id}                  (the collective browse list)
     GET /api/v1/collectives/{id}?view=grouped     (the same metadata, grouped page)
     GET /api/v1/collectives/{id}/pending          (the review queue)
     GET /api/v1/collectives/{id}/pending?view=grouped
     GET /api/v1/collectives/{id}/my-shares
     GET /api/v1/transcript-groups/{groupId}/members?scope=...
     GET /api/v1/auth/me

   The viewer is the collective's OWNER, so the review page's owner-only queue
   renders, and the same group is offered on the browse, review and
   contributions surfaces.

   Every row carries a canonical UUID identity because the opt-in grouped
   payload validates the whole row; the flat lists the page already serves are
   mapped through the SAME identity so the group attaches to the row it was
   grouped with.

   Usage:
     MOCK_REST_PORT=8847 node scripts/visual/mock-rest-grouped-collective.mjs
*/
import { createServer } from 'node:http'
import { HttpMethod } from './httpMethod.mjs'

const PORT = Number(process.env.MOCK_REST_PORT || 8847)
const GROUP_ID = '50000000-0000-4000-8000-000000000001'
const OWNER_ID = '30000000-0000-4000-8000-000000000099'
const VISITOR_ID = '30000000-0000-4000-8000-000000000010'
const HASH = 'a'.repeat(64)
/* Capture states for the grouped collective exits:
     MOCK_COLLECTIVE_EMPTY_FLAT=1  every flat list is empty, while the grouped
                                   pages still carry the saved helper groups.
     MOCK_COLLECTIVE_MY_SHARES=1   the viewer's own contributions carry a saved
                                   helper group, so the collective page's
                                   "your contributions" panel mounts its grouped
                                   disclosure under the contribution row. */
const EMPTY_FLAT = process.env.MOCK_COLLECTIVE_EMPTY_FLAT === '1'
const MY_SHARES = process.env.MOCK_COLLECTIVE_MY_SHARES === '1'
const LIST_PAGE_SIZE = 100
// The view value the collective, pending and my-shares reads take for their
// grouped envelope. The contract names no enum for it (only the contributable
// read's view is closed), so the mock names it once here.
const GROUPED_VIEW = 'grouped'

const user = {
  id: OWNER_ID,
  github_id: 123456,
  github_username: 'alice-dev',
  display_name: 'Alice Developer',
  avatar_url: null,
  created_at: '2026-06-01T12:00:00Z',
  updated_at: '2026-06-01T12:00:00Z',
  is_discoverable: true,
  username_chosen: true,
  provider_username: 'alice-dev',
}

/* Each person as the server names them to this viewer: their public profile.
   The viewer owns the collective, so the server shows them every contributor. */
const OWNER_PROFILE = { kind: 'profile', id: OWNER_ID, username: 'alice-dev', display_name: 'Alice Developer', avatar_url: null }
const VISITOR_PROFILE = { kind: 'profile', id: VISITOR_ID, username: 'bob-ai', display_name: null, avatar_url: null }

/* Each route variant mints its OWN opaque member scope for the same group, so
   the member page can answer with the route's own row arm: the collective
   browse list (variant `collective`) gets plain session rows, as its grouped
   page does, and the review route (variant `pending`) gets pending rows. */
const ownerGroup = (variant) => ({
  groupId: 'hg_capture_owner',
  purpose: 'helper_review',
  helperThreadCount: 2,
  memberScope: `scope-capture-owner-${variant}`,
})
const contextGroup = (variant) => ({
  groupId: 'hg_capture_context',
  purpose: 'helper_review',
  helperThreadCount: 1,
  memberScope: `scope-capture-context-${variant}`,
})
/* The caller's own contribution carries a DISTINCT group id, so a page that
   draws it beside the collective's browse list never has two groups claiming
   one identity. */
const myShareGroup = () => ({
  groupId: 'hg_capture_my_share',
  purpose: 'helper_review',
  helperThreadCount: 2,
  memberScope: 'scope-capture-my-share',
})

/* Rows, in one table so the flat list and the grouped page cannot disagree
   about an identity. */
const owned = [
  { id: '22222222-2222-4222-8222-000000000001', local: 'ses_captureparent', title: 'Rework the grouped collective browse' },
  { id: '22222222-2222-4222-8222-000000000002', local: 'ses_capturereview', title: 'Decide the review queue in one action' },
]
const members = [
  { id: '22222222-2222-4222-8222-0000000000a1', local: 'ses_capturehelper1', title: 'Guardian review of the schema contract' },
  { id: '22222222-2222-4222-8222-0000000000a2', local: 'ses_capturehelper2', title: 'Guardian review of the storage lock' },
]

const session = ({ id, local, title, parent = null }) => ({
  id,
  local_id: local,
  title,
  description: null,
  visibility: 'shared',
  model_provider: 'claude-code',
  model_name: 'claude-opus-4-8',
  harness_version: '2026.08',
  session_start: '2026-09-01T10:00:00Z',
  session_end: '2026-09-01T10:30:00Z',
  turn_count: 12,
  token_count: 96000,
  blob_size_bytes: 0,
  schema_version: '0.13.0',
  published_at: '2026-09-01T11:00:00Z',
  updated_at: '2026-09-01T11:00:00Z',
  parent_session_id: parent,
  parent_transcript_id: null,
  ingested_at: '2026-09-01T11:00:00Z',
  source_format: 'json',
  git_branch: 'develop',
  git_remote: null,
  project_hash: HASH,
  project_name: 'village',
  project_display_name: 'village',
  project_name_source: 'consented',
  project_remote_label: 'github.com:peasant-labs/village',
  tool_call_count: 12,
  subagent_count: 0,
  duration_ms: 1_800_000,
  session_origin: 'user',
  tokens_in: null,
  tokens_out: null,
  subagents: null,
  diagnostics_warnings: null,
  diagnostics_partial: null,
  title_generated: null,
  outcome: null,
  files_touched: null,
  lines_changed: null,
  retry_loops: null,
  retry_tokens_wasted: null,
  within_session_reverts: null,
  signal_density: null,
  spec_quality_score: null,
  exploration_ratio: null,
  scope_breadth: null,
  discovery_turns: null,
  m2_token_outcome_ratio: null,
  m3_unique_tool_count: null,
  m4_error_recovery_count: null,
  m4_consecutive_error_max: null,
  m5_context_utilization_pct: null,
  m5_peak_context_tokens: null,
  m5_avg_message_tokens: null,
  m6_output_survival_pct: null,
  m6_lines_survived: null,
  m6_lines_total: null,
  m7_spec_word_count: null,
  m7_spec_has_examples: null,
  m7_spec_has_constraints: null,
  computed_at: null,
  compute_version: null,
  content_hash: null,
  license_id: null,
})

const pendingArm = (row) => ({
  transcript_id: row.id,
  title: row.title,
  model_provider: 'claude-code',
  owner: VISITOR_PROFILE,
  local_id: row.local,
  parent_session_id: null,
  parent_transcript_id: null,
  project_hash: HASH,
  project_name: 'village',
  branch: 'develop',
  shared_at: '2026-09-02T10:00:00Z',
})

/* The caller's OWN contribution, as `GET /collectives/{id}/my-shares` serves it. The
   viewer is the collective's owner here, so the contribution belongs to them. */
const myShareArm = (row, status = 'approved') => ({
  id: row.id,
  owner: OWNER_PROFILE,
  local_id: row.local,
  parent_session_id: null,
  parent_transcript_id: null,
  title: row.title,
  model_provider: 'claude-code',
  model_name: 'claude-opus-4-8',
  visibility: 'shared',
  published_at: '2026-09-01T11:00:00Z',
  turn_count: 12,
  tokens_in: null,
  tokens_out: null,
  status,
  shared_at: '2026-09-02T10:00:00Z',
})

const myShareRows = [
  { id: '22222222-2222-4222-8222-000000000001', local: 'ses_captureparent', title: 'Rework the grouped collective browse' },
]
const myShareMembers = [
  { id: '22222222-2222-4222-8222-0000000000b1', local: 'ses_capturemysharehelper1', title: 'Guardian review of the contribution flow' },
  { id: '22222222-2222-4222-8222-0000000000b2', local: 'ses_capturemysharehelper2', title: 'Guardian review of the unshare path' },
]

const flatPending = EMPTY_FLAT ? [] : [...owned, ...members].map(pendingArm)

/* The grouped pages: each owner row keeps its place with the saved helper
   group nested, and one helper-only container names an owner this page does
   not carry. */
/* The route arm a row is served with: the grouped page and the member page
   both nest it under the session row, never flattening its fields onto the row. */
const withArm = (row, arm) => {
  if (arm === 'pending') return { pending: pendingArm(row) }
  if (arm === 'my-share') return { myShare: myShareArm(row) }
  return {}
}

const groupedItems = (arm, variant) => [
  { kind: 'transcript', transcript: { owner: VISITOR_PROFILE, session: session(owned[0]), ...withArm(owned[0], arm) }, helperGroups: [ownerGroup(variant)] },
  { kind: 'transcript', transcript: { owner: VISITOR_PROFILE, session: session(owned[1]), ...withArm(owned[1], arm) } },
  {
    kind: 'context_container',
    context: { groupId: contextGroup(variant).groupId, ownerStatus: 'known_unavailable' },
    helperGroups: [contextGroup(variant)],
  },
]

const listPage = (arm, variant) => {
  const items = groupedItems(arm, variant)
  return { items, page: 1, limit: LIST_PAGE_SIZE, totalItems: items.length, ordinarySessionTotal: owned.length, helperThreadTotal: 3 }
}

const groupRecord = {
  id: GROUP_ID,
  name: 'AI Research Collective',
  description: 'Shared governance for the village demo.',
  creator: OWNER_PROFILE,
  created_at: '2026-06-01T12:00:00Z',
  updated_at: '2026-06-28T12:00:00Z',
  acceptance_mode: 'curated',
  data_access: 'members_only',
  linked_github_org: null,
  display_members: true,
  transcript_deletion_policy: 'user_choice',
}

const flatGroupDetail = {
  group: { ...groupRecord, role: 'owner', member_since: '2026-06-01T12:00:00Z', member_count: 1, transcript_count: owned.length },
  members: [{ role: 'owner', joined_at: '2026-06-01T12:00:00Z', member: OWNER_PROFILE, github_orgs: [] }],
  // Each row was contributed as it was published.
  transcripts: EMPTY_FLAT ? [] : owned.map((row) => ({ ...session(row), contributed_at: session(row).published_at, owner: VISITOR_PROFILE })),
  // No row names a parent this list resolves, so every transcript is a root.
  stats: { total_transcripts: owned.length, total_root_transcripts: owned.length, weekly_transcripts: [], contributor_count: 1, total_turns: 0, total_duration_ms: 0, total_tokens: 0 },
  models: [],
  contributors: [],
  can_read: true,
  your_role: 'owner',
  pending_members: [],
}

const groupedGroupDetail = () => ({
  ...flatGroupDetail,
  transcripts: undefined,
  transcriptList: listPage(null, 'collective'),
})

const memberPayload = (arm) => ({
  members: members.map((row) => ({ kind: 'transcript', transcript: { owner: VISITOR_PROFILE, session: session(row), ...withArm(row, arm) } })),
  page: 1,
  limit: 20,
  total: members.length,
})

/* The caller's own contributions, for the collective page's "your
   contributions" panel: the flat list the panel always drew, and the grouped
   page that nests the saved helper group under the contribution the server
   grouped it with. Both the panel's rows and the nested members belong to the
   signed-in owner. */
const myShareSession = (row) => session(row)
const flatMyShares = MY_SHARES ? myShareRows.map((row) => myShareArm(row, 'pending')) : []
const groupedMySharesPage = () => {
  const items = MY_SHARES
    ? [
        {
          kind: 'transcript',
          transcript: {
            owner: OWNER_PROFILE,
            session: myShareSession(myShareRows[0]),
            myShare: myShareArm(myShareRows[0], 'pending'),
          },
          helperGroups: [myShareGroup()],
        },
      ]
    : []
  return {
    items,
    page: 1,
    limit: LIST_PAGE_SIZE,
    totalItems: items.length,
    ordinarySessionTotal: items.length,
    helperThreadTotal: MY_SHARES ? 2 : 0,
  }
}
const myShareMemberPayload = {
  members: myShareMembers.map((row) => ({
    kind: 'transcript',
    transcript: { owner: OWNER_PROFILE, session: myShareSession(row), myShare: myShareArm(row) },
  })),
  page: 1,
  limit: 20,
  total: myShareMembers.length,
}

const send = (res, status, body) => {
  res.writeHead(status, {
    'content-type': 'application/json',
    'access-control-allow-origin': '*',
    'access-control-allow-headers': '*',
    'access-control-allow-methods': 'GET,POST,PATCH,DELETE,OPTIONS',
  })
  res.end(body == null ? '' : JSON.stringify(body))
}

const server = createServer((req, res) => {
  const url = new URL(req.url, `http://localhost:${PORT}`)
  const path = url.pathname.replace(/^\/api\/v1/, '')
  if (req.method === HttpMethod.Options) return send(res, 204, null)
  console.log(`${req.method} ${url.pathname}${url.search}`)

  if (path === '/auth/me') return send(res, 200, user)
  if (path === '/auth/orgs') return send(res, 200, [])
  if (path === '/collectives/visible' || path === '/collectives') return send(res, 200, [flatGroupDetail.group])

  if (req.method === HttpMethod.Get && path === `/collectives/${GROUP_ID}`) {
    const grouped = url.searchParams.get('view') === GROUPED_VIEW
    return send(res, 200, grouped ? groupedGroupDetail() : flatGroupDetail)
  }
  if (req.method === HttpMethod.Get && path === `/collectives/${GROUP_ID}/pending`) {
    if (url.searchParams.get('view') === GROUPED_VIEW) return send(res, 200, listPage('pending', 'pending'))
    return send(res, 200, flatPending)
  }
  if (req.method === HttpMethod.Get && path === `/collectives/${GROUP_ID}/my-shares`) {
    if (url.searchParams.get('view') === GROUPED_VIEW) return send(res, 200, groupedMySharesPage())
    return send(res, 200, flatMyShares)
  }
  if (req.method === HttpMethod.Get && path === `/collectives/${GROUP_ID}/repositories`) {
    // The repository feature is optional server-side; 501 is a clean
    // not-configured state the panel states itself.
    return send(res, 501, { error: 'not configured' })
  }

  const membersMatch = path.match(/^\/transcript-groups\/([^/]+)\/members$/)
  if (req.method === HttpMethod.Get && membersMatch) {
    const scope = url.searchParams.get('scope') ?? ''
    const known = [
      ownerGroup('collective'),
      ownerGroup('pending'),
      myShareGroup(),
      contextGroup('collective'),
      contextGroup('pending'),
    ]
    if (!known.some((candidate) => candidate.groupId === membersMatch[1] && candidate.memberScope === scope)) {
      return send(res, 409, { code: 'group_scope_expired', error: 'refresh the originating list' })
    }
    if (scope.endsWith('-my-share')) return send(res, 200, myShareMemberPayload)
    if (scope.endsWith('-pending')) return send(res, 200, memberPayload('pending'))
    // The collective browse scope: plain session rows, like its grouped page.
    return send(res, 200, memberPayload(null))
  }

  return send(res, 404, { error: `no mock route for ${req.method} ${url.pathname}` })
})

server.on('error', (err) => {
  if (err.code === 'EADDRINUSE') {
    console.error(
      `ERROR [mock-rest-grouped-collective.mjs] port ${PORT} is already in use.\n` +
        `  Why: another process is bound to it, so this mock never served a byte.\n` +
        `  Means: the app would read that other server's fixtures and the capture would show the wrong data.\n` +
        `  Fix: stop the process holding port ${PORT}, or set MOCK_REST_PORT to a free port, and retry.`,
    )
    process.exit(2)
  }
  throw err
})

server.listen(PORT, () => {
  console.log(`mock-rest-grouped-collective: serving collective "${GROUP_ID}" on http://localhost:${PORT}/api/v1`)
})

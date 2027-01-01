/* REST mock for the capture that shows a session under the session that
   started it, on every list that now folds.

   One mock, six surfaces, because the six answers are one design and a reviewer
   reads them together:

     profile library        GET /users/{username}, GET /transcripts?owner=...
     collective data list   GET /collectives/{id}
     collective repos view  the same response, read by repository
     pending-share queue    GET /collectives/{id}/pending
     your contributions     GET /collectives/{id}/my-shares
     contribute tree        GET /collectives/{id}/contributable/projects, then
                            ?view=paged per project (the server's families),
                            ?view=snapshot for "select all", and
                            POST /collectives/{id}/shares/selection, which
                            contributes and approves every session it is sent

   EVERY one of those datasets carries the same two cases, because the contrast
   is the evidence:

     a parent with TWO started sessions, which fold under it, and
     a row naming a parent this response does NOT carry, which keeps its
     ordinary row rather than disappearing.

   The collective is `curated` and the viewer is its OWNER, so the review queue
   and the owner-only selection boxes render.

   Usage:
     MOCK_REST_PORT=8846 node scripts/visual/mock-rest-child-sessions.mjs
*/
import { createServer } from 'node:http'
import { VillageContributableView } from '@peasant-labs/schema'
import { HttpMethod } from './httpMethod.mjs'

const PORT = Number(process.env.MOCK_REST_PORT || 8846)
// A UUID, because the contribute page's paged reads carry the collective id
// under the contract's uuid format and the page checks it against its route.
const GROUP_ID = process.env.MOCK_GROUP_ID || '9a11e000-0000-4000-8000-000000000001'

const OWNER_ID = 'user-demo'
const OTHER_ID = 'member-2'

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

const otherUser = {
  id: OTHER_ID,
  github_id: 654321,
  github_username: 'bob-ai',
  display_name: 'Bob AI',
  avatar_url: null,
  created_at: '2026-06-01T12:00:00Z',
  updated_at: '2026-06-01T12:00:00Z',
  is_discoverable: true,
  username_chosen: true,
  provider_username: 'bob-ai',
}

/** A person as the server names them to another viewer: their public profile. */
const profileOf = (account) => ({ kind: 'profile', id: account.id, username: account.github_username, display_name: account.display_name, avatar_url: account.avatar_url })
const OWNER_PROFILE = profileOf(user)
const OTHER_PROFILE = profileOf(otherUser)

/* The server resolves each row's parent within the same owner and sends it as
   `parent_transcript_id`. This mock states that resolution once per list: the
   row of the same owner whose session id the row names, or null when the list
   carries none. */
const ROW_OWNERS = new Map()
const remember = (row, ownerID) => { ROW_OWNERS.set(row, ownerID); return row }
const withResolvedParents = (rows, idOf = (row) => row.id) => rows.map((row) => ({
  ...row,
  parent_transcript_id: row.parent_session_id == null
    ? null
    : idOf(rows.find((other) => ROW_OWNERS.get(other) === ROW_OWNERS.get(row) && other.local_id === row.parent_session_id) ?? {}) ?? null,
}))

// A root is a transcript whose starter this list does not carry.
const rootCount = (rows) => {
  const held = new Set(rows.map((row) => row.id))
  return rows.filter((row) => !(row.parent_transcript_id && held.has(row.parent_transcript_id))).length
}
// Each collective row was contributed as it was published.
const asContributed = (rows) => rows.map((row) => ({ ...row, contributed_at: row.contributed_at ?? row.published_at }))

const PEASANT_HASH = 'b'.repeat(64)
const VILLAGE_HASH = 'c'.repeat(64)
const PEASANT_REMOTE = 'git@github.com:peasant-labs/peasant.git'
const VILLAGE_REMOTE = 'git@github.com:peasant-labs/village.git'

/* One transcript row. Only the fields a case actually turns on are passed in;
   everything else is the same for every row, so a reader comparing two rows in
   a capture is comparing the thing under test rather than incidental noise. */
const transcript = ({
  id,
  ownerID,
  localID,
  parent,
  title,
  provider,
  model,
  projectHash,
  projectName,
  remote,
  branch = 'main',
  turns,
  tokensIn,
  tokensOut,
  published,
}) => remember({
  id,
  local_id: localID,
  title,
  description: null,
  visibility: 'public',
  model_provider: provider,
  model_name: model,
  harness_version: '1.0.0',
  session_start: published,
  session_end: published,
  turn_count: turns,
  conversation_turn_count: null,
  displayed_turn_count: turns,
  token_count: tokensIn + tokensOut,
  blob_key: `blob-${id}`,
  blob_size_bytes: 4096,
  schema_version: '0.13.0',
  published_at: published,
  updated_at: published,
  parent_session_id: parent,
  ingested_at: published,
  source_file_path: null,
  source_format: 'json',
  git_branch: branch,
  git_remote: remote,
  git_worktree: null,
  project_hash: projectHash,
  project_name: projectName,
  project_display_name: projectName,
  project_name_source: 'consented',
  project_remote_label: remote
    ? `github.com:${remote.replace(/^git@github\.com:/, '').replace(/\.git$/, '')}`
    : '',
  tool_call_count: 4,
  subagent_count: 0,
  duration_ms: 480000,
  tokens_in: tokensIn,
  tokens_out: tokensOut,
  subagents: [],
  diagnostics_warnings: [],
  diagnostics_partial: false,
  title_generated: null,
  outcome: 'resolved',
  files_touched: 3,
  lines_changed: 40,
  retry_loops: 0,
  retry_tokens_wasted: 0,
  within_session_reverts: 0,
  signal_density: 0.6,
  session_origin: 'user',
}, ownerID)

// ── The profile library ──────────────────────────────────────────────────────
// Two projects. The first holds a parent, the two sessions it started, and a
// row whose parent this response does not carry.

const libraryRows = [
  transcript({
    id: 'lib-parent',
    ownerID: OWNER_ID,
    localID: 'sess_lib_parent',
    parent: null,
    title: 'Rework the redaction rule ordering',
    provider: 'claude-code',
    model: 'claude-opus-4-8',
    projectHash: PEASANT_HASH,
    projectName: 'peasant',
    remote: PEASANT_REMOTE,
    turns: 42,
    tokensIn: 18000,
    tokensOut: 9000,
    published: '2026-06-24T09:00:00Z',
  }),
  transcript({
    id: 'lib-child-1',
    ownerID: OWNER_ID,
    localID: 'sess_lib_child_1',
    parent: 'sess_lib_parent',
    title: 'Search the rule table for the git-context rules',
    provider: 'claude-code',
    model: 'claude-sonnet-5',
    projectHash: PEASANT_HASH,
    projectName: 'peasant',
    remote: PEASANT_REMOTE,
    turns: 6,
    tokensIn: 2400,
    tokensOut: 900,
    published: '2026-06-24T09:20:00Z',
  }),
  transcript({
    id: 'lib-child-2',
    ownerID: OWNER_ID,
    localID: 'sess_lib_child_2',
    parent: 'sess_lib_parent',
    title: 'Write the activation-level table test',
    provider: 'claude-code',
    model: 'claude-sonnet-5',
    projectHash: PEASANT_HASH,
    projectName: 'peasant',
    remote: PEASANT_REMOTE,
    turns: 9,
    tokensIn: 3100,
    tokensOut: 1400,
    published: '2026-06-24T09:35:00Z',
  }),
  // The contrast case: it names a starter this response does not carry, so it
  // keeps an ordinary row.
  transcript({
    id: 'lib-unmatched',
    ownerID: OWNER_ID,
    localID: 'sess_lib_unmatched',
    parent: 'sess_lib_absent',
    title: 'A session whose starter is not on this page',
    provider: 'gemini-cli',
    model: 'gemini-2.5-pro',
    projectHash: PEASANT_HASH,
    projectName: 'peasant',
    remote: PEASANT_REMOTE,
    turns: 11,
    tokensIn: 4200,
    tokensOut: 2100,
    published: '2026-06-23T09:00:00Z',
  }),
  transcript({
    id: 'lib-solo',
    ownerID: OWNER_ID,
    localID: 'sess_lib_solo',
    parent: null,
    title: 'Serve the signed-in home page at the root',
    provider: 'codex',
    model: 'gpt-5-codex',
    projectHash: VILLAGE_HASH,
    projectName: 'village',
    remote: VILLAGE_REMOTE,
    turns: 17,
    tokensIn: 6400,
    tokensOut: 3300,
    published: '2026-06-22T09:00:00Z',
  }),
]

const libraryResponse = {
  transcripts: withResolvedParents(libraryRows).map((t) => ({ transcript: t, tags: [], owner: OWNER_PROFILE, shares: [] })),
  total: libraryRows.length,
  agent_total: 0,
  page: 1,
  per_page: 100,
  next_items: [],
}

// ── The collective's own contributions ───────────────────────────────────────
// Five rows, because the page previews the first five before "browse data" is
// opened. Three sit on one repository so the repos view has a fold too.

const withOwner = (t, username) => remember({
  ...t,
  owner: username === user.github_username ? OWNER_PROFILE : OTHER_PROFILE,
}, ROW_OWNERS.get(t))

const groupTranscripts = [
  withOwner(
    transcript({
      id: 'gt-parent',
      ownerID: OWNER_ID,
      localID: 'sess_col_parent',
      parent: null,
      title: 'Fold a started session under the session that started it',
      provider: 'claude-code',
      model: 'claude-opus-4-8',
      projectHash: PEASANT_HASH,
      projectName: 'peasant',
      remote: PEASANT_REMOTE,
      turns: 38,
      tokensIn: 16000,
      tokensOut: 8200,
      published: '2026-06-26T09:00:00Z',
    }),
    'alice-dev',
  ),
  withOwner(
    transcript({
      id: 'gt-child-1',
      ownerID: OWNER_ID,
      localID: 'sess_col_child_1',
      parent: 'sess_col_parent',
      title: 'Read the collapsed-group control',
      provider: 'claude-code',
      model: 'claude-sonnet-5',
      projectHash: PEASANT_HASH,
      projectName: 'peasant',
      remote: PEASANT_REMOTE,
      turns: 7,
      tokensIn: 2600,
      tokensOut: 1100,
      published: '2026-06-26T09:18:00Z',
    }),
    'alice-dev',
  ),
  withOwner(
    transcript({
      id: 'gt-child-2',
      ownerID: OWNER_ID,
      localID: 'sess_col_child_2',
      parent: 'sess_col_parent',
      title: 'Draw the selection box on a folded row',
      provider: 'claude-code',
      model: 'claude-sonnet-5',
      projectHash: PEASANT_HASH,
      projectName: 'peasant',
      remote: PEASANT_REMOTE,
      turns: 12,
      tokensIn: 3900,
      tokensOut: 1700,
      published: '2026-06-26T09:31:00Z',
    }),
    'alice-dev',
  ),
  withOwner(
    transcript({
      id: 'gt-unmatched',
      ownerID: OTHER_ID,
      localID: 'sess_col_unmatched',
      parent: 'sess_col_absent',
      title: 'A contribution whose starter this collective does not hold',
      provider: 'gemini-cli',
      model: 'gemini-2.5-pro',
      projectHash: VILLAGE_HASH,
      projectName: 'village',
      remote: VILLAGE_REMOTE,
      turns: 14,
      tokensIn: 5100,
      tokensOut: 2400,
      published: '2026-06-25T09:00:00Z',
    }),
    'bob-ai',
  ),
  withOwner(
    transcript({
      id: 'gt-solo',
      ownerID: OTHER_ID,
      localID: 'sess_col_solo',
      parent: null,
      title: 'List every visible collective with its badges',
      provider: 'codex',
      model: 'gpt-5-codex',
      projectHash: VILLAGE_HASH,
      projectName: 'village',
      remote: VILLAGE_REMOTE,
      turns: 21,
      tokensIn: 7300,
      tokensOut: 3800,
      published: '2026-06-24T09:00:00Z',
    }),
    'bob-ai',
  ),
]

const groupDetail = {
  group: {
    id: GROUP_ID,
    name: 'AI Research Collective',
    description: 'Shared governance for the village demo.',
    linked_github_org: 'anthropic-labs',
    display_members: true,
    transcript_deletion_policy: 'user_choice',
    creator: OWNER_PROFILE,
    created_at: '2026-06-01T12:00:00Z',
    updated_at: '2026-06-28T12:00:00Z',
    // Curated, so the review queue this capture needs is served at all.
    acceptance_mode: 'curated',
    data_access: 'members_only',
    role: 'owner',
    member_since: '2026-06-01T12:00:00Z',
    member_count: 12,
    transcript_count: groupTranscripts.length,
  },
  members: [
    {
      role: 'owner',
      joined_at: '2026-06-01T12:00:00Z',
      member: OWNER_PROFILE,
      github_orgs: ['anthropic-labs'],
    },
    {
      role: 'member',
      joined_at: '2026-06-10T12:00:00Z',
      member: OTHER_PROFILE,
      github_orgs: ['anthropic-labs'],
    },
  ],
  transcripts: asContributed(withResolvedParents(groupTranscripts)),
  stats: {
    total_transcripts: groupTranscripts.length,
    total_root_transcripts: rootCount(withResolvedParents(groupTranscripts)),
    weekly_transcripts: [{ week_start: '2026-06-08', transcripts: groupTranscripts.length }],
    contributor_count: 2,
    total_turns: groupTranscripts.reduce((sum, t) => sum + Math.max(t.displayed_turn_count ?? 0, 0), 0),
    total_duration_ms: 2400000,
    total_tokens: groupTranscripts.reduce((sum, t) => sum + (t.token_count ?? 0), 0),
  },
  models: [
    { model_provider: 'claude-code', transcript_count: 3 },
    { model_provider: 'gemini-cli', transcript_count: 1 },
    { model_provider: 'codex', transcript_count: 1 },
  ],
  contributors: [
    { contributor: OWNER_PROFILE, transcript_count: 3 },
    { contributor: OTHER_PROFILE, transcript_count: 2 },
  ],
  can_read: true,
  your_role: 'owner',
  pending_members: [],
}

// ── The review queue ─────────────────────────────────────────────────────────

const pendingShare = ({ id, localID, parent, title, provider, at }) => remember({
  transcript_id: id,
  title,
  model_provider: provider,
  owner: OTHER_PROFILE,
  local_id: localID,
  parent_session_id: parent,
  shared_at: at,
}, OTHER_ID)

const pendingShares = [
  pendingShare({
    id: 'ps-parent',
    localID: 'sess_pend_parent',
    parent: null,
    title: 'Rebuild the push wizard on the shared kit',
    provider: 'claude-code',
    at: '2026-06-27T09:00:00Z',
  }),
  pendingShare({
    id: 'ps-child-1',
    localID: 'sess_pend_child_1',
    parent: 'sess_pend_parent',
    title: 'Read the consent copy the wizard shows',
    provider: 'claude-code',
    at: '2026-06-27T09:14:00Z',
  }),
  pendingShare({
    id: 'ps-child-2',
    localID: 'sess_pend_child_2',
    parent: 'sess_pend_parent',
    title: 'Draft the published-transcript preview',
    provider: 'claude-code',
    at: '2026-06-27T09:26:00Z',
  }),
  pendingShare({
    id: 'ps-unmatched',
    localID: 'sess_pend_unmatched',
    parent: 'sess_pend_absent',
    title: 'A submission whose starter was never offered here',
    provider: 'gemini-cli',
    at: '2026-06-27T10:00:00Z',
  }),
]

// ── The caller's own contributions ───────────────────────────────────────────

const myShare = ({ id, localID, parent, title, provider, status, at }) => remember({
  id,
  owner: OWNER_PROFILE,
  local_id: localID,
  parent_session_id: parent,
  title,
  model_provider: provider,
  model_name: null,
  visibility: 'shared',
  published_at: at,
  turn_count: 12,
  conversation_turn_count: null,
  displayed_turn_count: 12,
  tokens_in: 4000,
  tokens_out: 2000,
  status,
  shared_at: at,
}, OWNER_ID)

const myShares = [
  myShare({
    id: 'ms-parent',
    localID: 'sess_my_parent',
    parent: null,
    title: 'Group a started session under its starter on every list',
    provider: 'claude-code',
    status: 'approved',
    at: '2026-06-28T09:00:00Z',
  }),
  myShare({
    id: 'ms-child-1',
    localID: 'sess_my_child_1',
    parent: 'sess_my_parent',
    title: 'Read the profile library grouping',
    provider: 'claude-code',
    status: 'approved',
    at: '2026-06-28T09:15:00Z',
  }),
  myShare({
    id: 'ms-child-2',
    localID: 'sess_my_child_2',
    parent: 'sess_my_parent',
    title: 'Check the queue keeps approve and reject',
    provider: 'claude-code',
    status: 'pending',
    at: '2026-06-28T09:29:00Z',
  }),
  myShare({
    id: 'ms-unmatched',
    localID: 'sess_my_unmatched',
    parent: 'sess_my_absent',
    title: 'A contribution whose starter stayed private',
    provider: 'codex',
    status: 'approved',
    at: '2026-06-27T09:00:00Z',
  }),
]

// ── The contribute tree ──────────────────────────────────────────────────────

// Transcript ids are UUIDs and local ids follow the session-id pattern: the
// paged read is validated against the contract before it renders.
const contributable = {
  group_id: GROUP_ID,
  transcripts: [
    {
      id: 'c0de0000-0000-4000-8000-000000000011',
      local_id: 'sess_ctParent',
      title: 'Carry the fold into the contribute tree',
      visibility: 'private',
      project_hash: PEASANT_HASH,
      project_display_name: 'peasant',
      project_name_source: 'consented',
      git_branch: 'main',
      parent_session_id: null,
      session_origin: 'user',
      model_provider: 'claude-code',
      published_at: '2026-06-26T09:00:00Z',
      already_shared: false,
    },
    {
      id: 'c0de0000-0000-4000-8000-000000000012',
      local_id: 'sess_ctChild1',
      title: 'Read the tree builder',
      visibility: 'private',
      project_hash: PEASANT_HASH,
      project_display_name: 'peasant',
      project_name_source: 'consented',
      git_branch: 'main',
      parent_session_id: 'sess_ctParent',
      session_origin: 'user',
      model_provider: 'claude-code',
      published_at: '2026-06-26T09:16:00Z',
      already_shared: false,
    },
    {
      id: 'c0de0000-0000-4000-8000-000000000013',
      local_id: 'sess_ctChild2',
      title: 'Swap the label onto the shared control',
      visibility: 'private',
      project_hash: PEASANT_HASH,
      project_display_name: 'peasant',
      project_name_source: 'consented',
      git_branch: 'main',
      parent_session_id: 'sess_ctParent',
      session_origin: 'user',
      model_provider: 'claude-code',
      published_at: '2026-06-26T09:28:00Z',
      already_shared: false,
    },
    {
      id: 'c0de0000-0000-4000-8000-000000000014',
      local_id: 'sess_ctUnmatched',
      title: 'A session whose starter was never fetched',
      visibility: 'public',
      project_hash: PEASANT_HASH,
      project_display_name: 'peasant',
      project_name_source: 'consented',
      git_branch: 'main',
      parent_session_id: 'sess_ctAbsent',
      session_origin: 'user',
      model_provider: 'codex',
      published_at: '2026-06-25T09:00:00Z',
      already_shared: false,
    },
    {
      id: 'c0de0000-0000-4000-8000-000000000015',
      local_id: 'sess_ctVillage1',
      title: 'Serve the collective browse list from the shared list',
      visibility: 'private',
      project_hash: VILLAGE_HASH,
      project_display_name: 'village',
      project_name_source: 'consented',
      git_branch: 'main',
      parent_session_id: null,
      session_origin: 'user',
      model_provider: 'gemini-cli',
      published_at: '2026-06-24T09:00:00Z',
      already_shared: false,
    },
  ],
}

/* The contribute page's paged reads, derived from the rows above the way the
   server files them: a row whose starter is in the same response is a helper
   of that family, and every other row is a family root of its own -- so the
   row naming a starter nobody sent keeps its own ordinary place. */
const contributableFamilies = (() => {
  const rows = contributable.transcripts
  const byLocal = new Map(rows.map((row) => [row.local_id, row]))
  const roots = rows.filter((row) => !row.parent_session_id || !byLocal.has(row.parent_session_id))
  return roots.map((root) => ({
    root: { transcript: root },
    helpers: rows
      .filter((row) => row.parent_session_id === root.local_id)
      .map((helper) => ({ transcript: helper, matched: true })),
  }))
})()

const contributableProjects = () => {
  const byProject = new Map()
  for (const row of contributable.transcripts) {
    const entry = byProject.get(row.project_hash) ?? {
      project_hash: row.project_hash,
      project_display_name: row.project_display_name,
      project_name_source: row.project_name_source,
      matching_count: 0,
      selectable_count: 0,
    }
    entry.matching_count += 1
    if (!row.already_shared) entry.selectable_count += 1
    byProject.set(row.project_hash, entry)
  }
  const providers = new Map()
  for (const row of contributable.transcripts) providers.set(row.model_provider, (providers.get(row.model_provider) ?? 0) + 1)
  const projects = [...byProject.values()]
  return {
    has_more: false,
    matching_total: contributable.transcripts.length,
    selectable_total: projects.reduce((sum, entry) => sum + entry.selectable_count, 0),
    providers: [...providers].map(([provider, count]) => ({ provider, count })),
    projects,
  }
}

const contributions = [
  {
    id: GROUP_ID,
    name: 'AI Research Collective',
    description: null,
    linked_github_org: 'anthropic-labs',
    approved_count: 3,
    pending_count: 1,
    rejected_attempt_count: 0,
    withdrawn_attempt_count: 0,
  },
]

// ── Server ───────────────────────────────────────────────────────────────────

const send = (res, code, body) => {
  res.writeHead(code, {
    'content-type': 'application/json',
    'access-control-allow-origin': '*',
    'access-control-allow-headers': '*',
    'access-control-allow-methods': 'GET,POST,PATCH,DELETE,OPTIONS',
  })
  res.end(body == null ? '' : JSON.stringify(body))
}

const server = createServer(async (req, res) => {
  const url = new URL(req.url, `http://localhost:${PORT}`)
  const p = url.pathname.replace(/^\/api\/v1/, '')
  if (req.method === HttpMethod.Options) return send(res, 204, null)
  console.log(`${req.method} ${url.pathname}${url.search}`)

  if (req.method === HttpMethod.Get && p === '/auth/me') return send(res, 200, user)
  if (req.method === HttpMethod.Get && p === '/auth/orgs') return send(res, 200, [])
  if (req.method === HttpMethod.Get && p === '/users/alice-dev') return send(res, 200, OWNER_PROFILE)
  if (req.method === HttpMethod.Get && p === '/users/bob-ai') return send(res, 200, OTHER_PROFILE)
  if (req.method === HttpMethod.Get && p === '/transcripts') return send(res, 200, libraryResponse)
  if (req.method === HttpMethod.Get && p === '/users/me/collectives/contributions') {
    return send(res, 200, { collectives: contributions })
  }
  if (req.method === HttpMethod.Get && p === '/collectives') return send(res, 200, [groupDetail.group])
  if (req.method === HttpMethod.Get && p === '/collectives/visible') return send(res, 200, [groupDetail.group])
  if (req.method === HttpMethod.Get && p === `/collectives/${GROUP_ID}`) return send(res, 200, groupDetail)
  if (req.method === HttpMethod.Get && p === `/collectives/${GROUP_ID}/settings`) return send(res, 200, groupDetail)
  if (req.method === HttpMethod.Get && p === `/collectives/${GROUP_ID}/pending`) return send(res, 200, withResolvedParents(pendingShares, (row) => row.transcript_id))
  if (req.method === HttpMethod.Get && p === `/collectives/${GROUP_ID}/my-shares`) return send(res, 200, withResolvedParents(myShares))
  if (req.method === HttpMethod.Get && p === `/collectives/${GROUP_ID}/transcripts`) {
    return send(res, 200, { transcripts: asContributed(withResolvedParents(groupTranscripts)) })
  }
  if (req.method === HttpMethod.Get && p === `/collectives/${GROUP_ID}/contributable/projects`) return send(res, 200, contributableProjects())
  if (req.method === HttpMethod.Get && p === `/collectives/${GROUP_ID}/contributable` && url.searchParams.get('view') === VillageContributableView.Paged) {
    const projectHash = url.searchParams.get('project_hash')
    return send(res, 200, {
      group_id: GROUP_ID,
      has_more: false,
      items: contributableFamilies.filter((family) => family.root.transcript.project_hash === projectHash),
    })
  }
  if (req.method === HttpMethod.Get && p === `/collectives/${GROUP_ID}/contributable` && url.searchParams.get('view') === VillageContributableView.Snapshot) {
    const projectHash = url.searchParams.get('project_hash')
    const records = contributable.transcripts
      .filter((row) => row.project_hash === projectHash && !row.already_shared)
      .map(({ id, title, project_hash, visibility }) => ({ id, title, project_hash, visibility }))
    return send(res, 200, { group_id: GROUP_ID, project_hash: projectHash, count: records.length, records })
  }
  if (req.method === HttpMethod.Post && p === `/collectives/${GROUP_ID}/shares/selection`) {
    let body = ''
    for await (const chunk of req) body += chunk
    const { project_hash, transcript_ids = [] } = JSON.parse(body || '{}')
    return send(res, 200, {
      project_hash,
      shared: transcript_ids.map((id) => ({ transcript_id: id, status: 'approved' })),
      already_shared: [],
    })
  }
  // No repository is linked here. Answered rather than refused, so the panel
  // renders its own empty state instead of a failure the capture would have to
  // explain away.
  if (req.method === HttpMethod.Get && p === `/collectives/${GROUP_ID}/repositories`) return send(res, 200, { repositories: [] })

  return send(res, 401, { error: 'unauthenticated (mock)' })
})

/* A busy port is a HARD failure, never a silent reuse.

   Binding is what proves the capture read THIS fixture: if another server
   already holds the port, the app would answer from that server's data and the
   run would produce a plausible image of the wrong dataset. Exiting non-zero
   makes the capture chain stop instead. */
server.on('error', (err) => {
  if (err.code === 'EADDRINUSE') {
    console.error(
      `ERROR [mock-rest-child-sessions.mjs] port ${PORT} is already in use.\n` +
        `  Why: another process is bound to it, so this mock never served a byte.\n` +
        `  Means: the app would read that other server's fixtures and the capture would show the wrong data.\n` +
        `  Fix: stop the process holding port ${PORT}, or set MOCK_REST_PORT to a free port, and retry.`,
    )
  } else {
    console.error(`ERROR [mock-rest-child-sessions.mjs] could not listen on port ${PORT}: ${err.message}`)
  }
  process.exit(1)
})

server.listen(PORT, () =>
  console.log(
    `mock-rest-child-sessions: serving collective "${GROUP_ID}" on http://localhost:${PORT}/api/v1 (point NEXT_PUBLIC_API_URL here)`,
  ),
)

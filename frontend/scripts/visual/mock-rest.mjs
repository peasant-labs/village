/* Minimal REST mock for the host-integration BOOT check (boot-village.mjs).

   The capture harness (village-shoot.mjs) drives a backend-free dev FIXTURE route for determinism, so
   it bypasses village's REAL data path: the `/transcripts/[id]` route → React Query (`useTranscript` +
   `useTranscriptContent`) → REST `GET /transcripts/{id}` + `/transcripts/{id}/content` → the
   SessionDetailV2 adapter → Fairtrade's canonical `<TranscriptViewer>` with fairtrade's own graph
   engine. This mock serves exactly those REST
   endpoints (a representative session) so `boot-village.mjs` can exercise that REAL route+adapter+
   React-Query path with no Postgres/MinIO/auth stack — village's analog of peasant's `--mock-data-store`.

   Point the village frontend at it via `NEXT_PUBLIC_API_URL` (the only env the app reads for its API
   base), then run boot-village against the real route:
     MOCK_REST_PORT=8788 node scripts/visual/mock-rest.mjs &
     NEXT_PUBLIC_API_URL=http://localhost:8788/api/v1 pnpm dev &
     CHROME_PATH=... VILLAGE_TRANSCRIPT=demo node scripts/visual/boot-village.mjs

   env: MOCK_REST_PORT (default 8788), MOCK_TRANSCRIPT_ID (default `demo`), MOCK_TITLE_HERO_DIAGNOSTIC
   (default off; set `1` for the title-hero + breadcrumb evidence case — see below), MOCK_ROLE
   (`owner` | `member`, default `owner`), MOCK_SELECTION_ANSWER (`approved` | `mixed`, default
   `approved`: how the contribute page's selection write answers, see its handler). `mixed` answers
   the first selection write the process receives; POST /__mock/selection-reset re-arms it, so a
   second capture in the same process (another theme, a retry) shows the mixed outcome again.
   Runs until killed.

   MOCK_ROLE decides what the signed-in viewer is IN THE COLLECTIVE, so a capture can show either
   header-action path. It rewrites every role-derived field of the group payload together — the
   viewer's `your_role`, the collective's own `role` mirror, and the viewer's row in `members` — so
   the three can never disagree the way a single hand-edited field would:
     MOCK_ROLE=owner  MOCK_REST_PORT=8788 node scripts/visual/mock-rest.mjs &   # default
     MOCK_ROLE=member MOCK_REST_PORT=8788 node scripts/visual/mock-rest.mjs &
   An unknown value is refused at startup rather than silently captured as the default. */
import { createServer } from 'node:http'
import { VillagePullRequestAttachmentState } from '@peasant-labs/schema'
import { HttpMethod } from './httpMethod.mjs'
import { readFileSync } from 'node:fs'
import { parse } from 'yaml'

const PORT = Number(process.env.MOCK_REST_PORT || 8788)
const ID = process.env.MOCK_TRANSCRIPT_ID || 'demo'
const contractFixtures = parse(
  readFileSync(new URL('../../src/testdata/final-contract-compatibility.yaml', import.meta.url), 'utf8'),
  { strict: true },
)
const observedModelFixture = contractFixtures.observedModelSessions?.find(
  ({ name }) => name === 'sticky-observed-model-transition',
)
if (!observedModelFixture) {
  throw new Error(
    'mock-rest.mjs could not load the sticky-observed-model-transition fixture from src/testdata/final-contract-compatibility.yaml; the mounted production-route evidence cannot run. Restore the strict fixture and retry.',
  )
}
const expectedSourceSequence = [
  'anthropic/claude-fable-5',
  null,
  'anthropic/claude-opus-4-8',
  null,
]
const actualSourceSequence = observedModelFixture.turns.map(({ sourceObservation }) => sourceObservation)
if (JSON.stringify(actualSourceSequence) !== JSON.stringify(expectedSourceSequence)) {
  throw new Error(
    `mock-rest.mjs loaded the wrong observed-model source sequence: got ${JSON.stringify(actualSourceSequence)}; want ${JSON.stringify(expectedSourceSequence)}. The real-route capture must prove A, omission, B, omission, so correct the strict fixture before retrying.`,
  )
}

const user = {
  id: 'user-demo',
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

/** A person as the server names them to another viewer: their public profile. */
const profile = (id, username, display_name = null) => ({ kind: 'profile', id, username, display_name, avatar_url: null })
const viewerProfile = profile(user.id, user.github_username, user.display_name)

// A UUID, because the contribute page's paged reads carry the collective id
// under the contract's uuid format and the page checks it against its route.
const groupId = process.env.MOCK_GROUP_ID || '9a11e000-0000-4000-8000-000000000001'

// The viewer's role in the collective. Closed set: an unrecognised value is a
// typo that would otherwise be captured as a silently different surface.
const VIEWER_ROLES = ['owner', 'member']
const viewerRole = process.env.MOCK_ROLE || 'owner'
// How the selection write answers: every session contributed and approved, or
// the first request answered with one of each outcome. Closed.
const SelectionAnswer = Object.freeze({ Approved: 'approved', Mixed: 'mixed' })
const SELECTION_ANSWER = process.env.MOCK_SELECTION_ANSWER || SelectionAnswer.Approved
let selectionAnswered = false
if (!Object.values(SelectionAnswer).includes(SELECTION_ANSWER)) {
  console.error(`ERROR [mock-rest.mjs] MOCK_SELECTION_ANSWER must be one of ${Object.values(SelectionAnswer).join(', ')}, got "${SELECTION_ANSWER}".`)
  process.exit(1)
}
if (!VIEWER_ROLES.includes(viewerRole)) {
  console.error(
    `ERROR [mock-rest.mjs] MOCK_ROLE="${viewerRole}" is not a role this mock can serve. ` +
    `Valid values are ${VIEWER_ROLES.join(' | ')} (default owner); the value decides the signed-in ` +
    `viewer's role in the collective, which decides which header contribute action renders. ` +
    `Re-run with MOCK_ROLE=owner or MOCK_ROLE=member.`,
  )
  process.exit(1)
}

const groupDetail = {
  group: {
    id: groupId,
    name: 'AI Research Collective',
    description: 'Shared governance for the village demo.',
    linked_github_org: 'anthropic-labs',
    display_members: true,
    transcript_deletion_policy: 'user_choice',
    creator: viewerProfile,
    created_at: '2026-06-01T12:00:00Z',
    updated_at: '2026-06-28T12:00:00Z',
    acceptance_mode: 'open',
    data_access: 'members_only',
    role: viewerRole,
    member_since: '2026-06-01T12:00:00Z',
    member_count: 12,
    transcript_count: 248,
  },
  members: [
    {
      role: viewerRole,
      joined_at: '2026-06-01T12:00:00Z',
      member: profile('member-1', 'alice-dev', 'Alice Developer'),
      github_orgs: ['anthropic-labs'],
    },
    {
      role: 'member',
      joined_at: '2026-06-10T12:00:00Z',
      member: profile('member-2', 'bob-ai', 'Bob AI'),
      github_orgs: ['anthropic-labs'],
    },
  ],
  transcripts: [
    {
      id: 'gt-1',
      local_id: 'sess_demo_0001',
      title: 'Port the transcript canvas into the shared package',
      description: 'Boot fixture transcript.',
      visibility: 'public',
      model_provider: 'claude-code',
      model_name: observedModelFixture.sessionModel,
      harness_version: '1.0.0',
      session_start: '2026-06-17T09:12:00Z',
      session_end: '2026-06-17T09:20:00Z',
      turn_count: 5,
      conversation_turn_count: null,
      displayed_turn_count: 5,
      token_count: 500,
      blob_key: 'blob-1',
      blob_size_bytes: 4096,
      schema_version: '0.2.0',
      published_at: '2026-06-17T09:21:00Z',
      // Contributed to the collective as it was published.
      contributed_at: '2026-06-17T09:21:00Z',
      updated_at: '2026-06-17T09:21:00Z',
      parent_session_id: null,
      parent_transcript_id: null,
      ingested_at: '2026-06-17T09:22:00Z',
      source_file_path: null,
      source_format: 'json',
      git_branch: 'main',
      git_remote: null,
      git_worktree: null,
      project_hash: null,
      project_path: null,
      project_name: 'fairtrade-design-system',
      tool_call_count: 0,
      subagent_count: 0,
      duration_ms: 480000,
      tokens_in: 300,
      tokens_out: 200,
      subagents: [],
      diagnostics_warnings: [],
      diagnostics_partial: false,
      owner: profile('member-1', 'alice-dev', 'Alice Developer'),
      pull_requests: { count: 0, recent: [] },
    },
    {
      id: 'gt-2',
      local_id: 'sess_demo_0002',
      title: 'Lift the manage surface into the shared package',
      description: 'Boot fixture transcript.',
      visibility: 'shared',
      model_provider: 'gemini-cli',
      model_name: 'gemini-2.5-pro',
      harness_version: '1.0.0',
      session_start: '2026-06-18T09:12:00Z',
      session_end: '2026-06-18T09:19:00Z',
      turn_count: 2,
      conversation_turn_count: null,
      displayed_turn_count: 2,
      token_count: 3100,
      blob_key: 'blob-2',
      blob_size_bytes: 2048,
      schema_version: '0.2.0',
      published_at: '2026-06-18T09:20:00Z',
      // Contributed to the collective as it was published.
      contributed_at: '2026-06-18T09:20:00Z',
      updated_at: '2026-06-18T09:20:00Z',
      parent_session_id: null,
      parent_transcript_id: null,
      ingested_at: '2026-06-18T09:21:00Z',
      source_file_path: null,
      source_format: 'json',
      git_branch: 'main',
      git_remote: null,
      git_worktree: null,
      project_hash: null,
      project_path: null,
      project_name: 'village',
      tool_call_count: 0,
      subagent_count: 0,
      duration_ms: 420000,
      tokens_in: 1800,
      tokens_out: 1300,
      subagents: [],
      diagnostics_warnings: [],
      diagnostics_partial: false,
      owner: profile('member-2', 'bob-ai', 'Bob AI'),
      pull_requests: { count: 0, recent: [] },
    },
  ],
  stats: {
    total_transcripts: 2,
    // Neither row names a parent, so both are roots.
    total_root_transcripts: 2,
    weekly_transcripts: [{ week_start: '2026-06-08', transcripts: 2 }],
    contributor_count: 2,
    total_turns: 5,
    total_duration_ms: 900000,
    total_tokens: 7300,
  },
  models: [
    { model_provider: 'claude-code', transcript_count: 1 },
    { model_provider: 'gemini-cli', transcript_count: 1 },
  ],
  contributors: [
    { id: 'member-1', github_username: 'alice-dev', avatar_url: null, transcript_count: 1 },
    { id: 'member-2', github_username: 'bob-ai', avatar_url: null, transcript_count: 1 },
  ],
  can_read: true,
  your_role: viewerRole,
  pending_members: [],
}

const groupsList = [groupDetail.group]

// The four kinds of row the collectives page (`GET /collectives/visible`) can show,
// so a capture of that surface carries every combination of the two badges
// rather than only the membership rows the old list could produce.
const visibleCollectives = [
  {
    ...groupDetail.group,
    id: groupId,
    name: 'AI Research Collective',
    role: viewerRole,
    member_since: '2026-03-01T00:00:00Z',
    member_count: 12,
    transcript_count: 340,
  },
  {
    ...groupDetail.group,
    id: 'collective-open-contributed',
    name: 'Prompt Engineering Guild',
    description: 'Patterns that survive contact with a real codebase.',
    acceptance_mode: 'open',
    data_access: 'public',
    role: null,
    member_since: null,
    member_count: 48,
    transcript_count: 912,
  },
  {
    ...groupDetail.group,
    id: 'collective-member-plain',
    name: 'Agent Tooling Workshop',
    description: 'Harness and tool-call transcripts, reviewed weekly.',
    acceptance_mode: 'curated',
    data_access: 'members_only',
    role: 'member',
    member_since: '2026-05-20T00:00:00Z',
    member_count: 7,
    transcript_count: 61,
  },
  {
    ...groupDetail.group,
    id: 'collective-public-plain',
    name: 'Open Transcript Archive',
    description: 'Everything published under a permissive license.',
    acceptance_mode: 'open',
    data_access: 'public',
    role: null,
    member_since: null,
    member_count: 213,
    transcript_count: 5400,
  },
]

// The caller's own contribution counters. Only the collectives the caller ever
// OFFERED something to appear, which is what the real endpoint does; one the
// caller never approached has no row at all.
const myCollectiveContributions = [
  {
    id: groupId,
    name: 'AI Research Collective',
    description: null,
    linked_github_org: null,
    approved_count: 4,
    pending_count: 0,
    rejected_attempt_count: 1,
    withdrawn_attempt_count: 0,
  },
  {
    id: 'collective-open-contributed',
    name: 'Prompt Engineering Guild',
    description: null,
    linked_github_org: null,
    approved_count: 0,
    pending_count: 2,
    rejected_attempt_count: 0,
    withdrawn_attempt_count: 0,
  },
]

// One transcript the viewer (alice-dev) owns but has not yet shared with the
// demo collective, so a `GET /transcripts?owner=alice-dev` (the contribute
// page's own shareable-list query) has something to render for the
// `manage-contribute` shot -- otherwise the panel would only ever capture
// its empty state.
const shareableTranscriptListResponse = {
  transcripts: [
    {
      transcript: {
        id: 'gt-3',
        local_id: 'sess_demo_0003',
        title: 'Draft the contribute route shell',
        description: null,
        visibility: 'private',
        model_provider: 'claude-code',
        model_name: 'claude-fable-5',
        harness_version: '1.0.0',
        session_start: '2026-06-19T09:12:00Z',
        session_end: '2026-06-19T09:18:00Z',
        turn_count: 3,
        conversation_turn_count: null,
        displayed_turn_count: 3,
        token_count: 800,
        blob_size_bytes: 2048,
        schema_version: '0.13.0',
        published_at: '2026-06-19T09:20:00Z',
        updated_at: '2026-06-19T09:20:00Z',
        parent_session_id: null,
        parent_transcript_id: null,
        ingested_at: '2026-06-19T09:21:00Z',
        source_format: 'json',
        git_branch: 'main',
        git_remote: null,
        project_hash: 'a'.repeat(64),
        project_name: 'village',
        project_display_name: 'village',
        project_name_source: 'consented',
        project_remote_label: '',
        tool_call_count: 0,
        subagent_count: 0,
        duration_ms: 360000,
        tokens_in: 500,
        tokens_out: 300,
        subagents: [],
        diagnostics_warnings: [],
        diagnostics_partial: false,
        session_origin: 'user',
      },
      tags: [],
      owner: viewerProfile,
      shares: [],
    },
  ],
  total: 1,
  agent_total: 0,
  page: 1,
  per_page: 100,
  next_items: [],
}

// The tree-based contribute page's own corpus (village#66): two projects (one
// with two branches, so the two-column @container layout and the tree's
// grouping both have something real to show), plus one orphaned row so the
// synthetic "orphaned transcripts" node renders in the capture too.
// The one submission the batch endpoint reports as already decided, so a
// capture shows the stale mark and the disabled row rather than only the
// happy path.
const ALREADY_DECIDED_ID = 'c0de0000-0000-4000-8000-000000000005'

// Transcript ids are UUIDs and local ids follow the session-id pattern: the
// paged and snapshot reads are validated against the contract before they render.
const contributableResponse = {
  group_id: groupId,
  transcripts: [
    {
      id: 'c0de0000-0000-4000-8000-000000000001',
      local_id: 'sess_ct0001',
      title: 'fix the redaction rule ordering',
      visibility: 'public',
      project_hash: 'b'.repeat(64),
      project_display_name: 'peasant',
      project_name_source: 'consented',
      git_branch: 'main',
      parent_session_id: null,
      session_origin: 'user',
      model_provider: 'claude-code',
      published_at: '2026-06-20T09:00:00Z',
      already_shared: false,
    },
    {
      id: 'c0de0000-0000-4000-8000-000000000002',
      local_id: 'sess_ct0002',
      title: 'draft the contribute tree page',
      visibility: 'private',
      project_hash: 'b'.repeat(64),
      project_display_name: 'peasant',
      project_name_source: 'consented',
      git_branch: 'feature/contribute-tree',
      parent_session_id: null,
      session_origin: 'user',
      model_provider: 'gemini-cli',
      published_at: '2026-06-21T09:00:00Z',
      already_shared: false,
    },
    {
      id: 'c0de0000-0000-4000-8000-000000000003',
      local_id: 'sess_ct0003',
      title: 'a session whose parent was never fetched',
      visibility: 'public',
      project_hash: 'b'.repeat(64),
      project_display_name: 'peasant',
      project_name_source: 'consented',
      git_branch: 'main',
      parent_session_id: 'sess_ctMissing',
      session_origin: 'user',
      model_provider: 'codex',
      published_at: '2026-06-22T09:00:00Z',
      already_shared: false,
    },
    {
      id: 'c0de0000-0000-4000-8000-000000000004',
      local_id: 'sess_ct0004',
      title: 'already shared with this collective',
      visibility: 'shared',
      project_hash: 'c'.repeat(64),
      project_display_name: 'village',
      project_name_source: 'consented',
      git_branch: 'main',
      parent_session_id: null,
      session_origin: 'user',
      model_provider: 'claude-code',
      published_at: '2026-06-18T09:00:00Z',
      already_shared: true,
    },
  ],
}

const ts = (min) => new Date(Date.parse('2026-06-17T09:12:00Z') + min * 60_000).toISOString()

// A small, realistic session detail for the contribute tree's OWN fixture ids
// (`ct-*`) -- so the `manage-contribute-preview` capture shows real turns +
// a tool call + a saved label chip in the preview column, not the harness's
// unrelated demo transcript's shimmer/"not found" state. Keyed by id so a
// future capture can distinguish rows if it needs to; every `ct-*` id
// currently answers the SAME payload (content is not part of what any tree
// case has to distinguish).
const previewTranscriptDetail = (id) => ({
  transcript: {
    id,
    local_id: `local-${id}`,
    visibility: 'private',
    title: 'draft the contribute tree page',
    description: 'A small worked example for the visual capture.',
    project_name: 'peasant',
  },
  owner: profile('owner-demo', 'owner-demo'),
  enriched_shares: [],
})

const previewTranscriptContent = {
  id: 'sess_ctPreview',
  harness: 'gemini-cli',
  startTime: ts(10),
  endTime: ts(16),
  durationMins: 6,
  totalTokens: 640,
  tokensIn: 400,
  tokensOut: 240,
  turnCount: 3,
  toolCallCount: 1,
  project: 'peasant',
  model: 'gemini-2.5-pro',
  workingDirectory: '/workspace/peasant',
  outcome: 'resolved',
  turns: [
    {
      index: 0,
      role: 'user',
      content: 'Draft the contribute tree page and wire the preview column.',
      timestamp: ts(10),
      depth: 0,
      tokensIn: 60,
      tokensOut: 0,
    },
    {
      index: 1,
      role: 'assistant',
      content: 'Building the project > branch > session tree, then reading the existing page shell.',
      timestamp: ts(12),
      depth: 0,
      tokensIn: 0,
      tokensOut: 90,
      toolCalls: [
        {
          id: 'tool-1',
          name: 'Read',
          arguments: '{"path":"src/app/collectives/[id]/contribute/page.tsx"}',
          result: 'read 344 lines',
          durationMs: 40,
          filePath: 'src/app/collectives/[id]/contribute/page.tsx',
          isError: false,
          toolKind: 'read',
        },
      ],
    },
    {
      index: 2,
      role: 'assistant',
      content: 'The tree groups sessions by project and branch, with a synthetic node for orphaned rows.',
      timestamp: ts(15),
      depth: 0,
      tokensIn: 0,
      tokensOut: 150,
    },
  ],
}

const previewAnnotations = {
  annotations: [
    {
      annotatorKind: 'human',
      annotatorName: 'alice-dev',
      createdAt: Date.parse('2026-06-21T09:05:00Z'),
      id: 'annotation-preview-1',
      isPrimary: true,
      targetEntryIndex: 1,
      targetKind: 'entry',
      typeId: 'outcome',
      typeName: 'outcome',
      value: 'good',
    },
  ],
}

// Preserve source omissions at the REST boundary. Fairtrade's adapter, not
// Village, derives effective model carry-forward for rendering.
const observedModelTurns = observedModelFixture.turns.map((turn, fixtureIndex) => {
  const wireTurn = {
    index: fixtureIndex + 1,
    role: 'assistant',
    content: turn.content,
    timestamp: ts(fixtureIndex + 1),
    depth: 0,
    tokensIn: 60,
    tokensOut: 40,
  }
  if (turn.sourceObservation != null) wireTurn.observedModel = turn.sourceObservation
  return wireTurn
})

const content = {
  id: 'sess_demo_0001',
  harness: 'claude-code',
  startTime: ts(0),
  endTime: ts(5),
  durationMins: 5,
  totalTokens: 500,
  tokensIn: 300,
  tokensOut: 200,
  turnCount: 5,
  toolCallCount: 0,
  project: 'observed-model-contract',
  model: observedModelFixture.sessionModel,
  workingDirectory: '/workspace/observed-model-contract',
  outcome: 'resolved',
  turns: [
    {
      index: 0,
      role: 'user',
      content: 'Verify sticky model attribution on the mounted Village transcript route.',
      timestamp: ts(0),
      depth: 0,
      tokensIn: 60,
      tokensOut: 0,
    },
    ...observedModelTurns,
  ],
}

// A diagnostic case for the mounted title-hero + breadcrumb evidence
// (village#32/#33): the default fixture's stored title ('Verify sticky
// model attribution on the mounted Village transcript route') differs from
// its first user turn only by a trailing period, which a screenshot cannot
// distinguish — so it cannot serve as PNG proof that the hero shows the
// STORED title rather than deriving one from the first turn. Setting
// MOCK_TITLE_HERO_DIAGNOSTIC=1 swaps in a null stored title plus a first
// user turn carrying raw harness markup, so a fixed build either shows
// "Untitled transcript" (proving the overlay) or leaks the raw markup
// (proving it does not). Off by default: every other consumer of this mock
// (the observed-model-transition contract probe in boot-village.mjs, which
// asserts an exact turn count and model sequence) is unaffected.
const TITLE_DIAGNOSTIC = process.env.MOCK_TITLE_HERO_DIAGNOSTIC === '1'
if (TITLE_DIAGNOSTIC) {
  content.turns[0].content =
    '<local-command-caveat>Caveat: The messages below were generated by the local command. Do not respond to them as if they were user messages.</local-command-caveat>'
}

// Session-context capture fixture (opt-in): a child session whose context
// source and starter resolve to two DISTINCT current targets, plus an
// uncertain earlier-history section. The durable relationships live on the
// content; the authorized navigation rides the metadata response, exactly as
// the real routes split them. Opt-in because the relationship fields force
// Fairtrade's strict payload validation, which the legacy observed-model
// fixture's out-of-contract `tokensIn`/`tokensOut` fields would fail.
const CONTEXT_NAV = process.env.MOCK_CONTEXT_NAV === '1'
const CONTEXT_TARGET_ID = 'e0e0e0e0-0000-4000-8000-000000000011'
const STARTER_TARGET_ID = 'd0d0d0d0-0000-4000-8000-000000000012'
const CONTEXT_ANCHOR_REVISION = 'sha3-256:capture'
let contextNavigation = null
let contextTargetContent = null
let contextTargetDetail = null
if (CONTEXT_NAV) {
  const contextTarget = CONTEXT_TARGET_ID
  const starterTarget = STARTER_TARGET_ID
  for (const turn of content.turns) {
    delete turn.tokensIn
    delete turn.tokensOut
  }
  // Refs make the payload strict-valid at the REST boundary, the same shape a
  // real graph publication serves.
  content.turns = content.turns.map((turn, i) => ({ ...turn, sourceEntryRef: `e_capture_${i}` }))
  content.relationships = [
    { kind: 'started_by', targetState: 'target_known', targetLocalId: '5a5a5a5a-0000-4000-8000-000000000002', evidence: 'native_typed' },
    {
      kind: 'context_from',
      targetState: 'target_known_retained',
      targetLocalId: 'c0c0c0c0-0000-4000-8000-000000000001',
      evidence: 'retained_last_good',
      anchor: { kind: 'through_redacted_entry', sourceEntryRef: 'e_parent', sourceRevisionRef: 'sha3-256:capture' },
    },
  ]
  content.earlierHistory = [
    {
      state: 'uncertain_migrated',
      turns: [
        {
          index: 0,
          role: 'user',
          content: 'inherited earlier work, retained with uncertain ownership',
          timestamp: ts(-3),
          depth: 0,
        },
      ],
    },
  ]
  contextNavigation = [
    { kind: 'started_by', status: 'resolved', transcriptId: starterTarget },
    {
      kind: 'context_from',
      status: 'resolved',
      transcriptId: contextTarget,
      anchor: { kind: 'through_redacted_entry', sourceEntryRef: 'e_parent', sourceRevisionRef: CONTEXT_ANCHOR_REVISION },
    },
  ]

  // The CURRENT context target itself: a long transcript whose NON-FIRST turn
  // carries the `e_parent` ref the anchor resolves to, so the capture can prove
  // the reader is scrolled to the branch point rather than the transcript top
  // (where a discarded anchor would leave them). Its `content_hash` is the
  // public revision the carried anchor is verified against.
  const PARENT_BRANCH_TURN = 8
  const targetTurns = []
  for (let i = 0; i < 16; i += 1) {
    const branch = i === PARENT_BRANCH_TURN
    targetTurns.push({
      index: i,
      role: i % 2 === 0 ? 'user' : 'assistant',
      content: branch
        ? 'parent: the conversation the child inherited context from'
        : `parent: turn ${i} of the source session before and after the branch`,
      timestamp: ts(-12 + i),
      depth: 0,
      entryType: 'text',
      sourceEntryRef: branch ? 'e_parent' : `e_parent_${i}`,
    })
  }
  contextTargetContent = {
    id: 'sess_context_target',
    harness: 'codex',
    startTime: ts(-12),
    endTime: ts(4),
    durationMins: 16,
    totalTokens: 30,
    tokensIn: 20,
    tokensOut: 10,
    turnCount: targetTurns.length,
    toolCallCount: 0,
    turns: targetTurns,
  }
  contextTargetDetail = {
    transcript: {
      id: contextTarget,
      local_id: contextTargetContent.id,
      model_provider: 'codex',
      visibility: 'public',
      title: 'the session the child inherited context from',
      description: null,
      project_name: 'native-provenance',
      content_hash: CONTEXT_ANCHOR_REVISION,
    },
    owner: profile('owner-demo', 'owner-demo'),
    enriched_shares: [],
    relationshipNavigation: [],
  }
}
const detail = {
  transcript: {
    id: ID,
    local_id: 'sess_demo_0001',
    visibility: 'public',
    title: TITLE_DIAGNOSTIC ? null : 'Verify sticky model attribution on the mounted Village transcript route',
    description: 'Host-integration boot fixture.',
    project_name: 'observed-model-contract',
  },
  owner: profile('owner-demo', 'owner-demo'),
  enriched_shares: [],
}
if (contextNavigation) detail.relationshipNavigation = contextNavigation

const send = (res, code, body) => {
  res.writeHead(code, {
    'content-type': 'application/json',
    'access-control-allow-origin': '*',
    'access-control-allow-headers': '*',
    'access-control-allow-methods': 'GET,POST,DELETE,OPTIONS',
  })
  res.end(body == null ? '' : JSON.stringify(body))
}

/** Whether a contributable row matches the page's search (q, on the title, case-insensitive). */
function matchesSearch(row, url) {
  const q = (url.searchParams.get('q') || '').toLowerCase()
  return !q || row.title.toLowerCase().includes(q)
}

/** Whether a contributable row matches the page's provider filter, when one is set. */
function matchesProvider(row, url) {
  const provider = url.searchParams.get('provider')
  return !provider || row.model_provider === provider
}

// Attestations created via the mock POST below, held in-memory for the life of the process —
// The review page's own corpus: the pending queue a curated collective's owner
// decides. Two projects, two publishers, and one submission started by another
// so the capture shows the project > branch > session grouping, the child
// disclosure, and a queue that is not one person's work.
const pendingShares = [
  {
    transcript_id: 'c0de0000-0000-4000-8000-000000000001',
    title: 'fix the redaction rule ordering',
    model_provider: 'claude-code',
    owner: profile('user-pat', 'pat-reviewer'),
    local_id: 'sess_ct0001',
    parent_session_id: null,
    parent_transcript_id: null,
    project_hash: 'b'.repeat(64),
    project_name: 'peasant',
    branch: 'main',
    shared_at: '2026-06-22T09:00:00Z',
  },
  {
    transcript_id: 'c0de0000-0000-4000-8000-000000000006',
    title: 'run the redaction fixtures again',
    model_provider: 'claude-code',
    owner: profile('user-pat', 'pat-reviewer'),
    local_id: 'sess_ct0001Child',
    parent_session_id: 'sess_ct0001',
    parent_transcript_id: 'c0de0000-0000-4000-8000-000000000001',
    project_hash: 'b'.repeat(64),
    project_name: 'peasant',
    branch: 'main',
    shared_at: '2026-06-22T10:00:00Z',
  },
  {
    transcript_id: 'c0de0000-0000-4000-8000-000000000002',
    title: 'draft the contribute tree page',
    model_provider: 'gemini-cli',
    owner: profile('user-pat', 'pat-reviewer'),
    local_id: 'sess_ct0002',
    parent_session_id: null,
    parent_transcript_id: null,
    project_hash: 'b'.repeat(64),
    project_name: 'peasant',
    branch: 'feature/contribute-tree',
    shared_at: '2026-06-23T09:00:00Z',
  },
  {
    transcript_id: 'c0de0000-0000-4000-8000-000000000005',
    title: 'widen the pending queue wire',
    model_provider: 'claude-code',
    owner: profile('user-sam', 'sam-contributor'),
    local_id: 'sess_ct0003',
    parent_session_id: null,
    parent_transcript_id: null,
    project_hash: 'c'.repeat(64),
    project_name: 'village',
    branch: 'main',
    shared_at: '2026-06-24T09:00:00Z',
  },
]

// enough for AttestButton's create-then-refetch flow to round-trip against a real REST shape.
const attestations = []

const server = createServer((req, res) => {
  const url = new URL(req.url, `http://localhost:${PORT}`)
  const p = url.pathname.replace(/^\/api\/v1/, '')
  if (req.method === HttpMethod.Options) return send(res, 204, null)
  console.log(`${req.method} ${url.pathname}`)
  if (req.method === HttpMethod.Get && p === `/transcripts/${ID}`) return send(res, 200, detail)
  if (req.method === HttpMethod.Get && p === `/transcripts/${ID}/content`) return send(res, 200, content)
  if (req.method === HttpMethod.Get && p === `/transcripts/${ID}/annotations`) return send(res, 200, { annotations: [] })
  // Bound to no pull request: the page shows no pull request list for it.
  if (req.method === HttpMethod.Get && p === `/transcripts/${ID}/pulls`) return send(res, 200, { pull_requests: [] })
  if (req.method === HttpMethod.Get && p === `/transcripts/${ID}/attestations`) return send(res, 200, attestations)
  // The context target behind the child's exact branch-point link, so a capture
  // can click the real link and land on the CURRENT target at the anchored turn.
  if (CONTEXT_NAV && req.method === HttpMethod.Get && p === `/transcripts/${CONTEXT_TARGET_ID}`) return send(res, 200, contextTargetDetail)
  if (CONTEXT_NAV && req.method === HttpMethod.Get && p === `/transcripts/${CONTEXT_TARGET_ID}/content`) return send(res, 200, contextTargetContent)
  if (CONTEXT_NAV && req.method === HttpMethod.Get && p === `/transcripts/${CONTEXT_TARGET_ID}/annotations`) return send(res, 200, { annotations: [] })
  if (CONTEXT_NAV && req.method === HttpMethod.Get && p === `/transcripts/${CONTEXT_TARGET_ID}/collectives`) return send(res, 200, { collectives: [] })
  // The contribute tree's own fixture ids (contributableResponse, above):
  // real turns + a tool call + a saved label, so the preview column's
  // capture shows actual content instead of a loading/not-found state. The
  // journey's home and project fixtures still name their transcripts `ct-*`
  // and open them through this mock, so both id forms are served.
  const ctMatch = /^\/transcripts\/(c0de0000-[0-9a-f-]+|ct-[a-z0-9-]+)(\/content|\/annotations)?$/.exec(p)
  if (req.method === HttpMethod.Get && ctMatch) {
    const [, ctId, suffix] = ctMatch
    if (suffix === '/content') return send(res, 200, previewTranscriptContent)
    if (suffix === '/annotations') return send(res, 200, previewAnnotations)
    return send(res, 200, previewTranscriptDetail(ctId))
  }
  if (req.method === HttpMethod.Post && p === `/transcripts/${ID}/attestations`) {
    let body = ''
    req.on('data', (chunk) => { body += chunk })
    req.on('end', () => {
      const { org_login, attestation_type, note } = JSON.parse(body || '{}')
      const created = {
        id: `attn-${attestations.length + 1}`,
        transcript_id: ID,
        org_login,
        attestation_type,
        note: note ?? null,
        created_at: new Date().toISOString(),
        attester: viewerProfile,
      }
      attestations.push(created)
      send(res, 201, created)
    })
    return
  }
  // The pull request page (#113): one attached attachment with a digest, plus
  // the caller's own attachment preference. The digest is the shape the backend
  // builds, so a capture shows real session/prompt/skill/commit rows.
  if (req.method === HttpMethod.Get && /^\/users\/me\/settings$/.test(p)) {
    return send(res, 200, { preview_before_attach: process.env.MOCK_PREVIEW_BEFORE_ATTACH === '0' ? false : true })
  }
  if (req.method === HttpMethod.Patch && p === '/users/me/settings') {
    let body = ''
    req.on('data', (chunk) => { body += chunk })
    req.on('end', () => {
      const parsed = JSON.parse(body || '{}')
      send(res, 200, { preview_before_attach: Boolean(parsed.preview_before_attach) })
    })
    return
  }
  const pullMatch = /^\/pulls\/([^/]+)\/([^/]+)\/(\d+)(\/confirm)?$/.exec(p)
  if (pullMatch) {
    const [, owner, name, number, confirm] = pullMatch
    const attached = req.method !== HttpMethod.Delete && confirm !== undefined
    // An empty digest only exists once the attachment is attached: a preview
    // always has at least one accepted transcript, so EMPTY_DIGEST serves the
    // state that can actually produce it.
    const state = req.method === HttpMethod.Delete ? 'detached' : attached || process.env.EMPTY_DIGEST === '1' ? 'attached' : 'preview'
    return send(res, 200, {
      attachment: {
        id: '7f3c1a2b-4d5e-4f60-8a9b-0c1d2e3f4a5b',
        owner,
        name,
        number: Number(number),
        head_sha: '0123456789abcdef0123456789abcdef01234567',
        // PULL_PRIVATE=1 serves a private repository, so the page's audience
        // statement can be captured naming the collective instead of everyone.
        is_private_repository: process.env.PULL_PRIVATE === '1',
        state,
        author: viewerProfile,
        requested_by: null,
        comment_id: state === VillagePullRequestAttachmentState.Attached ? 4242 : null,
        check_run_id: state === VillagePullRequestAttachmentState.Attached ? 77 : null,
        created_at: '2026-06-28T12:00:00Z',
        updated_at: '2026-06-28T12:00:00Z',
        confirmed_at: state === VillagePullRequestAttachmentState.Attached ? '2026-06-28T12:05:00Z' : null,
        detached_at: state === VillagePullRequestAttachmentState.Detached ? '2026-06-28T12:10:00Z' : null,
      },
      digest: {
        header: {
          sessionCount: 2,
          promptCount: 3,
          commitsCovered: 2,
          commitsTotal: 3,
          harness: 'claude-code',
          redactionLevel: 'standard',
          villageUrl: 'http://localhost:3000',
        },
        skills: [
          { name: 'commit', invocationCount: 2 },
          { name: 'review', invocationCount: 1 },
        ],
        // EMPTY_DIGEST=1 serves a digest with no rows left in it: every bound
        // prompt is gone, so the page must say so rather than render a shell.
        items: process.env.EMPTY_DIGEST === '1' ? [] : [
          { kind: 'session', transcriptId: '11111111-1111-1111-1111-111111111111', timestamp: '2026-06-28T11:00:00Z', text: 'session 1', promptCount: 2, commitCount: 1 },
          { kind: 'prompt', transcriptId: '11111111-1111-1111-1111-111111111111', timestamp: '2026-06-28T11:01:00Z', text: 'attach the prompts behind a pull request', ordinal: 1, turnIndex: 0 },
          { kind: 'commit', transcriptId: '11111111-1111-1111-1111-111111111111', timestamp: '2026-06-28T11:10:00Z', text: 'abc1234', commitSha: 'abc1234000000000000000000000000000000001', additions: 42, deletions: 7, filesChanged: 3 },
          { kind: 'session', transcriptId: '22222222-2222-2222-2222-222222222222', timestamp: '2026-06-28T12:00:00Z', text: 'session 2', promptCount: 1, commitCount: 1 },
          { kind: 'prompt', transcriptId: '22222222-2222-2222-2222-222222222222', timestamp: '2026-06-28T12:01:00Z', text: 'render the digest plainly until the component ships', ordinal: 2, turnIndex: 4 },
          { kind: 'skill', transcriptId: '22222222-2222-2222-2222-222222222222', timestamp: '2026-06-28T12:02:00Z', text: '/commit', args: '-m "render the digest"', turnIndex: 5 },
          // A long prompt carrying an unbroken token, so the capture shows the
          // clamp and the wrap rather than a row that happens to be short.
          { kind: 'prompt', transcriptId: '22222222-2222-2222-2222-222222222222', timestamp: '2026-06-28T12:03:00Z', text: 'please make the pull request page read the same way as the transcript viewer: the chain should show every session boundary, then each prompt in order, and each commit anchor with its change counts, and it must not overflow the panel when a prompt contains something long like https://github.com/peasant-labs/village/blob/0123456789abcdef0123456789abcdef01234567/frontend/src/app/pulls/%5Bowner%5D/%5Bname%5D/%5Bnumber%5D/page.tsx?plain=1#L120-L180 or a minified line of configuration, so clamp the preview and let the link carry the reader to the exact turn that produced it. This sentence repeats so the row is certainly longer than the clamp: the chain must stay complete while each prompt stays a readable preview, the chain must stay complete while each prompt stays a readable preview, the chain must stay complete while each prompt stays a readable preview, the chain must stay complete while each prompt stays a readable preview, the chain must stay complete while each prompt stays a readable preview, and the reader reaches the rest through the link.', ordinal: 3, turnIndex: 6 },
        ],
      },
      transcripts: [
        { transcript_id: '11111111-1111-1111-1111-111111111111', position: 0, previous_visibility: 'private', title: 'attachment lifecycle', session_start: '2026-06-28T11:00:00Z' },
        { transcript_id: '22222222-2222-2222-2222-222222222222', position: 1, previous_visibility: 'private', title: 'pull request page', session_start: '2026-06-28T12:00:00Z' },
        // Bound, but advertised by no digest item above: the capture exercises
        // the mark the page shows for a transcript the digest no longer lists.
        { transcript_id: '33333333-3333-3333-3333-333333333333', position: 2, previous_visibility: 'private', title: 'prompt request hint', session_start: '2026-06-28T13:00:00Z' },
      ],
      viewer_is_author: true,
    })
  }
  if (req.method === HttpMethod.Get && p === '/auth/me') return send(res, 200, user)
  if (req.method === HttpMethod.Get && p === '/auth/orgs') return send(res, 200, [{ org_id: 1, org_login: 'anthropic-labs', avatar_url: null, visible: true, fetched_at: '2026-06-28T12:00:00Z' }])
  if (req.method === HttpMethod.Get && p === '/collectives') return send(res, 200, groupsList)
  if (req.method === HttpMethod.Get && p === '/collectives/visible') return send(res, 200, visibleCollectives)
  if (req.method === HttpMethod.Get && p === '/users/me/collectives/contributions') return send(res, 200, { collectives: myCollectiveContributions })
  if (req.method === HttpMethod.Get && p === `/collectives/${groupId}`) return send(res, 200, groupDetail)
  if (req.method === HttpMethod.Get && p === `/collectives/${groupId}/my-shares`) {
    // The flat read sends no query and gets the share array; the paged read gets the list envelope.
    if (!url.searchParams.has('limit')) return send(res, 200, [])
    return send(res, 200, { items: [], page: 1, limit: Number(url.searchParams.get('limit')), totalItems: 0, ordinarySessionTotal: 0, helperThreadTotal: 0 })
  }
  if (req.method === HttpMethod.Get && p === `/collectives/${groupId}/repositories`) return send(res, 200, { repositories: [] })
  if (req.method === HttpMethod.Get && p === `/collectives/${groupId}/repositories/available`) {
    return send(res, 200, {
      repositories: [
        { owner: 'peasant-labs', name: 'village', is_private: false },
        { owner: 'peasant-labs', name: 'peasant', is_private: false },
        { owner: 'peasant-labs', name: 'schema', is_private: false },
      ],
    })
  }
  if (req.method === HttpMethod.Get && p === `/collectives/${groupId}/pending`) return send(res, 200, pendingShares)
  // The batch review decision. Every id is decided except a designated one,
  // so a capture can show BOTH outcomes the page has to render: rows that
  // leave the queue, and a row another reviewer already decided.
  if (req.method === HttpMethod.Patch && p === `/collectives/${groupId}/shares`) {
    let body = ''
    req.on('data', (chunk) => { body += chunk })
    req.on('end', () => {
      const { transcript_ids } = JSON.parse(body || '{}')
      const ids = transcript_ids || []
      send(res, 200, {
        decided: ids.filter((id) => id !== ALREADY_DECIDED_ID),
        already_decided: ids.filter((id) => id === ALREADY_DECIDED_ID),
      })
    })
    return
  }
  if (req.method === HttpMethod.Get && p === `/collectives/${groupId}/transcripts`) return send(res, 200, { transcripts: groupDetail.transcripts })
  if (req.method === HttpMethod.Get && p === `/collectives/${groupId}/settings`) return send(res, 200, groupDetail)
  if (req.method === HttpMethod.Post && p === '/__mock/selection-reset') {
    selectionAnswered = false
    return send(res, 200, { selection_answer: SELECTION_ANSWER })
  }
  // The contribute page's paged reads, all derived from contributableResponse:
  // the project list, one project's families (every row a root here), and
  // the "select all" snapshot of a project's selectable rows. All three apply
  // the page's search (q, on the title) and provider filter the same way, so a
  // select-all after a search selects only the rows the page shows.
  if (req.method === HttpMethod.Get && p === `/collectives/${groupId}/contributable/projects`) {
    const searched = contributableResponse.transcripts.filter((t) => matchesSearch(t, url))
    const rows = searched.filter((t) => matchesProvider(t, url))
    const byProject = new Map()
    for (const t of rows) {
      const entry = byProject.get(t.project_hash) ?? {
        project_hash: t.project_hash,
        project_display_name: t.project_display_name,
        project_name_source: t.project_name_source,
        matching_count: 0,
        selectable_count: 0,
      }
      entry.matching_count += 1
      if (!t.already_shared) entry.selectable_count += 1
      byProject.set(t.project_hash, entry)
    }
    const providers = new Map()
    // The provider facet counts the searched rows before the provider filter,
    // so choosing one provider still lists the others to switch to.
    for (const t of searched) providers.set(t.model_provider, (providers.get(t.model_provider) ?? 0) + 1)
    const projects = [...byProject.values()]
    return send(res, 200, {
      has_more: false,
      matching_total: rows.length,
      selectable_total: projects.reduce((sum, entry) => sum + entry.selectable_count, 0),
      providers: [...providers].map(([provider, count]) => ({ provider, count })),
      projects,
    })
  }
  if (req.method === HttpMethod.Get && p === `/collectives/${groupId}/contributable` && url.searchParams.get('view') === 'paged') {
    const projectHash = url.searchParams.get('project_hash')
    const rows = contributableResponse.transcripts.filter(
      (t) => t.project_hash === projectHash && matchesSearch(t, url) && matchesProvider(t, url),
    )
    return send(res, 200, {
      group_id: groupId,
      has_more: false,
      items: rows.map((t) => ({ root: { transcript: t }, helpers: [] })),
    })
  }
  if (req.method === HttpMethod.Get && p === `/collectives/${groupId}/contributable` && url.searchParams.get('view') === 'snapshot') {
    const projectHash = url.searchParams.get('project_hash')
    const records = contributableResponse.transcripts
      .filter((t) => t.project_hash === projectHash && !t.already_shared && matchesSearch(t, url) && matchesProvider(t, url))
      .map(({ id, title, project_hash, visibility }) => ({ id, title, project_hash, visibility }))
    return send(res, 200, { group_id: groupId, project_hash: projectHash, count: records.length, records })
  }
  if (req.method === HttpMethod.Get && p === `/collectives/${groupId}/contributable`) return send(res, 200, contributableResponse)
  if (req.method === HttpMethod.Post && p === `/collectives/${groupId}/shares`) {
    let body = ''
    req.on('data', (chunk) => { body += chunk })
    req.on('end', () => {
      const { project_hash, transcript_ids } = JSON.parse(body || '{}')
      // Artificial delay so the contribute page's progress bar has a real,
      // screenshot-able "in flight" window instead of settling before the
      // browser paints a frame -- a real backend round-trip has this window
      // too, an instant mock just doesn't reproduce it by default.
      setTimeout(() => {
        send(res, 200, {
          project_hash,
          shared: (transcript_ids || []).map((id) => ({ transcript_id: id, status: 'approved' })),
          already_shared: [],
        })
      }, 1200)
    })
    return
  }
  if (req.method === HttpMethod.Post && p === `/collectives/${groupId}/shares/selection`) {
    let body = ''
    req.on('data', (chunk) => { body += chunk })
    req.on('end', () => {
      const { project_hash, transcript_ids = [] } = JSON.parse(body || '{}')
      // The same in-flight window as the project write above, so the
      // progress bar and its stop control can be captured mid-run.
      setTimeout(() => {
        // MOCK_SELECTION_ANSWER=mixed answers the run's first request with one
        // of each outcome: the first session contributed and awaiting
        // approval, the second already contributed, the rest left unnamed (so
        // the page reports them unconfirmed and offers a retry). Every later
        // request, the retry included, contributes everything it sends.
        if (SELECTION_ANSWER === SelectionAnswer.Mixed && !selectionAnswered) {
          selectionAnswered = true
          return send(res, 200, {
            project_hash,
            shared: transcript_ids.slice(0, 1).map((id) => ({ transcript_id: id, status: 'pending' })),
            already_shared: transcript_ids.slice(1, 2),
          })
        }
        send(res, 200, {
          project_hash,
          shared: transcript_ids.map((id) => ({ transcript_id: id, status: 'approved' })),
          already_shared: [],
        })
      }, 1200)
    })
    return
  }
  if (req.method === HttpMethod.Get && p === '/transcripts') return send(res, 200, shareableTranscriptListResponse)
  // /me (and anything else) → 401: an unauthenticated viewer still renders the transcript (auth only
  // gates the per-turn ACTIONS, not the render).
  return send(res, 401, { error: 'unauthenticated (mock)' })
})

// Fail closed on a taken port. A mock that logged the failure and stayed up
// would leave every later capture pointed at WHATEVER already owns the port -
// a different fixture, or another worktree's server - and the images would
// look plausible while showing the wrong thing.
server.on('error', (err) => {
  if (err.code === 'EADDRINUSE') {
    console.error(
      `ERROR [mock-rest.mjs] port ${PORT} is already in use.\n` +
        `  why: another process is listening there, so this mock never bound.\n` +
        `  means: a capture pointed at this port would screenshot that other process's data.\n` +
        `  fix: stop the process holding the port, or set MOCK_REST_PORT to a free one.`,
    )
  } else {
    console.error(`ERROR [mock-rest.mjs] could not listen on ${PORT}: ${err.message}`)
  }
  process.exit(1)
})
server.listen(PORT, () => console.log(`mock-rest: serving transcript "${ID}" on http://localhost:${PORT}/api/v1 (point NEXT_PUBLIC_API_URL here)`))

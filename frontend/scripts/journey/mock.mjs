/* Composed journey mock: one command, one port, no env.
 *
 * Composes the explore browse fixtures (in-process, imported from
 * scripts/visual/mock-rest-explore.mjs) with the project-page fixtures
 * (in-process, from scripts/journey/lib/project-fixtures.mjs), the home and
 * settings fixtures (in-process, from scripts/journey/lib/home-fixtures.mjs) and the
 * transcript-detail fixtures (spawned from scripts/visual/mock-rest.mjs behind
 * an internal port). Journeys therefore need no per-area mock selection and no
 * port matrix; `pnpm journey` is the whole interface.
 *
 * Scenario control: POST /__mock/scenario {"name":"..."} lets a journey declare
 * the world it needs without an env var or a restart. Today:
 *   default              - the composed fixtures as-is, signed in as alice-dev
 *   empty                - the browse list and the home list answer with no rows
 *                          (empty-state journeys)
 *   signed-out           - `/auth/me` refuses, so the app treats the visitor as signed
 *                          out (the sign-in journey) whatever cookie the browser holds
 *   no-keys              - peasant is signed in on no computer (the settings page)
 *   pull-request-reader  - the pull request page is served to a reviewer once
 *                          attached, rather than to its author as a preview
 *   curated-owner        - the viewer's own collective is curated and two sessions
 *                          wait for their approval (lib/collective-fixtures.mjs)
 *   signed-out-public-collective - signed out, and the collective the viewer has
 *                          not joined is public, so it reads with no account
 *   signed-out-public-collective-paged - as signed-out-public-collective, but the
 *                          server's total is larger than the rows it sends
 *   signed-out-public-collective-empty - as signed-out-public-collective, but the
 *                          server's answer holds no row the reader can open
 *   positioned           - `/schema/version` advertises positioned reads, and the
 *                          positioned transcripts (lib/positioned-transcript-fixtures.mjs)
 *                          answer them; the curated collective's review queue lists
 *                          the preview transcript. Without a positioned scenario
 *                          nothing is advertised, so every other journey reads the
 *                          whole document.
 *   positioned-revoked   - as positioned, but every read of the positioned transcripts
 *                          answers 404, as after the reader's access was revoked
 *   positioned-withheld  - as positioned, with the owner, project and branch withheld
 *                          by the server's anonymous projection
 *
 * Setting any scenario also puts the collectives world back as it started.
 *   default           - the composed fixtures as-is
 *   empty             - the browse list answers with no rows (empty-state journeys)
 *   transcript-owner  - `GET /collectives` answers with the owner's collectives, the
 *                       pool the transcript page's `manage access` picker offers
 *   viewer-in-org     - `GET /auth/orgs` answers one visible org (`acme`), so the
 *                       new-collective dialog's org picker has one to offer
 * Setting any scenario restores the owned transcript's audience
 * (lib/transcript-fixtures.mjs), so each journey starts from the same readers.
 *
 * The transcript half is proxied rather than imported because its contract
 * fixtures are large and stateful; proxying keeps it byte-for-byte the mock the
 * Puppeteer shoots already trust.
 */
import { createServer, request as httpRequest } from 'node:http'
import { spawn } from 'node:child_process'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { handleExploreRequest } from '../visual/mock-rest-explore.mjs'
import { handleProjectRequest } from './lib/project-fixtures.mjs'
import {
  applyCollectivePageScenario,
  handleCollectivePageRequest,
  handleCollectiveTranscriptRequest,
  handleCollectiveRequest,
  handleNewCollectiveRequest,
  resetCollectiveWorld,
} from './lib/collective-fixtures.mjs'
import { handleHomeRequest } from './lib/home-fixtures.mjs'
import {
  OWNED_TRANSCRIPT,
  handleOwnedTranscriptRequest,
  resetOwnedTranscript,
} from './lib/transcript-fixtures.mjs'
import { handlePullRequestRequest } from './lib/pull-request-fixtures.mjs'
import { demoContributionContentPath, handleDemoContributionRequest, resetDemoContributions } from './lib/demo-contribution-fixtures.mjs'
import { handleLongDemoRequest, resetLongDemo } from './lib/long-transcript-demo.mjs'
import { handlePositionedRequest, PositionedWorld } from './lib/positioned-transcript-fixtures.mjs'

const PORT = Number(process.env.MOCK_REST_PORT || 8799)
const TRANSCRIPT_PORT = Number(process.env.JOURNEY_TRANSCRIPT_PORT || PORT + 1)
const TRANSCRIPT_SCRIPT = join(dirname(fileURLToPath(import.meta.url)), '..', 'visual', 'mock-rest.mjs')

let scenario = 'default'
/** The positioned world each positioned scenario answers in; any other scenario advertises nothing. */
const POSITIONED_SCENARIOS = {
  positioned: PositionedWorld.Served,
  'positioned-revoked': PositionedWorld.Revoked,
  'positioned-withheld': PositionedWorld.Withheld,
}
if (process.env.MOCK_DEMO_ATTACHMENTS === '1') applyCollectivePageScenario('curated-owner')

const send = (res, code, body) => {
  res.writeHead(code, {
    'content-type': 'application/json',
    'access-control-allow-origin': '*',
    'access-control-allow-headers': '*',
    'access-control-allow-methods': 'GET,POST,PATCH,DELETE,OPTIONS',
  })
  res.end(body == null ? '' : JSON.stringify(body))
}

const readBody = (req) =>
  new Promise((resolve) => {
    let data = ''
    req.on('data', (chunk) => { data += chunk })
    req.on('end', () => resolve(data))
  })

const proxyToTranscript = (req, res, path = req.url) => {
  const upstream = httpRequest(
    {
      hostname: '127.0.0.1',
      port: TRANSCRIPT_PORT,
      path,
      method: req.method,
      headers: req.headers,
    },
    (up) => {
      res.writeHead(up.statusCode || 502, up.headers)
      up.pipe(res)
    },
  )
  upstream.on('error', () => send(res, 502, { error: 'transcript mock unavailable' }))
  req.pipe(upstream)
}

const transcriptIsUp = () =>
  new Promise((resolve) => {
    const probe = httpRequest(
      { hostname: '127.0.0.1', port: TRANSCRIPT_PORT, path: '/api/v1/transcripts/demo', method: 'GET' },
      (resp) => { resp.resume(); resolve(true) },
    )
    probe.on('error', () => resolve(false))
    probe.end()
  })

const waitForTranscript = async (timeoutMs = 15000) => {
  const started = Date.now()
  while (Date.now() - started < timeoutMs) {
    if (await transcriptIsUp()) return true
    await new Promise((resolve) => setTimeout(resolve, 150))
  }
  return false
}

const transcript = spawn(process.execPath, [TRANSCRIPT_SCRIPT], {
  env: { ...process.env, MOCK_REST_PORT: String(TRANSCRIPT_PORT) },
  stdio: ['ignore', 'ignore', 'inherit'],
})
const stop = () => { try { transcript.kill('SIGTERM') } catch { /* already gone */ } }
process.on('exit', stop)

if (!(await waitForTranscript())) {
  console.error(`ERROR [journey mock] the transcript-detail mock never answered on 127.0.0.1:${TRANSCRIPT_PORT}.`)
  stop()
  process.exit(2)
}

const server = createServer(async (req, res) => {
  const url = new URL(req.url, `http://localhost:${PORT}`)
  const path = url.pathname.replace(/^\/api\/v1/, '')
  if (req.method === 'OPTIONS') return send(res, 204, null)

  if (path === '/__mock/scenario') {
    if (req.method === 'GET') return send(res, 200, { scenario })
    if (req.method === 'POST') {
      const body = await readBody(req)
      try {
        scenario = JSON.parse(body || '{}').name || scenario
        resetOwnedTranscript()
      } catch {
        return send(res, 400, { error: 'invalid JSON body' })
      }
      // Setting a scenario starts the collectives over, so one journey's
      // links and settings writes never reach the next.
      resetCollectiveWorld()
      resetDemoContributions()
      resetLongDemo()
      // A positioned world reviews the curated collective's queue, whose first
      // submission is the positioned preview transcript.
      const collectiveScenario = scenario in POSITIONED_SCENARIOS ? 'curated-owner' : scenario
      applyCollectivePageScenario(process.env.MOCK_DEMO_ATTACHMENTS === '1' && scenario === 'default' ? 'curated-owner' : collectiveScenario)
      return send(res, 200, { scenario })
    }
  }

  if ((scenario === 'signed-out' || scenario === 'signed-out-public-collective' || scenario === 'signed-out-public-collective-empty' || scenario === 'signed-out-public-collective-paged') && req.method === 'GET' && path === '/auth/me') {
    return send(res, 401, { error: 'not signed in' })
  }

  if (scenario in POSITIONED_SCENARIOS && (await handlePositionedRequest(req, res, POSITIONED_SCENARIOS[scenario]))) return

  // This scenario owns the transcript owner's membership list as well as the
  // transcript routes. Resolve it before the generic home membership fixture.
  if (scenario === 'transcript-owner' && handleOwnedTranscriptRequest(req, res, { ownerGroups: true })) return

  if (await handleLongDemoRequest(req, res)) return

  const demoContent = demoContributionContentPath(path)
  if (demoContent && req.method === 'GET') return proxyToTranscript(req, res, demoContent)
  if (await handleDemoContributionRequest(req, res)) return

  // The signed-in person's own home and settings reads, including the
  // owner-scoped list, which answers its own `empty` scenario.
  if (await handleHomeRequest(req, res, scenario)) return

  if (scenario === 'empty' && req.method === 'GET' && path === '/transcripts') {
    return send(res, 200, { transcripts: [], total: 0, agent_total: 0, page: 1, per_page: 25, next_items: [] })
  }

  // The owned transcript: its turns are the transcript mock's own content, and
  // the fixture serves its metadata, audience, pull requests and share routes.
  if (req.method === 'GET' && path === `/transcripts/${OWNED_TRANSCRIPT.id}/content`) {
    return proxyToTranscript(req, res, OWNED_TRANSCRIPT.contentPath)
  }
  if (handleOwnedTranscriptRequest(req, res, { ownerGroups: false })) return

  // Creating a collective, joining one and adding people (the new-collective
  // dialog and /discover) answer before the collective reads.
  if (handleNewCollectiveRequest(req, res, scenario)) return

  // Retained contribution withdrawals belong to the collective fixture,
  // before the generic transcript proxy claims that route.
  if (handleCollectivePageRequest(req, res)) return
  // A transcript of a public collective answers here, before
  // the generic transcript proxy, which knows no collective.
  if (handleCollectiveTranscriptRequest(req, res, proxyToTranscript)) return
  if (handleCollectiveRequest(req, res)) return

  // The pull request fixture owns its pull request and the reads of its own
  // transcripts, which are not `ct-*` ids, so it answers before the proxy.
  if (handlePullRequestRequest(req, res, scenario)) return

  // Transcript detail and its subroutes go to the transcript mock; the list
  // (`/transcripts`, exact) stays with the explore half.
  if (path.startsWith('/transcripts/')) return proxyToTranscript(req, res)

  // The project fixture owns the project route and its own project-scoped
  // grouped helper read; it declines the plain browse list.
  if (handleProjectRequest(req, res)) return

  if (handleExploreRequest(req, res)) return
  return send(res, 404, { error: `no mock route for ${req.method} ${url.pathname}` })
})

server.on('error', (err) => {
  if (err.code === 'EADDRINUSE') {
    console.error(
      `ERROR [journey mock] port ${PORT} is already in use; a stale server is serving there. ` +
      `Kill it (pkill -f 'scripts/journey/mock.mjs') or set MOCK_REST_PORT to a free port.`,
    )
    stop()
    process.exit(2)
  }
  throw err
})

server.listen(PORT, () => {
  console.log(`journey mock: browse + transcript fixtures on http://localhost:${PORT}/api/v1 (transcript on :${TRANSCRIPT_PORT})`)
})

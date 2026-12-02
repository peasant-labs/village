/* Where the evidence job finds each screenshot and clip that report.json records,
 * which test attempts and media each journey posts, how ffmpeg is located, and
 * how each workflow run block is formatted.
 *
 * The journey job runs inside the Playwright container, so report.json records
 * container paths (/__w/<repo>/<repo>/frontend/scripts/journey/.artifacts/...).
 * The evidence job runs on the host and downloads the artifact into its own
 * directory (such as notes/). Both direct local paths and re-rooted container
 * paths are confined strictly inside artifactsDir (and verified via realpathSync
 * and statSync by default) so untrusted report.json entries cannot probe or
 * read directories, symlinks, or files outside the downloaded artifact directory.
 *
 * The cases live in testdata/evidence-paths.yaml.
 */
import { execFileSync } from 'node:child_process'
import { existsSync, readdirSync, realpathSync, statSync } from 'node:fs'
import { homedir } from 'node:os'
import { basename, isAbsolute, join, relative, resolve, sep } from 'node:path'

const IMAGE = 'image/png'
const VIDEO = 'video/webm'
// Playwright records the test's own page as video.webm and each later page, such
// as the blank page axe opens, as video-1.webm, video-2.webm and so on.
const PAGE_CLIP = 'video.webm'
const DEFAULT_ARTIFACTS_SEGMENT = '/.artifacts/'
const DEFAULT_THEMES = Object.freeze(['dark', 'light'])

export const PLAYWRIGHT_STATUS = Object.freeze({
  passed: 'passed',
  failed: 'failed',
  timedOut: 'timedOut',
  skipped: 'skipped',
  interrupted: 'interrupted',
})

export const isFailedStatus = (status) =>
  Boolean(status) && status !== PLAYWRIGHT_STATUS.passed && status !== PLAYWRIGHT_STATUS.skipped

export const isSkippedStatus = (status) => status === PLAYWRIGHT_STATUS.skipped

const withinDir = (dir, target) => {
  const rel = relative(dir, target)
  return rel !== '' && rel !== '..' && !rel.startsWith(`..${sep}`) && !isAbsolute(rel)
}

// The local file a recorded attachment path names inside artifactsDir, or null
// when it is missing, not a regular file, or resolves outside artifactsDir.
export const resolveAttachmentPath = (
  recorded,
  artifactsDir,
  exists = existsSync,
  realpath = realpathSync,
  isFile = realpath ? (p) => statSync(p).isFile() : null,
) => {
  if (typeof recorded !== 'string' || !recorded || typeof artifactsDir !== 'string' || !artifactsDir) return null
  const root = resolve(artifactsDir)
  const tried = new Set()

  const acceptCandidate = (candidate) => {
    const resolved = resolve(candidate)
    if (!withinDir(root, resolved)) return null
    if (tried.has(resolved)) return null
    tried.add(resolved)
    if (!exists(resolved)) return null
    if (realpath) {
      try {
        const realRoot = realpath(root)
        const realTarget = realpath(resolved)
        if (!withinDir(realRoot, realTarget)) return null
        if (isFile && !isFile(realTarget)) return null
      } catch {
        return null
      }
    }
    return resolved
  }

  if (isAbsolute(recorded)) {
    const direct = acceptCandidate(recorded)
    if (direct) return direct
  }

  const dirName = basename(root)
  const segments = [...new Set([DEFAULT_ARTIFACTS_SEGMENT, ...(dirName ? [`/${dirName}/`] : [])])]
  for (const segment of segments) {
    const at = recorded.lastIndexOf(segment)
    if (at < 0) continue
    const rerooted = acceptCandidate(resolve(root, recorded.slice(at + segment.length)))
    if (rerooted) return rerooted
  }
  return null
}

// One record per test, in report order: the test, its first screenshot that
// resolves, and the clip of its own page (else the first clip that resolves).
// `listed` counts the media attachments that name a file and `resolved` how many
// of those are on disk. `problem` is the note for the job annotations and the
// comment when the report lists media and none of it resolves.
export const collectMedia = (
  tests,
  artifactsDir,
  exists = existsSync,
  realpath = realpathSync,
  isFile = realpath ? (p) => statSync(p).isFile() : null,
) => {
  let listed = 0
  let resolved = 0
  const media = tests.map((test) => {
    const found = { [IMAGE]: [], [VIDEO]: [] }
    for (const a of test.attachments || []) {
      if (!Object.hasOwn(found, a.contentType) || !a.path) continue
      listed++
      const local = resolveAttachmentPath(a.path, artifactsDir, exists, realpath, isFile)
      if (!local) continue
      resolved++
      found[a.contentType].push(local)
    }
    const clips = found[VIDEO]
    return {
      test,
      image: found[IMAGE][0] ?? null,
      video: clips.find((p) => basename(p) === PAGE_CLIP) ?? clips[0] ?? null,
    }
  })
  const problem =
    listed && !resolved ? `no screenshots or clips: the report lists ${listed}, but none of them is in the downloaded artifact.` : null
  return { listed, resolved, problem, media }
}

// Walk Playwright's JSON report recursively, selecting each test's final retry
// attempt so flaky retries that pass on retry report their passing outcome.
export const walkTests = (report) => {
  const tests = []
  const walk = (suite) => {
    for (const spec of suite.specs || []) {
      for (const t of spec.tests || []) {
        const results = t.results || []
        let status
        let attachments = []
        if (results.length > 0) {
          const result = results[results.length - 1]
          status = result.status
          attachments = result.attachments || []
        } else {
          status =
            t.status === PLAYWRIGHT_STATUS.skipped || t.expectedStatus === PLAYWRIGHT_STATUS.skipped
              ? PLAYWRIGHT_STATUS.skipped
              : undefined
        }
        tests.push({
          title: spec.title,
          file: spec.file,
          project: t.projectName,
          status,
          attachments,
        })
      }
    }
    for (const child of suite.suites || []) walk(child)
  }
  for (const suite of report?.suites || []) walk(suite)
  return tests
}

const defaultCanExec = (bin) => {
  try {
    execFileSync(bin, ['-version'], { stdio: 'ignore' })
    return true
  } catch {
    return false
  }
}

// Locate Playwright's bundled ffmpeg first, then fall back to system ffmpeg on PATH.
export const findFfmpeg = ({
  env = process.env,
  home = homedir(),
  exists = existsSync,
  readdir = readdirSync,
  canExec = defaultCanExec,
} = {}) => {
  const roots = [env.PLAYWRIGHT_BROWSERS_PATH, home ? join(home, '.cache', 'ms-playwright') : null].filter(Boolean)
  for (const root of roots) {
    if (!exists(root)) continue
    let entries
    try {
      entries = readdir(root, { withFileTypes: true })
    } catch {
      continue
    }
    for (const entry of entries) {
      if (!entry.isDirectory() || !entry.name.startsWith('ffmpeg-')) continue
      for (const name of ['ffmpeg-linux', 'ffmpeg']) {
        const candidate = join(root, entry.name, name)
        if (exists(candidate)) return candidate
      }
    }
  }
  return canExec('ffmpeg') ? 'ffmpeg' : null
}

export const deriveLabels = (media) => [...new Set(media.map((m) => m.label))]

export const deriveThemes = (media) => {
  const seen = [...new Set(media.map((m) => m.theme).filter(Boolean))]
  if (!seen.length) return [...DEFAULT_THEMES]
  const ordered = DEFAULT_THEMES.filter((t) => seen.includes(t))
  for (const t of seen.sort()) {
    if (!ordered.includes(t)) ordered.push(t)
  }
  return ordered
}

export const findMediaCell = (media, label, theme) => media.find((m) => m.label === label && m.theme === theme)

export const formatProblemNote = (problem) => (problem ? ['', `**${problem}**`] : [])

export const formatFailingLines = (failed) =>
  failed.length ? ['', 'Failing:', ...failed.map((f) => `- [${f.project}] ${f.title}`)] : []

// The body of one run: a title with the run/commit, then one collapsible block
// per journey. Failed journeys render expanded (`<details open>`); passing
// journeys start collapsed. The summary text is an H3, and the body holds four
// media blocks, each alone in its own paragraph so GitHub embeds images and
// renders clips as players.
export const buildRunContent = ({
  media,
  failed = [],
  labels = deriveLabels(media),
  themes = deriveThemes(media),
  problem = null,
  runId,
  runUrl,
  sha7,
  imageUrls,
  videoUrls,
}) => {
  const lines = [
    `# journey results: ${failed.length ? `${failed.length} failed` : 'all passed'}`,
    '',
    runUrl ? `workflow run: [${runId}](${runUrl})` : 'workflow run: unknown',
    `commit: ${sha7}`,
    ...formatProblemNote(problem),
    ...formatFailingLines(failed),
  ]
  for (const l of labels) {
    const ok = !media.filter((m) => m.label === l).some((m) => isFailedStatus(m.status))
    lines.push('', `<h3>${l} — ${ok ? 'passed' : 'failed'}</h3>`, ok ? '<details>' : '<details open>', '<summary>validation media</summary>', '', '---', '')
    for (const theme of themes) {
      const m = findMediaCell(media, l, theme)
      const imgUrl = m?.image ? imageUrls?.get(m.image) : null
      if (imgUrl) lines.push(`![${theme}](${imgUrl})`, '')
      const vidUrl = m?.video ? videoUrls?.get(m.video) : null
      if (vidUrl) lines.push(`[clip](${vidUrl})`, '')
    }
    lines.push('', '</details>', '', '---')
  }
  return lines.join('\n')
}

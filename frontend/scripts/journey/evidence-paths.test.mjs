/* Where the evidence job finds each screenshot and clip that report.json records.
 *
 * Drives the same functions ci-post-evidence.mjs uses. The cases live in
 * testdata/evidence-paths.yaml (never inline here); each case names the files that
 * exist, so the fixture runs the same on any machine. One case also runs through
 * collectMedia against the real filesystem, the check the posting script gets by
 * default.
 */
import { execFileSync } from 'node:child_process'
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import YAML from 'yaml'
import {
  buildRunContent,
  collectMedia,
  findFfmpeg,
  isFailedStatus,
  isSkippedStatus,
  resolveAttachmentPath,
  walkTests,
} from './evidence-paths.mjs'

const here = dirname(fileURLToPath(import.meta.url))
const fixture = YAML.parse(readFileSync(join(here, 'testdata/evidence-paths.yaml'), 'utf8'))

// An existence check over the case's files that records every path it is asked about.
const existsIn = (present, probed = []) => {
  const files = new Set(present)
  return (path) => {
    probed.push(path)
    return files.has(path)
  }
}

describe('evidence path fixtures', () => {
  it('carry every required case by name, each with a reason', () => {
    const groups = [
      [fixture.requiredPathCases, fixture.pathCases],
      [fixture.requiredReportCases, fixture.reportCases],
      [fixture.requiredWalkCases, fixture.walkCases],
      [fixture.requiredStatusCases, fixture.statusCases],
      [fixture.requiredFfmpegCases, fixture.ffmpegCases],
      [fixture.requiredRenderCases, fixture.renderCases],
      [fixture.requiredRealFsCases, fixture.realFsCases],
    ]
    for (const [required, cases] of groups) {
      expect(Array.isArray(required)).toBe(true)
      expect(Array.isArray(cases)).toBe(true)
      expect(new Set(required).size).toBe(required.length)
      const names = cases.map((c) => c.name)
      expect(new Set(names).size).toBe(names.length)
      expect([...names].sort()).toEqual([...required].sort())
      for (const c of cases) expect(c.why?.trim(), `${c.name} has no why`).toBeTruthy()
    }
    for (const c of fixture.pathCases) expect(Array.isArray(c.probed), `${c.name} has no probed list`).toBe(true)
    expect(fixture.cliSmokeCase?.why?.trim(), 'cliSmokeCase has no why').toBeTruthy()
  })
})

describe('resolveAttachmentPath', () => {
  for (const c of fixture.pathCases) {
    it(c.name, () => {
      const probed = []
      const got = resolveAttachmentPath(c.recorded, c.artifactsDir ?? fixture.artifactsDir, existsIn(c.present, probed), null)
      expect(got).toBe(c.want)
      expect(probed).toEqual(c.probed)
    })
  }

  for (const c of fixture.realFsCases) {
    it(c.name, () => {
      const root = mkdtempSync(join(tmpdir(), 'evidence-realfs-'))
      try {
        for (const d of c.dirs ?? []) mkdirSync(join(root, d), { recursive: true })
        for (const f of c.files ?? []) {
          const fp = join(root, f)
          mkdirSync(dirname(fp), { recursive: true })
          writeFileSync(fp, '')
        }
        for (const s of c.symlinks ?? []) symlinkSync(join(root, s.target), join(root, s.link))
        const artifactsDir = join(root, c.dirName)
        const recorded = join(root, c.recordedRel)
        const want = c.wantRel ? join(root, c.wantRel) : null
        const got = c.useCustomExists
          ? resolveAttachmentPath(recorded, artifactsDir, (p) => existsSync(p))
          : resolveAttachmentPath(recorded, artifactsDir)
        expect(got).toBe(want)
      } finally {
        rmSync(root, { recursive: true, force: true })
      }
    })
  }
})

describe('the journey workflow failure gate', () => {
  it('collects both evidence artifacts and posts through the reviewed comment job', () => {
    const workflow = YAML.parse(readFileSync(join(here, '../../../.github/workflows/journey.yml'), 'utf8'))
    const steps = workflow.jobs.journey.steps
    const catalog = steps.find((step) => step.id === 'journey')
    expect(catalog, 'the catalog step is the one whose outcome is re-raised').toBeTruthy()
    expect(catalog['continue-on-error'], 'the catalog step continues only so its evidence is collected').toBe(true)

    const uploads = steps
      .filter((step) => step.uses?.startsWith('actions/upload-artifact'))
      .map((step) => ({ name: step.with?.name, index: steps.indexOf(step) }))
    expect(uploads.map((upload) => upload.name)).toEqual(
      expect.arrayContaining(['journey-artifacts', 'collectives-built']),
    )

    const built = steps.findIndex((step) => step.name === 'Verify built collective routes and legacy redirects')
    expect(built, 'the built-route check runs in this job').toBeGreaterThanOrEqual(0)
    expect(steps[built]['continue-on-error'], 'a built-route failure fails the job directly').toBeUndefined()

    const gate = steps[steps.length - 1]
    // Exact condition and command: a trailing `&& false`, a comment-only run or
    // a no-op must not satisfy the guard. Only non-semantic whitespace is
    // normalized, so a folded YAML scalar reads the same.
    const condition = (value) => String(value ?? '').replace(/\s+/g, ' ').trim()
    expect(condition(gate.if), 'the gate re-raises the catalog outcome').toBe("always() && steps.journey.outcome != 'success'")
    expect(String(gate.run ?? '').trim(), 'the gate exits non-zero').toBe('exit 1')
    for (const upload of uploads) expect(steps.length - 1, `${upload.name} is uploaded before the gate`).toBeGreaterThan(upload.index)
    expect(built, 'the built-route check runs before the gate').toBeLessThan(steps.length - 1)

    const evidence = workflow.jobs.evidence.steps
    const checkout = evidence.find((step) => step.uses?.startsWith('actions/checkout'))
    expect(checkout?.with?.path, 'the reviewed script is isolated from the evidence data').toBe('reviewed')
    expect(condition(checkout?.with?.ref), 'the reviewed script comes from the default branch').toBe('${{ github.event.repository.default_branch }}')
    const download = evidence.find((step) => step.uses?.startsWith('actions/download-artifact'))
    expect(download?.with?.name, 'the evidence artifact is the download').toBe('journey-artifacts')
    expect(download?.with?.path, 'the evidence data is disjoint from the reviewed checkout').toBe('notes')
    const mint = evidence.find((step) => step.id === 'bot')
    expect(mint?.with?.['permission-contents'], 'the comment token cannot write contents').toBe('read')
    expect(mint?.with?.['permission-issues'], 'the comment token can write issues').toBe('write')
    expect(mint?.with?.['permission-pull-requests'], 'the comment token can write pull requests').toBe('write')
    const post = evidence.find((step) => step.name === 'Post evidence')
    expect(post?.env?.EVIDENCE_DIR, 'the reviewed script reads the downloaded directory').toBe('notes')
    expect(String(post?.run ?? '').trim(), 'the comment job runs only the reviewed script').toBe('node reviewed/frontend/scripts/journey/ci-post-evidence.mjs')
    expect(evidence.some((step) => step['continue-on-error'] != null), 'a failed evidence post is never hidden').toBe(false)
  })
})

describe('collectMedia', () => {
  for (const c of fixture.reportCases) {
    it(c.name, () => {
      const got = collectMedia(c.tests, fixture.artifactsDir, existsIn(c.present), null)
      got.media.forEach((m, i) => expect(m.test).toBe(c.tests[i]))
      const media = got.media.map(({ image, video }) => ({ image, video }))
      expect({ ...got, media }).toEqual(c.want)
    })
  }

  it('checks the real filesystem when no check is passed', () => {
    const c = fixture.pathCases.find((x) => x.name === 'container-path-re-roots-to-local')
    expect(c.artifactsDir, 'the case must use the shared artifacts directory').toBeUndefined()
    const root = mkdtempSync(join(tmpdir(), 'evidence-paths-'))
    try {
      const artifactsDir = join(root, '.artifacts')
      const local = join(artifactsDir, c.want.slice(fixture.artifactsDir.length))
      const tests = [{ attachments: [{ contentType: 'image/png', path: c.recorded }] }]
      mkdirSync(dirname(local), { recursive: true })
      writeFileSync(local, '')
      expect(collectMedia(tests, artifactsDir)).toMatchObject({ resolved: 1, media: [{ image: local }] })
      rmSync(local)
      expect(collectMedia(tests, artifactsDir)).toMatchObject({ resolved: 0, media: [{ image: null }] })
    } finally {
      rmSync(root, { recursive: true, force: true })
    }
  })

  it('resolves container paths into a renamed notes directory and rejects symlinks escaping it', () => {
    const c = fixture.pathCases.find((x) => x.name === 'container-path-re-roots-to-renamed-download-directory')
    expect(c?.artifactsDir, 'the renamed download case must define artifactsDir').toBeTruthy()
    const root = mkdtempSync(join(tmpdir(), 'evidence-paths-notes-'))
    try {
      const artifactsDir = join(root, 'notes')
      const local = join(artifactsDir, c.want.slice(c.artifactsDir.length))
      const outside = join(root, 'outside-secret.png')
      const tests = [{ attachments: [{ contentType: 'image/png', path: c.recorded }] }]
      mkdirSync(dirname(local), { recursive: true })
      writeFileSync(local, '')
      expect(collectMedia(tests, artifactsDir)).toMatchObject({ resolved: 1, media: [{ image: local }] })

      writeFileSync(outside, 'secret')
      rmSync(local)
      symlinkSync(outside, local)
      expect(collectMedia(tests, artifactsDir)).toMatchObject({ resolved: 0, media: [{ image: null }] })
    } finally {
      rmSync(root, { recursive: true, force: true })
    }
  })
})

describe('walkTests', () => {
  it('returns an empty list for null reports', () => {
    expect(walkTests(null)).toEqual([])
  })

  for (const c of fixture.walkCases) {
    it(c.name, () => {
      expect(walkTests(c.report)).toEqual(c.want)
    })
  }
})

describe('isFailedStatus', () => {
  for (const c of fixture.statusCases) {
    it(c.name, () => {
      expect(isFailedStatus(c.status)).toBe(c.wantFailed)
      expect(isSkippedStatus(c.status)).toBe(c.wantSkipped)
    })
  }
})

describe('findFfmpeg', () => {
  for (const c of fixture.ffmpegCases) {
    it(c.name, () => {
      const got = findFfmpeg({
        env: c.env ?? {},
        home: c.home,
        exists: existsIn(c.present),
        readdir: (dir) => (c.dirs?.[dir] ?? []).map((entry) => ({ name: entry.name, isDirectory: () => Boolean(entry.dir) })),
        canExec: (bin) => (c.executable ?? []).includes(bin),
      })
      expect(got).toBe(c.want)
    })
  }
})

describe('buildRunContent', () => {
  for (const c of fixture.renderCases) {
    it(c.name, () => {
      const got = buildRunContent({
        ...c.input,
        imageUrls: new Map(Object.entries(c.input.imageUrls ?? {})),
        videoUrls: new Map(Object.entries(c.input.videoUrls ?? {})),
      })
      expect(got).toBe(c.want)
    })
  }
})

describe('ci-post-evidence CLI', () => {
  it('resolves confined media, drops escaping symlinks, and posts fallback summary', () => {
    const smoke = fixture.cliSmokeCase
    const root = mkdtempSync(join(tmpdir(), 'evidence-cli-'))
    try {
      for (const d of smoke.dirs) mkdirSync(join(root, d), { recursive: true })
      for (const f of smoke.files) {
        const fp = join(root, f)
        mkdirSync(dirname(fp), { recursive: true })
        writeFileSync(fp, '')
      }
      for (const s of smoke.symlinks) symlinkSync(join(root, s.target), join(root, s.link))
      const artifactsDir = join(root, smoke.dirName)
      writeFileSync(join(artifactsDir, smoke.reportFile), JSON.stringify(smoke.report))
      const binDir = join(root, smoke.ghBinDir)
      const ghBin = join(binDir, smoke.ghName)
      writeFileSync(ghBin, smoke.ghStub)
      chmodSync(ghBin, 0o755)
      const ghLog = join(root, smoke.ghLogName)

      execFileSync(process.execPath, [join(here, smoke.script)], {
        env: {
          ...process.env,
          ...smoke.env,
          [smoke.evidenceDirEnvKey]: artifactsDir,
          [smoke.ghLogEnvVar]: ghLog,
          [smoke.pathEnvKey]: `${binDir}${smoke.pathSeparator}${process.env[smoke.pathEnvKey] ?? ''}`,
        },
        encoding: 'utf8',
        stdio: 'pipe',
      })

      const call = JSON.parse(readFileSync(ghLog, 'utf8'))
      expect(call.args).toContain(join(root, smoke.wantAttachRel))
      expect(call.args.some((arg) => arg.endsWith(smoke.forbidAttachRel))).toBe(false)
      for (const snippet of smoke.wantBodyIncludes) expect(call.body).toContain(snippet)
    } finally {
      rmSync(root, { recursive: true, force: true })
    }
  })
})

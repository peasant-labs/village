import {
  VillageContributableView,
  zVillageContributionPageResponse,
  zVillageContributionProjectPage,
  zVillageGroupedContributableResponse,
  zVillageSessionListPayload,
} from '@peasant-labs/schema'
import { readFileSync } from 'node:fs'
import { parse } from 'yaml'

/** The one project, and its one family, the contribute page shows with the context on. */
export const { contributionContext, contributionProject, contributionFamily } = parse(readFileSync(new URL('../testdata/collectives-built-support.yaml', import.meta.url), 'utf8'))

const QUEUE_PATH = /^\/api\/v1\/collectives\/([^/]+)\/(pending|contributable)$/
const PROJECTS_PATH = /^\/api\/v1\/collectives\/([^/]+)\/contributable\/projects$/
const PAGED_PATH = /^\/api\/v1\/collectives\/([^/]+)\/contributable$/

/** The contribute page's project picker: one project with the context on, none without. */
function contributionProjects(showContext) {
  return zVillageContributionProjectPage.parse({
    has_more: false,
    matching_total: showContext ? contributionProject.matching_count : 0,
    selectable_total: showContext ? contributionProject.selectable_count : 0,
    providers: showContext ? [{ provider: contributionFamily.root.transcript.model_provider, count: contributionProject.matching_count }] : [],
    projects: showContext ? [contributionProject] : [],
  })
}

/** One page of the contribute page's families. Only the fixture's project has any. */
function contributionPage(groupId, url, showContext) {
  const ours = showContext && url.searchParams.get('project_hash') === contributionProject.project_hash
  return zVillageContributionPageResponse.parse({ group_id: groupId, has_more: false, items: ours ? [contributionFamily] : [] })
}

/** The published operations have different envelopes, even when empty. */
export function collectiveQueueFixture(url, showContext = false) {
  const projects = url.pathname.match(PROJECTS_PATH)
  if (projects) return contributionProjects(showContext)
  const paged = url.searchParams.get('view') === VillageContributableView.Paged ? url.pathname.match(PAGED_PATH) : null
  if (paged) return contributionPage(paged[1], url, showContext)
  const match = url.pathname.match(QUEUE_PATH)
  if (!match) return undefined
  if (url.searchParams.get('view') !== VillageContributableView.Grouped) return match[2] === 'pending' ? [] : { transcripts: [] }
  const transcriptList = zVillageSessionListPayload.parse({
    items: showContext && match[2] === 'contributable' ? [contributionContext] : [],
    page: Number(url.searchParams.get('page') || 1), limit: Number(url.searchParams.get('limit') || 100),
    totalItems: showContext && match[2] === 'contributable' ? 1 : 0, ordinarySessionTotal: 0,
    helperThreadTotal: showContext && match[2] === 'contributable' ? 1 : 0,
  })
  return match[2] === 'pending' ? transcriptList
    : zVillageGroupedContributableResponse.parse({ group_id: match[1], transcriptList })
}

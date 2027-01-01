import { useMemo } from "react";
import { useInfiniteQuery, useQueryClient } from "@tanstack/react-query";
import { closed } from "@peasant-labs/fairtrade/closed-value";
import {
  VillageContributableView,
  VillageContributionErrorCode,
  zVillageContributionFamilyMember,
  zVillageContributionPageResponse,
  zVillageContributionProjectPage,
  zVillageContributionProjectSummary,
  zVillageContributionProviderFacet,
  zVillageContributionSnapshotRecord,
  zVillageContributionSnapshotResponse,
  type VillageContributionPageItem,
  type VillageContributionPageResponse,
  type VillageContributionProjectPage,
  type VillageContributionSnapshotResponse,
} from "@peasant-labs/schema";
import { useAuth } from "@/providers/AuthProvider";
import { api, ApiError } from "../api";
import { requestAdvice } from "@/lib/requestFailure";

/**
 * The contribute page's three reads of `GET /collectives/{id}/contributable`:
 * one page of families (`view=paged`), the project picker
 * (`/contributable/projects`), and the exact set of one project
 * (`view=snapshot`).
 *
 * A backend that predates these views treats any `view` other than `grouped` as
 * the flat read, so it answers a paged or snapshot request with a flat 200, or
 * with a 413 once the library passes the flat read's cap. It never answers 404
 * there. A status alone therefore proves nothing: every body is checked for the
 * variant that was asked for, and a body of another variant is a deployment
 * mismatch that shows no rows at all.
 *
 * The rows inside a body are a different matter. The database does not hold
 * every field to the contract's shape, so one stored row can be outside it
 * while the deployment is fine. Each row is therefore read on its own: a row
 * outside the contract is left out and counted, and its neighbours are shown.
 */

/** Families per page, counted in ROOT sessions: a root's helpers ride with it. */
export const CONTRIBUTION_PAGE_ROOTS = 500;

/** Projects per picker page. */
export const CONTRIBUTION_PICKER_PROJECTS = 500;

/** The search and provider filters every read narrows by. */
export interface ContributionFilters {
  q?: string;
  provider?: string;
}

/** The paged read also narrows by the root's project. */
export interface ContributionPageFilters extends ContributionFilters {
  project_hash?: string;
}

/**
 * The server answered with a body that is not the variant the client asked
 * for, or a refusal only an older backend gives. Nothing from such a response
 * may reach the page: it states the deployment is incomplete instead.
 */
export class ContributionDeploymentError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "ContributionDeploymentError";
  }
}

/** Which read failed. The same status means different things on each. */
const ContributionReadValues = {
  Page: closed("page", "the contribution page"),
  Projects: closed("projects", "the project list"),
  Snapshot: closed(VillageContributableView.Snapshot, "the project snapshot"),
} as const;
export type ContributionRead = (typeof ContributionReadValues)[keyof typeof ContributionReadValues];
export const ContributionRead = ContributionReadValues;

/**
 * The kinds of read failure. They discriminate {@link ContributionReadFailure},
 * so they are plain strings: a discriminant narrows only on a literal type.
 */
export const ContributionReadFailureKind = Object.freeze({
  Deployment: "deployment",
  TooLarge: "too_large",
  Busy: "busy",
  Cancelled: "cancelled",
  Failed: "failed",
} as const);
export type ContributionReadFailureKind = (typeof ContributionReadFailureKind)[keyof typeof ContributionReadFailureKind];

/**
 * Why a read failed, in the terms the page acts on.
 *
 * - `deployment`: the backend does not serve this read; no rows are shown.
 * - `too_large`: the snapshot is over the contract's size limit; narrow the
 *   search and try again. Nothing partial was returned.
 * - `busy`: the server could not take the snapshot now; retry.
 * - `cancelled`: the person cancelled the read.
 * - `failed`: any other failure; retry.
 */
export type ContributionReadFailure =
  | { kind: typeof ContributionReadFailureKind.Deployment; error: unknown }
  | { kind: typeof ContributionReadFailureKind.TooLarge }
  | { kind: typeof ContributionReadFailureKind.Busy }
  | { kind: typeof ContributionReadFailureKind.Cancelled }
  | { kind: typeof ContributionReadFailureKind.Failed; error: unknown };

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/** A body that carries a legacy variant's list is never one of the new views,
 *  whatever else it carries. */
function legacyVariant(raw: Record<string, unknown>): string | null {
  if ("transcripts" in raw) return "the flat list";
  if ("transcriptList" in raw) return "the grouped list";
  return null;
}

function mismatch(read: string, detail: string): ContributionDeploymentError {
  return new ContributionDeploymentError(`the ${read} answered with ${detail}; the backend deployment is incomplete`);
}

function parseOrMismatch<T>(read: string, result: { success: true; data: T } | { success: false }): T {
  if (!result.success) throw mismatch(read, "a body outside the contract");
  return result.data;
}

/** A parse that reports success or failure without throwing. */
interface RowSchema<T> {
  safeParse(value: unknown): { success: true; data: T } | { success: false };
}

/** A decoded body, and how many of its transcript rows were left out because
 *  they are outside the contract. */
export type Decoded<T> = T & { unreadable: number };

/**
 * The rows of one list that are inside the contract, and how many were not.
 * One row outside the contract is a fault in that stored row, not in the
 * deployment, so it is left out and counted while its neighbours are shown.
 */
function readableRows<T>(rows: readonly unknown[], schema: RowSchema<T>): { rows: T[]; unreadable: number } {
  const kept: T[] = [];
  for (const row of rows) {
    const parsed = schema.safeParse(row);
    if (parsed.success) kept.push(parsed.data);
  }
  return { rows: kept, unreadable: rows.length - kept.length };
}

/**
 * The families of one page that can be shown, counted in transcripts. A root
 * outside the contract leaves out its whole family, because its helpers ride
 * with it; a helper outside the contract leaves out only itself.
 */
function readableFamilies(items: readonly unknown[]): { items: VillageContributionPageItem[]; unreadable: number } {
  const kept: VillageContributionPageItem[] = [];
  let unreadable = 0;
  for (const item of items) {
    const helpers = isRecord(item) && Array.isArray(item.helpers) ? item.helpers : null;
    const root = isRecord(item) ? zVillageContributionFamilyMember.safeParse(item.root) : null;
    if (!root?.success || !helpers) {
      unreadable += 1 + (helpers?.length ?? 0);
      continue;
    }
    const members = readableRows(helpers, zVillageContributionFamilyMember);
    kept.push({ root: root.data, helpers: members.rows });
    unreadable += members.unreadable;
  }
  return { items: kept, unreadable };
}

/**
 * The list of rows under `key`, which must be an array. The rest of the body is
 * checked against the contract with that list emptied, so the envelope stays
 * as strict as before while its rows are read one by one.
 */
function rowList(read: string, raw: Record<string, unknown>, key: string): unknown[] {
  const rows = raw[key];
  if (!Array.isArray(rows)) throw mismatch(read, `${key} that is not a list`);
  return rows;
}

/** Validates one paged-view body before it can become cache data. */
export function decodeContributionPage(raw: unknown, groupId: string): Decoded<VillageContributionPageResponse> {
  const read = "contribution page";
  if (!isRecord(raw)) throw mismatch(read, "a body that is not an object");
  const legacy = legacyVariant(raw);
  if (legacy) throw mismatch(read, legacy);
  if (!("items" in raw) || !("has_more" in raw)) throw mismatch(read, "a body without items and has_more");
  const rawItems = rowList(read, raw, "items");
  const page = parseOrMismatch(read, zVillageContributionPageResponse.safeParse({ ...raw, items: [] }));
  if (page.group_id !== groupId) throw mismatch(read, "a different collective");
  if (page.has_more && !page.next_cursor) throw mismatch(read, "more pages but no cursor");
  const families = readableFamilies(rawItems);
  return { ...page, items: families.items, unreadable: families.unreadable };
}

/**
 * Validates one picker body before it can become cache data. Here `unreadable`
 * counts projects, not transcripts: a project summary outside the contract
 * cannot be opened, so all of its transcripts are out of reach.
 */
export function decodeContributionProjects(raw: unknown): Decoded<VillageContributionProjectPage> {
  const read = "project list";
  if (!isRecord(raw)) throw mismatch(read, "a body that is not an object");
  const legacy = legacyVariant(raw);
  if (legacy) throw mismatch(read, legacy);
  if (!("projects" in raw)) throw mismatch(read, "a body without projects");
  const rawProjects = rowList(read, raw, "projects");
  const rawProviders = rowList(read, raw, "providers");
  const page = parseOrMismatch(read, zVillageContributionProjectPage.safeParse({ ...raw, projects: [], providers: [] }));
  if (page.has_more && !page.next_cursor) throw mismatch(read, "more pages but no cursor");
  const projects = readableRows(rawProjects, zVillageContributionProjectSummary);
  // A provider facet outside the contract only loses one filter option. The
  // rows it counts are still listed, so it is left out without a notice.
  const providers = readableRows(rawProviders, zVillageContributionProviderFacet);
  return { ...page, projects: projects.rows, providers: providers.rows, unreadable: projects.unreadable };
}

/** Validates a snapshot body. Its `count` must equal its records: the client
 *  never trusts a count it cannot see. A record outside the contract is left
 *  out of the selection and counted. */
export function decodeContributionSnapshot(
  raw: unknown,
  groupId: string,
  projectHash: string,
): Decoded<VillageContributionSnapshotResponse> {
  const read = "project snapshot";
  if (!isRecord(raw)) throw mismatch(read, "a body that is not an object");
  const legacy = legacyVariant(raw);
  if (legacy) throw mismatch(read, legacy);
  if (!("records" in raw)) throw mismatch(read, "a body without records");
  const rawRecords = rowList(read, raw, "records");
  const snapshot = parseOrMismatch(read, zVillageContributionSnapshotResponse.safeParse({ ...raw, records: [] }));
  if (snapshot.count !== rawRecords.length) throw mismatch(read, "a count that differs from its records");
  if (snapshot.group_id !== groupId) throw mismatch(read, "a different collective");
  if (snapshot.project_hash !== projectHash) throw mismatch(read, "a different project");
  const records = readableRows(rawRecords, zVillageContributionSnapshotRecord);
  return { ...snapshot, records: records.rows, unreadable: records.unreadable };
}

/** What a person can do about a failed contribution read. */
export function contributionReadAdvice(failure: ContributionReadFailure): string {
  switch (failure.kind) {
    case ContributionReadFailureKind.Deployment:
      return "the server needs an update before it can answer. come back later.";
    case ContributionReadFailureKind.TooLarge:
      return "this project has too many matching transcripts to read at once. narrow the search, then retry.";
    case ContributionReadFailureKind.Busy:
      return "the server is busy. retry in a moment.";
    case ContributionReadFailureKind.Cancelled:
      return "the read was cancelled.";
    case ContributionReadFailureKind.Failed:
      return requestAdvice(failure.error);
  }
}

/** Turns a thrown read failure into what the page does about it. */
export function classifyContributionReadError(err: unknown, read: ContributionRead): ContributionReadFailure {
  if (err instanceof ContributionDeploymentError) return { kind: ContributionReadFailureKind.Deployment, error: err };
  if (err instanceof DOMException && err.name === "AbortError") return { kind: ContributionReadFailureKind.Cancelled };
  if (err instanceof ApiError) {
    if (err.status === 413) {
      // The snapshot's own size limit is the only 413 the new reads give. Any
      // other 413 is the flat read's cap, which only an older backend serves.
      if (read === ContributionRead.Snapshot && err.code === VillageContributionErrorCode.SnapshotTooLarge) return { kind: ContributionReadFailureKind.TooLarge };
      return { kind: ContributionReadFailureKind.Deployment, error: err };
    }
    // Only a 404 without the server's own error message is a missing route: a
    // 404 the handler wrote (an unknown collective, say) is an ordinary failure.
    if (read === ContributionRead.Projects && ((err.status === 404 && !err.fromServer) || err.status === 405)) {
      return { kind: ContributionReadFailureKind.Deployment, error: err };
    }
    if (read === ContributionRead.Snapshot && err.status === 503 && (err.code === VillageContributionErrorCode.SnapshotTimeout || err.code === VillageContributionErrorCode.SnapshotBusy)) {
      return { kind: ContributionReadFailureKind.Busy };
    }
  }
  return { kind: ContributionReadFailureKind.Failed, error: err };
}

function setFilters(query: URLSearchParams, filters: ContributionFilters): void {
  if (filters.q) query.set("q", filters.q);
  if (filters.provider) query.set("provider", filters.provider);
}

export function contributionPagePath(groupId: string, filters: ContributionPageFilters, cursor?: string): string {
  const query = new URLSearchParams({ view: VillageContributableView.Paged, limit: String(CONTRIBUTION_PAGE_ROOTS) });
  setFilters(query, filters);
  if (filters.project_hash) query.set("project_hash", filters.project_hash);
  if (cursor) query.set("cursor", cursor);
  return `/collectives/${encodeURIComponent(groupId)}/contributable?${query.toString()}`;
}

export function contributionProjectsPath(groupId: string, filters: ContributionFilters, cursor?: string): string {
  const query = new URLSearchParams({ limit: String(CONTRIBUTION_PICKER_PROJECTS) });
  setFilters(query, filters);
  if (cursor) query.set("cursor", cursor);
  return `/collectives/${encodeURIComponent(groupId)}/contributable/projects?${query.toString()}`;
}

export function contributionSnapshotPath(groupId: string, projectHash: string, filters: ContributionFilters): string {
  const query = new URLSearchParams({ view: VillageContributableView.Snapshot, project_hash: projectHash });
  setFilters(query, filters);
  return `/collectives/${encodeURIComponent(groupId)}/contributable?${query.toString()}`;
}

/** The query-key root every read of a collective's contributable sessions
 *  shares, so one invalidation of {@link contributableKey} refreshes them all. */
export const CONTRIBUTABLE_KEY_ROOT = "group-contributable";

/** The query-key prefix of every contributable read for one collective. */
export function contributableKey(groupId: string): readonly [typeof CONTRIBUTABLE_KEY_ROOT, string] {
  return [CONTRIBUTABLE_KEY_ROOT, groupId];
}

/**
 * The paged families, one page at a time. A later page resumes from the
 * server's opaque cursor, so a row added meanwhile can neither repeat a family
 * nor skip one.
 */
export function useContributionPages(groupId: string, filters: ContributionPageFilters) {
  const { user, isLoading } = useAuth();
  const client = useQueryClient();
  const queryKey = [...contributableKey(groupId), ContributionRead.Page.wire, user?.id ?? "anonymous", filters] as const;
  const query = useInfiniteQuery({
    queryKey,
    queryFn: async ({ pageParam, signal }) =>
      decodeContributionPage(await api<unknown>(contributionPagePath(groupId, filters, pageParam), { signal }), groupId),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => (last.has_more ? last.next_cursor : undefined),
    enabled: !isLoading && !!groupId,
    retry: false,
    staleTime: 0,
  });
  // One array per loaded set of pages, not per render: the page reports these
  // rows upward in an effect, and a fresh array each render would loop.
  const items = useMemo(() => query.data?.pages.flatMap((page) => page.items) ?? [], [query.data]);
  const unreadable = query.data?.pages.reduce((sum, page) => sum + page.unreadable, 0) ?? 0;
  return {
    ...query,
    items,
    /** Transcripts the loaded pages left out because their rows are outside the contract. */
    unreadable,
    failure: query.error ? classifyContributionReadError(query.error, ContributionRead.Page) : null,
    refresh: () => client.invalidateQueries({ queryKey, exact: true }),
  };
}

/** The project picker: every project with matching families, with its counts
 *  and the provider facets, whether or not any of its rows are loaded. */
export function useContributionProjects(groupId: string, filters: ContributionFilters) {
  const { user, isLoading } = useAuth();
  const client = useQueryClient();
  const queryKey = [...contributableKey(groupId), ContributionRead.Projects.wire, user?.id ?? "anonymous", filters] as const;
  const query = useInfiniteQuery({
    queryKey,
    queryFn: async ({ pageParam, signal }) =>
      decodeContributionProjects(await api<unknown>(contributionProjectsPath(groupId, filters, pageParam), { signal })),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => (last.has_more ? last.next_cursor : undefined),
    enabled: !isLoading && !!groupId,
    retry: false,
    staleTime: 0,
  });
  const first = query.data?.pages[0];
  const projects = useMemo(() => query.data?.pages.flatMap((page) => page.projects) ?? [], [query.data]);
  return {
    ...query,
    projects,
    /** Projects the loaded pages left out because their summaries are outside the contract. */
    unreadable: query.data?.pages.reduce((sum, page) => sum + page.unreadable, 0) ?? 0,
    // The totals and facets describe the whole filtered library, so they come
    // from the first page and do not grow as later pages load.
    matchingTotal: first?.matching_total ?? 0,
    selectableTotal: first?.selectable_total ?? 0,
    providers: first?.providers ?? [],
    failure: query.error ? classifyContributionReadError(query.error, ContributionRead.Projects) : null,
    refresh: () => client.invalidateQueries({ queryKey, exact: true }),
  };
}

/**
 * Reads the exact set of one project under the given filters. It is an action,
 * not a cached query: the result is merged into the selection once and then
 * frozen, so a row that matches later never joins it.
 */
export async function fetchContributionSnapshot(
  groupId: string,
  projectHash: string,
  filters: ContributionFilters,
  signal?: AbortSignal,
): Promise<Decoded<VillageContributionSnapshotResponse>> {
  const raw = await api<unknown>(contributionSnapshotPath(groupId, projectHash, filters), { signal });
  return decodeContributionSnapshot(raw, groupId, projectHash);
}

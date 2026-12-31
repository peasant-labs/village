import { useMemo } from "react";
import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { readContentHashHeader } from "@/lib/contentHashHeader";
import { ApiError, api, API_URL_BASE, getAuthHeaders } from "../api";
import { PageSize, type VillageTranscriptShare, type VillageUserCollectiveShare } from "@peasant-labs/schema";
import type {
  ResolvedProject,
  TranscriptDetailResponse,
  TranscriptListResponse,
  UserProjectPageResponse,
} from "../types";
import type {
  AnnotationSummary,
  ListAnnotationsResponse,
} from "../annotations";
import { TRANSCRIPT_LIST_ENDPOINT, TranscriptListQueryErrorCode } from "../transcriptPageRequest";
import { AGENT_ORIGIN } from "../sessionOrigin";
import { subagentTranscriptsUnder, type TranscriptParent } from "../subagentTranscripts";
import { useAuth } from "@/providers/AuthProvider";
import { parseTranscriptRead } from "./transcriptContent";
import { adaptTranscriptPaging } from "./transcriptPaging";

export { TranscriptListQueryErrorCode };

/**
 * The discovery endpoint described different explicit pagination values than
 * the request asked for. This error is thrown before TanStack Query can treat
 * the response as successful cache data.
 */
export class TranscriptListResponseMismatchError extends Error {
  readonly code = TranscriptListQueryErrorCode.ResponsePaginationMismatch;
  readonly endpoint = TRANSCRIPT_LIST_ENDPOINT;
  readonly operation = "loading the session list";

  constructor(
    readonly requestedPage: string | undefined,
    readonly requestedPerPage: string | undefined,
    readonly receivedPage: number,
    readonly receivedPerPage: number,
  ) {
    const requestedValues = [
      requestedPage === undefined ? null : `page ${requestedPage}`,
      requestedPerPage === undefined ? null : `per_page ${requestedPerPage}`,
    ].filter((value): value is string => value !== null);
    const receivedValues = [
      requestedPage === undefined ? null : `page ${receivedPage}`,
      requestedPerPage === undefined ? null : `per_page ${receivedPerPage}`,
    ].filter((value): value is string => value !== null);
    super(
      `Session list response pagination mismatch while loading ${TRANSCRIPT_LIST_ENDPOINT}: ` +
        `requested ${requestedValues.join(" and ")}, but received ${receivedValues.join(" and ")}. ` +
        `The response was rejected before it could become successful cached data. ` +
        `Retry the same session-list request. If the mismatch persists, verify the endpoint pagination response.`,
    );
    this.name = "TranscriptListResponseMismatchError";
  }
}

function explicitPaginationMatches(requested: string | undefined, received: number): boolean {
  if (requested === undefined) return true;
  const normalized = Number(requested);
  return Number.isSafeInteger(normalized) && normalized === received;
}

function assertTranscriptListResponseMatchesRequest(
  params: Record<string, string> | undefined,
  response: TranscriptListResponse,
): void {
  const requestedPage = params?.page;
  const requestedPerPage = params?.per_page;
  if (
    explicitPaginationMatches(requestedPage, response.page) &&
    explicitPaginationMatches(requestedPerPage, response.per_page)
  ) {
    return;
  }
  throw new TranscriptListResponseMismatchError(
    requestedPage,
    requestedPerPage,
    response.page,
    response.per_page,
  );
}

/**
 * The transcript list query, shared by discovery at `/discover` and by the
 * owner-scoped list the signed-in home page and the profile page read.
 *
 * `params` already carries every server-affecting value (page, limit, sort,
 * search, provider, tags, owner — see {@link buildTranscriptListParams}), so the
 * whole record is the query key: distinct page/filter intents never collide on
 * one cache entry. The fetch receives TanStack's per-request {@link AbortSignal}
 * so a superseded page request is cancelled instead of racing to commit.
 * Previous confirmed rows are retained via `placeholderData` while a new page
 * loads, and are retained on a failed refetch OF THE SAME KEY, so a caller that
 * renders a failure must decide whether it still holds rows worth keeping on
 * screen. A first fetch of a NEW key that fails retains nothing, which is why a
 * caller that changes page or filter still needs its no-rows failure surface.
 *
 * @param options.enabled withhold the request until the caller's parameters are
 *   real. A filter value that is not yet known is dropped by the list handler
 *   rather than narrowing anything, so an unconditional request would answer a
 *   narrow question with the whole commons.
 * @param options.staleTime how long an answer may be reused without asking
 *   again; the app's default when left out. A reader that must never show a row
 *   the person can no longer read passes 0 and waits for `isFetchedAfterMount`.
 */
export function useTranscripts(
  params?: Record<string, string>,
  options?: { enabled?: boolean; staleTime?: number },
) {
  const searchParams = new URLSearchParams(params);
  return useQuery({
    queryKey: ["transcripts", params],
    queryFn: async ({ signal }) => {
      // The response type is derived from the contract
      // (VillageTranscriptListResponse); its explicit page values are held to
      // the request before the page can become cached success data.
      const response = await api<TranscriptListResponse>(
        `/transcripts?${searchParams}`,
        { signal },
      );
      const paging = adaptTranscriptPaging(response);
      assertTranscriptListResponseMatchesRequest(params, response);
      return { ...response, paging };
    },
    placeholderData: (previousData) => previousData,
    enabled: options?.enabled ?? true,
    ...(options?.staleTime === undefined ? {} : { staleTime: options.staleTime }),
  });
}

/** How many rows each read of {@link useTranscriptPages} asks for. */
export const TRANSCRIPT_PAGES_SIZE = PageSize.P100;

/**
 * The same list, read from its start and continued one page per `fetchNextPage`,
 * for a page that keeps every row it has shown.
 *
 * Each answer is held to the page it was asked for before it can be cached, and
 * whether another page exists is the server's answer. A row published between
 * two reads moves the later ones along by one, so a row already shown is not
 * shown twice.
 */
export function useTranscriptPages(params: Record<string, string>) {
  const query = useInfiniteQuery({
    queryKey: ["transcripts", "pages", params],
    queryFn: async ({ pageParam, signal }) => {
      const asked = { ...params, page: String(pageParam), per_page: String(TRANSCRIPT_PAGES_SIZE) };
      const response = await api<TranscriptListResponse>(`/transcripts?${new URLSearchParams(asked)}`, { signal });
      const paging = adaptTranscriptPaging(response);
      assertTranscriptListResponseMatchesRequest(asked, response);
      return { ...response, paging };
    },
    initialPageParam: 1,
    getNextPageParam: (last) => (last.paging.hasMore ? last.paging.page + 1 : undefined),
  });
  const pages = query.data?.pages;
  const items = useMemo(() => {
    const byID = new Map((pages ?? []).flatMap((page) => page.transcripts).map((item) => [item.transcript.id, item]));
    return [...byID.values()];
  }, [pages]);
  const latest = pages?.at(-1);
  return { ...query, items, total: latest?.paging.total ?? 0, agentTotal: latest?.agent_total ?? 0 };
}

/**
 * The one definition of a transcript read, shared by {@link useTranscript} and
 * by a page that reads a variable number of transcripts at once (`useQueries`),
 * so both hit the same cache entry.
 */
export function transcriptQueryOptions(id: string) {
  return {
    queryKey: ["transcript", id] as const,
    queryFn: ({ signal }: { signal?: AbortSignal }) =>
      api<TranscriptDetailResponse>(`/transcripts/${id}`, { signal }),
    enabled: !!id,
  };
}

export function useTranscript(id: string) {
  return useQuery(transcriptQueryOptions(id));
}

export function useTranscriptContent(id: string, options: {knownHarness?: string; enabled?: boolean} = {}) {
  return useQuery({
    queryKey: ["transcript-content", id, options.knownHarness],
    queryFn: async ({ signal }) => {
      const res = await fetch(`${API_URL_BASE}/transcripts/${id}/content`, {
        headers: getAuthHeaders(),
        signal,
      });
      if (!res.ok) {
        // Carry the status and the server's message, so a caller can tell a
        // refused read from a rate-limited one instead of reading the number.
        let message = `API error: ${res.status}`;
        try {
          const body = (await res.json()) as { error?: string };
          if (body?.error) message = body.error;
        } catch {
          /* not a JSON body; the status stands on its own */
        }
        throw new ApiError(res.status, message);
      }
      const text = await res.text();
      // The hash of the bytes just read; the viewer marks flagged turns only
      // when it equals the detail response's content hash.
      const contentHash = readContentHashHeader(res.headers.get("Village-Content-Hash"));
      return { ...parseTranscriptRead(text, options.knownHarness), contentHash };
    },
    enabled: !!id && (options.enabled ?? true),
  });
}

/**
 * Manual per-turn labels for a transcript.
 *
 * GET /api/v1/transcripts/{id}/annotations (AuthOptional). Returns every stored
 * annotation (session- and entry-level); the viewer adapter narrows entry-level
 * ones into `savedLabelsByEntry`. Visibility follows the transcript's own rules.
 */
export function useTranscriptAnnotations(id: string, enabled = true) {
  return useQuery({
    queryKey: ["transcript-annotations", id],
    queryFn: () =>
      api<ListAnnotationsResponse>(`/transcripts/${id}/annotations`),
    enabled: !!id && enabled,
  });
}

/** Body for POST .../annotations — a single entry-level (per-turn) label. */
export interface CreateAnnotationInput {
  transcriptId: string;
  typeId: string;
  value: string;
  entryIndex: number;
}

/**
 * Persist a manual per-turn label.
 *
 * POST /api/v1/transcripts/{id}/annotations (AuthRequired). The 201 response is
 * the created `AnnotationSummary`. On success the cached annotation list is
 * invalidated so the new chip renders.
 */
export function useCreateTranscriptAnnotation() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ transcriptId, typeId, value, entryIndex }: CreateAnnotationInput) =>
      api<AnnotationSummary>(`/transcripts/${transcriptId}/annotations`, {
        method: "POST",
        body: JSON.stringify({ typeId, value, entryIndex }),
      }),
    onSuccess: (_, vars) => {
      qc.invalidateQueries({
        queryKey: ["transcript-annotations", vars.transcriptId],
      });
    },
  });
}

export function useUpdateTranscript() {
  const qc = useQueryClient();
  return useMutation({
    // Making it private changes its subagent transcripts too, so every
    // transcript's own reads refresh.
    mutationFn: ({ id, ...data }: { id: string; title?: string; description?: string; visibility?: string; tags?: string[] }) =>
      api(`/transcripts/${id}`, { method: "PATCH", body: JSON.stringify(data) }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["transcript"] });
      qc.invalidateQueries({ queryKey: ["transcripts"] });
    },
  });
}

/** Deletes a transcript and, on the server, every subagent transcript under it. */
export function useDeleteTranscript() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      api(`/transcripts/${id}`, { method: "DELETE" }),
    // Also after a failure: it can come after the transcripts are gone, or
    // because somebody already deleted them, and the lists then have to say so.
    // The answer waits for the lists, so a row that is gone reports no failure.
    onSettled: () => Promise.all([
      qc.invalidateQueries({ queryKey: ["transcripts"] }),
      qc.invalidateQueries({ queryKey: ["user-project"] }),
      qc.invalidateQueries({ queryKey: [SUBAGENTS_KEY] }),
    ]),
  });
}

const SUBAGENTS_KEY = "subagent-transcripts-under";

/**
 * The ids of the subagent transcripts that go when the viewer deletes their
 * transcript `id`. No read answers that for one transcript, so this reads the
 * viewer's own list to the end, each row with the parent the server resolved for
 * it. A list that changed while it was read is an error: a number is shown only
 * when every row was there.
 */
export function useSubagentTranscripts(id: string) {
  const { user } = useAuth();
  const qc = useQueryClient();
  const username = user?.github_username;
  return useQuery({
    queryKey: [SUBAGENTS_KEY, user?.id, id],
    queryFn: async ({ signal }) => {
      const list = { owner: username!, per_page: PageSize.P100 };
      const listed = await readWholeList(list, signal);
      // The list leaves out what an agent started, and counts it.
      const rows = listed.agentTotal > 0
        ? [...listed.rows, ...(await readWholeList({ ...list, origin: AGENT_ORIGIN }, signal)).rows]
        : listed.rows;
      if (!rows.some((row) => row.id === id)) {
        // Deleted somewhere else: the lists on the page have to say so.
        void qc.invalidateQueries({ queryKey: ["transcripts"] });
        void qc.invalidateQueries({ queryKey: ["user-project"] });
        throw new Error("the transcript is not in its owner's list; read it again");
      }
      return subagentTranscriptsUnder(rows, id);
    },
    enabled: !!username,
    staleTime: 0,
    gcTime: 0,
    refetchOnWindowFocus: false,
  });
}

/** Every row of one list. A response carries the page asked for and the next one. */
async function readWholeList(params: Record<string, string | number>, signal: AbortSignal) {
  const rows = new Map<string, TranscriptParent>();
  for (let page = 1; ; page += 2) {
    const query = new URLSearchParams(Object.entries({ ...params, page }).map(([key, value]) => [key, String(value)]));
    const response = await api<TranscriptListResponse>(`/transcripts?${query}`, { signal });
    for (const { transcript } of [...response.transcripts, ...response.next_items]) {
      rows.set(transcript.id, { id: transcript.id, parentId: transcript.parent_transcript_id });
    }
    if (response.next_items.length < response.per_page) {
      if (rows.size !== response.total) throw new Error("the list changed while it was read; read it again");
      return { rows: [...rows.values()], agentTotal: response.agent_total };
    }
  }
}

/**
 * The project page's payload: `GET /users/{username}/projects/{projectHash}`
 * (AuthOptional).
 *
 * A 404 from this route is the profile-visibility boundary, not a transport
 * failure: it answers identically for a user who does not exist, a user who has
 * turned discoverability off, and a project neither of those owns. `retry` is
 * therefore off — re-requesting a deliberate refusal only delays the not-found
 * render — and callers branch on the {@link ApiError} status rather than
 * treating the rejection as a generic error.
 */
export function useUserProject(username: string, projectHash: string) {
  return useQuery({
    queryKey: ["user-project", username, projectHash],
    queryFn: () =>
      api<UserProjectPageResponse>(
        `/users/${encodeURIComponent(username)}/projects/${encodeURIComponent(projectHash)}`,
      ),
    retry: false,
    enabled: !!username && !!projectHash,
  });
}

/**
 * Sets the owner override for a project's display name, keyed on
 * `project_hash` — the project's IDENTITY, not a derived name. The route this
 * replaced, `PATCH /users/me/projects/rename` (keyed on `{from, to}` name
 * strings), is deleted with no shim: it matched zero rows whenever the client's
 * locally-derived name disagreed with what the server actually stored, which is
 * the exact defect this project-identity work exists to fix. Do not reintroduce
 * a name-keyed body shape here.
 *
 * The response is the project's newly {@link ResolvedProject resolved} identity,
 * so the control that issued the change re-renders from the server's answer
 * instead of echoing the value it just sent.
 */
export function useSetProjectDisplayName() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ projectHash, displayName }: { projectHash: string; displayName: string }) =>
      api<ResolvedProject>(`/users/me/projects/${encodeURIComponent(projectHash)}`, {
        method: "PATCH",
        body: JSON.stringify({ display_name: displayName }),
      }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["transcripts"] });
      qc.invalidateQueries({ queryKey: ["user-project"] });
    },
  });
}

/**
 * Clears the owner override, reverting the project to its resolved default
 * (`DELETE /users/me/projects/{projectHash}/display-name`).
 *
 * The default is whatever the remaining evidence resolves to — a consented
 * name, a remote label, or the privacy-safe label — so the answer is read back
 * off the response rather than guessed at: after a clear, both the name AND the
 * tier it now comes from change, and a client that kept showing the cleared
 * value would be showing a name the server no longer holds.
 */
export function useClearProjectDisplayName() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ projectHash }: { projectHash: string }) =>
      api<ResolvedProject>(
        `/users/me/projects/${encodeURIComponent(projectHash)}/display-name`,
        { method: "DELETE" },
      ),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["transcripts"] });
      qc.invalidateQueries({ queryKey: ["user-project"] });
    },
  });
}

/**
 * The query keys a change to one transcript's audience moves: every
 * transcript's own metadata and collectives, because its subagent transcripts
 * can change with it, the lists that show it, and the collective's own pages.
 *
 * The returned promise resolves once the reads on screen have been fetched
 * again. A mutation that returns it from `onSettled` stays pending until then,
 * so a caller reading the lists after the mutation settles reads the server's
 * answer, never the state from before the request.
 */
function invalidateTranscriptAudience(
  qc: ReturnType<typeof useQueryClient>,
  groupId: string,
): Promise<unknown> {
  return Promise.all([
    qc.invalidateQueries({ queryKey: ["transcripts"] }),
    qc.invalidateQueries({ queryKey: ["transcript"] }),
    qc.invalidateQueries({ queryKey: ["transcript-collectives"] }),
    qc.invalidateQueries({ queryKey: ["group", groupId] }),
    qc.invalidateQueries({ queryKey: ["group-my-shares", groupId] }),
    qc.invalidateQueries({ queryKey: ["my-collective-contributions"] }),
  ]);
}

interface TranscriptInCollective {
  transcriptId: string;
  groupId: string;
}

const withdrawTranscript = ({ transcriptId, groupId }: TranscriptInCollective) =>
  api(
    `/transcripts/${encodeURIComponent(transcriptId)}/share/${encodeURIComponent(groupId)}`,
    { method: "DELETE" },
  );

/**
 * Withdraw one owned transcript from one collective, and with it, on the server,
 * its subagent transcripts. The reads refresh when the request settles, not only
 * when it succeeds: after a failure the lists show what the server holds, never
 * what the page hoped it would hold.
 */
export function useUnshareTranscript() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: withdrawTranscript,
    onSettled: (_data, _error, vars) => invalidateTranscriptAudience(qc, vars.groupId),
  });
}

/**
 * The same withdrawal, resolving to how many subagent transcripts left with the
 * transcript. The answer does not carry that number, so this compares what the
 * viewer holds in the collective before and after it. It is null when either
 * read fails, or when something else left at the same moment: the withdrawal
 * never depends on it, and no number that may be wrong is said.
 */
export function useWithdrawWithSubagents() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (vars: TranscriptInCollective): Promise<number | null> => {
      const before = await ownInCollective(vars.groupId);
      await withdrawTranscript(vars);
      const after = before && await ownInCollective(vars.groupId);
      if (!before || !after) return null;
      const still = new Set(after.map((row) => row.id));
      const left = before.filter((row) => row.id !== vars.transcriptId && !still.has(row.id));
      const under = new Set(subagentTranscriptsUnder(before, vars.transcriptId));
      return left.every((row) => under.has(row.id)) ? left.length : null;
    },
    onSettled: (_data, _error, vars) => invalidateTranscriptAudience(qc, vars.groupId),
  });
}

/** The viewer's own transcripts in the collective, or null when they cannot be read. */
async function ownInCollective(groupId: string): Promise<TranscriptParent[] | null> {
  try {
    const shares = await api<VillageUserCollectiveShare[]>(`/collectives/${encodeURIComponent(groupId)}/my-shares`);
    return shares.map((share) => ({ id: share.id, parentId: share.parent_transcript_id }));
  } catch {
    return null;
  }
}

/**
 * Offer one owned transcript to one collective (`POST /transcripts/{id}/share`).
 * A refused request rejects, so the caller can say it failed. The server skips a
 * collective that does not take this owner's submission and still answers 200,
 * so the caller compares the returned group IDs to learn whether it was recorded.
 */
export function useShareTranscript() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ transcriptId, groupId }: { transcriptId: string; groupId: string }) =>
      api<VillageTranscriptShare[]>(`/transcripts/${encodeURIComponent(transcriptId)}/share`, {
        method: "POST",
        body: JSON.stringify({ group_ids: [groupId] }),
      }),
    onSettled: (_data, _error, vars) =>
      Promise.all([
        invalidateTranscriptAudience(qc, vars.groupId),
        qc.invalidateQueries({ queryKey: ["groups-public"] }),
      ]),
  });
}

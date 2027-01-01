import { useQuery } from "@tanstack/react-query";
import { Harness } from "@peasant-labs/schema";
import { api } from "../api";
import { TRANSCRIPT_PAGE_SIZE } from "../transcriptPageRequest";
import type { TranscriptListResponse } from "../types";
import { useAuth } from "@/providers/AuthProvider";

/**
 * Every harness the contract defines, in its declaration order. Village
 * stores whichever member a publish names, so the facets read the whole closed
 * set rather than the declared harvest subset.
 */
const FACET_HARNESSES: readonly Harness[] = Object.values(Harness);

/** A harness and how many public transcripts came from it. */
export interface HarnessFacet {
  harness: Harness;
  count: number;
}

/** How long a viewer's corpus counts are reused before they are read again. */
const HARNESS_FACETS_STALE_MS = 5 * 60 * 1000;

/**
 * The harness filter's options from one corpus-wide total per harness: positive
 * counts only, in the contract's harness order. A harness with no transcript
 * is left out, so the menu never offers a filter that empties the list.
 */
export function buildHarnessFacets(
  totals: ReadonlyArray<{ harness: Harness; total: number }>,
): HarnessFacet[] {
  return totals
    .filter(({ total }) => Number.isSafeInteger(total) && total > 0)
    .map(({ harness, total }) => ({ harness, count: total }));
}

/**
 * One harness's corpus-wide count: the existing discovery read filtered to
 * that provider, in the default discovery scope, reading only its `total`.
 * The list route accepts only the closed page sizes, so this asks for the
 * smallest one.
 */
async function readHarnessTotal(harness: Harness, signal: AbortSignal): Promise<number> {
  const params = new URLSearchParams({
    provider: harness,
    page: "1",
    per_page: String(TRANSCRIPT_PAGE_SIZE),
  });
  const response = await api<TranscriptListResponse>(`/transcripts?${params}`, { signal });
  return response.total;
}

/**
 * Corpus-wide harness counts for discover's harness filter, built from the existing
 * route's `total` with one read per harness (no contract change). The reads
 * run in parallel, are cached per viewer, and fail as one: if any read fails
 * the result is undefined, and discover offers no harness filter.
 */
export function useHarnessFacets(): HarnessFacet[] | undefined {
  const { user, isLoading } = useAuth();
  const { data } = useQuery({
    // The corpus a viewer may read depends on who they are.
    queryKey: ["explore-harness-facets", user?.id ?? null],
    queryFn: async ({ signal }) => {
      const totals = await Promise.all(
        FACET_HARNESSES.map(async (harness) => ({ harness, total: await readHarnessTotal(harness, signal) })),
      );
      return buildHarnessFacets(totals);
    },
    enabled: !isLoading,
    staleTime: HARNESS_FACETS_STALE_MS,
    retry: 1,
  });
  return data;
}

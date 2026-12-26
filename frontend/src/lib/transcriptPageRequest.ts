import type { DiscoverFilters } from "@peasant-labs/fairtrade/commons";
import { PageSize } from "@peasant-labs/schema";

/**
 * Session-list page request helpers for discover's transcripts.
 *
 * The reader's *requested* page is `DiscoverFilters.page`. The discovery response carries a *confirmed* page for
 * the key that produced it. These helpers keep those two concepts separate:
 *
 *   • `buildTranscriptListParams` turns the current filters into the complete
 *     set of server-affecting request parameters (`sort`, `page`, `per_page`, and
 *     the optional `q`/`provider`/`tags`). Every value that changes the response
 *     lives here so it can form a complete TanStack query key.
 * Response pagination is validated at the production query boundary before
 * TanStack Query can cache it as successful data; this module only builds the
 * complete request identity used by that boundary.
 */

/** Explicit Village page size for the commons discovery list. The server
 *  accepts only the schema `PageSize` members, so the request can never fall
 *  outside the closed set. */
export const TRANSCRIPT_PAGE_SIZE = PageSize.P25;

/** The `/api/v1/transcripts` discovery endpoint, named in the errors a failed
 *  request throws (for whoever reads the logs), never on the page. */
export const TRANSCRIPT_LIST_ENDPOINT = "/api/v1/transcripts";

/** Stable machine-readable category for discovery response trust failures. */
export enum TranscriptListQueryErrorCode {
  ResponsePaginationMismatch = "response_pagination_mismatch",
}

/**
 * Build the complete set of server-affecting request parameters from the active
 * filters. Every returned value changes the discovery response, so the whole
 * record is safe to use as (part of) the TanStack query key.
 */
export function buildTranscriptListParams(
  filters: DiscoverFilters,
): Record<string, string> {
  const params: Record<string, string> = {
    sort: filters.order.wire,
    page: String(filters.page),
    per_page: String(TRANSCRIPT_PAGE_SIZE),
  };
  const trimmedQuery = filters.query.trim();
  if (trimmedQuery) params.q = trimmedQuery;
  if (filters.harness !== null) params.provider = filters.harness;
  if (filters.topics.length > 0) params.tags = filters.topics.join(",");
  return params;
}

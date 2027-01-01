"use client";

import { useMemo, useRef, useState, type ReactNode } from "react";
import Link from "next/link";
import { Loader2 } from "lucide-react";
import { useRouter } from "next/navigation";
import { useTranscripts } from "@/lib/queries/transcripts";
import { useSearchCollectives } from "@/lib/queries/groups";
import { usePopularTags } from "@/lib/queries/tags";
import { useHarnessFacets } from "@/lib/queries/harnessFacets";
import { DiscoverLabel } from "./discoverLabel";
import { discoverRow } from "@/lib/adapters/explore";
import {
  TRANSCRIPT_PAGE_SIZE,
  buildTranscriptListParams,
} from "@/lib/transcriptPageRequest";
import type { TranscriptListResponse } from "@/lib/types";
import { DEFAULT_DISCOVER_FILTERS, DiscoverList, type DiscoverFilters } from "@peasant-labs/fairtrade/commons";
import { OverflowList } from "@/lib/ft-ui";
import AgentSessionGroup from "@/components/transcript/AgentSessionGroup";
import ScopedGroupedHelperSection from "@/components/transcript/ScopedGroupedHelperSection";
import { groupChildSessions, visibleTranscriptTotal } from "@/lib/childSessions";
import RequestFailureState from "@/components/RequestFailureState";
import { useSearchRequest } from "@/lib/exploreSearch";
import { useRequestFailure } from "@/lib/requestFailure";

/** How many collectives a search names before the rest fold behind `+N`. */
const COLLECTIVES_SHOWN = 3;

export default function ExplorePage() {
  const router = useRouter();
  const [filters, setFilters] = useState<DiscoverFilters>(DEFAULT_DISCOVER_FILTERS);
  // The search palette's "search all transcripts" lands here.
  const resultsRef = useRef<HTMLDivElement>(null);
  useSearchRequest(resultsRef);

  const params = useMemo(() => buildTranscriptListParams(filters), [filters]);

  const transcripts = useTranscripts(params);
  const { data, isLoading, isError, isPlaceholderData, isFetching } = transcripts;
  const { data: collData } = useSearchCollectives(filters.query);
  const { data: popularTags } = usePopularTags(15);
  // Corpus-wide counts for the harness filter; undefined until read or when a
  // read fails, and then the menu offers no harness.
  const harnessFacets = useHarnessFacets();

  // `filters.page` is the requested navigation intent. The query function is the
  // response trust boundary: data reaches TanStack's successful cache only after
  // every explicit page/limit value matches its request key. Placeholder data is
  // therefore always previously validated successful data.
  const requestedPage = filters.page;

  // Retain the last successful non-placeholder response for initial/transition
  // failures. This guarded render-phase update converges on the latest validated
  // object without an effect or a ref read during render.
  const [lastConfirmed, setLastConfirmed] = useState<TranscriptListResponse | null>(null);
  if (data != null && !isPlaceholderData && !isError && data !== lastConfirmed) {
    setLastConfirmed(data);
  }

  const displayData: TranscriptListResponse | null = data ?? lastConfirmed;

  // A session that a harness started from inside another session arrives in
  // this same response and would otherwise sit beside the session that started
  // it. Discovery shows the session a person ran, so a started session is
  // folded away under it and the list keeps the parent row alone.
  //
  // Discovery offers no control to reveal what was folded, by design: a row
  // names no parent, so a count of rows hanging off one here would ask a
  // visitor to guess which row it belonged to. The rows are listed where
  // that question has an answer -- under their own parent row on the home page
  // and on the project page.
  //
  // The fold is done on the client because the response already carries every
  // field it needs (`parent_session_id`, the owner, `local_id`), with no second
  // request and no change to the list contract. It only ever folds a row whose
  // parent is in this same response; a row whose parent is absent keeps its
  // ordinary browse row, so nothing is ever lost from browsing (see
  // `groupChildSessions`).
  const grouping = useMemo(
    () => groupChildSessions(displayData?.transcripts ?? []),
    [displayData],
  );

  // The count under the list and the pager beside it both read this one total.
  // It is corrected for the rows this page folded away only when this response
  // is the whole result set; on a longer one the server's own total stands, so
  // the pager cannot end early (see `visibleTranscriptTotal`).
  const visibleTotal = displayData
    ? visibleTranscriptTotal(displayData.total, displayData.transcripts.length, grouping)
    : 0;

  const rows = useMemo(() => grouping.rootItems.map(discoverRow), [grouping]);
  const profiles = useMemo(() => new Map(rows.map((row) => [row.id, row.profileHref])), [rows]);
  const topics = useMemo(
    () => (popularTags ?? []).map((tag) => ({ name: tag.name, count: tag.usage_count })),
    [popularTags],
  );
  const collectives = collData?.collectives ?? [];

  const confirmedPage = displayData?.page ?? null;
  const agentTotal = displayData?.agent_total ?? 0;
  // The page count the status text reports describes the same visible set the
  // list and the pager describe.
  const totalPages = Math.max(1, Math.ceil(visibleTotal / TRANSCRIPT_PAGE_SIZE));

  // aria-busy reflects active work only. On a terminal error, or on a settled
  // rejection that is now awaiting a user retry, no request is in flight, so this
  // is false and the region is not announced as loading forever.
  const busy = isFetching;

  // One surface owns failure announcement; it is never repeated in the polite
  // status region below. A failure belongs to its own request, so asking for a
  // different page or filter gets its own loading state and its own answer.
  const failure = useRequestFailure(transcripts, JSON.stringify(params));
  const retrying = failure?.retrying ?? false;

  // The concise transient loading text, shared by the sr-only announcer and the
  // visible cue so both stay identical. When prior rows remain visible during a
  // page change it names both the requested page and the page still on screen.
  const busyMessage =
    confirmedPage != null && confirmedPage !== requestedPage
      ? `loading page ${requestedPage}; showing page ${confirmedPage} until it arrives`
      : `loading page ${requestedPage}`;

  // The polite live region carries only transient loading/loaded status; failure
  // is owned by the alert surface, so a failure is announced exactly once.
  let statusMessage: string;
  if (retrying) {
    statusMessage = "retrying";
  } else if (isLoading) {
    statusMessage = "loading session list";
  } else if (busy) {
    statusMessage = busyMessage;
  } else if (failure) {
    // A retry in flight is already answered by the first branch, so this arm is
    // only ever the settled failure, which the alert surface owns.
    statusMessage = "";
  } else if (confirmedPage != null) {
    statusMessage = `page ${confirmedPage} of ${totalPages} loaded`;
  } else {
    statusMessage = "";
  }

  let content: ReactNode;
  if (failure && displayData == null) {
    // With no rows to keep, the notice stands where the list would.
    content = (
      <RequestFailureState title="the transcripts could not be loaded" failure={failure} />
    );
  } else if ((isLoading && !failure) || !displayData) {
    content = (
      <div className="flex flex-col gap-4 animate-fade-up" aria-hidden="true">
        <div className="h-12 w-full max-w-96 animate-shimmer" />
        <div className="h-[420px] animate-shimmer" />
      </div>
    );
  } else {
    content = (
      <>
        {failure && (
          <div className="mb-4">
            <RequestFailureState
              title="this page could not be loaded"
              note="the transcripts below are the last ones loaded."
              failure={failure}
            />
          </div>
        )}
        {busy && (
          // A concise visible loading cue so sighted users see that the newer page
          // is loading while the prior page stays on screen (the pager already
          // reflects the requested page). Icon plus text carry the meaning, never
          // colour alone; the spin is reduced-motion safe. It is aria-hidden so
          // the single sr-only polite region above remains the sole announcer and
          // the message is not read twice. It sits above the unchanged results, so
          // no row is remounted and focus is not moved.
          <div
            aria-hidden="true"
            data-testid="session-list-loading"
            className="flex items-center gap-2 px-4 py-2 mb-4 border border-rule bg-surface text-[length:var(--fs-body)] text-ink-3"
          >
            <Loader2 size={14} className="text-ink-3 motion-safe:animate-spin" aria-hidden="true" />
            <span className="mono tnum">{busyMessage}</span>
          </div>
        )}
        <div ref={resultsRef} aria-busy={busy} data-testid="session-list-results">
          <DiscoverList
            transcripts={rows}
            total={visibleTotal}
            pageSize={TRANSCRIPT_PAGE_SIZE}
            filters={filters}
            onFiltersChange={setFilters}
            harnesses={harnessFacets}
            topics={topics}
            transcriptHref={(row) => `/transcripts/${row.id}`}
            publisherHref={(row) => profiles.get(row.id) ?? null}
            onNavigate={(href) => router.push(href)}
            beforeList={
              collectives.length > 0 && (
                <section className="on-found" aria-label={DiscoverLabel.Collectives.wire}>
                  <span>collectives</span>
                  <OverflowList
                    items={collectives.map(({ id, name }) => (
                      <Link key={id} href={`/collectives/${encodeURIComponent(id)}`}>{name}</Link>
                    ))}
                    limit={COLLECTIVES_SHOWN}
                    label={DiscoverLabel.Collectives.wire}
                    noun={["collective", "collectives"]}
                  />
                </section>
              )
            }
            afterList={
              <>
                <AgentSessionGroup agentTotal={agentTotal} baseParams={params} />
                <ScopedGroupedHelperSection params={params} />
              </>
            }
          />
        </div>
      </>
    );
  }

  // The polite status region is mounted persistently across every render branch
  // (loading, error, and results) so a live region always exists before its
  // content changes, which reliable announcement requires.
  return (
    <div>
      <p
        role="status"
        aria-live="polite"
        className="sr-only"
        data-testid="session-list-status"
      >
        {statusMessage}
      </p>
      {content}
    </div>
  );
}

"use client";

import { VillageReviewDecision } from "@peasant-labs/schema";

import { use, useCallback, useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { Lock } from "lucide-react";
import { useAuth } from "@/providers/AuthProvider";
import { loginHref } from "@/lib/signIn";
import { OnCrumb, OnEmpty, OnHead, OnPage } from "@/components/online/Page";
import type { VillageSessionListItem } from "@peasant-labs/schema";
import { useGroup } from "@/lib/queries/groups";
import { isApiErrorStatus } from "@/lib/api";
import { CollectiveReadError } from "@/components/collective/page/CollectiveStates";
import { usePendingShares, useBatchReview } from "@/lib/queries/groupReview";
import { useGroupedPendingShares } from "@/lib/queries/groupedCollectives";
import { GROUPED_TOP_LEVEL_PAGE_SIZE } from "@/lib/queries/helperGroups";
import { buildReviewTree, toReviewRows } from "@/lib/review/tree";
import type { ReviewDecision } from "@/lib/review/types";
import { sessionRows, toggleNode } from "@/lib/contribute/selection";
import { groupedReviewSelection } from "@/lib/contribute/groupedSelection";
import { helperItemID, useCollectiveIdentitySelection } from "@/lib/contribute/helperSelection";
import { applyFilters, harnessCounts, type ContributeFilters } from "@/lib/contribute/filter";
import ContributeTree from "@/components/contribute/ContributeTree";
import MetaItems from "@/components/MetaItems";
import { ReviewPageTestId } from "@/app/collectives/[id]/review/reviewTestId";
import TranscriptPreview from "@/components/contribute/TranscriptPreview";
import {
  ScopedOwnerHelperTree,
  ScopedUnownedHelperGroups,
  helperGroupsByTranscript,
  unownedGroupedItems,
} from "@/components/transcript/ScopedHelperGroups";
import ScopedGroupedContinuation from "@/components/transcript/ScopedGroupedContinuation";
import { Button, ProviderName } from "@/lib/ft-ui";
import { isHarness } from "@/lib/harness";
import RequestFailureState from "@/components/RequestFailureState";

/**
 * Owner-only review of pending submissions. Session rows put preview and a
 * single-session decision together; checkboxes retain explicit bulk decisions.
 * Started sessions and saved helper threads keep their canonical disclosures,
 * shared selection identities and server-resolved access boundaries.
 */
export default function GroupReviewPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = use(params);
  const collective = useGroup(id);
  const group = collective.data;
  const { isLoading: sessionLoading, isLoggedIn } = useAuth();
  const isOwner = group?.your_role === "owner";
  const listing = usePendingShares(id, isOwner);
  const { data: pending, isLoading: pendingLoading } = listing;
  // Keep the failed read and its retry control mounted while that retry runs.
  const [retryingListing, setRetryingListing] = useState(false);
  const listingFailed = listing.isError || retryingListing;
  const review = useBatchReview(id);

  const [previewId, setPreviewId] = useState<string | null>(null);
  const [quickDecisionID, setQuickDecisionID] = useState<string | null>(null);
  const [filters, setFilters] = useState<ContributeFilters>({ search: "", harness: null });
  // Rows the server reported as no longer waiting on the LAST action: another
  // owner decided them, or their author made them private. They stay
  // on screen, marked and unselectable, until the refetched queue drops them:
  // a reviewer must be able to see which of their rows went stale, not just
  // watch a selection silently shrink.
  const [skipped, setSkipped] = useState<ReadonlySet<string>>(new Set());
  // Rows whose preview the server stopped serving while the page was open.
  const [unreadable, setUnreadable] = useState<ReadonlySet<string>>(new Set());
  const stale = useMemo(() => new Set([...skipped, ...unreadable]), [skipped, unreadable]);
  // The transcript being read left the queue and nobody decided it here.
  const [previewLost, setPreviewLost] = useState(false);

  // The grouped read of the SAME queue: it supplements the flat review tree
  // with the saved helper threads the server grouped under each submission.
  // A failed or still-loading grouped read removes nothing -- the flat tree
  // above stays the authority for its own rows. The read pages, so a later
  // grouped owner or helper-only context container still has its grouped exit;
  // the server's own total decides the next page.
  const grouped = useGroupedPendingShares(
    id,
    { limit: GROUPED_TOP_LEVEL_PAGE_SIZE },
    isOwner,
  );
  const groupedItems = useMemo(() => grouped.items, [grouped.items]);
  const helperGroups = useMemo(() => helperGroupsByTranscript(groupedItems), [groupedItems]);
  // A helper is decidable only while the row it was served with is still a
  // live pending submission for this collective, and not already answered by
  // another reviewer on this page's last action.
  const helperDisabled = useCallback(
    (item: VillageSessionListItem) => {
      const row = item.transcript;
      const pendingRow = row?.pending;
      const itemID = helperItemID(item);
      return (
        itemID == null ||
        !row ||
        !pendingRow ||
        pendingRow.transcript_id !== row.session.id ||
        stale.has(itemID)
      );
    },
    [stale],
  );
  const helper = useCollectiveIdentitySelection(helperDisabled);
  // The ONE identity set both surfaces read: a submission the flat queue draws
  // and a helper disclosure nests is one selection, so it is counted once and
  // both of its checkboxes state the same thing.
  const selection = helper.selectedIds;

  const shares = useMemo(() => pending ?? [], [pending]);
  const rows = useMemo(() => toReviewRows(shares, stale), [shares, stale]);
  const rowByID = useMemo(() => new Map(rows.map((row) => [row.id, row])), [rows]);
  const filteredRows = useMemo(() => applyFilters(rows, filters), [rows, filters]);
  const tree = useMemo(() => buildReviewTree(filteredRows), [filteredRows]);
  const counts = useMemo(() => harnessCounts(rows, filters.search), [rows, filters.search]);
  // Reading the first submission is safe; selection always waits for a checkbox.
  const activePreviewId = rows.some((row) => row.id === previewId && !row.stale)
    ? previewId : tree.flatMap((project) => project.children.flatMap((branch) => branch.children)).find((session) => !session.locked)?.id ?? null;

  const forgetSelection = helper.forget;
  const refetchListing = listing.refetch;
  const refetchGrouped = grouped.refreshOrigin;
  const handleUnavailable = useCallback(
    (transcriptID: string) => {
      setUnreadable((current) => (current.has(transcriptID) ? current : new Set([...current, transcriptID])));
      setPreviewLost(true);
      forgetSelection(new Set([transcriptID]));
      void refetchListing();
      void refetchGrouped();
    },
    [forgetSelection, refetchListing, refetchGrouped],
  );
  const handlePreview = useCallback((transcriptID: string) => {
    setPreviewLost(false);
    setPreviewId(transcriptID);
  }, []);
  // The queue can also drop the transcript being read on its own refetch,
  // before the preview asks for it again. A row decided here is not lost.
  const decidedHere = useRef(new Set<string>());
  const lastPreviewId = useRef<string | null>(null);
  useEffect(() => {
    const last = lastPreviewId.current;
    lastPreviewId.current = activePreviewId;
    if (last != null && last !== activePreviewId && !rowByID.has(last) && !decidedHere.current.has(last)) {
      setPreviewLost(true);
    }
  }, [activePreviewId, rowByID]);
  // Once the queue drops an unreadable row its mark is spent: if the author
  // shares the transcript again, it returns as an ordinary waiting row.
  if (pending != null && [...unreadable].some((rowID) => !rowByID.has(rowID))) {
    setUnreadable(new Set([...unreadable].filter((rowID) => rowByID.has(rowID))));
  }

  // Every transcript the flat tree actually draws, folded rows included. A
  // grouped owner named here is ALREADY represented, so the grouped exit below
  // skips it instead of mounting a second owner row.
  const flatOwnerIds = useMemo(
    () => new Set(tree.flatMap((project) => sessionRows(project).map((row) => row.id))),
    [tree],
  );
  const groupedFallback = useMemo(
    () => unownedGroupedItems(groupedItems, flatOwnerIds),
    [groupedItems, flatOwnerIds],
  );
  // Grouped content the flat queue did not carry, plus the way to any grouped
  // page not read yet. Either one is enough that the queue is not empty.
  const hasGroupedExit = groupedFallback.length > 0 || grouped.remainingItems > 0;
  const listingUnavailable = listingFailed && (pending == null || (tree.length === 0 && !hasGroupedExit));

  /**
   * The selection, narrowed to the rows the QUEUE still holds.
   *
   * A selection is a set of ids and the queue is refetched, so a row a
   * reviewer ticked can disappear from under them - another owner decided it -
   * and leave its id behind. Counting that id would state a number no ticked
   * row on screen accounts for, and send it on the next decision. Reconciling
   * here rather than pruning in an effect means the count is DERIVED from the
   * queue and cannot drift from it.
   *
   * It narrows against every fetched row, NOT against the filtered tree: a row
   * hidden by the search or harness filter has not left the queue and
   * deliberately keeps its selection, which is the same rule select-all
   * follows.
   */
  const queuedIds = useMemo(() => new Set(rows.map((row) => row.id)), [rows]);
  const selected = useMemo(
    () => new Set([...selection].filter((id) => queuedIds.has(id))),
    [selection, queuedIds],
  );
  // The helper rows the queue still holds: one that left it since it was ticked
  // must not be counted or resent. Their ids are already part of `selected` (the
  // shared identity set), so the union below counts each identity once.
  const queuedHelperItems = useMemo(
    () =>
      [...helper.helperItems.values()].filter((item) => {
        const id = helperItemID(item);
        return id != null && queuedIds.has(id);
      }),
    [helper.helperItems, queuedIds],
  );
  const queuedHelperIds = useMemo(
    () => new Set(queuedHelperItems.map((item) => helperItemID(item)).filter((id): id is string => id != null)),
    [queuedHelperItems],
  );
  const selectedCount = new Set([...selected, ...queuedHelperIds]).size;

  // Pending covers the wait for the session too: the read is not sent until the
  // viewer is known, and "not found" must never show before it has answered.
  if (collective.isPending || (isOwner && pendingLoading && !retryingListing)) {
    return (
      <OnPage tight testId={ReviewPageTestId.Loading.wire}>
        <div className="h-4 w-40 bg-surface-hover animate-shimmer" />
        <div className="h-16 w-72 bg-surface-hover animate-shimmer" />
        <div className="h-64 w-full bg-surface-hover animate-shimmer" />
      </OnPage>
    );
  }

  // A 404 is the not-found notice below; other failures say what broke.
  if (collective.isError && !isApiErrorStatus(collective.error, 404)) {
    return (
      <CollectiveReadError
        crumb={[{ label: "collectives", href: "/collectives" }, { label: "review" }]}
        title={null}
        message={collective.error.message}
        retrying={collective.isFetching}
        onRetry={() => void collective.refetch()}
      />
    );
  }

  if (!group || !isOwner) {
    // Somebody who is not signed in is offered the one thing that could change
    // the answer, and returns to this page afterwards.
    const signedOut = !sessionLoading && !isLoggedIn;
    return (
      <OnPage tight>
        {group && (
          <OnCrumb
            items={[
              { label: "collectives", href: "/collectives" },
              { label: <span className="normal-case">{group.group.name}</span>, href: `/collectives/${id}` },
              { label: "review" },
            ]}
          />
        )}
        <OnEmpty
          headingLevel={1}
          icon={<Lock aria-hidden="true" />}
          title={
            signedOut
              ? "log in to review transcripts for this collective"
              : group
                ? "only an owner of this collective can review its transcripts"
                : "collective not found"
          }
          testId={ReviewPageTestId.NonOwnerNotice.wire}
          actions={
            <>
              {signedOut && (
                <Link href={loginHref(`/collectives/${id}/review`)} className="btn btn-primary">
                  log in
                </Link>
              )}
              <Link href={group ? `/collectives/${id}` : "/collectives"} className="btn btn-secondary">
                back to <span className="normal-case">{group ? group.group.name : "collectives"}</span>
              </Link>
            </>
          }
        />
      </OnPage>
    );
  }

  function handleToggle(node: Parameters<typeof toggleNode>[1]) {
    helper.applyTreeSelection(toggleNode(selection, node));
  }

  // Select-all / deselect-all acts on the leaves the tree currently SHOWS, so
  // a row hidden by the search or harness filter keeps whatever state it had
  // and a filtered view can never silently add a row to a decision.
  function handleToggleAll(ids: string[], selectAll: boolean) {
    const next = new Set(selection);
    for (const rowID of ids) {
      if (selectAll) next.add(rowID);
      else next.delete(rowID);
    }
    helper.applyTreeSelection(next);
  }

  async function decide(status: ReviewDecision, quickID?: string) {
    if (review.isPending || (!quickID && selectedCount === 0)) return;
    setQuickDecisionID(quickID ?? null);
    // Tree rows and individually ticked helper members are ONE set of explicit
    // transcript ids: the decision names submissions, never a group id and
    // never a parent/sibling a helper happened to be grouped under.
    const ids = quickID ? [quickID] : [...new Set([...selected, ...groupedReviewSelection(queuedHelperItems)])];
    try {
      const outcome = await review.mutateAsync({ transcript_ids: ids, status });
      // Every id the server answered about leaves the selection: a decided row
      // is done, and a stale row can never be decided from here — leaving it
      // ticked would resend it on every later action and make the count
      // disagree with the row, which is drawn disabled. The stale ids stay
      // VISIBLE and marked, so the reviewer can see what was not decided
      // instead of the rows simply vanishing.
      const answered = new Set([...outcome.decided, ...outcome.already_decided]);
      for (const answeredID of answered) decidedHere.current.add(answeredID);
      setSkipped(new Set(outcome.already_decided));
      helper.forget(answered);
    } catch {
      // The mutation keeps its error beside the action, with selection intact.
    }
  }

  const deciding = review.isPending;

  return (
    <OnPage tight>
      <OnCrumb
        items={[
          { label: "collectives", href: "/collectives" },
          { label: <span className="normal-case">{group.group.name}</span>, href: `/collectives/${id}` },
          { label: "review" },
        ]}
      />
      <OnHead title="review transcripts" />

      {previewLost && (
        <div role="status" className="on-notice" data-testid={ReviewPageTestId.PreviewLost.wire}>
          <p>
            the transcript you were reading is no longer available to review. its author made it private or withdrew it,
            or another owner decided it.
          </p>
        </div>
      )}
      {listingFailed && (
        <RequestFailureState
          title="the review queue could not load"
          message="the waiting transcripts could not be read. retry to load the queue before making a decision."
          retryLabel="retry review queue"
          retryDisabled={listing.isFetching || retryingListing}
          onRetry={() => {
            setRetryingListing(true);
            void listing.refetch().finally(() => setRetryingListing(false));
          }}
        />
      )}
      {listingUnavailable ? null : tree.length === 0 && !hasGroupedExit ? (
        <div className="border border-rule bg-surface px-5 py-12 text-center" data-testid={ReviewPageTestId.EmptyQueue.wire}>
          <p className="text-sm text-ink-3">nothing is waiting for review in this collective.</p>
        </div>
      ) : (
        <>
          {tree.length > 0 && (
            <div className="on-contribute-workspace on-review-workspace" data-testid="review-panel">
              <div className="on-contribute-columns">
                <div className="on-contribute-browser">
                  <ContributeTree
                    tree={tree}
                    selection={selected}
                    onToggleNode={handleToggle}
                    onToggleAll={handleToggleAll}
                    onPreview={handlePreview}
                    previewId={activePreviewId}
                    layout="sessions"
                    selectionSummary={<MetaItems items={[
                      `${filteredRows.filter((row) => !row.stale).length} waiting`,
                      <span key="selected" data-testid={ReviewPageTestId.SelectionCount.wire}>{selectedCount} selected</span>,
                    ]} />}
                    filters={filters}
                    onFiltersChange={setFilters}
                    harnessCounts={counts}
                    countNoun="transcript"
                    emptyLabel="no waiting transcripts match this filter."
                    sessionFacts={(session) => {
                      const row = rowByID.get(session.id)!;
                      return <span className="on-review-facts">
                        <span>{row.project_display_name}</span>
                        {row.git_branch && <span>{row.git_branch}</span>}
                        <span>{row.share.owner?.kind === "profile" ? `@${row.owner_label}` : row.owner_label}</span>
                        {isHarness(row.model_provider) ? <ProviderName harness={row.model_provider} /> : <span>{row.model_provider}</span>}
                        <span>{new Date(row.share.shared_at).toLocaleDateString("en-US", { month: "short", day: "numeric" })}</span>
                      </span>;
                    }}
                    sessionActions={(session) => (
                      <div className="on-review-row-actions">
                        <Button size="sm" variant="secondary" disabled={deciding || listing.isFetching || session.locked}
                          loading={deciding && quickDecisionID === session.id && review.variables?.status === VillageReviewDecision.Approved}
                          aria-label={`approve ${session.label}`} onClick={() => void decide("approved", session.id)}>approve</Button>
                        <Button size="sm" variant="ghost" disabled={deciding || listing.isFetching || session.locked}
                          loading={deciding && quickDecisionID === session.id && review.variables?.status === VillageReviewDecision.Rejected}
                          aria-label={`reject ${session.label}`} onClick={() => void decide("rejected", session.id)}>reject</Button>
                        {review.isError && quickDecisionID === session.id && <p role="alert" className="on-review-error">
                          {review.error instanceof Error ? review.error.message : "the decision could not be applied. try again."}
                        </p>}
                      </div>
                    )}
                    helperGroupSlot={(session, owner) => {
                      const groups = helperGroups.get(session.id);
                      // A submission with no saved helper group renders
                      // unchanged: no tree, and no marker claiming one.
                      if (groups == null || groups.length === 0) return undefined;
                      return (
                        <ScopedOwnerHelperTree
                          owner={owner}
                          groups={groups}
                          onRefreshOrigin={grouped.refreshOrigin}
                          selection={helper.contract}
                        />
                      );
                    }}
                  />
                </div>
                <div className="on-contribute-preview">
                  <TranscriptPreview transcriptId={activePreviewId} onUnavailable={handleUnavailable} />
                </div>
              </div>
            </div>
          )}
          {/* The grouped exits the flat queue above did not draw: the context
              containers it has no row for, and each submission it does not
              carry. Mounted OUTSIDE the tree branch, so an empty or partial
              queue still reaches the saved helper threads the server grouped --
              and a submission the tree already draws is skipped, never mounted
              twice. */}
          {hasGroupedExit && (
            <div className="border border-rule bg-surface" data-testid="grouped-helper-fallback">
              <ScopedUnownedHelperGroups
                items={groupedItems}
                representedOwnerIds={flatOwnerIds}
                onRefreshOrigin={grouped.refreshOrigin}
                selection={helper.contract}
              />
              <ScopedGroupedContinuation
                remaining={grouped.remainingItems}
                busy={grouped.isFetchingNextPage}
                onLoadMore={() => void grouped.fetchNextPage()}
              />
            </div>
          )}
        </>
      )}

      {review.isSuccess && (review.data?.decided.length ?? 0) > 0 && <p role="status" className="on-review-result">
        {review.data!.decided.length} {review.variables?.status === VillageReviewDecision.Approved ? "approved" : "rejected"}
      </p>}
      {(selectedCount > 0 || skipped.size > 0 || (review.isError && quickDecisionID == null)) && <div className="on-contribute-footer">
        <div className="on-contribute-footer-inner">
          <div className="flex flex-col gap-1 min-w-0">
            <p className="text-[length:var(--fs-label)] font-mono text-ink-3 tabular-nums">
              {selectedCount} selected
            </p>
            {skipped.size > 0 && (
              <p className="text-[length:var(--fs-label)] font-mono text-ink-3 tabular-nums" data-testid="review-stale-notice">
                {skipped.size} skipped: already decided, or made private by the author
              </p>
            )}
            {review.isError && quickDecisionID == null && (
              <p className="text-[length:var(--fs-body)] text-danger" data-testid="review-error">
                {review.error instanceof Error ? review.error.message : "the decision could not be applied."}
              </p>
            )}
          </div>
          {selectedCount > 0 && <div className="flex flex-wrap items-center gap-2">
            <Button
              variant="ghost"
              loading={deciding && quickDecisionID == null && review.variables?.status === VillageReviewDecision.Rejected}
              disabled={selectedCount === 0 || deciding}
              onClick={() => void decide("rejected")}
            >
              reject selected
            </Button>
            <Button
              variant="primary"
              loading={deciding && quickDecisionID == null && review.variables?.status === VillageReviewDecision.Approved}
              disabled={selectedCount === 0 || deciding}
              onClick={() => void decide("approved")}
            >
              approve selected
            </Button>
          </div>}
        </div>
      </div>}
    </OnPage>
  );
}

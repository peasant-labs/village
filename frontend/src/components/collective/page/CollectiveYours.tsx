"use client";

import { VillageShareStatus, type HelperGroupSummary } from "@peasant-labs/schema";
import { useState } from "react";
import Link from "next/link";
import { ConfirmInline, SessionGroupDisclosure, TranscriptRowTitle } from "@/lib/ft-ui";
import { WithdrawLabel } from "./withdrawLabel";
import { useUnshareTranscript } from "@/lib/queries/transcripts";
import { formatRelativeTime } from "@/lib/format";
import { type SessionIdentity, childSessionGroupLabel, childSessionsByRowID, groupSessionRows } from "@/lib/childSessions";
import { transcriptHref } from "@/lib/transcriptContext";
import type { UserGroupShare } from "@/lib/types";
import RequestFailureState from "@/components/RequestFailureState";
import { ChildSessionDisclosureTestId } from "@/components/transcript/childSessionDisclosureTestId";
import { ScopedOwnerHelperGroups, ScopedUnownedHelperGroups, helperGroupsByTranscript, unownedGroupedItems } from "@/components/transcript/ScopedHelperGroups";
import ScopedGroupedContinuation from "@/components/transcript/ScopedGroupedContinuation";
import { CollectivePageTestId } from "./collectiveHeadLabel";
import type { CollectiveYoursRead } from "./useCollectiveYours";

/** What every row of the list shares. */
interface YoursList {
  groupID: string;
  now: number;
  /** The transcript being withdrawn; one at a time. */
  withdrawing: string | undefined;
  /** Resolves when the server has answered, whatever it answered. */
  onWithdraw: (transcriptID: string) => Promise<void>;
  helperGroups: ReadonlyMap<string, HelperGroupSummary[]>;
  onRefreshOrigin: () => void;
}

/** One of the viewer's own transcripts here, with the way to take it back. */
function YoursRow({ share, list }: { share: UserGroupShare; list: YoursList }) {
  const title = share.title || "untitled";
  return (
    <div data-helper-group-owner={list.helperGroups.has(share.id) ? share.id : undefined}>
      <div className="on-yours-row">
        <div className="on-yours-text">
          <TranscriptRowTitle
            className="on-bare-title"
            title={<Link href={transcriptHref(share.id, { kind: "collective", id: list.groupID })}>{title}</Link>}
            titleText={title}
          />
          <span className="on-yours-line">
            <time dateTime={share.shared_at}>{formatRelativeTime(share.shared_at, list.now)}</time>
            {share.status === VillageShareStatus.Pending && <span>waits for approval</span>}
          </span>
        </div>
        {/* The question reads only "withdraw?", so the group says of which transcript. */}
        <span role="group" aria-label={title} className="on-yours-act">
          <ConfirmInline
            label={WithdrawLabel.Action.wire}
            aria-label={`${WithdrawLabel.Action.wire} ${title}`}
            busy={list.withdrawing === share.id}
            disabled={list.withdrawing !== undefined}
            onConfirm={() => list.onWithdraw(share.id)}
          />
        </span>
      </div>
      <ScopedOwnerHelperGroups groups={list.helperGroups.get(share.id)} onRefreshOrigin={list.onRefreshOrigin} />
    </div>
  );
}

/** The transcripts one of the viewer's own started, behind the shared control. */
function YoursStarted({ parentID, started, list }: { parentID: string; started: UserGroupShare[]; list: YoursList }) {
  const [expanded, setExpanded] = useState(false);
  const rowsID = `collective-yours-started-${parentID}`;
  if (started.length === 0) return null;
  return (
    <div data-parent-transcript-id={parentID}>
      <SessionGroupDisclosure
        label={childSessionGroupLabel(started.length)}
        collapsedLabel={childSessionGroupLabel(started.length)}
        expanded={expanded}
        onToggle={() => setExpanded((open) => !open)}
        rowsID={rowsID}
        testID={ChildSessionDisclosureTestId.Root.wire}
        bare
      >
        <div id={rowsID} data-testid={ChildSessionDisclosureTestId.Rows.wire} className="on-yours-started">
          {started.map((child) => <YoursRow key={child.id} share={child} list={list} />)}
        </div>
      </SessionGroupDisclosure>
    </div>
  );
}

/** The transcript id of a contribution is its row identity here. */
function shareIdentity(share: UserGroupShare): SessionIdentity {
  return { rowID: share.id, parentSessionID: share.parent_session_id, parentRowID: share.parent_transcript_id };
}

/**
 * Everything the viewer published to this collective, those that still wait for
 * approval included, each with a way to withdraw it. The server's list is the
 * whole set, so there is no pager.
 */
export default function CollectiveYours({ groupID, yours }: { groupID: string; yours: CollectiveYoursRead }) {
  const { grouped, failure } = yours;
  const withdraw = useUnshareTranscript();
  const [now] = useState(() => Date.now());

  const rows = yours.rows ?? [];
  const folded = groupSessionRows(rows, shareIdentity);
  const started = childSessionsByRowID(folded, shareIdentity);
  const represented = new Set(rows.map((row) => row.id));
  const unowned = unownedGroupedItems(grouped.items, represented);
  const list: YoursList = {
    groupID,
    now,
    withdrawing: withdraw.isPending ? withdraw.variables.transcriptId : undefined,
    onWithdraw: (transcriptId) => new Promise((resolve) => withdraw.mutate({ transcriptId, groupId: groupID }, { onSettled: () => resolve() })),
    helperGroups: helperGroupsByTranscript(grouped.items),
    onRefreshOrigin: grouped.refreshOrigin,
  };

  return (
    <div className="on-yours" data-testid={CollectivePageTestId.Yours.wire}>
      {failure && <RequestFailureState title="your transcripts here could not be loaded" failure={failure} />}
      {withdraw.isError && <p role="alert" className="on-yours-alert">could not withdraw the transcript: {withdraw.error.message}. try again.</p>}
      {!failure && yours.loading && <p role="status" className="on-muted">loading your transcripts</p>}
      {!failure && yours.rows && rows.length === 0 && unowned.length === 0 && <p className="on-muted">you have published nothing here.</p>}
      {folded.rootItems.map((share) => (
        <div key={share.id} className="on-yours-item">
          <YoursRow share={share} list={list} />
          <YoursStarted parentID={share.id} started={started.get(share.id) ?? []} list={list} />
        </div>
      ))}
      {(unowned.length > 0 || grouped.remainingItems > 0) && (
        <div data-testid={CollectivePageTestId.HelperThreads.wire}>
          <ScopedUnownedHelperGroups items={grouped.items} representedOwnerIds={represented} onRefreshOrigin={grouped.refreshOrigin} />
          <ScopedGroupedContinuation remaining={grouped.remainingItems} busy={grouped.isFetchingNextPage} onLoadMore={() => void grouped.fetchNextPage()} />
        </div>
      )}
    </div>
  );
}

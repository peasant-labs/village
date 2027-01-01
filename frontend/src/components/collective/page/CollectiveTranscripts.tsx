"use client";

import { useState, type ReactNode } from "react";
import { FileStack } from "lucide-react";
import { Button, Checkbox, ConfirmInline } from "@/lib/ft-ui";
import { OnEmpty } from "@/components/online/Page";
import { ViewMenu, ViewMenuOne } from "@/lib/ft-ui";
import RequestFailureState from "@/components/RequestFailureState";
import CollectiveRepos from "@/components/group/CollectiveRepos";
import { ScopedOwnerHelperGroups, ScopedUnownedHelperGroups, helperGroupsByTranscript, unownedGroupedItems } from "@/components/transcript/ScopedHelperGroups";
import ScopedGroupedContinuation from "@/components/transcript/ScopedGroupedContinuation";
import { collectiveTranscriptRow, pullRequestCells, rootChildCounts } from "@/lib/adapters/collective";
import { childSessionsByParentID, groupChildSessions } from "@/lib/childSessions";
import { collectiveTranscriptRow as listRow, resolveAttribution } from "@/lib/format";
import { publicProfile } from "@/lib/publicOwner";
import { useGroupedCollective } from "@/lib/queries/groupedCollectives";
import { useGroupTranscripts } from "@/lib/queries/groups";
import { GROUPED_TOP_LEVEL_PAGE_SIZE } from "@/lib/queries/helperGroups";
import { useRequestFailure } from "@/lib/requestFailure";
import type { GroupTranscript, GroupTranscriptStats } from "@/lib/types";
import CollectiveTranscriptsTable, { CollectivePager } from "./CollectiveTranscriptsTable";
import CollectiveYours from "./CollectiveYours";
import { CollectivePageTestId } from "./collectiveHeadLabel";
import {
  ALL_COLLECTIVE_GROUP_BYS,
  CollectiveGroupBy,
  DEFAULT_COLLECTIVE_VIEW,
  PublishedBy,
  collectiveViewLabel,
  parseCollectiveGroupBy,
  pickedPerson,
  type CollectiveView,
  type PublishedByChoice,
} from "./collectiveView";
import { useCollectiveRemoval } from "./useCollectiveRemoval";
import type { CollectiveYoursRead } from "./useCollectiveYours";

const GROUP_BY_OPTIONS = ALL_COLLECTIVE_GROUP_BYS.map((by) => ({ value: by.wire, label: by.label }));

/** How many root transcripts one page of the list holds. */
export const COLLECTIVE_PAGE_SIZE = 20;

/**
 * The collective's transcripts as one list. A menu narrows it to one person or
 * to the viewer's own, or groups it by repository; an owner's removal puts a
 * tick box on the same rows. The server pages the list by root transcript, so
 * a person's filter and the repositories describe the page on screen, and the
 * line under the list says so.
 */
export default function CollectiveTranscripts({
  groupID,
  viewerID,
  firstPage,
  stats,
  empty,
  view,
  onView,
  yours,
  removing,
  onRemovingDone,
  action,
  narrow,
}: {
  groupID: string;
  /** The signed-in account, when there is one. */
  viewerID: string | undefined;
  /** Page one, which the collective's own read already holds. */
  firstPage: GroupTranscript[];
  stats: GroupTranscriptStats | undefined;
  /** The collective holds no transcript the viewer can read. */
  empty: boolean;
  view: CollectiveView;
  onView: (view: CollectiveView) => void;
  /** What the viewer published here; "you" is a choice when there is any. */
  yours: CollectiveYoursRead;
  /** The owner is picking transcripts out to remove. */
  removing: boolean;
  onRemovingDone: () => void;
  /** A control that shares the list's toolbar. */
  action?: ReactNode;
  /** The page has its phone layout: the menu stands at the left, not at the end of its line. */
  narrow: boolean;
}) {
  const [index, setIndex] = useState(0);
  // The server pages by root: a page is this many roots, each with the
  // transcripts it started.
  const pageCount = Math.max(1, Math.ceil((stats?.total_root_transcripts ?? 0) / COLLECTIVE_PAGE_SIZE));
  const page = Math.min(index, pageCount - 1);
  const later = useGroupTranscripts(groupID, page, COLLECTIVE_PAGE_SIZE, page > 0);
  const laterFailure = useRequestFailure(later, `${groupID}:${page}`);
  const grouped = useGroupedCollective(groupID, { limit: GROUPED_TOP_LEVEL_PAGE_SIZE }, true);
  const groupedFailure = useRequestFailure(grouped, groupID);
  const removal = useCollectiveRemoval(groupID);
  const [now] = useState(() => new Date());

  // A placeholder belongs to the previous page. Never label those rows as the
  // newly selected page, including while its request is delayed or fails.
  const loading = page > 0 && (later.isPending || later.isPlaceholderData);
  const failure = page > 0 ? laterFailure : null;
  const onPage = page === 0 ? firstPage : !later.isPlaceholderData && !laterFailure ? (later.data ?? []) : [];

  // Only a person the viewer may identify can be picked. An anonymous row has
  // no id, and one shared "anon" choice would claim they are all one person.
  const people = new Map<string, string>();
  for (const row of onPage) {
    const profile = publicProfile(row.owner);
    if (profile && profile.id !== viewerID) people.set(profile.id, resolveAttribution(row.owner).label);
  }

  const shown = removing ? { ...DEFAULT_COLLECTIVE_VIEW, by: pickedPerson(view.by) ?? PublishedBy.Everyone } : view;
  const person = pickedPerson(shown.by);
  const visible = person ? onPage.filter((row) => publicProfile(row.owner)?.id === person.profileID) : onPage;

  const cells = pullRequestCells(visible);
  // A page holds whole families, so a started transcript always finds its root
  // here. One whose root the viewer cannot read keeps its own row.
  const folded = groupChildSessions(visible.map(listRow));
  const childSessions = childSessionsByParentID(folded);
  const tableRows = new Map(visible.map((row) => [row.id, collectiveTranscriptRow(row, cells, now)]));
  const rows = folded.rootItems.map((item) => tableRows.get(item.transcript.id)!);
  const childRows = new Map(
    [...childSessions].map(([rootID, started]) => [rootID, started.map((item) => tableRows.get(item.transcript.id)!)]),
  );
  const { roots: rootCount, children: childCount } = stats
    ? rootChildCounts(stats)
    : { roots: rows.length, children: visible.length - rows.length };

  const helpers = helperGroupsByTranscript(grouped.items);
  const represented = new Set(onPage.map((row) => row.id));
  const hasUnowned = unownedGroupedItems(grouped.items, represented).length > 0 || grouped.remainingItems > 0;

  const visibleIDs = visible.map((row) => row.id);
  const turnTo = (next: number) => {
    removal.clear();
    setIndex(next - 1);
  };

  const choices: { value: string; by: PublishedByChoice; label: string; ownCase?: boolean }[] = [
    { value: PublishedBy.Everyone.wire, by: PublishedBy.Everyone, label: PublishedBy.Everyone.label },
    ...(yours.any || view.by === PublishedBy.You ? [{ value: PublishedBy.You.wire, by: PublishedBy.You, label: PublishedBy.You.label }] : []),
    // A person picked on another page stays a choice here, so the button's
    // name and the menu always agree.
    ...[...(person ? new Map(people).set(person.profileID, person.label) : people)].map(([profileID, label]) => ({
      value: profileID,
      by: person?.profileID === profileID ? person : { profileID, label },
      label: `@${label}`,
      ownCase: true,
    })),
  ];
  const pickPublisher = (value: string) => {
    const by = choices.find((choice) => choice.value === value)?.by ?? PublishedBy.Everyone;
    onView({ by, groupBy: by === PublishedBy.You ? CollectiveGroupBy.Nothing : view.groupBy });
  };
  const menu = (
    <ViewMenu label="show" value={collectiveViewLabel(shown)} alignEnd={!narrow}>
      <ViewMenuOne label="published by" options={choices} value={choices.find(({ by }) => by === shown.by)?.value ?? PublishedBy.Everyone.wire} onChange={pickPublisher} />
      {shown.by !== PublishedBy.You && (
        <ViewMenuOne
          label="group by"
          options={GROUP_BY_OPTIONS}
          value={shown.groupBy.wire}
          onChange={(wire) => onView({ ...view, groupBy: parseCollectiveGroupBy(wire) })}
        />
      )}
    </ViewMenu>
  );

  const helperThreads = (
    <>
      {groupedFailure && <RequestFailureState title="the saved helper threads could not be loaded" failure={groupedFailure} />}
      {/* These are not known to be the picked person's. */}
      {!person && hasUnowned && (
        <div data-testid={CollectivePageTestId.HelperThreads.wire} className="on-one-list-helpers">
          <ScopedUnownedHelperGroups items={grouped.items} representedOwnerIds={represented} onRefreshOrigin={grouped.refreshOrigin} />
          <ScopedGroupedContinuation remaining={grouped.remainingItems} busy={grouped.isFetchingNextPage} onLoadMore={() => void grouped.fetchNextPage()} />
        </div>
      )}
    </>
  );

  // A collective can hold saved helper threads and no transcript of its own.
  if (empty) {
    return (
      <div className="on-one-list" data-testid={CollectivePageTestId.List.wire}>
        {!hasUnowned && (
          <OnEmpty
            icon={<FileStack />}
            title="no transcripts yet"
            body="sessions published to this collective show up here."
            headingLevel={3}
            testId="collective-no-transcripts"
            actions={action}
          />
        )}
        {helperThreads}
      </div>
    );
  }

  return (
    <div className="on-one-list" data-testid={CollectivePageTestId.List.wire}>
      {removing ? (
        <div className="on-removing" role="group" aria-label="remove transcripts">
          <Checkbox
            checked={visibleIDs.length > 0 && visibleIDs.every((id) => removal.selected.has(id))}
            disabled={removal.busy}
            onChange={(on) => removal.select(visibleIDs, on)}
          >
            select all on this page
          </Checkbox>
          <span className="on-removing-actions">
            <ConfirmInline
              label={`remove ${removal.selected.size}`}
              confirmLabel={`remove ${removal.selected.size} from here`}
              disabled={removal.selected.size === 0}
              busy={removal.busy}
              onConfirm={() => removal.removeSelected(onRemovingDone)}
            />
            <Button type="button" variant="ghost" size="sm" disabled={removal.busy} onClick={() => { removal.clear(); onRemovingDone(); }}>
              done
            </Button>
          </span>
        </div>
      ) : (
        <div className="on-tools on-one-list-tools" role="toolbar" aria-label="view">
          {menu}
          {action}
        </div>
      )}
      {removal.error && (
        <p role="alert" className="on-yours-alert">
          could not remove all of them: {removal.error}. the ones left are still selected; try again.
        </p>
      )}
      {shown.by === PublishedBy.You ? (
        <CollectiveYours groupID={groupID} yours={yours} />
      ) : rows.length === 0 && !loading && !failure && person ? (
        <OnEmpty
          icon={<FileStack />}
          title={<>nothing by <span className="on-keep-case">@{person.label}</span> on this page</>}
          headingLevel={3}
          testId="collective-none-by-person"
          actions={<Button type="button" variant="secondary" onClick={() => onView({ ...view, by: PublishedBy.Everyone })}>show everyone</Button>}
        />
      ) : shown.groupBy === CollectiveGroupBy.Repository && !loading && !failure ? (
        <CollectiveRepos transcripts={visible} helperGroups={helpers} onRefreshOrigin={grouped.refreshOrigin} context={{ kind: "collective", id: groupID }} />
      ) : (
        <CollectiveTranscriptsTable
          collectiveId={groupID}
          rows={rows}
          childRows={childRows}
          childSessions={childSessions}
          pullRequestHref={(label) => cells.hrefs.get(label)}
          rootCount={rootCount}
          childCount={childCount}
          loading={loading}
          failure={failure}
          selection={removing ? { selectedIDs: removal.selected, onToggle: (id) => { if (!removal.busy) removal.toggle(id); } } : undefined}
          helperSlot={(id) => <ScopedOwnerHelperGroups groups={helpers.get(id)} onRefreshOrigin={grouped.refreshOrigin} />}
        />
      )}
      {shown.by !== PublishedBy.You && (
        <>
          {helperThreads}
          <CollectivePager
            shown={rows.length}
            person={person?.label}
            rootCount={rootCount}
            page={page + 1}
            pageSize={COLLECTIVE_PAGE_SIZE}
            onPageChange={turnTo}
            loading={loading}
            failed={failure !== null}
          />
        </>
      )}
    </div>
  );
}

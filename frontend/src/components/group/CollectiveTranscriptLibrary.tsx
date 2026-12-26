"use client";

import { VillageShareStatus } from "@peasant-labs/schema";
import { useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { getAuthHeaders } from "@/lib/api";
import Link from "next/link";
import { FolderGit2, List, Trash2 } from "lucide-react";
import type { HelperGroupSummary } from "@peasant-labs/schema";
import type { GroupTranscript, UserGroupShare, User } from "@/lib/types";
import { Button, Checkbox, ConfirmInline, Segmented, Select, SessionGroupDisclosure } from "@/lib/ft-ui";
import { useAuth } from "@/providers/AuthProvider";
import { useMyGroupShares, useRemoveGroupTranscript } from "@/lib/queries/groups";
import { useUnshareTranscript } from "@/lib/queries/transcripts";
import { useGroupedCollective, useGroupedMyShares } from "@/lib/queries/groupedCollectives";
import { GROUPED_TOP_LEVEL_PAGE_SIZE } from "@/lib/queries/helperGroups";
import { collectiveTranscriptRow, resolveAttribution } from "@/lib/format";
import { publicProfile } from "@/lib/publicOwner";
import { type SessionIdentity, childSessionGroupLabel, childSessionsByParentID, childSessionsByRowID, groupChildSessions, groupSessionRows } from "@/lib/childSessions";
import TranscriptList, { type TranscriptRowFact } from "@/components/transcript/TranscriptList";
import CollectiveRepos from "@/components/group/CollectiveRepos";
import { CollectiveLibraryTestId } from "@/components/group/collectiveLibraryTestId";
import { ChildSessionDisclosureTestId } from "@/components/transcript/childSessionDisclosureTestId";
import { transcriptHref } from "@/lib/transcriptContext";
import ProviderBadge from "@/components/transcript/ProviderBadge";
import { ScopedOwnerHelperGroups, ScopedUnownedHelperGroups, helperGroupsByTranscript, unownedGroupedItems } from "@/components/transcript/ScopedHelperGroups";
import ScopedGroupedContinuation from "@/components/transcript/ScopedGroupedContinuation";
import { joinFailures, useRequestFailure } from "@/lib/requestFailure";
import RequestFailureState from "@/components/RequestFailureState";
/** One of the caller's own contributions to a collective. */
function MyContributionRow({ share, groupID, onUnshare, unsharing, helperGroups, onRefreshOrigin, }: {
    share: UserGroupShare;
    groupID: string;
    onUnshare: (input: {
        transcriptId: string;
        groupId: string;
    }) => void;
    unsharing: boolean;
    /** The saved helper groups the server grouped under this contribution. */
    helperGroups?: readonly HelperGroupSummary[];
    /** Refresh of the originating grouped list, offered by an expired scope. */
    onRefreshOrigin: () => void;
}) {
    const row = (<div className="flex flex-wrap items-center gap-x-3 gap-y-1 px-5 py-2.5 hover:bg-surface-hover transition-colors">
      <ProviderBadge provider={share.model_provider}/>
      <Link href={transcriptHref(share.id, { kind: "collective", id: groupID })} className="text-[length:var(--fs-body)] text-ink truncate min-w-0 flex-1 basis-[12rem] hover:underline focus-mono cursor-pointer">
        {share.title || "untitled"}
      </Link>
      {share.status === VillageShareStatus.Pending && (<span className="text-sm font-mono text-ink-3 tracking-wider shrink-0">
          pending
        </span>)}
      <span className="text-sm font-mono text-ink-3 tabular-nums shrink-0">
        {new Date(share.shared_at).toLocaleDateString("en-US", {
            month: "short",
            day: "numeric",
        })}
      </span>
      <Button type="button" variant="danger" size="sm" icon={Trash2} onClick={() => onUnshare({ transcriptId: share.id, groupId: groupID })} disabled={unsharing} title="withdraw contribution" aria-label="withdraw contribution" className="shrink-0"/>
    </div>);
    // A contribution the server grouped helpers under reads them beneath its own
    // row, exactly like every other collective surface. A contribution with no
    // saved helpers is drawn as the row alone, so nothing else on this list
    // changes shape.
    if (helperGroups == null || helperGroups.length === 0)
        return row;
    return (<div data-helper-group-owner={share.id}>
      {row}
      <ScopedOwnerHelperGroups groups={helperGroups} onRefreshOrigin={onRefreshOrigin}/>
    </div>);
}
/**
 * The contributions one contribution started, behind the shared collapsed
 * control. Nothing renders when the row above started nothing in this response.
 *
 * Collapse state lives here, one instance per parent row, because a group is an
 * aside: a person who opened one has not asked for every one to be open.
 */
function MyContributionChildren({ parentShareID, startedShares, groupID, onUnshare, unsharing, helperGroupsByRowID, onRefreshOrigin, }: {
    parentShareID: string;
    startedShares: UserGroupShare[];
    groupID: string;
    onUnshare: (input: {
        transcriptId: string;
        groupId: string;
    }) => void;
    unsharing: boolean;
    helperGroupsByRowID: ReadonlyMap<string, HelperGroupSummary[]>;
    onRefreshOrigin: () => void;
}) {
    const [expanded, setExpanded] = useState(false);
    const rowsID = `my-contribution-children-${parentShareID}`;
    if (startedShares.length === 0)
        return null;
    return (<div data-parent-transcript-id={parentShareID}>
      <SessionGroupDisclosure label={childSessionGroupLabel(startedShares.length)} collapsedLabel={childSessionGroupLabel(startedShares.length)} expanded={expanded} onToggle={() => setExpanded((open) => !open)} rowsID={rowsID} testID={ChildSessionDisclosureTestId.Root.wire} bare>
        <div id={rowsID} data-testid={ChildSessionDisclosureTestId.Rows.wire} className="border-t border-rule divide-y divide-rule">
          {startedShares.map((child) => (<MyContributionRow key={child.id} share={child} groupID={groupID} onUnshare={onUnshare} unsharing={unsharing} helperGroups={helperGroupsByRowID.get(child.id)} onRefreshOrigin={onRefreshOrigin}/>))}
        </div>
      </SessionGroupDisclosure>
    </div>);
}
/** The shared fold's three facts, read out of one of the caller's own
 *  contributions. Its row identity is the transcript id under a different
 *  name -- this response calls it `id` where the pending queue calls it
 *  `transcript_id` -- which is exactly why each list states its own reading
 *  instead of the fold guessing at a field name. */
function myShareIdentity(share: UserGroupShare): SessionIdentity {
    return {
        rowID: share.id,
        parentSessionID: share.parent_session_id,
        parentRowID: share.parent_transcript_id,
    };
}
/**
 * What a row states on a collective's browse list: everything its table stated
 * as a column, in the order every other transcript list in this app reads.
 */
/** The two ways the transcript groups are listed: one list, or by repository. */
const LIBRARY_VIEWS = [
    { value: "list", label: "list", icon: List },
    { value: "repos", label: "repos", icon: FolderGit2 },
];
export const COLLECTIVE_BROWSE_FACTS: readonly TranscriptRowFact[] = [
    "provider",
    "date",
    "turns",
    "tokens",
];
/** Retained production exits inside the collective's transcripts tab: the
 * transcript groups (contributor filter, list or repositories, the owner's
 * bulk removal) and the viewer's own contributions with withdraw. The
 * server's existing flat rows and opaque grouped scopes remain authoritative. */
export default function CollectiveTranscriptLibrary({ groupID, transcripts, canRead, isOwner }: {
    groupID: string;
    transcripts: GroupTranscript[];
    canRead: boolean;
    isOwner: boolean;
}) {
    const { user } = useAuth();
    const client = useQueryClient();
    const removalActive = useRef(false);
    const selectionActor = useRef<{ id: string; authorization: string | undefined } | null>(null);
    const actor = (): { id: string; authorization: string | undefined } => ({ id: client.getQueryData<User>(["me"])?.id ?? "", authorization: getAuthHeaders().Authorization });
    const sameActor = (decision: ReturnType<typeof actor>) => { const current = actor(); return !!decision.id && current.id === decision.id && current.authorization === decision.authorization; };
    function changeSelection(update: (current: Set<string>) => Set<string>) {
        if (removalActive.current) return;
        const current = actor();
        const retain = selectionActor.current && sameActor(selectionActor.current);
        selectionActor.current = current;
        setSelected((previous) => update(retain ? previous : new Set()));
    }
    const [expanded, setExpanded] = useState(false);
    const [view, setView] = useState<"list" | "repos">("list");
    const [contributor, setContributor] = useState("");
    const [selected, setSelected] = useState<Set<string>>(new Set());
    const [removing, setRemoving] = useState(false);
    const [removeError, setRemoveError] = useState<string | null>(null);
    const grouped = useGroupedCollective(groupID, { limit: GROUPED_TOP_LEVEL_PAGE_SIZE }, canRead);
    const myShares = useMyGroupShares(groupID, !!user);
    const groupedMine = useGroupedMyShares(groupID, { limit: GROUPED_TOP_LEVEL_PAGE_SIZE }, !!user);
    // One notice for the panel it stands in, and one when both panels failed.
    const groupedFailure = useRequestFailure(grouped, groupID);
    const mineFailure = joinFailures(useRequestFailure(myShares, groupID), useRequestFailure(groupedMine, groupID));
    const withdraw = useUnshareTranscript();
    const remove = useRemoveGroupTranscript();
    // Only a contributor the viewer may identify can be filtered by: an
    // anonymous row carries no id, and one shared "anon" entry would claim
    // that every anonymous row is one person's.
    const contributors = new Map(transcripts.flatMap((row) => {
        const profile = publicProfile(row.owner);
        return profile ? [[profile.id, resolveAttribution(row.owner).label] as const] : [];
    }));
    const visible = contributor ? transcripts.filter((row) => publicProfile(row.owner)?.id === contributor) : transcripts;
    const folded = groupChildSessions(visible.map(collectiveTranscriptRow));
    const children = childSessionsByParentID(folded);
    // Include folded children in the represented set; their helper slots live
    // under those rows, and the fallback must not draw them a second time.
    const represented = new Set(transcripts.map((row) => row.id));
    const helpers = helperGroupsByTranscript(grouped.items);
    const fallback = unownedGroupedItems(grouped.items, represented);
    const shares = myShares.data ?? [];
    const mine = groupSessionRows(shares, myShareIdentity);
    const myChildren = childSessionsByRowID(mine, myShareIdentity);
    const representedMine = new Set(shares.map((row) => row.id));
    const myHelpers = helperGroupsByTranscript(groupedMine.items);
    const myFallback = unownedGroupedItems(groupedMine.items, representedMine);
    async function removeSelected() {
        const decision = selectionActor.current;
        if (removalActive.current) return;
        if (!decision || !sameActor(decision)) {
            setSelected(new Set());
            return;
        }
        const transcriptIDs = [...selected].filter((id) => transcripts.some((row) => row.id === id));
        removalActive.current = true;
        setRemoving(true);
        setRemoveError(null);
        const failed = new Set<string>();
        try {
            for (const transcriptId of transcriptIDs) {
                if (!sameActor(decision)) return;
                try {
                    await remove.mutateAsync({ groupId: groupID, transcriptId, decision });
                } catch (error) {
                    if (!sameActor(decision)) return;
                    failed.add(transcriptId);
                    setRemoveError(error instanceof Error ? error.message : "the request failed");
                }
                if (!sameActor(decision)) return;
            }
            setSelected(failed);
        } finally {
            removalActive.current = false;
            setRemoving(false);
            if (!sameActor(decision) && selectionActor.current === decision) {
                selectionActor.current = null;
                setSelected(new Set());
            }
        }
    }
    return <div className="flex flex-col gap-4 min-w-0" data-testid={CollectiveLibraryTestId.Library.wire}>
    {canRead && (transcripts.length > 0 || fallback.length > 0 || grouped.remainingItems > 0 || groupedFailure) && <div className="on-collective-library-panel">
      <SessionGroupDisclosure label="transcript groups" collapsedLabel="transcript groups" expanded={expanded} onToggle={() => setExpanded((open) => !open)} rowsID={`collective-library-${groupID}`} testID={CollectiveLibraryTestId.Disclosure.wire} bare>
        <div id={`collective-library-${groupID}`}>
          {transcripts.length > 0 && <div className="on-lib-tools" role="group" aria-label="view and select transcripts">
            <div className="on-lib-tools-view">
              <Segmented label="show transcripts as" options={LIBRARY_VIEWS} value={view} onChange={(next) => setView(next === "repos" ? "repos" : "list")}/>
              <Select aria-label="filter transcripts by contributor" value={contributor} onChange={(event: React.ChangeEvent<HTMLSelectElement>) => setContributor(event.target.value)}><option value="">all contributors</option>{[...contributors].map(([id, label]) => <option key={id} value={id}>{label}</option>)}</Select>
            </div>
            {isOwner && view === "list" && <div className="on-lib-tools-select"><Checkbox checked={visible.length > 0 && visible.every((row) => selected.has(row.id))} disabled={removing} onChange={(checked) => changeSelection((current) => { const next = new Set(current); for (const row of visible) {
                if (checked)
                    next.add(row.id);
                else
                    next.delete(row.id);
            } return next; })}>select all</Checkbox><ConfirmInline aria-label={`remove selected (${selected.size})`} label={`remove selected (${selected.size})`} confirmLabel="remove from collective" disabled={selected.size === 0} busy={removing} onConfirm={removeSelected}/></div>}
          </div>}
          {removeError && <p role="alert" className="text-[length:var(--fs-body)] text-danger px-5 py-3">could not remove all selected contributions: {removeError}. failed rows remain selected; try again.</p>}
          {view === "repos" ? <CollectiveRepos transcripts={visible} helperGroups={helpers} onRefreshOrigin={grouped.refreshOrigin} context={{ kind: "collective", id: groupID }}/> : <TranscriptList items={folded.rootItems} childSessions={children} facts={COLLECTIVE_BROWSE_FACTS} selection={isOwner ? { selectedIDs: selected, onToggle: (id) => { if (removing)
                return; changeSelection((current) => { const next = new Set(current); if (next.has(id))
                next.delete(id);
            else
                next.add(id); return next; }); } } : undefined} linkOwner hideVisibility bare context={{ kind: "collective", id: groupID }} helperGroupSlot={(item) => <ScopedOwnerHelperGroups groups={helpers.get(item.transcript.id)} onRefreshOrigin={grouped.refreshOrigin}/>}/>}
          {groupedFailure && !mineFailure && <div className="px-5 py-3"><RequestFailureState title="the transcript groups could not be loaded" failure={groupedFailure} /></div>}
          {(fallback.length > 0 || grouped.remainingItems > 0) && <div data-testid="grouped-helper-fallback" className="border-t border-rule"><ScopedUnownedHelperGroups items={grouped.items} representedOwnerIds={represented} onRefreshOrigin={grouped.refreshOrigin}/><ScopedGroupedContinuation remaining={grouped.remainingItems} busy={grouped.isFetchingNextPage} onLoadMore={() => void grouped.fetchNextPage()}/></div>}
        </div>
      </SessionGroupDisclosure>
    </div>}
    {user && (shares.length > 0 || myFallback.length > 0 || groupedMine.remainingItems > 0 || mineFailure) && <div className="on-collective-library-panel" data-testid="my-contributions-panel">
      <div className="flex justify-between px-5 py-3 border-b border-rule"><span className="text-[length:var(--fs-body)] text-ink">your contributions</span><span className="font-mono text-sm text-ink-3 tabular-nums">{shares.length}</span></div>
      {mineFailure && <div className="px-5 py-3"><RequestFailureState title={groupedFailure ? "the transcript groups and your contributions could not be loaded" : "your contributions could not be loaded"} failure={joinFailures(mineFailure, groupedFailure) ?? mineFailure} /></div>}
      {withdraw.isError && <p role="alert" className="text-[length:var(--fs-body)] text-danger px-5 py-3">could not withdraw the contribution: {withdraw.error.message}. try again.</p>}
      <div className="divide-y divide-rule">{mine.rootItems.map((share) => <div key={share.id}><MyContributionRow share={share} groupID={groupID} onUnshare={withdraw.mutate} unsharing={withdraw.isPending} helperGroups={myHelpers.get(share.id)} onRefreshOrigin={groupedMine.refreshOrigin}/><MyContributionChildren parentShareID={share.id} startedShares={myChildren.get(share.id) ?? []} groupID={groupID} onUnshare={withdraw.mutate} unsharing={withdraw.isPending} helperGroupsByRowID={myHelpers} onRefreshOrigin={groupedMine.refreshOrigin}/></div>)}</div>
      {(myFallback.length > 0 || groupedMine.remainingItems > 0) && <div data-testid="grouped-helper-fallback" className="border-t border-rule"><ScopedUnownedHelperGroups items={groupedMine.items} representedOwnerIds={representedMine} onRefreshOrigin={groupedMine.refreshOrigin}/><ScopedGroupedContinuation remaining={groupedMine.remainingItems} busy={groupedMine.isFetchingNextPage} onLoadMore={() => void groupedMine.fetchNextPage()}/></div>}
    </div>}
  </div>;
}

"use client";

import { VillageCollectiveViewerRole, VillageShareStatus, type VillageCollectiveAcceptanceMode, type VillageCollectiveDataAccess } from "@peasant-labs/schema";

import { useEffect, useLayoutEffect, useMemo, useRef, useState, type ComponentProps } from "react";
import { useQueries, useQuery } from "@tanstack/react-query";
import type { VillageUserCollectiveShare } from "@peasant-labs/schema";
import ConfirmContributeDialog from "./ConfirmContributeDialog";
import { PublicAudience } from "@/lib/publicAudience";
import PrivacyPolicyLink from "./PrivacyPolicyLink";
import RequestFailureState from "@/components/RequestFailureState";
import { joinFailures, joinReads, nameList, useRequestFailure } from "@/lib/requestFailure";
import { ManageAccessLabel, removedCollective } from "./transcriptHeaderActionsNames";
import { AccessList, CollectivePicker, Dialog } from "@/lib/ft-ui";
import { useTranscriptCollectives } from "@/lib/queries/collectives";
import { useCollectiveReadBinding } from "@/lib/queries/groups";
import { heldCollectives, heldConsentTarget } from "@/lib/transcriptAudience";
import type { ContributedCollective, Group } from "@/lib/types";
import { useShareTranscript, useTranscript, useWithdrawWithSubagents } from "@/lib/queries/transcripts";
import { PublicReadNotice, readsPublicly } from "@/components/collective/publicReadNotice";

type AccessItem = ComponentProps<typeof AccessList>["items"][number];
type Suggestion = ComponentProps<typeof CollectivePicker>["suggestions"][number];

/** A note on a suggested collective that takes submissions differently from
 *  an open one, so the owner knows what `add` will do before pressing it. */
const ACCEPTANCE_NOTE: Record<string, string | undefined> = {
  curated: "curated: waits for the collective owner’s approval",
  verified_only: "verified members only",
};

/** The picker's note on a collective that holds the private transcript. */
const HELD_NOTE = "holds it: add it to share it again";

type Change = { kind: "add" | "remove"; id: string; name: string };
/** An `add` waiting for consent, with the policies the consent is about. */
type Consent = Change & { dataAccess: VillageCollectiveDataAccess; acceptanceMode: VillageCollectiveAcceptanceMode; waits?: boolean };

interface ManageAccessDialogProps {
  open: boolean;
  onClose: () => void;
  transcriptId: string;
}

/**
 * Who can read this transcript, for its owner: the collectives it is shared
 * with, a remove button on each, and a picker to add another. Each change is
 * its own request on the existing share routes, and the list is re-read from
 * the server once the request settles, so it only ever shows what village
 * holds.
 *
 * - a private transcript: nobody else, and the collectives that hold it are
 *   listed apart, from the detail read's own shares.
 * - who can read it: `GET /transcripts/{id}/collectives` (approved
 *   submissions). Owner-only contribution reads supply recorded pending and
 *   accepted submissions, including collectives the owner has left.
 * - add: `POST /transcripts/{id}/share` with one collective.
 * - remove: `DELETE /transcripts/{id}/share/{groupID}`; its members lose access,
 *   to its subagent transcripts too.
 */
export default function ManageAccessDialog({ open, onClose, transcriptId }: ManageAccessDialogProps) {
  const collectives = useTranscriptCollectives(transcriptId);
  const transcript = useTranscript(transcriptId);
  const { viewer, version, isLoading, read } = useCollectiveReadBinding();
  const groups = useQuery({
    queryKey: ["groups", "manage-access", viewer, version],
    queryFn: ({ signal }) => read<Group[]>("/collectives", signal),
    enabled: open && !isLoading,
  });
  const contributions = useQuery({
    queryKey: ["my-collective-contributions", "manage-access", viewer, version],
    queryFn: async ({ signal }) => (await read<{ collectives: ContributedCollective[] }>("/users/me/collectives/contributions", signal)).collectives ?? [],
    enabled: open && !isLoading,
  });
  const liveGroups = (contributions.data ?? []).filter((g) => g.approved_count > 0 || g.pending_count > 0);
  const submissions = useQueries({
    queries: liveGroups.map((group) => ({
      queryKey: ["group-my-shares", group.id, "manage-access", viewer, version],
      queryFn: ({ signal }: { signal: AbortSignal }) => read<VillageUserCollectiveShare[]>(`/collectives/${encodeURIComponent(group.id)}/my-shares`, signal),
      enabled: open && !isLoading,
    })),
  });
  const share = useShareTranscript();
  const unshare = useWithdrawWithSubagents();
  const doneRef = useRef<HTMLButtonElement>(null);
  const [query, setQuery] = useState("");
  const [change, setChange] = useState<Change | null>(null);
  const [failed, setFailed] = useState<Change | null>(null);
  const [consent, setConsent] = useState<Consent | null>(null);
  const [recorded, setRecorded] = useState<boolean | null>(null);

  // The button that opened it, read before either modal takes the focus. Left to
  // itself, a modal remembers what has the focus when its own effect runs: that can
  // be its own close button when a frame below comes first, and it is nothing once
  // the consent question was in between.
  const openerRef = useRef<HTMLElement | null>(null);
  useLayoutEffect(() => {
    if (open) openerRef.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  }, [open]);

  // Replacing one modal with the other runs its focus-return frame. Move focus
  // after that frame, and only when it ended outside the current modal.
  useEffect(() => {
    if (!open) return;
    let followup: number | undefined;
    const frame = requestAnimationFrame(() => {
      followup = requestAnimationFrame(() => {
        const label = consent ? "cns-contribute" : "manage-access-title";
        const dialog = document.getElementById(label)?.closest<HTMLElement>('[role="dialog"]');
        if (dialog && !dialog.contains(document.activeElement)) {
          (dialog.querySelector<HTMLElement>('button:not([disabled]), input:not([disabled])') ?? dialog).focus();
        }
      });
    });
    return () => {
      cancelAnimationFrame(frame);
      if (followup !== undefined) cancelAnimationFrame(followup);
    };
  }, [open, consent]);

  const memberCounts = useMemo(
    () => new Map((groups.data ?? []).map((g) => [g.id, g.member_count])),
    [groups.data],
  );

  // While it is private nobody else reads it, whatever collectives hold it. The
  // detail read names those, waiting ones included.
  const isPrivate = transcript.data?.transcript.visibility === "private";
  const held = isPrivate ? heldCollectives(transcript.data?.enriched_shares ?? []) : [];
  const heldItems: AccessItem[] = held.map((c) => ({
    id: c.id,
    name: c.name,
    members: memberCounts.get(c.id),
    ...(c.waiting ? { pending: "approval" as const } : {}),
  }));

  const items: AccessItem[] = isPrivate ? [] : (collectives.data ?? []).map((c) => ({
    id: c.id,
    name: c.name,
    members: memberCounts.get(c.id),
  }));
  for (let index = 0; !isPrivate && index < liveGroups.length; index++) {
    const group = liveGroups[index];
    const row = submissions[index].data?.find((s) => s.id === transcriptId);
    if (!row || (row.status !== VillageShareStatus.Approved && row.status !== VillageShareStatus.Pending)) continue;
    const at = items.findIndex((item) => item.id === group.id);
    const item: AccessItem = {
      id: group.id,
      name: group.name,
      members: memberCounts.get(group.id),
      ...(row.status === VillageShareStatus.Pending ? { pending: "approval" as const } : {}),
    };
    if (at < 0) items.push(item);
    else items[at] = item;
  }

  const suggestions: Suggestion[] = (() => {
    const present = new Set(items.map((item) => item.id));
    const needle = query.trim().toLowerCase();
    return (groups.data ?? [])
      .filter((g) => g.role && g.role !== VillageCollectiveViewerRole.Pending && !present.has(g.id))
      .filter((g) => !needle || g.name.toLowerCase().includes(needle))
      .map((g) => ({
        id: g.id,
        name: g.name,
        members: g.member_count ?? undefined,
        // A public collective says so before `add`: the submission is the
        // contributor's consent to be read by anyone.
        note: [
          held.some((c) => c.id === g.id) ? HELD_NOTE : null,
          readsPublicly(g.data_access) ? PublicReadNotice.Note.wire : null,
          ACCEPTANCE_NOTE[g.acceptance_mode],
        ]
          .filter((note): note is string => Boolean(note))
          .join(" · ") || undefined,
      }));
  })();

  const busy = share.isPending || unshare.isPending;

  function submit(next: Change) {
    setConsent(null);
    setChange(next);
    setFailed(null);
    setRecorded(null);
    setQuery("");
    share.mutate({ transcriptId, groupId: next.id }, {
      onSuccess: (shares) => setRecorded(shares.some((s) => s.group_id === next.id)),
      onError: () => setFailed(next),
    });
  }

  function add(id: string) {
    if (busy) return;
    const group = groups.data?.find((g) => g.id === id);
    if (!group) return;
    const next: Change = { kind: "add", id, name: group.name };
    const heldHere = held.find((c) => c.id === id);
    if (heldHere) setConsent({ ...next, ...heldConsentTarget(heldHere, group) });
    else if (isPrivate) setConsent({ ...next, dataAccess: group.data_access, acceptanceMode: group.acceptance_mode });
    else submit(next);
  }

  function remove(id: string) {
    if (busy) return;
    const name = [...items, ...heldItems].find((item) => item.id === id)?.name ?? "that collective";
    const next: Change = { kind: "remove", id, name };
    setChange(next);
    setFailed(null);
    unshare.mutate({ transcriptId, groupId: id }, {
      onSuccess: () => doneRef.current?.focus(),
      onError: () => setFailed(next),
    });
  }

  // The POST response names recorded submissions; an omitted collective was
  // skipped by the server. Read failures never decide this outcome.
  let status: string | null = null;
  if (change && busy) {
    status = change.kind === "add" ? `adding ${change.name}…` : `removing ${change.name}…`;
  } else if (change && !failed) {
    status = change.kind === "remove"
      ? removedCollective(change.name, unshare.data ?? 0)
      : recorded === false
        ? `${change.name} did not record a submission.`
        : recorded === true ? `submitted to ${change.name}.` : null;
  }

  const visibility = transcript.data?.transcript.visibility;
  // Who can read it, and what could be added, are two answers. When both fail
  // there is one notice, with one `retry` for both.
  const readersFailure = useRequestFailure(joinReads([collectives, contributions, transcript, ...submissions]), transcriptId);
  const groupsFailure = useRequestFailure(groups, transcriptId);
  const failure = joinFailures(readersFailure, groupsFailure);
  const failureNotice = failure && (
    <RequestFailureState
      title={`${nameList([
        ...(readersFailure ? ["the collectives it is shared with"] : []),
        ...(groupsFailure ? ["your collectives"] : []),
      ])} could not be loaded`}
      failure={failure}
    />
  );
  const loading = collectives.isLoading || contributions.isLoading || transcript.isLoading || submissions.some((q) => q.isLoading);
  const ready = !readersFailure && !loading;

  return (
    <>
    <Dialog
      open={open && !consent}
      onClose={onClose}
      title={ManageAccessLabel.Title.wire}
      labelId="manage-access-title"
      className="pub-dialog"
      returnFocusRef={openerRef}
      footer={
        <button type="button" className="btn btn-primary btn-sm" ref={doneRef} onClick={onClose}>
          done
        </button>
      }
    >
      <section className="pub-section" aria-labelledby="manage-access-readers">
        <h4 className="pub-section-title" id="manage-access-readers">
          who can read it
        </h4>
        {visibility === "public" && <p className="pub-line">{PublicAudience.Can.wire}.</p>}
        {readersFailure ? failureNotice : loading ? (
          <p className="pub-line" role="status">
            loading who can read it…
          </p>
        ) : (
          <AccessList
            items={items}
            onRemove={remove}
            empty={visibility === "public" ? "no collective holds it." : "only you can read it."}
          />
        )}
        {ready && heldItems.length > 0 && (
          <>
            <p className="pub-line">these collectives hold it, and can read it again once you share it.</p>
            <AccessList items={heldItems} onRemove={remove} label={ManageAccessLabel.HeldList.wire} />
          </>
        )}
        {groupsFailure ? (readersFailure ? null : failureNotice) : groups.isLoading ? (
          <p className="pub-line" role="status">loading your collectives…</p>
        ) : ready && !busy ? <CollectivePicker
          suggestions={suggestions}
          query={query}
          onQueryChange={setQuery}
          onAdd={add}
          empty="none of your collectives matches that name."
        /> : null}
        <PrivacyPolicyLink />
        {/* Always mounted, so a screen reader hears each change as it lands. */}
        <p className={status ? "pub-line" : "sr-only"} role="status" aria-live="polite">
          {status}
        </p>
        {failed && (
          <p className="pub-line pub-line-alert" role="alert">
            {failed.kind === "add"
              ? `could not add ${failed.name}. review the list and try again.`
              : `could not remove ${failed.name}. review the list and try again.`}
          </p>
        )}
      </section>
    </Dialog>
    <ConfirmContributeDialog
      open={open && consent !== null}
      onClose={() => setConsent(null)}
      onConfirm={() => { if (consent) submit(consent); }}
      transcripts={[{ id: transcriptId, title: transcript.data?.transcript.title ?? null, privateNow: true }]}
      collective={consent}
      alsoReopens={held.filter((c) => c.id !== consent?.id)}
      isSubmitting={busy}
    />
    </>
  );
}

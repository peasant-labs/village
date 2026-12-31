import { VillageShareStatus, type VillageCollectiveAcceptanceMode, type VillageCollectiveDataAccess, type VillageEnrichedTranscriptShare } from "@peasant-labs/schema";

/** A collective that holds a transcript its author has made private: nobody
 *  there can read it until the author shares it again. */
export interface HeldCollective {
  id: string;
  name: string;
  /** Its submission still waits for an owner's decision. */
  waiting: boolean;
}

/**
 * The collectives that hold a transcript, accepted ones first, from the shares
 * its own detail read serves to the author. A rejected or withdrawn submission
 * holds nothing.
 */
export function heldCollectives(shares: readonly VillageEnrichedTranscriptShare[]): HeldCollective[] {
  const held = (status: VillageShareStatus, waiting: boolean) =>
    shares.filter((s) => s.status === status).map((s) => ({ id: s.group_id, name: s.group_name, waiting }));
  return [...held(VillageShareStatus.Approved, false), ...held(VillageShareStatus.Pending, true)];
}

/**
 * What the confirmation says about sharing again to a collective that already
 * holds the transcript. Its earlier answer stands: an accepted one opens to its
 * readers at once, and a waiting one goes back to its owners.
 */
export function heldConsentTarget(held: HeldCollective, group: { data_access: VillageCollectiveDataAccess; acceptance_mode: VillageCollectiveAcceptanceMode }) {
  return {
    id: held.id,
    name: held.name,
    dataAccess: group.data_access,
    acceptanceMode: group.acceptance_mode,
    waits: held.waiting,
  };
}

function names(collectives: readonly HeldCollective[]): string {
  const all = collectives.map((c) => c.name);
  return all.length < 2 ? all.join("") : `${all.slice(0, -1).join(", ")} and ${all[all.length - 1]}`;
}

/**
 * Sharing a private transcript anywhere opens it to every collective that still
 * holds it, so the confirmation names those too. `null` when there are none.
 */
export function reopenedLine(others: readonly HeldCollective[]): string | null {
  const accepted = others.filter((c) => !c.waiting);
  const waiting = others.filter((c) => c.waiting);
  const parts = [
    accepted.length > 0 ? `everyone who reads in ${names(accepted)} can read it again too.` : null,
    waiting.length > 0 ? `the owners of ${names(waiting)} can read it again too, to review it.` : null,
  ].filter((part): part is string => part !== null);
  return parts.length > 0 ? parts.join(" ") : null;
}

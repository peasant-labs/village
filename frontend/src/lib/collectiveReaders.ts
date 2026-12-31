import { VillageCollectiveDataAccess, VillageCollectiveViewerRole } from "@peasant-labs/schema";
import { isMemberRole } from "@/lib/adapters/collective";
import { isOwnedBy, publicProfile } from "@/lib/publicOwner";
import type { Group, GroupMember } from "@/lib/types";

/** The most people a sentence names before it gives their number instead. */
export const MAX_READERS_NAMED = 5;

/**
 * The people of one collective who can read what the viewer publishes to it.
 *
 * - `only_you`: nobody else is in the collective.
 * - `named`: the viewer, the `names`, and `unnamed` more people whose profile is hidden.
 * - `counted`: `count` people, too many to name. `besideYou` says that the viewer is not one of
 *   them: a contributor reads their own transcript where otherwise only members read. `listed`
 *   says whether the collective's page lists them to the viewer.
 */
export type CollectiveReaders =
  | { kind: "only_you" }
  | { kind: "named"; names: string[]; unnamed: number }
  | { kind: "counted"; count: number; besideYou: boolean; listed: boolean };

/** What the two collective reads answered about one collective. */
export interface CollectiveRoster {
  /** The collective, from its own read. */
  group: Pick<Group, "data_access" | "display_members">;
  /** Everyone in it whom the server lists to this viewer. */
  members: readonly GroupMember[];
  yourRole: string | null | undefined;
  /** How many people are in it, those the list leaves out included. */
  memberCount: number | null | undefined;
}

/**
 * Who `roster` says can read a transcript, or `null` when it does not say for
 * sure. It restates the server's answers for a sentence and decides nothing.
 *
 * A person who hides their profile is counted in the collective and left out of
 * the list, except for its owner. Their role is then unknown too, and in a
 * collective whose members alone can read, a contributor cannot. A number there
 * could be wrong, so that answer is `null`.
 */
export function collectiveReaders(
  { group, members, yourRole, memberCount }: CollectiveRoster,
  viewerId: string,
): CollectiveReaders | null {
  if (!isMemberRole(yourRole) || typeof memberCount !== "number") return null;
  const listed = members.filter((m) => isMemberRole(m.role));
  const others = listed.filter((m) => !isOwnedBy(m.member, viewerId));
  // The two reads disagree: somebody joined, left or changed account in between.
  if (listed.length - others.length !== 1) return null;
  const hidden = memberCount - listed.length;
  const owns = yourRole === VillageCollectiveViewerRole.Owner;
  if (hidden < 0 || (owns && hidden > 0)) return null;
  if (memberCount === 1) return { kind: "only_you" };

  let readers = others;
  let besideYou = false;
  if (group.data_access !== VillageCollectiveDataAccess.Contributors) {
    if (group.data_access !== VillageCollectiveDataAccess.MembersOnly || hidden > 0) return null;
    readers = others.filter((m) => m.role !== VillageCollectiveViewerRole.Contributor);
    if (readers.length === 0) return null;
    besideYou = yourRole === VillageCollectiveViewerRole.Contributor;
  }

  const count = 1 + readers.length + hidden;
  const rosterShown = owns || group.display_members === true;
  if (count > MAX_READERS_NAMED || !rosterShown) {
    return { kind: "counted", count: besideYou ? count - 1 : count, besideYou, listed: rosterShown };
  }
  const names = readers.flatMap((m) => {
    const profile = publicProfile(m.member);
    return profile ? [profile.display_name?.trim() || profile.username] : [];
  });
  return { kind: "named", names, unnamed: count - 1 - names.length };
}

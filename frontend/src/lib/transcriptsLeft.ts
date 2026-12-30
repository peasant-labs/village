import type { VillageContributedCollective } from "@peasant-labs/schema";
import { isMemberRole } from "@/lib/adapters/collective";
import type { Group } from "@/lib/types";

/**
 * A person's transcripts that are still in a collective they are not a member of.
 *
 * It compares two answers of the server: what each collective holds or reviews
 * of theirs, and which collectives they belong to. The server records nothing
 * about why somebody is not a member, so neither does this.
 */
export interface TranscriptsLeft {
  collectiveID: string;
  name: string;
  /** Published there or waiting for approval. Never zero. */
  count: number;
}

export function transcriptsLeft(
  contributions: readonly VillageContributedCollective[],
  memberships: readonly Pick<Group, "id" | "role">[],
): TranscriptsLeft[] {
  // An invitation that isn't accepted is in the same list, with a role that is no membership.
  const memberOf = new Set(memberships.filter((c) => isMemberRole(c.role)).map((c) => c.id));
  return contributions
    .filter((c) => !memberOf.has(c.id))
    .map((c) => ({ collectiveID: c.id, name: c.name, count: c.approved_count + c.pending_count }))
    .filter((left) => left.count > 0);
}

/** Where this device keeps what each account hid: how many transcripts each
 *  collective held when its line was hidden. */
export const HIDDEN_LEFT_STORAGE_KEY = "peasant-online.hidden-transcripts-left";

/** How many transcripts a collective held when its line was hidden, by collective. */
export type HiddenLeft = Readonly<Record<string, number>>;

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === "object" && value !== null && !Array.isArray(value);

/** Every account's part, as stored. Anything unreadable hides nothing. */
function readStored(): Record<string, unknown> {
  try {
    const stored: unknown = JSON.parse(globalThis.localStorage.getItem(HIDDEN_LEFT_STORAGE_KEY) ?? "{}");
    return isRecord(stored) ? stored : {};
  } catch {
    return {};
  }
}

/** What this account hid on this device. */
export function loadHiddenLeft(userID: string): HiddenLeft {
  const mine = readStored()[userID];
  if (!isRecord(mine)) return {};
  return Object.fromEntries(
    Object.entries(mine).filter((entry): entry is [string, number] => Number.isSafeInteger(entry[1])),
  );
}

/** Remembers on this device that the account hid these lines. Best effort:
 *  without storage a hidden line is back on the next visit. */
export function saveHiddenLeft(userID: string, left: readonly Pick<TranscriptsLeft, "collectiveID" | "count">[]): void {
  const mine = { ...loadHiddenLeft(userID), ...Object.fromEntries(left.map((l) => [l.collectiveID, l.count])) };
  try {
    globalThis.localStorage.setItem(HIDDEN_LEFT_STORAGE_KEY, JSON.stringify({ ...readStored(), [userID]: mine }));
  } catch {
    // Storage is a convenience; the page still hides the line until it is left.
  }
}

/** A hidden line stays away until the collective holds more than it did then. */
export function isHiddenLeft(left: TranscriptsLeft, hidden: HiddenLeft): boolean {
  const countWhenHidden = hidden[left.collectiveID];
  return countWhenHidden !== undefined && left.count <= countWhenHidden;
}

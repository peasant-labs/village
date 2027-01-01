/**
 * What the settings row, the remove dialog and the leave dialog say about a
 * member's transcripts. Each sentence restates what the server decides
 * (`transcript_deletion_policy`, `acceptance_mode`, the linked org) and decides
 * nothing itself, so a change to the server's rule moves this copy with it.
 */

import { VillageCollectiveAcceptanceMode } from "@peasant-labs/schema";

/** The deletion policy that takes a leaving member's transcripts out. */
export const TAKES_THEM_OUT = "mandatory";

/**
 * The settings row: its name, its help line, and its two choices. The choices
 * sit in a select, which cuts what doesn't fit, so they are short enough for a
 * 320px screen and the help line carries the rest.
 */
export const MemberLeavesCopy = Object.freeze({
  label: "when a member leaves or is removed",
  help: "what happens to the transcripts they published here. the transcripts stay theirs, and they can take back any that stay.",
  stay: "they stay",
  comeOut: "they come out",
});

/** What removing a member does with their transcripts, for the owner. */
export function removalOutcome(policy: string | undefined): string {
  return policy === TAKES_THEM_OUT
    ? "the transcripts they published here come out of the collective, and so does anything waiting for approval. the transcripts stay theirs."
    : "the transcripts they published here stay. they can still take them back.";
}

/** How a person who leaves can come back. Only an open collective takes anyone. */
export function wayBack(acceptanceMode: string, linkedOrg: string | null): string {
  switch (acceptanceMode) {
    case VillageCollectiveAcceptanceMode.Open:
      return "you can join again later.";
    case VillageCollectiveAcceptanceMode.VerifiedOnly:
      return linkedOrg
        ? `you can join again while you're in the ${linkedOrg} github org.`
        : "you can join again while you're in a github org.";
    default:
      return "to come back, you need a new invitation.";
  }
}

/** How many of the leaver's own transcripts the collective holds. */
export function ownTranscriptsHere(count: number): string {
  return count === 1
    ? "1 of your transcripts is published here or waiting for approval."
    : `${count.toLocaleString("en-US")} of your transcripts are published here or waiting for approval.`;
}

/** Leaving a collective changes who reads through it, never a transcript's own setting. */
export const PUBLIC_STAYS_PUBLIC = "public ones stay public.";

/** The leave dialog's consent line and its two buttons. */
export const LeaveLabel = Object.freeze({
  consent: "i understand i stop being a member",
  leave: "leave collective",
  leaveAndTakeOut: "leave and take them out",
});

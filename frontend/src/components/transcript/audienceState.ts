import { closed } from "@peasant-labs/fairtrade/closed-value";
import { VillageTranscriptVisibility } from "@peasant-labs/schema";
import { PublicAudience } from "@/lib/publicAudience";
import type { HeldCollective } from "@/lib/transcriptAudience";

/** What the owner reads and presses in the header's one word on who can read the transcript. */
export const AudienceLabel = {
  Public: closed("public", "the state of a transcript anyone can read"),
  OnlyYou: closed("only you", "the state of a private transcript"),
  Shared: closed("shared", "the state of a shared transcript that no collective holds"),
  Waiting: closed("waiting", "a submission its collective's owners have not decided"),
  NotLoaded: closed("access not loaded", "the state when the server's answer is missing"),
  ShareAgain: closed("share again", "the row that opens a private transcript to its collectives again"),
  NotShared: closed("not shared", "the notice after sharing again failed"),
} as const;

export const AudienceTestId = {
  Root: closed("transcript-audience", "the owner's state of who can read the transcript"),
} as const;

/** Which sign leads the state, so no two of them differ by words or colour alone. */
export const AudienceSign = {
  Everyone: closed("everyone", "anyone can read it"),
  Collectives: closed("collectives", "the readers of its collectives can read it"),
  Waiting: closed("waiting", "nobody has accepted it yet"),
  Owner: closed("owner", "only its owner can read it"),
} as const;
export type AudienceSign = (typeof AudienceSign)[keyof typeof AudienceSign];

export interface AudienceState {
  sign: AudienceSign;
  /** One collective's name, or the words that stand for the readers. The only part that may be cut. */
  who: string;
  /** What waits for a decision, or null. Never cut. */
  waiting: string | null;
  /** The sentence that opens the menu. */
  says: string;
  /** The collectives the menu names, accepted ones first. */
  named: readonly HeldCollective[];
}

const collectives = (held: readonly HeldCollective[]) => (held.length === 1 ? held[0].name : `${held.length} collectives`);

/**
 * The owner's state of a transcript, from its visibility and the collectives that hold it. It
 * restates what the server answered and decides nothing. A visibility this page does not know has no
 * state (null): the page then says it could not be loaded rather than guess who can read it.
 */
export function audienceState(visibility: string | undefined, held: readonly HeldCollective[]): AudienceState | null {
  const accepted = held.filter((c) => !c.waiting);
  const waiting = held.filter((c) => c.waiting);
  const count = waiting.length > 0 ? `${waiting.length} ${AudienceLabel.Waiting.wire}` : null;
  switch (visibility) {
    case VillageTranscriptVisibility.Public:
      return { sign: AudienceSign.Everyone, who: AudienceLabel.Public.wire, waiting: count, says: `${PublicAudience.Can.wire}.`, named: waiting };
    case VillageTranscriptVisibility.Private:
      return {
        sign: AudienceSign.Owner,
        who: AudienceLabel.OnlyYou.wire,
        waiting: count,
        says: held.length > 0 ? "only you can read it. closed to" : "only you can read it.",
        named: held,
      };
    case VillageTranscriptVisibility.Shared:
      if (accepted.length > 0) {
        return { sign: AudienceSign.Collectives, who: collectives(accepted), waiting: count, says: "readable by", named: held };
      }
      if (waiting.length > 0) {
        return { sign: AudienceSign.Waiting, who: collectives(waiting), waiting: AudienceLabel.Waiting.wire, says: "waiting for approval", named: held };
      }
      return { sign: AudienceSign.Collectives, who: AudienceLabel.Shared.wire, waiting: null, says: "no collective holds it.", named: [] };
    default:
      return null;
  }
}

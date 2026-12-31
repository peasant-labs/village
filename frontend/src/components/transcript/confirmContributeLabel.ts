import { closed } from "@peasant-labs/fairtrade/closed-value";

/**
 * The names an owner meets in the dialog that asks before a private transcript
 * is opened to a collective. The dialog renders them and the tests query by them.
 */
export const ConfirmContributeLabel = {
  PrivateNow: closed("private now", "the mark on a transcript only its owner can read until this is confirmed"),
  SeeMembers: closed("see members", "the link to the collective's member list, beside the number of people who can read"),
  Cancel: closed("cancel", "the control that closes the dialog without publishing"),
} as const;

/** The box an owner ticks to agree. */
export function consentLabel(count: number): string {
  return count === 1 ? "i agree to publish it" : `i agree to publish these ${count}`;
}

/** The control that publishes the transcripts to the collective. */
export function confirmLabel(count: number): string {
  return count === 1 ? "publish" : `publish ${count}`;
}

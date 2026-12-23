import { closed } from "@peasant-labs/fairtrade/closed-value";

/**
 * The test ids of the dialog that asks before a private transcript is opened to
 * a collective. The dialog renders a member's `wire` and the tests query by it.
 */
export const ConfirmContributeTestId = {
  Readers: closed("confirm-contribute-readers", "the line saying who can read the transcripts once they are published"),
  Transcript: closed("confirm-contribute-transcript", "one listed transcript"),
} as const;

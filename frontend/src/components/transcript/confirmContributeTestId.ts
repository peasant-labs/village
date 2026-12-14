import { closed } from "@peasant-labs/fairtrade/closed-value";

/**
 * The test ids of the dialog that asks consent before a private session is
 * made visible. The dialog renders a member's `wire` and the tests query by it.
 */
export const ConfirmContributeTestId = {
  Unchanged: closed("confirm-contribute-unchanged", "the line naming the shared and public transcripts whose visibility stays"),
  PublicRead: closed("confirm-contribute-public-read", "the line saying anyone can read what is shared to a public collective"),
} as const;

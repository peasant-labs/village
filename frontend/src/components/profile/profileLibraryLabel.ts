import { closed } from "@peasant-labs/fairtrade/closed-value";

/**
 * The words at the end of a person's library. The component renders a member's
 * `wire`; the tests query by it. This module imports nothing from the app, so
 * the journey scripts import it directly under Node.
 */
export const ProfileLibraryLabel = {
  Loading: closed("loading", "the button while the next transcripts are on their way"),
  Failed: closed("the next transcripts could not load. the ones above are still here.", "a continuation that failed"),
  Retry: closed("try again", "the button that asks for the same transcripts again"),
} as const;

/** The test ids of the library's end. */
export const ProfileLibraryTestId = {
  End: closed("profile-library-end", "how much of the library is shown, and the way to the rest"),
} as const;

export const showMoreLabel = (count: number): string => `show ${count.toLocaleString("en-US")} more`;
export const shownOfLabel = (shown: number, total: number): string =>
  `${shown.toLocaleString("en-US")} of ${total.toLocaleString("en-US")} transcripts shown`;
export const allShownLabel = (total: number): string => `all ${total.toLocaleString("en-US")} transcripts shown`;

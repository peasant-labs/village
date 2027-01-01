import { closed } from "@peasant-labs/fairtrade/closed-value";

/**
 * The names in the list of what a person offered to each collective. The
 * components render a member's `wire`; the tests query by it. This module
 * imports nothing from the app, so the journey scripts import it directly.
 */
export const ProfileCollectivesLabel = {
  Submissions: closed("submissions", "the button that opens what was offered to one collective"),
  History: closed("history", "the button that opens one submission's events"),
} as const;

export const ProfileCollectivesTestId = {
  Section: closed("profile-collectives", "the collectives a person publishes to, on their own profile"),
  Submission: closed("collective-submission", "one transcript offered to one collective"),
  Event: closed("share-event", "one recorded event of a submission"),
} as const;

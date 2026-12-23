import { closed } from "@peasant-labs/fairtrade/closed-value";

/**
 * The names of the controls in a collective page's head. The page renders a
 * member's `wire` and the tests query by it.
 */
export const CollectiveHeadLabel = {
  More: closed("more", "the menu of the actions that do not fit in the head"),
  SignInToJoin: closed("log in to join", "the link a signed-out reader follows to sign in and join"),
} as const;

/** The collective page's own test ids. */
export const CollectivePageTestId = {
  WaitingSkipped: closed("collective-waiting-skipped", "the line saying a waiting transcript was not decided"),
  Page: closed("collective-page", "the collective page's mounted frame"),
  RootChildCount: closed("collective-root-child-count", "the count of root sessions and the sessions they started, drawn as 4 | 8 and named in words"),
} as const;

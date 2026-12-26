import { closed } from "@peasant-labs/fairtrade/closed-value";

/**
 * The names of the controls in a collective page's head. The page renders a
 * member's `wire` and the tests query by it.
 */
export const CollectiveHeadLabel = {
  More: closed("more", "the menu of the actions that do not fit in the head"),
  ConnectGithub: closed("connect github", "the owner's way to give the collective its GitHub organization"),
  SignInToJoin: closed("log in to join", "the link a signed-out reader follows to sign in and join"),
} as const;

/** The collective page's own test ids. */
export const CollectivePageTestId = {
  List: closed("collective-transcripts", "the collective's one list of transcripts"),
  Waiting: closed("collective-waiting", "the line saying how many transcripts wait for approval"),
  HelperThreads: closed("grouped-helper-fallback", "saved helper threads that belong under no row on screen"),
  Yours: closed("collective-yours", "the viewer's own transcripts in this collective"),
  Page: closed("collective-page", "the collective page's mounted frame"),
  HeadActions: closed("collective-header-actions", "the actions beside the collective's name, or under it"),
  Restricted: closed("collective-restricted", "what stands in the list's place for a viewer who may not read it"),
  RowFacts: closed("collective-row-facts", "who published a row and when, under its title in a narrow column"),
  RootChildCount: closed("collective-root-child-count", "the count of root sessions and the sessions they started, drawn as 4 | 8 and named in words"),
} as const;

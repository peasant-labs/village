import { closed } from "@peasant-labs/fairtrade/closed-value";

/**
 * The names of the controls in a collective page's head. The page renders a
 * member's `wire` and the tests query by it.
 */
export const CollectiveHeadLabel = {
  More: closed("more", "the menu of the actions that do not fit in the head"),
} as const;

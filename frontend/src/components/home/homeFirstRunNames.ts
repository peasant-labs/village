import { closed } from "@peasant-labs/fairtrade/closed-value";

/** The first-run home's test id. A plain module, so the journeys and shoots
 *  import the same members as the component. */
export const HomeFirstRunTestId = {
  Root: closed("home-empty-state", "home before anything is published"),
} as const;

/** The names a reader meets on the first-run home. */
export const HomeFirstRunLabel = {
  Title: closed("publish your first session", "the page's title"),
  Install: closed("install peasant", "the link to the install docs"),
  Collectives: closed("browse collectives", "the link to discover"),
} as const;

import { closed } from "@peasant-labs/fairtrade/closed-value";

/**
 * The names on the list of your own collectives. The page renders a member's
 * `wire`; the tests query by it. This module imports nothing from the app, so
 * the journey scripts import it directly under Node.
 */
export const MembershipsLabel = {
  Table: closed("collectives you belong to", "the table's name"),
  Publish: closed("who can publish", "the column's heading, and its name in a stacked row"),
} as const;

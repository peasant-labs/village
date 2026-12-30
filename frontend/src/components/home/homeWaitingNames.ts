import { closed } from "@peasant-labs/fairtrade/closed-value";

/** The names a reader meets in home's lines about their own transcripts in collectives. A plain
 *  module, so the journeys import the same members as the component. */
export const HomeWaitingLabel = {
  List: closed("your transcripts in collectives", "the list of the lines"),
  Hide: closed("hide", "puts a line away on this device; the server stores nothing"),
  Hidden: closed("hidden on this device", "said when a line was put away"),
} as const;

import { closed } from "@peasant-labs/fairtrade/closed-value";

/** The names a reader, and a test, finds discover's transcripts by. */
export const DiscoverLabel = {
  Search: closed("search transcripts", "the search field"),
  List: closed("transcripts", "the list's own name"),
  Pages: closed("transcript pages", "the pager under the list"),
  Filters: closed("filters", "the menu of order, harness and topics"),
  OneFilterOn: closed("filters: 1 on", "the menu's button while one filter is on"),
  Harness: closed("harness", "the harness part of the menu"),
  MostTurns: closed("most turns", "the order by turn count"),
  Collectives: closed("matching collectives", "the collectives a search also found"),
} as const;

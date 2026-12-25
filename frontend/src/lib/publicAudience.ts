import { closed } from "@peasant-labs/fairtrade/closed-value";

/**
 * Who a public transcript is for, in the words every surface uses. The server
 * decides it: a public transcript opens for every reader and is listed on
 * `/discover`. This copy restates that and decides nothing.
 */
export const PublicAudience = {
  Can: closed("anyone can find and read it", "what public means, wherever a sentence fits"),
  Who: closed("anyone", "who can read it, where only a name fits: a table cell, a group heading, a chip"),
} as const;

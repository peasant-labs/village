import { closed } from "@peasant-labs/fairtrade/closed-value";

/** The names of the drawings on a collective's stats tab. The tab renders a member's `wire` and the tests query by it. */
export const CollectiveStatsLabel = {
  Weekly: closed("contributed per week", "the chart of the transcripts contributed in each of the last weeks"),
  Harness: closed("by harness", "the transcripts each harness recorded"),
  Contributor: closed("by contributor", "the transcripts each contributor gave"),
  NotListed: closed("not listed", "the one row for the transcripts of people this viewer cannot see"),
} as const;

/** The name of the row of totals over the charts. */
export const collectiveTotalsLabel = (collective: string): string => `${collective} in numbers`;

/** Every number on the tab counts these too, while the transcripts tab counts the sessions people started. */
export const includesChildSessions = (count: number): string =>
  `includes ${count.toLocaleString("en-US")} child ${count === 1 ? "session" : "sessions"}`;

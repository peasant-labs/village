import { closed } from "@peasant-labs/fairtrade/closed-value";

/**
 * The test ids `HomePage.tsx` renders. A test or a visual script finds the
 * element through a member's `wire`; the label says what the element is.
 *
 * This module imports nothing from the app, so the visual scripts under
 * `scripts/visual/` import it directly under Node.
 */
const HomeTestIdValues = {
  Transcripts: closed("home-transcripts", "the region that holds the transcript table"),
  TranscriptRow: closed("home-transcript-row", "the title cell of one transcript row"),
  CollectiveLines: closed("home-waiting", "the lines about the viewer's own transcripts in collectives"),
  WaitingLine: closed("home-waiting-collective", "the line about transcripts that wait for one collective's approval"),
  LeftLine: closed("home-left-collective", "the line about transcripts still in a collective the viewer is not a member of"),
} as const;

export type HomeTestId = (typeof HomeTestIdValues)[keyof typeof HomeTestIdValues];
export const HomeTestId = HomeTestIdValues;

/** The parts of home's view menu, each named by the words that head it. */
const HomeViewPartValues = {
  GroupBy: closed("group by", "how the table's rows are grouped"),
  Projects: closed("projects", "the projects the table shows"),
  Columns: closed("columns", "the columns the table shows"),
} as const;

export type HomeViewPart = (typeof HomeViewPartValues)[keyof typeof HomeViewPartValues];
export const HomeViewPart = HomeViewPartValues;

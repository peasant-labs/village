import { closed } from "@peasant-labs/fairtrade/closed-value";

/** What the person whose transcript it is can do from its row. */
export const TranscriptRowLabel = {
  Delete: closed("delete transcript", "asks about deleting the transcript"),
  Cancel: closed("cancel", "calls the question off"),
} as const;

/** The test id of the words that say who can read a row, shown where there is no room for the icon. */
export const TranscriptRowTestId = {
  Readers: closed("transcript-row-readers", "who can read the row, in words"),
} as const;

export const openTranscriptLabel = (title: string): string => `open transcript ${title}`;
export const deleteQuestionLabel = (title: string): string => `delete ${title}?`;

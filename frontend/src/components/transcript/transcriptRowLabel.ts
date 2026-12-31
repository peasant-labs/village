import { closed } from "@peasant-labs/fairtrade/closed-value";

/** What the person whose transcript it is can do from its row. */
export const TranscriptRowLabel = {
  Delete: closed("delete transcript", "asks about deleting the transcript"),
  Confirm: closed("yes", "deletes the transcript and its subagent transcripts"),
  Removing: closed("removing…", "the same control while the deletion runs"),
  Cancel: closed("cancel", "calls the question off"),
} as const;

/** The test id of the words that say who can read a row, shown where there is no room for the icon. */
export const TranscriptRowTestId = {
  Readers: closed("transcript-row-readers", "who can read the row, in words"),
} as const;

export const openTranscriptLabel = (title: string): string => `open transcript ${title}`;
export const deleteQuestionLabel = (title: string): string => `delete ${title}?`;

/** What else a deletion takes, said before it is asked for; nothing when that is nothing. */
export const subagentsDeletedToo = (count: number): string | null =>
  count === 0 ? null : `this also deletes its ${count.toLocaleString("en-US")} subagent transcript${count === 1 ? "" : "s"}.`;
export const COUNTING_SUBAGENTS = "counting its subagent transcripts…";
export const SUBAGENTS_NOT_COUNTED = "its subagent transcripts could not be counted, so nothing was deleted.";
export const NOT_DELETED = "it could not be deleted.";
export const SUBAGENT_NUMBER_CHANGED = "the number changed, so nothing was deleted.";
/** Others than before, and as many of them. */
export const SUBAGENTS_CHANGED = "its subagent transcripts changed, so nothing was deleted.";

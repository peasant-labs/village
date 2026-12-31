import { closed } from "@peasant-labs/fairtrade/closed-value";

/** The test ids the transcript header's actions render. A plain module, so the journeys and
 *  shoots import the same members as the component. */
export const TranscriptHeaderActionsTestId = {
  Root: closed("transcript-header-actions", "the transcript header's more menu"),
} as const;

/** The test ids of the bar where a collective's owner decides a submission. */
export const TranscriptApprovalTestId = {
  Bar: closed("transcript-approval-bar", "the bar offering a decision on the transcript's waiting submissions"),
} as const;

/** The owner's `manage access` popup and its list on a private transcript. */
export const ManageAccessLabel = {
  Title: closed("manage access", "the popup where the owner changes who can read the transcript"),
  HeldList: closed("collectives that hold it", "the list of collectives that hold a private transcript"),
} as const;

/** What a removal did. The subagent transcripts that left with the transcript are named when there are any. */
export const removedCollective = (collective: string, subagents: number): string =>
  subagents === 0
    ? `removed ${collective}.`
    : `removed ${collective}, and its ${subagents.toLocaleString("en-US")} subagent transcript${subagents === 1 ? "" : "s"} too.`;

/** The names a reader meets: the menu trigger and every reader's download rows. */
export const TranscriptHeaderActionsLabel = {
  More: closed("more", "the menu of transcript actions"),
  CopyLink: closed("copy link", "copy the transcript's address"),
  DownloadMarkdown: closed("download markdown", "save the transcript as markdown"),
  DownloadJSON: closed("download json", "save the stored transcript as json"),
  DownloadJSONL: closed("download jsonl", "save the stored transcript's turns as json lines"),
} as const;

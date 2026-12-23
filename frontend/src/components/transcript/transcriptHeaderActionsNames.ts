import { closed } from "@peasant-labs/fairtrade/closed-value";

/** The test ids the transcript header's actions render. A plain module, so the journeys and
 *  shoots import the same members as the component. */
export const TranscriptHeaderActionsTestId = {
  Root: closed("transcript-header-actions", "the transcript header's more menu"),
} as const;

export const TranscriptReadersTestId = {
  Root: closed("transcript-readers", "the owner's chip row of who can read the transcript"),
  Private: closed("transcript-private", "the owner's line saying only they can read the transcript"),
} as const;

/** The test ids of the bar where a collective's owner decides a submission. */
export const TranscriptApprovalTestId = {
  Bar: closed("transcript-approval-bar", "the bar offering a decision on the transcript's waiting submissions"),
} as const;

/** What the owner reads and presses on a private transcript. */
export const PrivateAudienceLabel = {
  Region: closed("who can read it", "the name of the owner's line on a private transcript"),
  OnlyYou: closed("private: only you can read it.", "the statement on a private transcript"),
  ClosedTo: closed("closed to", "the lead of the collectives that hold a private transcript"),
  Waiting: closed("waiting", "the mark on a collective whose owners have not decided the submission"),
  ShareAgain: closed("share again", "the control that opens a private transcript to those collectives again"),
} as const;

/** The owner's `manage access` popup and its list on a private transcript. */
export const ManageAccessLabel = {
  Title: closed("manage access", "the popup where the owner changes who can read the transcript"),
  HeldList: closed("collectives that hold it", "the list of collectives that hold a private transcript"),
} as const;

/** The names a reader meets: the menu trigger and every reader's download rows. */
export const TranscriptHeaderActionsLabel = {
  More: closed("more", "the menu of transcript actions"),
  CopyLink: closed("copy link", "copy the transcript's address"),
  DownloadMarkdown: closed("download markdown", "save the transcript as markdown"),
  DownloadJSON: closed("download json", "save the stored transcript as json"),
  DownloadJSONL: closed("download jsonl", "save the stored transcript's turns as json lines"),
} as const;

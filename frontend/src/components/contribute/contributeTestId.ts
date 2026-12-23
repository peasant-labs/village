import { closed } from "@peasant-labs/fairtrade/closed-value";

/**
 * The test ids the contribute page and its receipt render. A test or a visual
 * script finds the element through a member's `wire`; the label says what the
 * element is.
 *
 * This module imports nothing from the app, so the visual scripts under
 * `scripts/visual/` import it directly under Node.
 */
export const ContributePageTestId = {
  Loading: closed("contribute-loading", "the placeholder while the session and the collective are read"),
  MemberPanel: closed("contribute-member-panel", "the contribute workspace a member of the collective sees"),
  PublicRead: closed("contribute-public-read", "the notice that anyone can read what is shared to a public collective"),
  NonMemberNotice: closed("contribute-non-member-notice", "the notice a signed-in person who is not a member sees"),
  SelectionTally: closed("contribute-selection-tally", "the line that counts the selection"),
  UnlistedNotice: closed("contribute-unlisted-notice", "the notice that selected sessions no longer match the search"),
  MeanwhileNotice: closed("contribute-meanwhile-notice", "the notice that selected sessions were contributed meanwhile"),
  UnreadableNotice: closed("contribute-unreadable-notice", "the notice that some projects could not be shown"),
  ProjectsLoading: closed("contribute-projects-loading", "the placeholder while the project list loads"),
  RunProgress: closed("contribute-run-progress", "the progress of a running contribution"),
  RunOutcome: closed("contribute-run-outcome", "the line that says how the last run ended"),
} as const;

/** The test id of the preview column both the contribute and review pages mount. */
export const TranscriptPreviewTestId = {
  Ended: closed("transcript-preview-ended", "the line saying the open transcript is no longer available"),
} as const;

/** The test ids of the receipt a contribution run leaves. */
export const ContributionReceiptTestId = {
  Root: closed("contribute-run-receipt", "the receipt of what the run did with every session"),
  Contributed: closed("contribute-receipt-contributed", "the bucket of contributed sessions"),
  Already: closed("contribute-receipt-already", "the bucket of sessions an earlier attempt contributed"),
  Failed: closed("contribute-receipt-failed", "the bucket of sessions that were not contributed"),
  Unattempted: closed("contribute-receipt-unattempted", "the bucket of sessions the run did not reach"),
  Stopped: closed("contribute-receipt-stopped", "why the run stopped early"),
} as const;

/**
 * The test ids of one row or one project in a contribute tree. Each id carries
 * the record it names, so these are builders rather than closed values; both
 * trees and their tests build an id through the same function.
 */
export const ContributeRowTestId = {
  /** One session row, by transcript id. */
  session: (transcriptId: string) => `contribute-session-row-${transcriptId}`,
  /** One collapsible group row in the grouped tree, by node id. */
  group: (nodeId: string) => `contribute-group-row-${nodeId}`,
  /** The region that holds the sessions a root session started. */
  childSessions: (rootId: string) => `contribute-child-sessions-${rootId}`,
  /** The prefix every branch row of one project shares. */
  branchPrefix: (projectHash: string) => `contribute-branch-row-${projectHash}-`,
  /** One branch row of one project. */
  branch: (projectHash: string, branchKey: string) => `${ContributeRowTestId.branchPrefix(projectHash)}${branchKey}`,
  /** One project section. */
  project: (projectHash: string) => `contribute-project-${projectHash}`,
  /** The line that counts a project's sessions. */
  projectCounts: (projectHash: string) => `contribute-project-counts-${projectHash}`,
  /** The notice under a project's heading. */
  projectNotice: (projectHash: string) => `contribute-project-notice-${projectHash}`,
  /** The placeholder while a project's sessions load. */
  projectLoading: (projectHash: string) => `contribute-project-loading-${projectHash}`,
  /** The opened body of a project. */
  projectBody: (projectHash: string) => `contribute-project-body-${projectHash}`,
  /** The line that says how many of a project's sessions are loaded. */
  projectLoaded: (projectHash: string) => `contribute-project-loaded-${projectHash}`,
  /** The notice that some of a project's sessions could not be shown. */
  projectUnreadable: (projectHash: string) => `contribute-project-unreadable-${projectHash}`,
} as const;

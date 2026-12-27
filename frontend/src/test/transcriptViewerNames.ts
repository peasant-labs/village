import { closed } from "@peasant-labs/fairtrade/closed-value";

/** What fairtrade's transcript viewer calls its own controls. It publishes no list of them, so the
 *  tests and the journeys share this one. A plain module: the journeys import it too. */
export const TranscriptView = {
  Trace: closed("full trace", "the conversation"),
  Graphs: closed("graphs", "the drawings and the records of the session"),
  Files: closed("files", "the files it touched"),
  Annotations: closed("annotations", "its labels"),
} as const;
export type TranscriptView = (typeof TranscriptView)[keyof typeof TranscriptView];

/** The views that have no tab until one is open. */
export const VIEWS_BEHIND_MORE = [TranscriptView.Files, TranscriptView.Annotations] as const;

export const ViewerLabel = {
  Views: closed("session views", "the tabs of the views"),
  MoreViews: closed("more views", "the menu of the views without a tab"),
  GraphTabs: closed("graphs", "the tabs of the graphs"),
  MoreGraphs: closed("more graphs", "the menu of the graphs without a tab"),
  NotVerified: closed("not verified", "the menu of a pull request nobody has checked"),
  ShowSource: closed("show where it was recorded", "the way to the turn a pull request was recorded in"),
} as const;

/** The graph that is village's own trajectory graph. */
export const FLOW_GRAPH = closed("flow", "village's own trajectory graph");

/** A view's tab or menu row by its name: a count can follow it. */
export const viewName = (view: TranscriptView) => new RegExp(`^${view.wire}\\b`);

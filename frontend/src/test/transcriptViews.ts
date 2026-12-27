import { fireEvent, screen, within } from "@testing-library/react";
import { FLOW_GRAPH, TranscriptView, ViewerLabel, viewName } from "@/test/transcriptViewerNames";

export const viewTabs = () => within(screen.getByRole("tablist", { name: ViewerLabel.Views.wire }));

/** Picks a view the way a reader does, with its tab. */
export function pickTranscriptView(view: TranscriptView): void {
  fireEvent.click(viewTabs().getByRole("tab", { name: viewName(view) }));
}

/** Picks a view that has no tab, from the menu beside the tabs. */
export async function pickViewBehindMore(view: TranscriptView): Promise<void> {
  fireEvent.click(screen.getByRole("button", { name: ViewerLabel.MoreViews.wire }));
  fireEvent.click(await screen.findByRole("menuitem", { name: viewName(view) }));
}

/** Opens the graphs on the one named: by its tab, or from the menu that holds the rest. */
export async function openGraph(name: string): Promise<HTMLElement> {
  pickTranscriptView(TranscriptView.Graphs);
  const tabs = within(await screen.findByRole("tablist", { name: ViewerLabel.GraphTabs.wire }));
  if (!tabs.queryByRole("tab", { name })) {
    fireEvent.click(screen.getByRole("button", { name: ViewerLabel.MoreGraphs.wire }));
    fireEvent.click(await screen.findByRole("menuitem", { name }));
  }
  fireEvent.click(await tabs.findByRole("tab", { name }));
  return tabs.getByRole("tab", { name });
}

/** Opens the graphs on village's own trajectory graph. */
export const openFlowGraph = () => openGraph(FLOW_GRAPH.wire);

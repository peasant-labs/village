import { fireEvent, screen } from "@testing-library/react";

/** The two views of the transcript page, by the words on their toggles. Closed. */
export const TranscriptView = Object.freeze({ List: "list", Graphs: "graphs" } as const);
export type TranscriptView = (typeof TranscriptView)[keyof typeof TranscriptView];

/** The tab of the graphs that holds village's own trajectory graph. */
const FLOW_TAB = "flow";

/** Picks a view the way a reader does, with the toggle above the transcript. */
export function pickTranscriptView(view: TranscriptView): void {
  fireEvent.click(screen.getByRole("button", { name: view }));
}

/** Opens the graphs on village's own trajectory graph. */
export async function openFlowGraph(): Promise<void> {
  pickTranscriptView(TranscriptView.Graphs);
  fireEvent.click(await screen.findByRole("tab", { name: FLOW_TAB }));
}

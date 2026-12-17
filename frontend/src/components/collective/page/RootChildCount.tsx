import { rootChildCountText } from "@/lib/adapters/collective";
import { CollectivePageTestId } from "./collectiveHeadLabel";

/**
 * A collective's root sessions and the sessions they started, drawn as
 * `4 | 8`. The bar is not read aloud: the drawn text is hidden from assistive
 * technology and the same element carries the count in words, so the tab and
 * the table caption that hold it are named "4 sessions, 8 child sessions".
 */
export default function RootChildCount({ roots, childCount }: { roots: number; childCount: number }) {
  const { text, spoken } = rootChildCountText(roots, childCount);
  return (
    <span className="on-k tabular-nums" data-testid={CollectivePageTestId.RootChildCount.wire}>
      <span aria-hidden="true">{text}</span>
      <span className="sr-only">{spoken}</span>
    </span>
  );
}

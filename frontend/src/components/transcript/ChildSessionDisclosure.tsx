"use client";

import { useId, useState } from "react";
import TranscriptList from "./TranscriptList";
import { ChildSessionDisclosureTestId } from "./childSessionDisclosureTestId";
import { SessionGroupDisclosure } from "@/lib/ft-ui";
import { childSessionGroupSelectionLabel } from "@/lib/childSessions";
import type { TranscriptRowFact, TranscriptRowSelection } from "./TranscriptList";
import type { TranscriptContext } from "@/lib/transcriptContext";
import type { TranscriptRow } from "@/lib/types";

interface ChildSessionDisclosureProps {
  /** The id of the row this chip hangs under. Rendered as a `data-` attribute
   *  so what a chip belongs to is observable, rather than inferred from the
   *  order elements happen to appear in. */
  parentTranscriptID: string;
  /** The rows the row above started, already in server order. */
  childSessions: TranscriptRow[];
  /** Render Edit/Delete actions for rows the current viewer owns. */
  showOwnerActions?: boolean;
  /** Hide the owner pill, on a list where every row is the same person's. */
  hideOwner?: boolean;
  /** Hide the visibility eye, on a list where every row is shared alike. */
  hideVisibility?: boolean;
  /** The facts each revealed row states, so a child reads exactly like the row
   *  it hangs under rather than like a row from some other list. */
  facts?: readonly TranscriptRowFact[];
  /** Selection for the revealed rows. A session started by another session is
   *  picked out exactly like any other row, so a "select everything" action
   *  cannot silently miss it. */
  selection?: TranscriptRowSelection;
  /** Carried through so a revealed handle leads where the parent's does. */
  linkOwner?: boolean;
  /** Carried through so a revealed row can disclose the helper groups the
   *  grouped response attached to it, exactly like a top-level row. */
  helperGroupSlot?: (item: TranscriptRow) => React.ReactNode;
  /** Carried through so a revealed row's link names the same place. */
  context?: TranscriptContext;
  /** Draw the chip for a table title cell: no indent, no trailing show/hide
   *  hint, and the count on one line, so it fits a narrow phone column. */
  compact?: boolean;
}

/**
 * The expandable chip a session list shows under a row that started other
 * sessions.
 *
 * A harness can start a session from inside another session. Each started
 * session is published as its own transcript, so without this a list shows the
 * session a person ran and every session it spawned as equal neighbours. Here
 * the spawned rows are one count directly beneath the row that started them,
 * which is what makes them readable: the chip needs no words to say whose
 * children these are, because it hangs off that row.
 *
 * It shares `SessionGroupDisclosure` with the agent-session group, so the two
 * collapsed controls in this app cannot drift apart.
 *
 * The rows are already in hand: they arrived in the same response as the row
 * above and were folded out of it, so expanding costs no request and can never
 * disagree with the count on the control. Nothing is hidden -- every row it
 * lists links to its transcript page as usual.
 */
export default function ChildSessionDisclosure({
  parentTranscriptID,
  childSessions,
  showOwnerActions = false,
  hideOwner = false,
  hideVisibility = false,
  facts,
  selection,
  linkOwner = false,
  helperGroupSlot,
  context,
  compact = false,
}: ChildSessionDisclosureProps) {
  const disclosure = useChildSessionDisclosure(childSessions, selection);

  if (childSessions.length === 0) return null;

  const { expanded, toggle, rowsID, label: text } = disclosure;
  const label = compact ? <span className="whitespace-nowrap">{text}</span> : text;

  return (
    // Indented by the control itself, so the chip reads as belonging to the
    // row above it rather than as another row of the list. The wrapper keeps
    // only the parent marker the tests observe.
    <div data-parent-transcript-id={parentTranscriptID}>
      <SessionGroupDisclosure
        label={label}
        // No leading `+`. The chip hangs off its own parent's row, where the
        // count reads as part of that row rather than as an item being offered.
        collapsedLabel={label}
        expanded={expanded}
        onToggle={toggle}
        rowsID={rowsID}
        testID={ChildSessionDisclosureTestId.Root.wire}
        bare
        indent={!compact}
        showActionHint={!compact}
      >
        <div
          id={rowsID}
          data-testid={ChildSessionDisclosureTestId.Rows.wire}
          className="border-t border-rule"
        >
          <TranscriptList
            items={childSessions}
            showOwnerActions={showOwnerActions}
            hideOwner={hideOwner}
            hideVisibility={hideVisibility}
            facts={facts}
            selection={selection}
            linkOwner={linkOwner}
            helperGroupSlot={helperGroupSlot}
            context={context}
            bare
          />
        </div>
      </SessionGroupDisclosure>
    </div>
  );
}

/** What one child-session control needs: whether it is open, how to toggle it,
 *  the id of the element it reveals, and its label. */
export interface ChildSessionDisclosureState {
  expanded: boolean;
  toggle: () => void;
  /** The id of the element the control reveals; the caller puts it there. */
  rowsID: string;
  /** The control's text: the count, and how many are selected when any are. */
  label: string;
}

/**
 * The state of one child-session control, for a caller that draws the revealed
 * rows itself (a table puts them in its own rows). Call it on every render,
 * above any early return, as with any hook.
 */
export function useChildSessionDisclosure(
  childSessions: readonly TranscriptRow[],
  selection?: TranscriptRowSelection,
): ChildSessionDisclosureState {
  const [expanded, setExpanded] = useState(false);
  // How many of the rows behind this control the viewer has picked out.
  //
  // A selection the viewer cannot see is the one way this fold could do real
  // harm. "Select everything" reaches the rows inside a control, as it must --
  // a select-all that quietly skipped them would act on less than it says --
  // but a control starts CLOSED, so without this a person could tick
  // everything, untick every box on screen, and still have rows selected for a
  // destructive action they never laid eyes on. Stating the count on the closed
  // control means a selection is never invisible.
  const selectedCount =
    selection === undefined
      ? 0
      : childSessions.filter((child) => selection.selectedIDs.has(child.transcript.id)).length;
  // One id per mounted control: a list carries one control per parent row, and
  // each control must name its own rows.
  const rowsID = `child-session-disclosure-rows-${useId()}`;
  return {
    expanded,
    toggle: () => setExpanded((open) => !open),
    rowsID,
    label: childSessionGroupSelectionLabel(childSessions.length, selectedCount),
  };
}

/**
 * The child-session control alone, for a caller that renders the revealed rows
 * somewhere else (a table renders them as its own rows, after the row that holds
 * this control). It is the same fairtrade control the list form uses, so the two
 * cannot drift apart.
 */
export function ChildSessionDisclosureControl({
  parentTranscriptID,
  state,
  compact = false,
}: {
  /** The id of the row this control hangs under. */
  parentTranscriptID: string;
  state: ChildSessionDisclosureState;
  /** The table form: no indent, no trailing show/hide hint, the count on one line. */
  compact?: boolean;
}) {
  const label = compact ? <span className="whitespace-nowrap">{state.label}</span> : state.label;
  return (
    <div data-parent-transcript-id={parentTranscriptID}>
      <SessionGroupDisclosure
        label={label}
        collapsedLabel={label}
        expanded={state.expanded}
        onToggle={state.toggle}
        rowsID={state.rowsID}
        testID={ChildSessionDisclosureTestId.Root.wire}
        bare
        indent={!compact}
        showActionHint={!compact}
      />
    </div>
  );
}

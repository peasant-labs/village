"use client";

import { useEffect, useRef } from "react";
import { CheckState } from "@/lib/contribute/checkState";

/**
 * A parent row's checkbox carries three states: none, some, or all of its
 * selectable descendants. "some" is drawn as the filled square with a dash
 * (the native indeterminate face styled in `globals.css`), so partial
 * selection reads as a distinct SHAPE and never rides on colour alone.
 *
 * A row the collective already holds is `contributed`: its box is locked and
 * carries a muted tick, so it reads as finished rather than as a faint empty
 * box. The input itself stays unchecked, because the row is not part of the
 * member's selection; the row's "already contributed" tag says why.
 */
export default function TriStateCheckbox({
  state,
  disabled = false,
  contributed = false,
  onChange,
  label,
  inputRef,
}: {
  state: CheckState;
  disabled?: boolean;
  contributed?: boolean;
  onChange: () => void;
  label: string;
  inputRef?: (element: HTMLInputElement | null) => void;
}) {
  const ref = useRef<HTMLInputElement | null>(null);
  const mixed = state === CheckState.Some;
  useEffect(() => {
    if (ref.current) ref.current.indeterminate = mixed;
  }, [mixed]);
  return (
    <label className="check contribute-check">
      <input
        ref={(element) => {
          ref.current = element;
          inputRef?.(element);
        }}
        type="checkbox"
        className="check-box"
        data-state={state.wire}
        data-indeterminate={mixed || undefined}
        data-contributed={contributed || undefined}
        aria-checked={mixed ? "mixed" : state === CheckState.All}
        checked={state === CheckState.All}
        disabled={disabled || contributed}
        onChange={onChange}
        aria-label={label}
      />
      {mixed && <span className="contribute-check__mixed" aria-hidden="true" />}
      {contributed && <span className="contribute-check__done" aria-hidden="true" />}
    </label>
  );
}

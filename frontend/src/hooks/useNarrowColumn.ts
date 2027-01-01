"use client";

import { useCallback, useState, useSyncExternalStore } from "react";

/** Whether a page's column is narrower than `rem`, kept current as it changes
 *  size: a sidebar beside a page takes room the window's width does not show.
 *  Give the first value, as its ref, to an element that spans the column. The server render, and
 *  an element with no layout, read false. */
export function useNarrowColumn(rem: number): [column: (element: HTMLElement | null) => void, narrow: boolean] {
  const [element, setElement] = useState<HTMLElement | null>(null);
  const subscribe = useCallback(
    (onChange: () => void) => {
      if (element === null || typeof ResizeObserver === "undefined") return () => {};
      const watcher = new ResizeObserver(onChange);
      watcher.observe(element);
      return () => watcher.disconnect();
    },
    [element],
  );
  const read = () => {
    if (element === null || element.clientWidth === 0) return false;
    return element.clientWidth < rem * parseFloat(getComputedStyle(document.documentElement).fontSize);
  };
  return [setElement, useSyncExternalStore(subscribe, read, () => false)];
}

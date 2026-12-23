import { useEffect, type RefObject } from "react";

/**
 * Discover's transcript search, opened from somewhere else in the app: the
 * search palette hands it the words to look for. A request waits a short while
 * for Discover to open, and then for as long as Discover takes to draw its box.
 */
export const EXPLORE_HREF = "/discover?view=transcripts";
const SEARCH_EVENT = "peasant-online:search-transcripts";
/** How long a request waits for Discover to open. */
const ARRIVAL_MS = 3000;
let pending: { query: string; until: number } | null = null;

/** Opens Discover's transcripts, searching for `query`. */
export function searchAllTranscripts(push: (href: string) => void, query: string): void {
  pending = { query, until: Date.now() + ARRIVAL_MS };
  push(EXPLORE_HREF);
  // Already on Discover's transcripts, that navigation draws nothing new.
  window.dispatchEvent(new Event(SEARCH_EVENT));
}

/**
 * Answers a waiting request with the text box inside `root`, once it is drawn.
 * `enabled` is false for the same surface at another address: the request is
 * leaving that page, so its box must not take the words.
 */
export function useSearchRequest(root: RefObject<HTMLElement | null>, enabled = true): void {
  useEffect(() => {
    if (!enabled) return;
    // Discover is open, so a request that is still fresh waits for its box
    // however long the first results take.
    if (pending && Date.now() <= pending.until) pending.until = Infinity;
    const onAsk = () => answer(root.current);
    window.addEventListener(SEARCH_EVENT, onAsk);
    return () => {
      window.removeEventListener(SEARCH_EVENT, onAsk);
      if (pending) pending.until = Date.now() + ARRIVAL_MS;
    };
  }, [root, enabled]);
  // Runs after every render: the box is drawn only once the first results
  // arrive, and a waiting request is answered on the render that draws it.
  useEffect(() => {
    if (enabled) answer(root.current);
  });
}

function answer(root: HTMLElement | null): void {
  if (!pending) return;
  if (Date.now() > pending.until) {
    pending = null;
    return;
  }
  const box = root?.querySelector<HTMLInputElement>('input[type="text"], input[type="search"]');
  if (!box || box.closest("[hidden]")) return;
  const { query } = pending;
  pending = null;
  // fairtrade's explore surface owns its box and takes no starting query, so
  // the words are typed into it: the native setter and an input event are what
  // a keystroke amounts to, and the surface filters as it does for one.
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set?.call(box, query);
  box.dispatchEvent(new Event("input", { bubbles: true }));
  box.focus();
}

/** Calls `onPress` for ⌘K or Ctrl+K anywhere in the app. */
export function useSearchShortcut(onPress: () => void): void {
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && !event.altKey && !event.shiftKey && event.key.toLowerCase() === "k") {
        event.preventDefault();
        onPress();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onPress]);
}

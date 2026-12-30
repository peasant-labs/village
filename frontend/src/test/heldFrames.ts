/**
 * Holds animation frames, so a test decides when one is drawn. `draw` runs the
 * frames asked for so far. Once `ready` is true, every frame still held is drawn
 * right after the change to the page that made it true, before React has run the
 * effects of that change. A busy browser can do the same.
 */
export function holdFrames(ready: () => boolean) {
  const real = { request: window.requestAnimationFrame, cancel: window.cancelAnimationFrame };
  const held = new Map<number, FrameRequestCallback>();
  let next = 1;
  let early = false;
  window.requestAnimationFrame = (callback) => {
    held.set(next, callback);
    return next++;
  };
  window.cancelAnimationFrame = (id) => void held.delete(id);
  const draw = () => {
    const now = [...held.values()];
    held.clear();
    now.forEach((callback) => callback(performance.now()));
  };
  const observer = new MutationObserver(() => {
    if (early || held.size === 0 || !ready()) return;
    early = true;
    while (held.size > 0) draw();
  });
  observer.observe(document.body, { childList: true, subtree: true });
  return {
    draw,
    drawnEarly: () => early,
    stop() {
      observer.disconnect();
      window.requestAnimationFrame = real.request;
      window.cancelAnimationFrame = real.cancel;
      held.forEach((callback) => requestAnimationFrame(callback));
    },
  };
}

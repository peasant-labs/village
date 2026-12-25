"use client";

import { useEffect, useRef } from "react";
import RetryButton from "@/components/RetryButton";
import { allShownLabel, ProfileLibraryLabel, ProfileLibraryTestId, showMoreLabel, shownOfLabel } from "./profileLibraryLabel";

/**
 * The end of a person's library: how many transcripts are shown, and the way to
 * the next ones. A library read whole in one answer has no end to state.
 *
 * The button goes once the last transcript is shown, so the line that says so
 * takes the focus the button held.
 */
export default function ProfileLibraryEnd({
  shown,
  total,
  pageSize,
  pagesRead,
  hasMore,
  busy,
  failed,
  onMore,
}: {
  shown: number;
  total: number;
  pageSize: number;
  pagesRead: number;
  hasMore: boolean;
  busy: boolean;
  failed: boolean;
  onMore: () => void;
}) {
  const line = useRef<HTMLParagraphElement>(null);
  const pressed = useRef(false);
  useEffect(() => {
    if (!hasMore && pressed.current) {
      pressed.current = false;
      line.current?.focus();
    }
  }, [hasMore]);

  if (!hasMore && pagesRead <= 1) return null;
  const alerting = failed && !busy;
  const left = Math.max(1, Math.min(pageSize, total - shown));
  return (
    <div className="on-library-end" data-testid={ProfileLibraryTestId.End.wire}>
      <p ref={line} tabIndex={-1} role={alerting ? "alert" : "status"}>
        {alerting ? ProfileLibraryLabel.Failed.wire : hasMore ? shownOfLabel(shown, total) : allShownLabel(shown)}
      </p>
      {hasMore ? (
        <RetryButton
          label={busy ? ProfileLibraryLabel.Loading.wire : alerting ? ProfileLibraryLabel.Retry.wire : showMoreLabel(left)}
          busy={busy}
          onRetry={() => {
            pressed.current = true;
            onMore();
          }}
        />
      ) : null}
    </div>
  );
}

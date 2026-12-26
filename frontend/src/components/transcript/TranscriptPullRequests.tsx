"use client";

import { useEffect, useId, useRef, useState } from "react";
import Link from "next/link";
import { GitPullRequest } from "lucide-react";
import RetryButton from "@/components/RetryButton";
import { RequestFailureLabel } from "@/components/requestFailureLabel";
import type { RequestFailure } from "@/lib/requestFailure";
import { pullPath } from "@/lib/queries/pulls";
import { cn } from "@/lib/utils";
import { VillagePullRequestAttachmentState, type VillageTranscriptPullRequest } from "@peasant-labs/schema";

/** How many pull requests show before `+N`. */
export const PULL_REQUESTS_SHOWN = 3;

interface TranscriptPullRequestsProps {
  pullRequests: VillageTranscriptPullRequest[];
  /** The read failed: say so and offer a retry instead of showing nothing. One
   *  quiet line rather than a page's failure notice, because the transcript is
   *  the content here and these are a detail about it. */
  failure?: RequestFailure | null;
  /** Each chip opens village's page for its pull request. False for a reader
   *  without a session, who cannot open that page: the chip is then plain text. */
  linked?: boolean;
}

/**
 * The pull requests this transcript is bound to, as one row of chips under the
 * header's meta row. A transcript can be bound to many, so the row shows the
 * first few and a `+N` that reveals the rest in place. A chip carries the pull
 * request's title on hover; one that is no longer attached says so.
 */
export default function TranscriptPullRequests({
  pullRequests,
  failure = null,
  linked = true,
}: TranscriptPullRequestsProps) {
  const [all, setAll] = useState(false);
  const titleId = useId();
  const listRef = useRef<HTMLUListElement>(null);
  const total = pullRequests.length;
  // `+N` removes itself, so focus moves to the first chip it revealed rather
  // than falling back to the page.
  useEffect(() => {
    if (!all) return;
    listRef.current?.children[PULL_REQUESTS_SHOWN]?.querySelector<HTMLElement>(".chip")?.focus();
  }, [all]);
  const shown = all ? pullRequests : pullRequests.slice(0, PULL_REQUESTS_SHOWN);
  const more = total - shown.length;

  const lead = (
    <>
      <GitPullRequest aria-hidden="true" />
      {total === 1 && !failure ? "pull request" : "pull requests"}
    </>
  );

  return (
    <section
      className={cn("on-chiprow", failure && "on-chiprow-failed")}
      aria-labelledby={titleId}
      data-testid="transcript-pull-requests"
    >
      {failure ? (
        <>
          {/* The words are the alert; the control is not, so its changing label
              does not announce the failure again. */}
          <div role="alert" className="on-chiprow on-chiprow-failed" id={titleId}>
            <span className="on-chiprow-lead">{lead}</span>{" "}
            <p className="on-chiprow-note">could not be loaded</p>
          </div>
          <RetryButton
            label={(failure.retrying ? RequestFailureLabel.Retrying : RequestFailureLabel.Retry).wire}
            busy={failure.retrying}
            onRetry={failure.retry}
            describedBy={titleId}
          />
        </>
      ) : (
        <>
          <span className="on-chiprow-lead" id={titleId}>{lead}</span>
          <ul className="on-chips" ref={listRef}>
            {shown.map((pr) => {
              const name = `${pr.owner}/${pr.name}#${pr.number}`;
              const chip = (
                <>
                  {name}
                  {pr.state === VillagePullRequestAttachmentState.Detached && <span className="on-chip-note">detached</span>}
                </>
              );
              return (
                <li key={name} data-testid="transcript-pull-request">
                  {linked ? (
                    <Link className="chip" href={pullPath(pr.owner, pr.name, pr.number)} title={pr.title ?? undefined}>
                      {chip}
                    </Link>
                  ) : (
                    // Focusable from script only, so `+N` can still move focus
                    // to the first chip it revealed.
                    <span className="chip" tabIndex={-1} title={pr.title ?? undefined}>
                      {chip}
                    </span>
                  )}
                </li>
              );
            })}
            {more > 0 && (
              <li>
                <button
                  type="button"
                  className="chip tabular-nums"
                  aria-label={`show ${more} more ${more === 1 ? "pull request" : "pull requests"}`}
                  onClick={() => setAll(true)}
                >
                  +{more}
                </button>
              </li>
            )}
          </ul>
        </>
      )}
    </section>
  );
}

"use client";

import { useEffect, useId, useRef, useState } from "react";
import Link from "next/link";
import { GitPullRequest } from "lucide-react";
import RequestFailureState from "@/components/RequestFailureState";
import type { RequestFailure } from "@/lib/requestFailure";
import { pullPath } from "@/lib/queries/pulls";
import { VillagePullRequestAttachmentState, type VillageTranscriptPullRequest } from "@peasant-labs/schema";

/** How many pull requests show before `+N`. */
export const PULL_REQUESTS_SHOWN = 3;

interface TranscriptPullRequestsProps {
  pullRequests: VillageTranscriptPullRequest[];
  /** The read failed: the notice takes the row's place instead of showing nothing. */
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

  if (failure) {
    return (
      <RequestFailureState title="the pull requests could not be loaded" failure={failure} testId="transcript-pull-requests" />
    );
  }

  return (
    <section className="on-chiprow" aria-labelledby={titleId} data-testid="transcript-pull-requests">
      <span className="on-chiprow-lead" id={titleId}>
        <GitPullRequest aria-hidden="true" />
        {total === 1 ? "pull request" : "pull requests"}
      </span>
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
    </section>
  );
}

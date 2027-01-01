"use client";

import { useId } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { GitPullRequest } from "lucide-react";
import RetryButton from "@/components/RetryButton";
import { RequestFailureLabel } from "@/components/requestFailureLabel";
import { Menu } from "@/lib/ft-ui";
import type { RequestFailure } from "@/lib/requestFailure";
import { pullPath } from "@/lib/queries/pulls";
import { VillagePullRequestAttachmentState, type VillageTranscriptPullRequest } from "@peasant-labs/schema";

interface TranscriptPullRequestsProps {
  pullRequests: VillageTranscriptPullRequest[];
  /** The read failed: say so and offer a retry instead of showing nothing. A few
   *  words rather than a page's failure notice, because the transcript is the
   *  content here and these are a detail about it. */
  failure?: RequestFailure | null;
  /** Each name opens village's page for its pull request. False for a reader
   *  without a session, who cannot open that page: the names are then plain text. */
  linked?: boolean;
}

const nameOf = (pr: VillageTranscriptPullRequest) => `${pr.owner}/${pr.name}#${pr.number}`;
const isDetached = (pr: VillageTranscriptPullRequest) => pr.state === VillagePullRequestAttachmentState.Detached;

/**
 * The pull requests this transcript is bound to, on the viewer's one line of
 * facts: one is named and leads to its page, several are a count whose menu names
 * them. One that is no longer attached says so.
 */
export default function TranscriptPullRequests({
  pullRequests,
  failure = null,
  linked = true,
}: TranscriptPullRequestsProps) {
  const router = useRouter();
  const failedId = useId();

  if (failure) {
    return (
      <span className="on-fact" data-testid="transcript-pull-requests">
        {/* The words are the alert; the control is not, so its changing label
            does not announce the failure again. */}
        <span role="alert" id={failedId}>pull requests not loaded</span>
        <RetryButton
          label={(failure.retrying ? RequestFailureLabel.Retrying : RequestFailureLabel.Retry).wire}
          busy={failure.retrying}
          onRetry={failure.retry}
          describedBy={failedId}
        />
      </span>
    );
  }
  if (pullRequests.length === 0) return null;

  const [first] = pullRequests;
  const name = nameOf(first);
  const words = (
    <>
      <span className="on-fact-name">{first.owner}/{first.name}</span>#{first.number}
    </>
  );
  return (
    <span className="on-fact" data-testid="transcript-pull-requests">
      <GitPullRequest aria-hidden="true" />
      {pullRequests.length > 1 ? (
        <Menu
          label={`${pullRequests.length} pull requests`}
          triggerClassName="on-fact-link tabular-nums"
          items={pullRequests.map((pr) => ({
            label: isDetached(pr) ? `${nameOf(pr)}, detached` : nameOf(pr),
            icon: GitPullRequest,
            disabled: !linked,
            onSelect: () => router.push(pullPath(pr.owner, pr.name, pr.number)),
          }))}
        />
      ) : linked ? (
        <Link className="on-fact-link tabular-nums" href={pullPath(first.owner, first.name, first.number)} aria-label={`pull request ${name}`} title={first.title ?? name}>
          {words}
        </Link>
      ) : (
        <span className="on-fact-text tabular-nums" title={first.title ?? name}>{words}</span>
      )}
      {pullRequests.length === 1 && isDetached(first) && <span>detached</span>}
    </span>
  );
}

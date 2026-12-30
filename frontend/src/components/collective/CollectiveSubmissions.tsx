"use client";

import { useState } from "react";
import Link from "next/link";
import { History } from "lucide-react";
import { DataState } from "@/lib/ft-ui";
import { useMyCollectiveSubmissions } from "@/lib/queries/collectives";
import TranscriptName from "@/components/transcript/TranscriptName";
import { submissionPairChip } from "@/lib/shareEvents";
import { ProfileCollectivesLabel, ProfileCollectivesTestId } from "./profileCollectivesLabel";
import ShareEventLog from "./ShareEventLog";
import RequestFailureState from "@/components/RequestFailureState";
import { useRequestFailure } from "@/lib/requestFailure";

/**
 * The signed-in person's own submissions to ONE collective, each openable into
 * its full event history.
 *
 * The history request is per (transcript, collective) pair and is issued only
 * for the submission the reader opens, so reaching a profile never fans out
 * into a request per contribution.
 *
 * This reads the owner-only PAIRS endpoint
 * (`GET /users/me/collectives/{groupId}/submissions`), not the legacy
 * current-state list — every (transcript, collective) pair the owner has ever
 * had with this collective is a row, INCLUDING one whose every event ended in
 * a withdrawal and so has no current-state row left. That pair renders with
 * its history control intact and a chip reading "withdrawn"
 * ({@link submissionPairChip}). The server answers 404 — never a 200 with an
 * empty array — when the owner genuinely has none; {@link useMyCollectiveSubmissions}
 * normalizes that to an empty list, so the empty-state copy below means
 * exactly what it says regardless of which cause produced it.
 */
export default function CollectiveSubmissions({
  groupId,
  groupName,
}: {
  groupId: string;
  groupName: string;
}) {
  const submissions = useMyCollectiveSubmissions(groupId);
  const { data, isLoading } = submissions;
  const failure = useRequestFailure(submissions, groupId);
  const [openTranscriptId, setOpenTranscriptId] = useState<string | null>(null);
  const pairs = data ?? [];

  if (failure) {
    return <RequestFailureState title="your submissions to this collective could not be loaded" failure={failure} />;
  }

  return (
    <DataState
      loading={isLoading}
      empty={pairs.length === 0}
      emptyState={
        <p
          data-testid="collective-submissions-empty"
          className="px-1 py-2 font-mono text-[length:var(--fs-label)] text-ink-3"
        >
          no submissions of yours are on record in this collective
        </p>
      }
    >
      <ul data-testid="collective-submissions" className="on-submissions-list">
        {pairs.map((pair) => {
          const open = openTranscriptId === pair.transcript_id;
          return (
            <li
              key={pair.transcript_id}
              data-testid={ProfileCollectivesTestId.Submission.wire}
              data-transcript-id={pair.transcript_id}
            >
              {/* The title is shown whole, on as many lines as it needs; on a
                  narrow screen its status and history take the line under it. */}
              <div className="on-submission-row">
                <Link
                  href={`/transcripts/${pair.transcript_id}`}
                  className="text-[length:var(--fs-body)] text-ink hover:text-ink-2 transition-colors focus-mono cursor-pointer"
                >
                  <TranscriptName title={pair.title} id={pair.transcript_id} />
                </Link>
                <span
                  data-testid="collective-submission-status"
                  data-status={pair.status}
                  className="font-mono text-[length:var(--fs-label)] text-ink-3 shrink-0"
                >
                  {submissionPairChip(pair.status)}
                </span>
                <button
                  type="button"
                  aria-expanded={open}
                  onClick={() =>
                    setOpenTranscriptId(open ? null : pair.transcript_id)
                  }
                  className="btn btn-secondary btn-sm shrink-0"
                >
                  <History className="size-3.5" aria-hidden="true" />
                  {ProfileCollectivesLabel.History.wire}
                </button>
              </div>
              {open && (
                <div className="on-submission-history">
                  <p className="on-history-caption">
                    every recorded event for this submission in {groupName}, oldest first
                  </p>
                  <ShareEventLog groupId={groupId} transcriptId={pair.transcript_id} />
                </div>
              )}
            </li>
          );
        })}
      </ul>
    </DataState>
  );
}

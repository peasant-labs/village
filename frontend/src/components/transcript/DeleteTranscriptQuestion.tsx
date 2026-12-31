"use client";

import { useEffect, useId, useRef } from "react";
import RetryButton from "@/components/RetryButton";
import { RequestFailureLabel } from "@/components/requestFailureLabel";
import { Button } from "@/lib/ft-ui";
import { useDeleteTranscript, useSubagentTranscriptCount } from "@/lib/queries/transcripts";
import { requestAdvice, useRequestFailure } from "@/lib/requestFailure";
import {
  COUNTING_SUBAGENTS,
  deleteQuestionLabel,
  NOT_DELETED,
  SUBAGENTS_NOT_COUNTED,
  subagentsDeletedToo,
  TranscriptRowLabel,
} from "./transcriptRowLabel";

/**
 * Asks before a transcript is deleted, and says how many subagent transcripts
 * go with it. The server deletes those as well, so there is no `yes` to press
 * until that number is known.
 */
export default function DeleteTranscriptQuestion({ id, title, onCancel }: { id: string; title: string; onCancel: () => void }) {
  const del = useDeleteTranscript();
  const count = useSubagentTranscriptCount(id);
  const uncounted = useRequestFailure(count, id);
  const wordsID = useId();
  const questionRef = useRef<HTMLDivElement>(null);
  // The question replaces the button that asked for it, so the keyboard goes here.
  useEffect(() => questionRef.current?.focus(), []);

  const counted = uncounted === null && count.data !== undefined;
  const words = uncounted
    ? SUBAGENTS_NOT_COUNTED
    : count.data === undefined
      ? COUNTING_SUBAGENTS
      : subagentsDeletedToo(count.data);

  return (
    <div
      ref={questionRef}
      tabIndex={-1}
      role="group"
      aria-label={deleteQuestionLabel(title)}
      className="on-transcript-ask focus-mono font-mono text-[length:var(--fs-label)] text-ink-2"
    >
      {del.isError && (
        <span role="alert" className="on-transcript-ask-words text-danger">
          {NOT_DELETED} {requestAdvice(del.error)}
        </span>
      )}
      <span id={wordsID} role="status" className="on-transcript-ask-words">{words}</span>
      <span className="on-transcript-ask-buttons">
        {uncounted ? (
          <RetryButton
            label={uncounted.retrying ? RequestFailureLabel.Retrying.wire : RequestFailureLabel.Retry.wire}
            busy={uncounted.retrying}
            onRetry={uncounted.retry}
            describedBy={wordsID}
          />
        ) : (
          <>
            <span>delete?</span>
            <Button
              type="button"
              variant="danger"
              size="sm"
              aria-describedby={wordsID}
              disabled={!counted || count.isFetching || del.isPending}
              onClick={() => del.mutate(id)}
            >
              {del.isPending ? TranscriptRowLabel.Removing.wire : TranscriptRowLabel.Confirm.wire}
            </Button>
          </>
        )}
        <Button type="button" variant="ghost" size="sm" onClick={onCancel}>
          {TranscriptRowLabel.Cancel.wire}
        </Button>
      </span>
    </div>
  );
}

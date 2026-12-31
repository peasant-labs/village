"use client";

import { useEffect, useId, useRef, useState } from "react";
import RetryButton from "@/components/RetryButton";
import { RequestFailureLabel } from "@/components/requestFailureLabel";
import { Button } from "@/lib/ft-ui";
import { useDeleteTranscript, useSubagentTranscripts } from "@/lib/queries/transcripts";
import { requestAdvice, useRequestFailure } from "@/lib/requestFailure";
import {
  COUNTING_SUBAGENTS,
  deleteQuestionLabel,
  NOT_DELETED,
  SUBAGENT_NUMBER_CHANGED,
  SUBAGENTS_CHANGED,
  SUBAGENTS_NOT_COUNTED,
  subagentsDeletedToo,
  TranscriptRowLabel,
} from "./transcriptRowLabel";

/**
 * Asks before a transcript is deleted, and says how many subagent transcripts
 * go with it. The server deletes those as well, so there is no `yes` to press
 * until that number is known, and `yes` reads them again: when they are not the
 * same ones by then, it says so and asks again.
 */
export default function DeleteTranscriptQuestion({ id, title, onCancel }: { id: string; title: string; onCancel: () => void }) {
  const del = useDeleteTranscript();
  const subagents = useSubagentTranscripts(id);
  const uncounted = useRequestFailure(subagents, id);
  // What `yes` found to be different, said before the new number.
  const [changed, setChanged] = useState<string | null>(null);
  // Set as `yes` is pressed, before the count reports that it is running.
  const [recounting, setRecounting] = useState(false);
  const wordsID = useId();
  const questionRef = useRef<HTMLDivElement>(null);
  // The question replaces the button that asked for it, so the keyboard goes here.
  useEffect(() => questionRef.current?.focus(), []);

  const counted = uncounted === null && subagents.data !== undefined;
  const words = uncounted
    ? SUBAGENTS_NOT_COUNTED
    : subagents.data === undefined || subagents.isFetching
      ? COUNTING_SUBAGENTS
      : [changed, subagentsDeletedToo(subagents.data.length)].filter(Boolean).join(" ");

  async function confirm() {
    const shown = subagents.data ?? [];
    setChanged(null);
    setRecounting(true);
    del.reset();
    const again = await subagents.refetch();
    setRecounting(false);
    // Called off meanwhile, or the count failed, which the question says itself.
    if (questionRef.current === null || !again.isSuccess) return;
    if (again.data.length !== shown.length) setChanged(SUBAGENT_NUMBER_CHANGED);
    else if (again.data.some((subagent, i) => subagent !== shown[i])) setChanged(SUBAGENTS_CHANGED);
    else return del.mutate(id);
    questionRef.current.focus();
  }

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
              disabled={!counted || recounting || subagents.isFetching || del.isPending}
              onClick={() => void confirm()}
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

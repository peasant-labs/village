"use client";

import { useId, type ReactNode } from "react";
import RetryButton from "@/components/RetryButton";
import { requestAdvice, type RequestFailure } from "@/lib/requestFailure";
import { RequestFailureLabel } from "@/components/requestFailureLabel";

/**
 * The one notice for a load that failed: what could not be loaded, what to do
 * about it, and one `retry`. It is the same notice wherever it appears, in
 * place of a page, in place of a list, or above rows that are being kept.
 *
 * It exists because a failed list must never be shown as an empty one.
 * "Nothing here" and "we could not find out" are different answers, and only
 * the second one is worth a retry.
 *
 * Fairtrade's `DataState` carries an error slot, but its panel is worded for a
 * program running on the reader's own computer, which is not what failed here.
 */
export interface RequestFailureStateProps {
  /** What could not be loaded, as a short sentence without its full stop. */
  title: ReactNode;
  failure: RequestFailure;
  /** Set where the title is a heading: 1 when the notice replaces the page. */
  headingLevel?: 1 | 2 | 3;
  /** Anything to know before retrying, such as "nothing has been deleted.". */
  note?: ReactNode;
  /** Replaces the advice the cause gives, where the read knows better. */
  advice?: ReactNode;
  testId?: string;
}

export default function RequestFailureState({
  title,
  failure,
  headingLevel,
  note,
  advice = requestAdvice(failure.error),
  testId,
}: RequestFailureStateProps) {
  const titleId = useId();
  const Heading = headingLevel === 1 ? "h1" : headingLevel === 2 ? "h2" : headingLevel === 3 ? "h3" : "p";
  return (
    <div className="on-notice" data-tone="danger" data-failure-panel="" data-testid={testId}>
      {/* The words are the alert; the control is not. An alert is atomic, so a
          control inside it would announce the whole failure again each time its
          label changes. */}
      <div role="alert" className="on-fail">
        <Heading className="on-fail-title" id={titleId}>{title}</Heading>
        <p>
          {note ? <>{note} </> : null}
          {advice}
        </p>
      </div>
      <RetryButton
        label={(failure.retrying ? RequestFailureLabel.Retrying : RequestFailureLabel.Retry).wire}
        busy={failure.retrying}
        onRetry={failure.retry}
        describedBy={titleId}
      />
    </div>
  );
}

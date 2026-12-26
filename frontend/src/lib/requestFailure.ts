import { useState } from "react";

/** The parts of a query a failure notice reads. */
export interface FailableRead {
  data?: unknown;
  error: unknown;
  isError: boolean;
  isFetching: boolean;
  isPlaceholderData?: boolean;
  refetch: () => unknown;
}

/** A load that failed: why, whether it is being asked for again, and how to ask. */
export interface RequestFailure {
  error: unknown;
  retrying: boolean;
  retry: () => void;
}

/**
 * The failure of `read`, kept until the read succeeds, or null.
 *
 * A failure has to outlive its own retry. With no data to fall back on, asking
 * again puts the query back to pending, so `isError` goes false while the
 * retry is in flight: a page that read it directly would drop the notice for a
 * loading state the moment `retry` was pressed, and keyboard focus with it.
 *
 * `key` names the question the read answers, for a read whose question changes
 * (a page, a search). A failure belongs to its question and is never shown for
 * another one.
 */
export function useRequestFailure(read: FailableRead, key = ""): RequestFailure | null {
  const [held, setHeld] = useState<{ key: string; error: unknown } | null>(null);
  if (read.isError) {
    if (held?.key !== key || held.error !== read.error) setHeld({ key, error: read.error });
  } else if (held !== null && read.data != null && !read.isPlaceholderData) {
    setHeld(null);
  }
  if (held?.key !== key) return null;
  return { error: held.error, retrying: read.isFetching, retry: () => void read.refetch() };
}

/**
 * Several reads that answer one question together, as one read: it fails when
 * any of them does, holds data once all of them do, and asks again only for
 * the ones that failed. For a list of reads whose length changes, where each
 * can't have a `useRequestFailure` of its own.
 */
export function joinReads(reads: readonly FailableRead[]): FailableRead {
  const failed = reads.filter((read) => read.isError);
  return {
    data: reads.every((read) => read.data != null) ? true : null,
    error: failed[0]?.error,
    isError: failed.length > 0,
    // Another read still on its first answer is not a retry of the failed one.
    isFetching: (failed.length > 0 ? failed : reads).some((read) => read.isFetching),
    refetch: () => failed.forEach((read) => void read.refetch()),
  };
}

/**
 * One failure for several that a page shows together, so an outage has one
 * notice and one `retry`, which asks again for everything that failed. Null
 * when nothing did.
 */
export function joinFailures(...failures: (RequestFailure | null)[]): RequestFailure | null {
  const failed = failures.filter((failure) => failure !== null);
  if (failed.length === 0) return null;
  return {
    error: failed[0].error,
    retrying: failed.some((failure) => failure.retrying),
    retry: () => failed.forEach((failure) => failure.retry()),
  };
}

/**
 * What a person can do about a failed load. Only two causes have an answer of
 * their own: too many requests, and no connection. The server's own words are
 * left out: they are written for whoever reads the logs.
 */
export function requestAdvice(error: unknown): string {
  if ((error as { status?: unknown } | null)?.status === 429) return "too many requests just now. wait a minute, then retry.";
  if (error instanceof TypeError) return "check your connection, then retry.";
  return "retry now, or come back in a few minutes.";
}

/** Names joined as a sentence says them: "a", "a and b", "a, b and c". */
export function nameList(names: readonly string[]): string {
  return names.length < 2 ? names.join("") : `${names.slice(0, -1).join(", ")} and ${names.at(-1)}`;
}

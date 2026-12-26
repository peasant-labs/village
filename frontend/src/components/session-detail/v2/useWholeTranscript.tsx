'use client';

import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode, type RefObject } from 'react';
import { WholeDocumentStatus, type WholeDocument } from '@peasant-labs/fairtrade/ui';
import type { SessionRelationshipNavigation } from '@peasant-labs/schema';
import RequestFailureState from '@/components/RequestFailureState';
import { readWholeTranscript, WholeTranscriptPurpose, type WholeTranscript } from '@/lib/transcriptExport';
import { SessionDetailV2TestId } from './readModeTestIds';
import { WholeDocumentGraph } from './WholeDocumentGraph';

/** The page's current read epoch: whole-document reads carry its signal, and a read whose epoch
 *  has ended is discarded. The page ends it on a revision change or an unmount. */
export interface WholeDocumentReadEpoch {
  id: number;
  abort: AbortController;
}

/** Where the positioned page's one read of the whole stored copy stands. */
type WholeRead =
  | { status: typeof WholeDocumentStatus.Idle }
  | { status: typeof WholeDocumentStatus.Loading; revision: string | undefined }
  | { status: typeof WholeDocumentStatus.Ready; revision: string | undefined; whole: WholeTranscript }
  | { status: typeof WholeDocumentStatus.Failed; revision: string | undefined; message: string };

const IDLE: WholeRead = { status: WholeDocumentStatus.Idle };

/** The flow graph of a positioned page: the read in flight, its failure with a retry, or the graph.
 *  The list beside it stays positioned whatever happens here.
 *
 *  It is drawn from the whole stored copy, so opening it starts that read when nobody has: the
 *  viewer only asks for the copy while some of the transcript's parts are missing. */
function PositionedFlow({ read, onRead }: { read: WholeRead; onRead: () => void }) {
  const unread = read.status === WholeDocumentStatus.Idle;
  useEffect(() => {
    if (unread) onRead();
  }, [unread, onRead]);
  if ('whole' in read) return <WholeDocumentGraph detail={read.whole.detail} viewModel={read.whole.viewModel} />;
  if ('message' in read) {
    return (
      <RequestFailureState
        title="the trajectory graph could not be loaded"
        failure={{ error: null, retrying: false, retry: onRead }}
        advice={read.message}
      />
    );
  }
  return (
    <p className="px-6 py-6 text-[length:var(--fs-body)] text-ink-3" role="status" data-testid={SessionDetailV2TestId.GraphLoading.wire}>
      loading the trajectory graph
    </p>
  );
}

export interface WholeTranscriptOptions {
  /** The revision the positioned reader shows; an answer for another revision is dropped. */
  revision: string | undefined;
  transcriptId: string;
  storedTitle: string | null | undefined;
  knownHarness?: string;
  relationshipNavigation?: SessionRelationshipNavigation[];
  /** The page's read epoch, shared with its downloads. */
  epoch: RefObject<WholeDocumentReadEpoch>;
}

/**
 * The positioned page's one read of the whole stored copy, for the overview, the graphs and a
 * search of every turn. The viewer starts it when the reader asks for one of those and some parts
 * are missing, and the flow graph starts it when nobody has: a reader action like a download, never
 * an answer to a positioned failure. The list never reads it. The read carries the page's epoch, so
 * a revision change or an unmount aborts it and discards its answer.
 */
export function useWholeTranscript({
  revision,
  transcriptId,
  storedTitle,
  knownHarness,
  relationshipNavigation,
  epoch: epochRef,
}: WholeTranscriptOptions): { wholeDocument: WholeDocument; renderFlow: () => ReactNode } {
  const [read, setRead] = useState<WholeRead>(IDLE);
  const current = 'revision' in read && read.revision === revision ? read : IDLE;
  // The epoch a read is in flight for; asking again meanwhile never starts a second read.
  const inFlight = useRef<number | null>(null);

  const load = useCallback(() => {
    const { id, abort } = epochRef.current;
    if (inFlight.current === id) return;
    inFlight.current = id;
    setRead({ status: WholeDocumentStatus.Loading, revision });
    const epoch = { signal: abort.signal, isCurrent: () => epochRef.current.id === id };
    const settle = (next: WholeRead) => {
      if (!epoch.isCurrent()) return;
      inFlight.current = null;
      setRead(next);
    };
    readWholeTranscript({ transcriptId, storedTitle, knownHarness, relationshipNavigation }, epoch, WholeTranscriptPurpose.Graph).then(
      (whole) => {
        if (whole) settle({ status: WholeDocumentStatus.Ready, revision, whole });
      },
      (reason: unknown) => settle({
        status: WholeDocumentStatus.Failed,
        revision,
        message: reason instanceof Error ? reason.message : 'the trajectory graph could not be read. try again.',
      }),
    );
  }, [revision, transcriptId, storedTitle, knownHarness, relationshipNavigation, epochRef]);

  const viewModel = 'whole' in current ? current.whole.viewModel : null;
  const wholeDocument = useMemo<WholeDocument>(
    () => ({ status: current.status, viewModel, load }),
    [current.status, viewModel, load],
  );
  return { wholeDocument, renderFlow: () => <PositionedFlow read={current} onRead={load} /> };
}

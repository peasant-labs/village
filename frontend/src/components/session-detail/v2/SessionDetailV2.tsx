'use client';

import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useRouter } from 'next/navigation';
import Link from 'next/link';
// The demo's drop-in composite + its one wire to view adapter. This viewer
// mounts fairtrade's own graph engine and helpers directly; the demo and both
// apps all render the SAME composite.
import {
  TranscriptViewer,
  UnverifiedPullRequests,
  ToastProvider,
  useToast,
  PositionedLanding,
  PositionedReadStatus,
  TranscriptScrollCause,
  usePositionedTranscript,
  notesFromAnnotations,
  NoteReader,
  type PositionedTranscript,
  type TranscriptNotes,
  type TranscriptScrollHandle,
  type TurnLabel,
} from '@peasant-labs/fairtrade/ui';
import '@xyflow/react/dist/style.css';
import { SessionDetailV2TestId } from './readModeTestIds';
import { WholeDocumentGraph } from './WholeDocumentGraph';
import { useWholeTranscript, type WholeDocumentReadEpoch } from './useWholeTranscript';
import type { SessionDetailPayload } from '@/types/messages';
import { VillageTranscriptVisibility, type SessionRelationshipNavigation, type UnverifiedPullRequestSource, type VillageTranscriptIntegrity } from '@peasant-labs/schema';
import {
  readTranscriptReadState,
  writeTranscriptReadState,
} from '@/lib/transcriptReadState';
import {
  readCarriedRelationshipAnchor,
  relationshipHref,
  resolveRelationshipAnchorTurn,
} from '@/lib/relationshipAnchor';
import { useAuth } from '@/providers/AuthProvider';
import { useTheme } from '@/hooks/useTheme';
import {
  useTranscriptAnnotations,
  useCreateTranscriptAnnotation,
} from '@/lib/queries/transcripts';
import { buildSavedLabelsByEntry } from '@/lib/annotations';
import type { TranscriptContext } from '@/lib/transcriptContext';
import TranscriptEditDialog from '@/components/transcript/TranscriptEditDialog';
import TurnLabelPopover from '@/components/transcript/TurnLabelPopover';
import ContributePicker from '@/components/transcript/ContributePicker';
import TranscriptHeaderActions from '@/components/transcript/TranscriptHeaderActions';
import TranscriptPullRequests from '@/components/transcript/TranscriptPullRequests';
import PrivateAudience from '@/components/transcript/PrivateAudience';
import TranscriptReaders from '@/components/transcript/TranscriptReaders';
import type { HeldCollective } from '@/lib/transcriptAudience';
import ManageAccessDialog from '@/components/transcript/ManageAccessDialog';
import { useTranscriptCollectives } from '@/lib/queries/collectives';
import { useTranscriptPullRequests } from '@/lib/queries/pulls';
import { useRequestFailure } from '@/lib/requestFailure';
import {
  cookWholeTranscript,
  readTranscriptForDownload,
  saveTranscriptFile,
  transcriptFile,
  type TranscriptExportFormat,
} from '@/lib/transcriptExport';
import { buildProjectHref, buildTranscriptBreadcrumb, shownTranscriptTitle } from './transcriptChrome';
import { TranscriptReadMode } from '@/lib/queries/segmentedReadCapability';
import { positionedReadTarget, villagePositionedTransport } from '@/lib/queries/positionedTransport';
import { isOwnedBy, type PublicOwner } from '@/lib/publicOwner';

/** A transcript's stored visibility. `shared` is set server-side when the
 *  transcript is shared to a collective; it is not directly selectable. */
type TranscriptVisibility = 'public' | 'private' | 'shared';

interface SessionDetailV2Props {
  sessionId: string;
  /** Backend transcript record id — the village identity of this page's own
   *  `/transcripts/<id>` route. Required: the one production caller
   *  (`app/transcripts/[id]/page.tsx`) always has it by the time this
   *  component renders past its loading/error states, and the copied link
   *  must be the real village id, never Peasant's local `sessionId`. */
  transcriptId: string;
  /** The transcript's real, stored visibility. */
  transcriptVisibility?: TranscriptVisibility;
  /** The collectives that hold the transcript, for its owner. */
  heldBy?: HeldCollective[];
  /** Called when a positioned read answers 404, for a host that must notice a
   *  transcript its viewer may no longer read. It must keep one identity: the
   *  reader restarts when it changes. */
  onReadNotFound?: () => void;
  /** The transcript's stored title — drives the edit form's initial value. */
  transcriptTitle?: string | null;
  /** The transcript's stored description — drives the edit form's initial value. */
  transcriptDescription?: string | null;
  /** Owner user id — gates owner-only actions. */
  /** The transcript's owner as the server resolved them for this viewer. It
   *  decides whether the viewer owns the transcript and, with `projectHash`,
   *  builds the breadcrumb's project-page href. An anonymous owner yields
   *  neither. */
  owner?: PublicOwner | null;
  /** Where the transcript was opened from: the breadcrumb leads back there. */
  context?: TranscriptContext | null;
  /** The collective's name, for a collective context. */
  collectiveName?: string | null;
  /** The one server-resolved project display name (`Transcript.project_display_name`)
   *  — the single name every surface renders. */
  projectName: string | null;
  /** The transcript's `project_hash`, combined with `owner` to build
   *  the breadcrumb's project-page href. `null`/`undefined` degrades the
   *  crumb to a label with no link. */
  projectHash?: string | null;
  detail: SessionDetailPayload | undefined;
  /** The viewer's authorized current-target navigation from the metadata read
   *  (`GET /transcripts/{id}`). It is read metadata, never durable content:
   *  it is handed to Fairtrade's one adapter, which cooks the source/starter
   *  links and any exact branch anchor. Absent when the metadata response
   *  carried no relationship link. */
  relationshipNavigation?: SessionRelationshipNavigation[];
  /** This transcript's current public representation revision
   *  (`Transcript.content_hash`, the digest of the redacted public bytes).
   *  A carried exact branch anchor is applied only while it still matches this
   *  value, the same authority the server used to emit the anchor. */
  transcriptContentHash?: string | null;
  /** The detail response's `integrity`, present only when the server flagged
   *  this transcript for a reader allowed to see the flag. Handed to the
   *  viewer as served. */
  integrity?: VillageTranscriptIntegrity | null;
  /** The content route's `Village-Content-Hash` for the rendered `detail`.
   *  The viewer marks flagged turns only when it equals
   *  `transcriptContentHash`; village never compares them. */
  renderedContentHash?: string | null;
  error?: string | null;
  beforeHeader?: ReactNode;
  omittedImages?: number;
  publishedContent?: boolean;
  presentation?: 'ledger' | 'classic';
  /** `"full"` (default) is the standalone `/transcripts/{id}` route: every
   *  owner/viewer action, the trajectory graph, and the header action row.
   *  `"preview"` is the contribute page's read-only preview column: turns +
   *  tool calls only, a small header with a link to the full route, and
   *  every capability forced off (see the `variant === "preview"` branches
   *  below). Closed union; there is no third variant. */
  variant?: "full" | "preview";
  /** How the content is read, chosen by the page before this mounts.
   *  `content` (default) renders `detail`, the whole document. `positioned`
   *  mounts fairtrade's positioned reader over the transcript's segment
   *  routes and ignores `detail`; a failed positioned read shows the
   *  reader's own failure state and never falls back to the whole document. */
  readMode?: TranscriptReadMode;
  /** The harness the metadata read names; a download parses with it. */
  knownHarness?: string;
}

/** The two ways the view is mounted: the standalone route, or a preview column. */
const SessionDetailVariant = { Full: "full", Preview: "preview" } as const satisfies Record<string, NonNullable<SessionDetailV2Props["variant"]>>;

export { SessionDetailV2TestId };

/** Where a positioned read's target turn came from: the address's `?turn=N`, or the reading
 *  position a previous visit saved. It names the target in the snapped-turn line. Closed. */
export const PositionedOpening = Object.freeze({ Start: 'start', DeepLink: 'deep-link', SavedPosition: 'saved-position' } as const);
export type PositionedOpening = (typeof PositionedOpening)[keyof typeof PositionedOpening];

type ContentProps = SessionDetailV2Props & { positioned?: PositionedTranscript; opening?: PositionedOpening };

/**
 * Thin adapter around fairtrade's `<TranscriptViewer>` composite, the same
 * surface the design-system demo renders. Village owns the *app glue*: the
 * REST data layer (React Query `useTranscriptContent`), auth/ownership, the
 * header's copy-link and `more` actions with their dialogs, the pull request
 * list, and the downloads, and feeds the composite via props/callbacks; the
 * composite owns all rendering + view state. The
 * trajectory-graph engine is fairtrade's own `/graph` entry, mounted through
 * `graphSlot`.
 */
export function SessionDetailV2(props: SessionDetailV2Props) {
  return (
    <ToastProvider placement="top-right">
      {props.readMode === TranscriptReadMode.Positioned
        ? <PositionedSessionDetailV2 {...props} />
        : <SessionDetailV2Content {...props} />}
    </ToastProvider>
  );
}

/**
 * The positioned read: one reader per transcript and mount. The transport is
 * memoised on the transcript id, because the reader restarts whenever its
 * transport object changes. A `?turn=N` deep link asks for the window at that
 * recorded index and lands exactly on it when it is served; a carried branch
 * point goes through the locator. With neither, a reading position a previous
 * visit saved is the target the same way, by its recorded index: the reader
 * lands exactly on it, or on the window's anchor with the snapped-turn line
 * when the transcript no longer serves it.
 */
function PositionedSessionDetailV2(props: SessionDetailV2Props) {
  const { transcriptId, transcriptTitle, transcriptContentHash, relationshipNavigation, variant, onReadNotFound } = props;
  const transport = useMemo(
    () => villagePositionedTransport(transcriptId, Date.now, onReadNotFound),
    [transcriptId, onReadNotFound],
  );
  // A preview column sits on another page, whose query is not a deep link,
  // and it opens at the start rather than where the full page was read.
  const [{ target, opening }] = useState(() => {
    const preview = variant === SessionDetailVariant.Preview || typeof window === 'undefined';
    const deepLink = positionedReadTarget(transcriptId, preview ? '' : window.location.search, transcriptContentHash);
    const saved = preview ? null : readTranscriptReadState(transcriptId).activeTurn;
    if (deepLink.turn !== undefined || deepLink.entry !== undefined) return { target: deepLink, opening: PositionedOpening.DeepLink };
    return saved !== null
      ? { target: { ...deepLink, turn: saved }, opening: PositionedOpening.SavedPosition }
      : { target: deepLink, opening: PositionedOpening.Start };
  });
  const session = useMemo(() => ({ title: shownTranscriptTitle(transcriptTitle) }), [transcriptTitle]);
  const positioned = usePositionedTranscript({ transport, target, landing: PositionedLanding.Exact, session, relationshipNavigation });
  return <SessionDetailV2Content {...props} positioned={positioned} opening={opening} />;
}

/** The status line for a target turn the transcript does not serve. `requestedTurn` is the
 *  recorded index asked for: the value a `?turn=N` address carries, or the saved reading
 *  position. `openedLabel` is the label the opened row itself shows (the server's display
 *  number), or undefined when the row shows none; the reader then opened the window's anchor,
 *  the nearest turn it serves. */
export function snappedTurnLine(opening: PositionedOpening, requestedTurn: number, openedLabel: string | undefined): string {
  const opened = openedLabel ? `#${openedLabel}` : 'the nearest available turn';
  return opening === PositionedOpening.SavedPosition
    ? `the turn you were reading is no longer in this transcript's served view, so the viewer opened ${opened}.`
    : `?turn=${requestedTurn} is not in this transcript's served view, so the viewer opened ${opened}.`;
}

type LoadedSegments = NonNullable<PositionedTranscript['viewerProps']['segments']>;

/** Every main-partition turn the positioned reader has loaded. `usePositionedTranscript` supplies
 *  its loaded segments as an array in ordinal order; the viewer's prop type also admits a Map or
 *  a record, for hosts that pass segments to it directly, which this page never does. */
function loadedSegmentTurns(segments: LoadedSegments | undefined) {
  return Array.isArray(segments) ? segments.flatMap((segment) => segment.turns) : [];
}

/** Frames a restored offset waits for the landing and the reopened history to settle before it
 *  gives up and leaves the row where the landing put it: about ten seconds at 60 frames a second. */
export const RESTORE_OFFSET_MAX_FRAMES = 600;

/** Listen to scroll on the viewer's stream and persist at most once per animation frame. */
function observeStreamScroll(handle: TranscriptScrollHandle, persist: () => void, onScrollEvent?: () => void): () => void {
  let frame = 0;
  const unsubscribe = handle.subscribeScroll((event) => {
    if (event.cause !== TranscriptScrollCause.Other) return;
    onScrollEvent?.();
    if (frame) return;
    frame = requestAnimationFrame(() => {
      frame = 0;
      persist();
    });
  });
  const onPageHide = () => {
    if (!frame) return;
    cancelAnimationFrame(frame);
    frame = 0;
    persist();
  };
  window.addEventListener('pagehide', onPageHide);
  return () => {
    unsubscribe();
    window.removeEventListener('pagehide', onPageHide);
    if (frame) cancelAnimationFrame(frame);
  };
}

function SessionDetailV2Content({
  sessionId,
  transcriptId,
  transcriptVisibility,
  heldBy = [],
  transcriptTitle,
  transcriptDescription,
  owner,
  context,
  collectiveName,
  projectName,
  projectHash,
  detail,
  relationshipNavigation,
  transcriptContentHash,
  integrity,
  renderedContentHash,
  error,
  beforeHeader,
  omittedImages = 0,
  publishedContent = false,
  presentation,
  variant = "full",
  knownHarness,
  positioned,
  opening = PositionedOpening.DeepLink,
}: ContentProps) {
  const toast = useToast();
  void sessionId; // retained in the prop contract for callers / deep links
  const { user } = useAuth();
  const { theme } = useTheme();
  const isPreview = variant === "preview";
  // A split-pane preview starts with room for the transcript. Explicit rail
  // toggles stay available; the standalone reader keeps its own defaults.
  const [previewSidebarLayout, setPreviewSidebarLayout] = useState({ outline: false, filters: false, host: true });
  const isOwner = !isPreview && isOwnedBy(owner, user?.id);

  const router = useRouter();
  // Read the persisted per-transcript read state once; the state initializers
  // below seed from it, so Back after following a source link restores the
  // child's query, selection, disclosure, and scroll.
  const [restoredReadState] = useState(() => readTranscriptReadState(transcriptId));
  const isPositioned = positioned !== undefined;
  // Both reads save the active turn by its recorded index and the earlier-history
  // disclosure by section, so either read restores what the other saved. A
  // saved scroll offset belongs to the read that wrote it.
  const savedByPositioned = restoredReadState.readMode === TranscriptReadMode.Positioned;
  const [sourcePosition, setSourcePosition] = useState<(UnverifiedPullRequestSource & { requestKey: number }) | null>(null);

  // A source link may have carried the child's verified branch-point anchor
  // here (see `relationshipAnchor`). Capture the mount query once — it is a
  // one-time entry point, like `?turn=N` — and accept it only while this
  // target's current public revision still matches the carried revision.
  const [mountSearch] = useState(() =>
    typeof window === 'undefined' ? '' : window.location.search,
  );
  const carriedAnchor = useMemo(
    () => readCarriedRelationshipAnchor(mountSearch, transcriptContentHash),
    [mountSearch, transcriptContentHash],
  );

  // Manual per-turn labels: fetch existing (GET) + persist new ones (POST).
  // Reachable here means the transcript is viewable, so labelling is gated on
  // a signed-in viewer with a backing transcript record. The composite never
  // reads auth — village decides who can label and supplies its own popover.
  const canLabel = !isPreview && !!user && !!transcriptId;
  const annotationsQuery = useTranscriptAnnotations(transcriptId ?? '', !!transcriptId);
  const createAnnotation = useCreateTranscriptAnnotation();

  // Host-owned action dialogs, opened from the header's `more` menu.
  const [editOpen, setEditOpen] = useState(false);
  const [accessOpen, setAccessOpen] = useState(false);
  const [contributeOpen, setContributeOpen] = useState(false);

  // Who can read it, for the owner's `readable by` chips and popup. Nobody
  // else asks: the header shows the collectives to no one but the owner.
  const ownerCollectives = useTranscriptCollectives(isOwner ? transcriptId : '');

  // The pull requests this transcript is bound to that this viewer may read.
  // The preview column shows none.
  const pullRequestsQuery = useTranscriptPullRequests(transcriptId, !isPreview);
  const pullRequestsFailure = useRequestFailure(pullRequestsQuery, transcriptId);
  const hasPullRequests = pullRequestsFailure !== null || (pullRequestsQuery.data?.pull_requests?.length ?? 0) > 0;

  // The ONE wire→view projection (fairtrade's adapter). Village has no
  // personal-medians stream; the scorecard rides when the payload carries one.
  const vm = useMemo(
    () => (detail
      ? cookWholeTranscript(detail, { storedTitle: transcriptTitle, relationshipNavigation, published: publishedContent })
      : null),
    [detail, transcriptTitle, relationshipNavigation, publishedContent],
  );

  // Resolve the carried anchor against the COOKED target turns (the adapter's
  // rendered mapping, including folded call refs). Absent/unresolvable stays
  // null: the target opens at its ordinary position.
  // A positioned read resolves the carried anchor through its locator.
  const anchorTurn = useMemo(
    () => (!isPositioned && carriedAnchor && vm ? resolveRelationshipAnchorTurn(vm.turns, carriedAnchor) : null),
    [isPositioned, carriedAnchor, vm],
  );

  // ?turn=N permalinks land on that turn; otherwise the persisted read state
  // from a previous visit (Back after following a source link) is restored.
  // Afterwards the composite reports position changes back and the host
  // persists them, so browser Back returns to the same reading position.
  const [initialTurnParam] = useState<number | undefined>(() => {
    if (typeof window === 'undefined') return undefined;
    const raw = new URLSearchParams(window.location.search).get('turn');
    if (raw != null && raw !== '') {
      const n = Number(raw);
      if (Number.isInteger(n) && n >= 0) return n;
    }
    return undefined;
  });
  const [activeTurn, setActiveTurn] = useState<number | undefined>(
    // A positioned read lands where the reader's window says: a deep link,
    // or a saved position asked for by its recorded index as the target.
    () => (positioned ? undefined : initialTurnParam ?? restoredReadState.activeTurn ?? undefined),
  );
  // The positioned page's active row by its recorded index, which is what it
  // saves; `activeTurn` there is the row's served position.
  const [activeRecordedIndex, setActiveRecordedIndex] = useState<number | null>(
    () => (positioned ? restoredReadState.activeTurn : null),
  );
  const [search, setSearch] = useState<string>(restoredReadState.search);
  const [earlierHistoryOpen, setEarlierHistoryOpen] = useState<Record<string, boolean>>(
    () => (positioned ? {} : restoredReadState.earlierHistoryOpen),
  );

  // The positioned reader owns its earlier-history disclosure. A saved one is
  // handed to it once, when its directory names the sections, and only for the
  // sections it names; until then the saved disclosure is what the page keeps.
  const positionedSections = positioned?.viewerProps.viewModel?.earlierHistory;
  const sectionsKnown = (positionedSections?.length ?? 0) > 0;
  const historyHandedOver = useRef(false);
  useEffect(() => {
    if (!positioned || !sectionsKnown || historyHandedOver.current) return;
    historyHandedOver.current = true;
    const named = new Set(positionedSections?.map((section) => section.id));
    const open = Object.fromEntries(
      Object.entries(restoredReadState.earlierHistoryOpen).filter(([id, isOpen]) => isOpen && named.has(id)),
    );
    if (Object.keys(open).length > 0) positioned.viewerProps.onEarlierHistoryOpenChange?.(open);
  }, [positioned, positionedSections, sectionsKnown, restoredReadState]);

  // The verified branch point wins over `?turn=N` and any previously saved
  // position for this target: the reader asked to be shown where the child
  // branched. The viewer's `initialPosition` below performs the one-time
  // scroll; this keeps the turn selected (and persisted) afterwards. Adjusting
  // state during render (not in an effect) is the derived-state pattern: it
  // applies once per resolved anchor and re-renders immediately.
  const [appliedAnchorTurn, setAppliedAnchorTurn] = useState<number | null>(null);
  if (anchorTurn != null && anchorTurn !== appliedAnchorTurn) {
    setAppliedAnchorTurn(anchorTurn);
    setActiveTurn(anchorTurn);
  }

  // The positioned reader's landing (a deep link, a saved position, a carried
  // branch point, or the default open) selects the row it opened, as a
  // `?turn=N` does on the whole-document page.
  const landing = positioned?.controls.landing;
  const [selectedLanding, setSelectedLanding] = useState<typeof landing>(null);
  if (landing && landing !== selectedLanding && landing.position !== undefined) {
    setSelectedLanding(landing);
    setActiveTurn(landing.position);
    if (landing.anchorTurn !== undefined) setActiveRecordedIndex(landing.anchorTurn);
  }

  // What the page saves, in the index space both reads share. The positioned
  // page saves the active row's recorded index when that row carries one, and
  // keeps the last one it knew otherwise.
  const activeRow = positioned && activeTurn !== undefined
    ? loadedSegmentTurns(positioned.viewerProps.segments).find((turn) => turn.index === activeTurn)
    : undefined;
  const savedActiveTurn = positioned ? (activeRow?.recordedIndex ?? activeRecordedIndex) : activeTurn ?? null;
  const positionedHistoryOpen = positioned?.viewerProps.earlierHistoryOpen;
  const savedEarlierHistoryOpen = useMemo(
    () => (isPositioned
      ? sectionsKnown ? positionedHistoryOpen ?? {} : restoredReadState.earlierHistoryOpen
      : earlierHistoryOpen),
    [isPositioned, sectionsKnown, positionedHistoryOpen, restoredReadState, earlierHistoryOpen],
  );

  // The scroller the host restores after Back. Fairtrade owns the stream's own
  // scroll behavior; village owns where the reader was.
  const scrollHandleRef = useRef<TranscriptScrollHandle | null>(null);
  const scrollTopRef = useRef<number>(savedByPositioned ? 0 : restoredReadState.scrollTop);
  const turnOffsetRef = useRef<number>(savedByPositioned ? restoredReadState.turnOffset : 0);
  // A reopened history section above the landed row moves it as it loads, so
  // the saved offset waits until every section the page reopens has settled.
  const reopening = Object.keys(restoredReadState.earlierHistoryOpen).filter((id) => restoredReadState.earlierHistoryOpen[id]);
  const historySettling = isPositioned && reopening.length > 0 && (
    !sectionsKnown || (positionedSections ?? []).some(
      (section) => reopening.includes(section.id) && section.status !== PositionedReadStatus.Ready && section.status !== PositionedReadStatus.Failed,
    )
  );
  const readStateRef = useRef({ search, activeTurn: savedActiveTurn, earlierHistoryOpen: savedEarlierHistoryOpen, activePosition: activeTurn, historySettling });
  useEffect(() => {
    readStateRef.current = { search, activeTurn: savedActiveTurn, earlierHistoryOpen: savedEarlierHistoryOpen, activePosition: activeTurn, historySettling };
  }, [search, savedActiveTurn, savedEarlierHistoryOpen, activeTurn, historySettling]);

  const lastSavedStateRef = useRef<string | null>(null);
  const persistReadState = useCallback(() => {
    // A positioned preview opens at the start and never restores, so it saves
    // nothing over the full page's reading position either.
    if (isPositioned && isPreview) return;
    if (isPositioned) {
      // Where the active row sits in the stream, while the stream is still
      // on the page; an unmount keeps the offset the last scroll measured.
      const handle = scrollHandleRef.current;
      const position = readStateRef.current.activePosition;
      const offset = handle && position !== undefined ? handle.getRowOffset(position) : undefined;
      if (offset !== undefined) turnOffsetRef.current = offset;
    }
    const nextState = {
      search: readStateRef.current.search,
      activeTurn: readStateRef.current.activeTurn,
      earlierHistoryOpen: readStateRef.current.earlierHistoryOpen,
      scrollTop: isPositioned ? 0 : scrollTopRef.current,
      turnOffset: isPositioned ? turnOffsetRef.current : 0,
      readMode: isPositioned ? TranscriptReadMode.Positioned : TranscriptReadMode.Content,
    };
    const key = `${transcriptId}:${JSON.stringify(nextState)}`;
    if (lastSavedStateRef.current === key) return;
    lastSavedStateRef.current = key;
    writeTranscriptReadState(transcriptId, nextState);
  }, [transcriptId, isPositioned, isPreview]);

  // Persist the latest reading position when the child route unmounts (e.g.
  // navigating to the current parent) so Back lands where it left.
  // useLayoutEffect runs before React detaches the stream from the DOM and
  // before observeStreamScroll cancels any pending animation frame, so the
  // active row's exact offset is measured on unmount too.
  useLayoutEffect(() => () => persistReadState(), [persistReadState]);

  // A positioned page also saves as its position changes: a full page load
  // away from it runs no unmount.
  useEffect(() => {
    if (isPositioned) persistReadState();
  }, [isPositioned, persistReadState, search, savedActiveTurn, savedEarlierHistoryOpen]);

  useEffect(() => {
    if (!detail) return;
    const handle = scrollHandleRef.current;
    if (!handle) return;
    // A one-time position — the `?turn=N` permalink or the carried branch
    // anchor — owns the initial scroll. Only when neither is present does the
    // saved read position apply; otherwise this restore would immediately undo
    // the composite's own `initialPosition` scroll. A position the positioned
    // page saved has no offset in this stream: the viewer opens at the saved
    // active turn instead.
    const hasInitialPosition = initialTurnParam != null || anchorTurn != null || savedByPositioned;
    if (!hasInitialPosition) handle.setScrollTop(scrollTopRef.current);
    return observeStreamScroll(handle, persistReadState, () => {
      const top = handle.getScrollTop();
      if (top !== undefined) scrollTopRef.current = top;
    });
  }, [detail, persistReadState, initialTurnParam, anchorTurn, savedByPositioned]);

  // The positioned stream exists once the reader shows rows; it saves on
  // scroll, gated to at most once per animation frame.
  const positionedStatus = positioned?.viewerProps.positionedRead?.status;
  const loadedSegmentCount = Array.isArray(positioned?.viewerProps.segments) ? positioned.viewerProps.segments.length : 0;
  useEffect(() => {
    if (!isPositioned) return;
    const handle = scrollHandleRef.current;
    if (!handle) return;
    return observeStreamScroll(handle, persistReadState);
  }, [isPositioned, positionedStatus, loadedSegmentCount, persistReadState]);

  // A saved position the reader landed on exactly is put back where it sat in
  // the stream: once the landed row is active and the stream has stopped
  // moving, the stream scrolls by the row's distance from its saved offset.
  // Fairtrade's landing has put the row in view; this only restores the
  // offset within it, once, and gives up if the landing never settles.
  const offsetRestored = useRef(!(isPositioned && opening === PositionedOpening.SavedPosition && savedByPositioned));
  useEffect(() => {
    const position = landing?.position;
    if (offsetRestored.current || !landing || landing.snapped || position === undefined) return;
    let frames = 0;
    let previous: number | undefined;
    let settled = false;
    let rafHandle = 0;
    let canceled = false;
    let subscribedHandle: TranscriptScrollHandle | null = null;
    let unsubscribeScroll: (() => void) | null = null;

    const detach = () => {
      unsubscribeScroll?.();
      unsubscribeScroll = null;
      subscribedHandle = null;
    };
    const cancel = () => {
      if (canceled) return;
      canceled = true;
      offsetRestored.current = true;
      cancelAnimationFrame(rafHandle);
      detach();
    };
    // Fairtrade's landing and history-reopen adjustments scroll the stream
    // before it settles; once settled, any scroll the restore did not cause
    // cancels it, while wheel/touch/key input cancels at any time.
    const attach = (scrollHandle: TranscriptScrollHandle) => {
      if (subscribedHandle === scrollHandle) return;
      detach();
      subscribedHandle = scrollHandle;
      unsubscribeScroll = scrollHandle.subscribeScroll((event) => {
        if (event.cause === TranscriptScrollCause.ReaderInput) {
          cancel();
        } else if (event.cause === TranscriptScrollCause.Other && settled) {
          cancel();
        }
      });
    };

    const step = () => {
      if (canceled) return;
      const scrollHandle = scrollHandleRef.current;
      if (scrollHandle) attach(scrollHandle);
      const scrollTop = scrollHandle?.getScrollTop();
      if (
        scrollHandle &&
        scrollTop !== undefined &&
        readStateRef.current.activePosition === position &&
        readStateRef.current.activeTurn === restoredReadState.activeTurn &&
        !readStateRef.current.historySettling &&
        scrollHandle.isRowInView(position)
      ) {
        if (settled && previous === scrollTop) {
          offsetRestored.current = true;
          detach();
          scrollHandle.restoreRowOffset(position, restoredReadState.turnOffset);
          return;
        }
        settled = previous === scrollTop;
        previous = scrollTop;
      } else {
        settled = false;
      }
      frames += 1;
      if (frames < RESTORE_OFFSET_MAX_FRAMES) rafHandle = requestAnimationFrame(step);
      else {
        offsetRestored.current = true;
        detach();
      }
    };
    const initialHandle = scrollHandleRef.current;
    if (initialHandle) attach(initialHandle);
    rafHandle = requestAnimationFrame(step);
    return () => {
      canceled = true;
      cancelAnimationFrame(rafHandle);
      detach();
    };
  }, [landing, restoredReadState]);

  // A source/starter link opens the CURRENT target, never a historical replay.
  // The adapter only reports a usable navigation target when the viewer is
  // authorized; village owns the route and the Back restoration above. When
  // the navigation carries a verified exact branch point, the route carries it
  // too, so the target opens there instead of at its default position.
  function handleNavigateRelationship(navigation: SessionRelationshipNavigation) {
    persistReadState();
    const href = relationshipHref(navigation);
    if (href) router.push(href);
  }

  // The transcript's own village link: the copy button copies it and the
  // markdown download names it. The header renders only
  // once the content has loaded in the browser, so the origin is known there.
  const transcriptUrl =
    typeof window === 'undefined'
      ? `/transcripts/${transcriptId}`
      : `${window.location.origin}/transcripts/${transcriptId}`;

  // Every download, from the header's `download markdown` row and from the
  // raw json/jsonl rows, is one file written from what the page shows.
  // A positioned page holds only part of the transcript, so its downloads
  // read the whole stored copy, once per download, and save it only while the
  // page still shows the same revision of the same transcript.
  const positionedRevision = positioned?.controls.header?.revision;
  const downloadEpoch = useRef<WholeDocumentReadEpoch>({ id: 0, abort: new AbortController() });
  useEffect(() => {
    const epoch = downloadEpoch.current;
    return () => {
      epoch.abort.abort();
      downloadEpoch.current = { id: epoch.id + 1, abort: new AbortController() };
    };
  }, [transcriptId, positionedRevision]);
  const { wholeDocument, renderFlow } = useWholeTranscript({
    revision: positionedRevision,
    transcriptId,
    storedTitle: transcriptTitle,
    knownHarness,
    relationshipNavigation,
    epoch: downloadEpoch,
  });

  // A download the page's revision change stopped saves nothing, so the page
  // says so until the next download starts. Leaving the page stops one too,
  // and then there is nobody to tell.
  const [downloadStopped, setDownloadStopped] = useState(false);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  function handleExport(format: TranscriptExportFormat) {
    if (positioned) {
      const { id, abort } = downloadEpoch.current;
      setDownloadStopped(false);
      readTranscriptForDownload(
        { transcriptId, format, url: transcriptUrl, storedTitle: transcriptTitle, knownHarness, relationshipNavigation },
        { signal: abort.signal, isCurrent: () => downloadEpoch.current.id === id },
      ).then((saved) => {
        if (!saved && mounted.current) setDownloadStopped(true);
      }, (reason: unknown) => {
        toast.err(reason instanceof Error ? reason.message : 'the transcript download could not be read. try the download again.', { title: 'download failed' });
      });
      return;
    }
    if (!vm || !detail) return;
    saveTranscriptFile(
      transcriptFile(format, { viewModel: vm, detail, url: transcriptUrl, transcriptId }),
    );
  }

  // Existing saved labels → chips rendered in the host's per-turn actions.
  const savedLabelsByEntry = useMemo(
    () => buildSavedLabelsByEntry(annotationsQuery.data?.annotations ?? []),
    [annotationsQuery.data],
  );

  // Notes are read here, not written: this server has no way to take one back.
  // Everyone who can read the transcript is served them.
  const notes = useMemo<TranscriptNotes | undefined>(() => {
    const items = isPreview ? [] : notesFromAnnotations(annotationsQuery.data?.annotations, { reader: NoteReader.Readers, mine: () => false });
    return items.length > 0 ? { items, turnHref: (turn) => `/transcripts/${transcriptId}?turn=${turn}` } : undefined;
  }, [annotationsQuery.data, isPreview, transcriptId]);

  // POST a manual label; the chips refresh through the annotations query.
  async function handleLabelSave(label: TurnLabel): Promise<TurnLabel> {
    if (!transcriptId) return label;
    const created = await createAnnotation.mutateAsync({
      transcriptId,
      typeId: label.typeId,
      value: label.value,
      entryIndex: label.entryIndex,
    });
    return { ...label, id: created.id };
  }

  if (!detail && !positioned) {
    // A REST failure with nothing loaded must be VISIBLE — an endless
    // shimmer with the error swallowed is how a dead backend hides.
    if (error) {
      return (
        <div className="max-w-[1600px] mx-auto px-6 pt-6">
          <div className="border border-danger/40 bg-danger-soft px-4 py-3 text-sm text-danger">
            <p className="font-medium">transcript unavailable</p>
            <p className="mt-1 text-[length:var(--fs-body)]">{error}</p>
          </div>
        </div>
      );
    }
    return (
      // The page lays its children out in a column, where auto margins shrink a
      // block with no words to nothing: the width has to be asked for.
      <div className="w-full max-w-[1600px] mx-auto px-6 pt-6 pb-12">
        <div className="flex flex-col gap-3">
          <div className="h-4 w-1/3 animate-shimmer" />
          <div className="h-9 w-2/3 animate-shimmer" />
          <div className="h-6 w-1/2 animate-shimmer" />
        </div>
        <div className="mt-6 h-[60vh] w-full animate-shimmer" />
      </div>
    );
  }

  // The one server-resolved project name every surface renders.
  // `detail.project` is the content endpoint's own raw wire field and is NOT
  // the resolved identity — reading it here would reintroduce the "two
  // algorithms disagree" bug this slice removes, so `projectName` always
  // wins.
  // What the viewer reads: the positioned reader's own props, or the whole
  // document cooked here. The host keeps its own active-turn state either way.
  const positionedProps = positioned?.viewerProps;
  const readProps = positionedProps
    ? {
        ...positionedProps,
        // `usePositionedTranscript` always supplies the view model; its
        // published type is a partial of the viewer's props.
        viewModel: positionedProps.viewModel!,
        initialPosition: sourcePosition != null
          ? { kind: 'tool-call' as const, ...sourcePosition, requestKey: String(sourcePosition.requestKey) }
          // Nobody asked for a turn, so the page opens at its top: the first turn can have rows
          // above it that say where the session came from.
          : opening === PositionedOpening.Start
          ? { kind: 'top' as const }
          : positionedProps.initialPosition,
        onActiveTurnChange: (turn: number) => {
          setActiveTurn(turn);
          // `turn` is the row's served position; the page saves its recorded index. A row with
          // none keeps the last saved position.
          const row = loadedSegmentTurns(positionedProps.segments).find((loaded) => loaded.index === turn);
          if (row?.recordedIndex != null) setActiveRecordedIndex(row.recordedIndex);
          positionedProps.onActiveTurnChange?.(turn);
        },
      }
    : {
        viewModel: vm!,
        integrity,
        transcriptContentHash,
        contentHash: renderedContentHash,
        initialPosition:
          sourcePosition != null
            ? { kind: 'tool-call' as const, ...sourcePosition, requestKey: String(sourcePosition.requestKey) }
            : anchorTurn != null
            ? { kind: 'turn' as const, turnIndex: anchorTurn, requestKey: carriedAnchor?.sourceEntryRef }
            : undefined,
        onActiveTurnChange: setActiveTurn,
        earlierHistoryOpen,
        onEarlierHistoryOpenChange: setEarlierHistoryOpen,
      };
  // The opened row names itself by the label the server gave it; the host never derives a
  // number from the recorded index. The line waits until that row is loaded, and it goes when
  // the reader evicts the opened row's segment after the reader has moved far from it: the line
  // describes the opening, and a reader who has read on has moved past it.
  const openedRow =
    landing?.snapped && landing.anchorTurn !== undefined
      ? loadedSegmentTurns(positionedProps?.segments).find((turn) => turn.recordedIndex === landing.anchorTurn)
      : undefined;
  const snappedLine =
    openedRow && landing?.requestedAnchor !== undefined
      ? snappedTurnLine(opening, landing.requestedAnchor, openedRow.numberAbsent ? undefined : openedRow.label)
      : null;
  const shownOmittedImages = positioned ? positioned.controls.header?.omittedImages ?? 0 : omittedImages;
  const readMode = positioned ? TranscriptReadMode.Positioned : TranscriptReadMode.Content;

  const project = projectName;
  const projectHref = buildProjectHref(owner, projectHash);
  const visibility = transcriptVisibility ?? 'private';
  // An unknown visibility is not a private one: the page then says nothing.
  const saysPrivate = isOwner && transcriptVisibility === VillageTranscriptVisibility.Private;
  const hasReaders = saysPrivate || (isOwner && (visibility === VillageTranscriptVisibility.Public || (ownerCollectives.data?.length ?? 0) > 0));

  return (
    // Bounded host: the composite's .txn-app is height:100%, so a bounded
    // column is what lets its stream scroll internally — which is what
    // reveals the sticky scrubber timeline and anchors the keybind hint.
    <div
      className={isPreview ? 'on-transcript-preview' : 'flex flex-col h-full min-h-0 min-w-0'}
      data-transcript-mode={readMode}
      data-testid={(positioned ? SessionDetailV2TestId.ModePositioned : SessionDetailV2TestId.ModeContent).wire}
    >
      <div className="flex-1 min-h-0 min-w-0">
        <TranscriptViewer
          ref={scrollHandleRef}
          {...readProps}
          beforeHeader={<>
      {beforeHeader}
      {/* Above the header, not in the stream: landing scrolls the stream to
          the opened row, which would carry a line at its top out of view. */}
      {snappedLine && (
        <p
          role="status"
          className="max-w-[1600px] w-full mx-auto px-6 pt-2 text-[length:var(--fs-body)] text-ink-3"
          data-testid={SessionDetailV2TestId.SnappedTurn.wire}
        >
          {snappedLine}
        </p>
      )}
      {downloadStopped && (
        <p
          role="status"
          className="max-w-[1600px] w-full mx-auto px-6 pt-2 text-[length:var(--fs-body)] text-ink-3"
          data-testid={SessionDetailV2TestId.DownloadStopped.wire}
        >
          the transcript changed while it was downloading, so no file was saved. download it again to save the current version.
        </p>
      )}
      {shownOmittedImages > 0 && (
        <p className="max-w-[1600px] w-full mx-auto px-6 pt-2 text-[length:var(--fs-body)] text-ink-3">
          {shownOmittedImages} {shownOmittedImages === 1 ? 'image' : 'images'} omitted
        </p>
      )}
      {error != null && (
        <p className="max-w-[1600px] w-full mx-auto px-6 pt-2 text-[length:var(--fs-body)] text-danger shrink-0">
          connection error; showing the last loaded transcript.
        </p>
      )}
      {isPreview && (
        // The preview column's own small header: title + a link to the full
        // route. Everything else the full route's header row carries
        // (collectives, attest, breadcrumb project link) is owner/viewer
        // chrome that does not belong in a read-only preview.
        <div
          className="flex items-center justify-between gap-3 px-4 py-2 border-b border-rule shrink-0"
          data-testid="preview-header"
        >
          <span className="text-sm text-ink truncate">
            {transcriptTitle || 'untitled transcript'}
          </span>
          {transcriptId && (
            <Link
              href={`/transcripts/${transcriptId}`}
              className="text-[length:var(--fs-body)] text-ink-3 hover:text-ink transition-colors focus-mono shrink-0"
              data-testid="preview-open-full-link"
            >
              open full transcript
            </Link>
          )}
        </div>
      )}
          </>}
          // The standalone route is the whole page, so its title is the page's
          // h1; the contribute page's preview column sits under that page's own.
          headingLevel={isPreview ? 2 : 1}
          presentation={presentation}
          sidebarLayout={isPreview ? previewSidebarLayout : undefined}
          onSidebarLayoutChange={isPreview ? setPreviewSidebarLayout : undefined}
          theme={theme}
          // The header row's one control is the host's own `more` menu: copy
          // the link, the owner's `manage access` and `edit title`, and the
          // downloads. The composite's share/more tail is off, and so is the
          // outcome chip. The preview column shows none of it.
          utilityActions={
            isPreview ? undefined : (
              <span className="inline-flex items-center gap-2">
                {transcriptId && (
                  <TranscriptHeaderActions
                    url={transcriptUrl}
                    onCopied={() => toast.ok('transcript link copied.', { title: 'copied' })}
                    onCopyFailed={() => toast.err('copy it from the address bar.', { title: 'could not copy the link' })}
                    owner={
                      isOwner
                        ? {
                            onManageAccess: () => setAccessOpen(true),
                            onEditTitle: () => setEditOpen(true),
                          }
                        : undefined
                    }
                    onDownloadMarkdown={() => handleExport('markdown')}
                    onDownloadJSON={() => handleExport('json')}
                    onDownloadJSONL={() => handleExport('jsonl')}
                  />
                )}
              </span>
            )
          }
          showTail={false}
          showOutcome={false}
          // The footer's shortcut hint and position counter stay available.
          footer={{ hints: true, progress: true }}
          pullRequests={
            !isPreview && (hasPullRequests || (pullRequestsQuery.data?.unverified_pull_requests?.length ?? 0) > 0 || hasReaders) ? (
              <>
                <UnverifiedPullRequests pullRequests={pullRequestsQuery.data?.unverified_pull_requests ?? []} onSourceSelect={(source) => setSourcePosition((previous) => ({ ...source, requestKey: (previous?.requestKey ?? 0) + 1 }))} />
                {(hasPullRequests || hasReaders) && (
                  <div className="on-chiprows">
                    {hasPullRequests && (
                      <TranscriptPullRequests
                        pullRequests={pullRequestsQuery.data?.pull_requests ?? []}
                        failure={pullRequestsFailure}
                        // A pull request's page needs a session.
                        linked={!!user}
                      />
                    )}
                    {saysPrivate && (
                      <PrivateAudience
                        transcriptId={transcriptId}
                        transcriptTitle={transcriptTitle ?? null}
                        held={heldBy}
                        onManageAccess={() => setAccessOpen(true)}
                      />
                    )}
                    {hasReaders && visibility !== VillageTranscriptVisibility.Private && (
                      <TranscriptReaders
                        collectives={ownerCollectives.data}
                        visibility={visibility}
                        onManageAccess={() => setAccessOpen(true)}
                      />
                    )}
                  </div>
                )}
              </>
            ) : undefined
          }
          // The composite tail is hidden. Header menus own downloads and
          // editing; the viewer retains only its mounted per-turn labels.
          capabilities={{
            canLabel,
            canEdit: false,
            canChangeVisibility: false,
            canContribute: !isPreview && !!user && !!transcriptId,
            canExport: false,
          }}
          callbacks={{
            // The contribute picker stays: it is the transcript page's way to
            // share this session to a collective, and nothing in the new header
            // replaces it.
            onContribute: isPreview ? undefined : () => setContributeOpen(true),
            // Village owns the route to the current source/starter target and
            // the read-state restoration on Back. The adapter only reports a
            // target the viewer is authorized to open.
            onNavigateRelationship: isPreview ? undefined : handleNavigateRelationship,
          }}
          // Village's host trail through the app router (lowercase chrome).
          // The project crumb links to `/users/{username}/projects/{hash}`
          // when both the owner's username and the project hash are
          // known; otherwise it degrades to a label-only crumb rather than
          // emitting a broken link. The last crumb reads the RAW stored
          // title (trimmed, truncated) — not the overlaid hero fallback
          // above — so an untitled transcript shows the short VILLAGE
          // transcript id instead of repeating "Untitled transcript" three
          // words wide in a breadcrumb.
          breadcrumbContext={buildTranscriptBreadcrumb({
            project,
            projectHref,
            isLoggedIn: !!user,
            context,
            collectiveName,
          })}
          LinkComponent={Link}
          // The one-time position (a verified branch point, a deep link's
          // landing) and the earlier-history disclosures come in `readProps`.
          activeTurn={activeTurn}
          // Controlled read state the host persists, so Back after following a
          // source link restores the child's query and earlier disclosures.
          search={search}
          onSearchChange={setSearch}
          // Per-turn copied anchors are full permalinks into the transcript
          // record — the pre-composite link shape.
          anchorHref={(turnIndex) =>
            transcriptId
              ? `/transcripts/${transcriptId}?turn=${turnIndex}`
              : `#turn-${turnIndex}`
          }
          // The "flow" tab of the graphs mounts fairtrade's @xyflow engine
          // (graph topology/pan/zoom; node visuals are the design-system's own).
          // The preview variant omits this render-prop entirely so the
          // trajectory graph is never mounted there. The composite's own
          // list/graph toggle is not conditioned on graphSlot, so it still
          // renders in preview and shows the composite's built-in "no graph
          // engine" empty state; hiding the toggle itself is a fairtrade
          // follow-up.
          // A positioned page holds only some segments, so its graphs draw
          // the whole stored copy, which the viewer asks for when they open.
          graphSlot={
            isPreview
              ? undefined
              : positioned
              ? renderFlow
              : detail && vm
              ? () => <WholeDocumentGraph detail={detail} viewModel={vm} />
              : undefined
          }
          wholeDocument={positioned ? wholeDocument : undefined}
          showSearchTrigger={!isPreview}
          showOverview={!isPreview}
          showGraphs={!isPreview}
          notes={notes}
          // Village's typed label model — saved chips + the single-panel
          // popover both host-owned (the composite's good/neutral/bad model
          // stays the demo's).
          // Saved labels are keyed by the recorded index; a positioned row
          // carries its own, and a row with none has no labels.
          renderTurnActions={(turn) => {
            const entryIndex = positioned ? turn.recordedIndex : turn.index;
            return (
            <span className="inline-flex items-center gap-1.5">
              {(entryIndex === undefined ? [] : savedLabelsByEntry.get(entryIndex) ?? []).map((label) => (
                <span key={label.id || `${label.typeId}:${label.value}`} className="chip">
                  {label.value}
                </span>
              ))}
              {presentation === 'classic' && canLabel && transcriptId && entryIndex !== undefined && (
                <TurnLabelPopover
                  entryIndex={entryIndex}
                  onSave={(label) => handleLabelSave(label)}
                />
              )}
            </span>
            );
          }}
        />
      </div>

      {!isPreview && transcriptId && isOwner && (
        <TranscriptEditDialog
          open={editOpen}
          onClose={() => setEditOpen(false)}
          transcriptId={transcriptId}
          initialTitle={transcriptTitle ?? null}
          initialDescription={transcriptDescription ?? null}
          initialVisibility={visibility}
        />
      )}

      {!isPreview && transcriptId && isOwner && accessOpen && (
        <ManageAccessDialog
          open={accessOpen}
          onClose={() => setAccessOpen(false)}
          transcriptId={transcriptId}
        />
      )}

      {!isPreview && transcriptId && (
        <ContributePicker
          open={contributeOpen}
          onClose={() => setContributeOpen(false)}
          transcriptId={transcriptId}
          transcriptTitle={transcriptTitle ?? null}
          transcriptVisibility={visibility}
          held={heldBy}
        />
      )}
    </div>
  );
}

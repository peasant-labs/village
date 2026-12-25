import { readFileSync } from "node:fs";
import { Suspense } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { parse } from "yaml";
import { testdataPath } from "@/test/testdataPath";
import { buildPositionedBodies, PositionedRoute } from "../scripts/journey/lib/positioned-bodies.mjs";
import {
  installMountedRouteTeardown,
  installRESTFixture,
  renderProductionRoute,
  type MountedRouteHandler,
} from "@/test/mountedProductionRoute";
import { readTranscriptForDownload } from "@/lib/transcriptExport";
import TranscriptPreview from "@/components/contribute/TranscriptPreview";
import { TranscriptPreviewTestId } from "@/components/contribute/contributeTestId";
import { TranscriptHeaderActionsLabel, TranscriptHeaderActionsTestId } from "@/components/transcript/TranscriptHeaderActions";
import { RESTORE_OFFSET_MAX_FRAMES, SessionDetailV2TestId } from "@/components/session-detail/v2/SessionDetailV2";
import { openFlowGraph, pickTranscriptView, TranscriptView } from "@/test/transcriptViews";
import { TranscriptReadMode } from "@/lib/queries/segmentedReadCapability";
import { emptyTranscriptReadState, readTranscriptReadState, writeTranscriptReadState } from "@/lib/transcriptReadState";
import { NOTE_TYPE_ID } from "@peasant-labs/fairtrade/ui";
import { EvidenceKind, RelationshipTargetState, TranscriptSegmentPartitionKind, type SessionRelationshipNavigation } from "@peasant-labs/schema";
import { pushedRoutes, resetNextNavigation } from "@/test/nextNavigationMock";

// The transcript page over the positioned reader. The real route mounts
// (TranscriptDetailPage -> SessionDetailV2 -> fairtrade's reader and viewer);
// only the REST API is mocked, and every positioned body comes from the one
// shared builder, so it is a body Schema's parsers accept.

type Spec = Parameters<typeof buildPositionedBodies>[0] & { title: string };
type NoFallbackCase = {
  name: string; status?: number; retryAfter?: string; network?: boolean; malformed?: boolean;
  kind: string; retry?: string;
};
type LandingCase = {
  name: string; why: string; search: string; expectWindowAnchor: string; expectSegments: string[];
  expectText?: string; expectSnapped?: string;
  /** main-partition positions this case's server sends no display number for */
  numberAbsent?: number[];
  /** the number label the opened (active) row itself shows */
  expectOpenedLabel?: string;
};
type DownloadRow = { name: string; label: string; file: string; type: string };
/** What a graph case ends on: the drawn graph, the list alone, or the graph's failure state. */
const GraphOutcome = Object.freeze({ Graph: "graph", List: "list", Failure: "failure" } as const);
type GraphCase = {
  name: string; views: TranscriptView[]; contentStatus: number; retry?: boolean; everyPart?: boolean; searches?: boolean; graphTab?: string; expectContentReads: number;
  expect: (typeof GraphOutcome)[keyof typeof GraphOutcome];
};
type SearchCase = { name: string; loadRest: boolean; expectContentReads: number; expectStatus?: string };
type SourceCase = {
  name: string; navigation?: SessionRelationshipNavigation[]; rows: { label: string; link?: string; status?: string }[]; opens?: string;
};
type NoteCase = { name: string; text: string; entryIndex: number; button: string };
/** One body the shared builder must refuse: which, the edit that breaks it, and the read that builds it on demand. */
type BuilderRefusal = {
  name: string; body: string; field: string; value: unknown; call?: { window?: number; locate?: string };
};
/** One request the mocks must refuse with `status`, or answer when `status` is absent. */
type RequestRefusal = {
  name: string; route: (typeof PositionedRoute)[keyof typeof PositionedRoute];
  query: Record<string, string>; body?: unknown; status?: number;
};
type RestoreVisit = { mode: TranscriptReadMode; search: string; activeText?: string; clickText?: string; openHistory?: boolean; servedTurns?: number };
type RestoreCase = {
  name: string; visits: RestoreVisit[]; history?: Spec["turns"];
  recordedIndexAbsent?: number[];
  seed?: { activeTurn: number | null; turnOffset: number; readMode: TranscriptReadMode };
  rowTopBase?: number; expectScrollTop?: number;
  expectWindowAnchor?: string; expectNoWindowAnchor?: string; expectActiveText?: string;
  expectSnapped?: string; expectHistoryText?: string;
};
type ScrollSaveCase = {
  name: string; search: string; rowTopBase: number; burstEvents: number; movedScrollTop: number;
};
type RestoreGuardCase = {
  name: string; event?: "wheel" | "touchstart" | "keydown" | "scroll"; rowTopBase: number; settleFirst: boolean;
};
type RestoreBudgetCase = {
  name: string; activeTurn: number; turnOffset: number; outOfViewTop: number; inViewTop: number; expectActiveText: string;
};
type Fixture = {
  transcript: Spec;
  retryActions: string[];
  noFallback: NoFallbackCase[];
  landing: LandingCase[];
  sources: { localId: string; cases: SourceCase[] };
  downloads: { search: string; loadedSegments: string[]; staleReloadAction: string; stoppedLine: string; rows: DownloadRow[] };
  graphFailureTitle: string;
  graphRetry: string;
  graph: GraphCase[];
  graphRevisionChange: { name: string; revision: string; lastTurn: string };
  search: { box: string; loadRest: string; query: string; cases: SearchCase[] };
  notes: { readers: string; writeControls: string[]; cases: NoteCase[] };
  builderRefusals: BuilderRefusal[];
  requestRefusals: RequestRefusal[];
  restore: RestoreCase[];
  scrollSave: ScrollSaveCase;
  restoreGuards: RestoreGuardCase[];
  restoreBudget: RestoreBudgetCase;
};

const fixture = parse(readFileSync(testdataPath("transcript-positioned-host.yaml"), "utf8")) as Fixture;
const spec = fixture.transcript;
const [opening, , , middle, last] = spec.turns.map((turn) => turn.content);
const id = spec.transcriptId;

const requiredFixtureNames = [
  "v2-failure-409-stale", "v2-failure-503-busy", "v2-failure-410-unavailable", "v2-failure-404-denied",
  "v2-failure-network", "v2-failure-malformed",
  "turn-param-lands-requested-position", "turn-param-snapped-status-copy", "turn-param-snapped-unnumbered-row",
  "source-linked", "source-not-stored", "source-not-readable-is-never-named-or-linked", "source-none-shows-no-row",
  "download-json-bytes-partial-load", "download-jsonl-bytes-partial-load", "download-markdown-bytes-partial-load",
  "graph-open-reads-content-once", "list-mode-never-reads-content", "graph-content-failure-keeps-list", "graph-retry-reads-content-again",
  "graph-with-every-part-held-reads-content-once", "graph-with-every-part-held-retries", "graph-with-every-part-held-failure-is-not-retried-alone",
  "other-graph-with-every-part-held-never-reads-content", "search-with-every-part-held-never-reads-content",
  "graph-reads-again-for-a-new-revision", "list-with-every-part-held-never-reads-content",
  "search-states-the-loaded-part", "search-reads-the-rest-once", "note-shown-beside-its-recorded-turn",
  "mock-refuses-header-body", "mock-refuses-directory-body", "mock-refuses-default-window-body",
  "mock-refuses-anchored-window-body", "mock-refuses-segment-body", "mock-refuses-locate-body", "mock-refuses-content-body",
  "mock-refuses-read-without-selector", "mock-refuses-read-with-other-selector", "mock-refuses-segment-without-echo",
  "mock-refuses-segment-stale-revision", "mock-refuses-segment-stale-representation", "mock-refuses-window-partial-echo",
  "mock-answers-window-before-echo", "mock-answers-segment-with-echo", "mock-refuses-invalid-locate-body", "mock-refuses-stale-locate",
  "restore-positioned-lands-saved-turn", "restore-deep-link-wins-over-saved-turn", "restore-saved-turn-not-served-snaps",
  "restore-content-after-positioned-same-turn", "restore-positioned-after-content-same-turn",
  "restore-positioned-earlier-history-open", "restore-content-earlier-history-after-positioned",
  "restore-positioned-restores-offset",
  "restore-absent-recorded-index-keeps-previous",
  "scroll-save-throttled-per-frame",
  "restore-offset-cancels-on-wheel", "restore-offset-cancels-on-touchstart",
  "restore-offset-cancels-on-keydown", "restore-offset-cancels-on-scroll",
  "restore-offset-skips-out-of-view",
  "restore-offset-stops-at-frame-budget",
];

it("retains every named positioned-host case", () => {
  const names = [
    ...fixture.noFallback, ...fixture.landing, ...fixture.sources.cases, ...fixture.downloads.rows, ...fixture.graph, fixture.graphRevisionChange,
    ...fixture.search.cases, ...fixture.notes.cases,
    ...fixture.builderRefusals, ...fixture.requestRefusals, ...fixture.restore, fixture.scrollSave,
    ...fixture.restoreGuards, fixture.restoreBudget,
  ].map(({ name }) => name);
  expect(names.sort()).toEqual([...requiredFixtureNames].sort());
});

installMountedRouteTeardown();
afterEach(() => vi.restoreAllMocks());

const json = (body: unknown, init: ResponseInit = {}) =>
  new Response(JSON.stringify(body), { status: 200, ...init, headers: { "content-type": "application/json", ...init.headers } });

const ADVERTISED = { segmentedReadVersion: "0.2.0", minSegmentedReadVersion: "0.1.0" };
const POSITIONED_ROUTE = /\/transcripts\/[^/]+\/(header|segments\/locate|segments\/\d+|segments|window)$/;

type Bodies = ReturnType<typeof buildPositionedBodies>;
/** The positioned route each matched path names; any other match is a segment read. */
const ROUTE_KIND: Record<string, (typeof PositionedRoute)[keyof typeof PositionedRoute]> = {
  header: PositionedRoute.Header,
  segments: PositionedRoute.Directory,
  window: PositionedRoute.Window,
  "segments/locate": PositionedRoute.Locate,
};
type Failure = { status?: number; retryAfter?: string; network?: boolean; malformed?: boolean };

/** The advertisement, and the five positioned routes answered from `bodies`, or failed the given
    way. `segmentFailure` fails only segment reads, after the rest answer. */
function positionedRoutes(
  bodies: Bodies,
  options: { failure?: Failure; segmentFailure?: Failure; annotations?: unknown[]; contentStatus?: number } = {},
): MountedRouteHandler {
  const fail = (failure: Failure) => {
    if (failure.network) throw new TypeError("Failed to fetch");
    if (failure.malformed) return json({ unexpected: true });
    return json({ error: "refused" }, { status: failure.status, headers: failure.retryAfter ? { "Retry-After": failure.retryAfter } : {} });
  };
  return (raw, init) => {
    const url = new URL(raw);
    if (url.pathname.endsWith("/schema/version")) return json(ADVERTISED);
    if (options.contentStatus !== undefined && options.contentStatus !== 200 && url.pathname.endsWith(`/transcripts/${id}/content`)) {
      return json({ error: "refused" }, { status: options.contentStatus });
    }
    if (options.annotations && url.pathname.endsWith(`/transcripts/${id}/annotations`)) {
      return json({ annotations: options.annotations });
    }
    const match = url.pathname.match(POSITIONED_ROUTE);
    if (!match) return undefined;
    if (options.failure) return fail(options.failure);
    // A request a real server would refuse is refused here too.
    const route = match[1];
    const kind = ROUTE_KIND[route] ?? PositionedRoute.Segment;
    const refusal = bodies.requestRefusal(kind, url.searchParams, kind === PositionedRoute.Locate ? JSON.parse(String(init?.body)) : undefined);
    if (refusal) return json({ error: refusal.error }, { status: refusal.status });
    // Each read answers the partition it names: the main one, or a history section.
    const partition = url.searchParams.get("partition") === TranscriptSegmentPartitionKind.History
      ? { kind: TranscriptSegmentPartitionKind.History, sectionIndex: Number(url.searchParams.get("section")) }
      : { kind: TranscriptSegmentPartitionKind.Main };
    const served = (body: unknown) => (body === undefined ? json({ error: "no such positioned read" }, { status: 404 }) : json(body));
    const answers: Record<string, () => Response> = {
      header: () => json(bodies.header),
      window: () => {
        const anchor = url.searchParams.get("anchor");
        return served(bodies.windowFor(partition, anchor === null ? undefined : Number(anchor)));
      },
      segments: () => served(bodies.directoryFor(partition, Number(url.searchParams.get("page") ?? "1"))),
      "segments/locate": () => {
        const found = bodies.locate(JSON.parse(String(init?.body)).reference);
        return found ? json(found) : json({ error: "no match" }, { status: 404 });
      },
    };
    const answer = answers[route];
    if (answer) return answer();
    if (options.segmentFailure) return fail(options.segmentFailure);
    return served(bodies.segmentFor(partition, Number(route.split("/")[1])));
  };
}

function metadata(contentHash = "hash-current", relationshipNavigation?: SessionRelationshipNavigation[]) {
  return {
    transcript: {
      id, local_id: "local-positioned", model_provider: "claude-code" as const, visibility: "public",
      title: spec.title, description: null, project_name: "positioned-reader", content_hash: contentHash,
    },
    owner: { id: "owner-1" },
    enriched_shares: [],
    ...(relationshipNavigation ? { relationshipNavigation } : {}),
  };
}

async function mountPositioned(
  bodies: Bodies,
  search = "",
  options: Parameters<typeof positionedRoutes>[1] & { contentHash?: string; relationshipNavigation?: SessionRelationshipNavigation[] } = {},
) {
  const fetchMock = installRESTFixture(id, metadata(options.contentHash, options.relationshipNavigation), bodies.content, "positioned host", undefined, positionedRoutes(bodies, options));
  await renderProductionRoute(id, search);
  await waitFor(() => expect(screen.getByTestId(SessionDetailV2TestId.ModePositioned.wire)).toBeInTheDocument());
  return fetchMock;
}

const urls = (fetchMock: ReturnType<typeof vi.fn>) => fetchMock.mock.calls.map(([input]) => new URL(String(input)));
const contentReads = (fetchMock: ReturnType<typeof vi.fn>) => urls(fetchMock).filter((url) => url.pathname.endsWith("/content"));
const segmentReads = (fetchMock: ReturnType<typeof vi.fn>) =>
  urls(fetchMock).map((url) => url.pathname.match(/\/segments\/(\d+)$/)?.[1]).filter((value): value is string => value !== undefined);

/** Waits until every read the page has started has answered and the page started no new one in
    answer to them: the condition the graph cases wait on, instead of a fixed sleep. */
async function readsSettled(fetchMock: ReturnType<typeof vi.fn>): Promise<void> {
  let seen = -1;
  while (seen !== fetchMock.mock.calls.length) {
    seen = fetchMock.mock.calls.length;
    await act(async () => {
      await Promise.allSettled(fetchMock.mock.results.map((result) => result.value));
    });
  }
}

async function openMore(): Promise<HTMLElement> {
  fireEvent.click(screen.getByRole("button", { name: TranscriptHeaderActionsLabel.More.wire }));
  return screen.findByRole("menu");
}

/** Records every file handed to the browser, without navigating jsdom. */
function captureDownloads(): Blob[] {
  const saved: Blob[] = [];
  vi.spyOn(URL, "createObjectURL").mockImplementation((blob) => {
    saved.push(blob as Blob);
    return "blob:transcript";
  });
  vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => {});
  vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
  return saved;
}

describe("v2-failure-never-requests-content", () => {
  for (const row of fixture.noFallback) {
    it(row.name, async () => {
      const fetchMock = await mountPositioned(buildPositionedBodies(spec), "", { failure: row });
      await waitFor(() => expect(document.querySelector(`[data-read-failure="${row.kind}"]`)).not.toBeNull());
      if (row.retry) {
        fireEvent.click(screen.getByRole("button", { name: row.retry }));
        await waitFor(() => expect(document.querySelector(`[data-read-failure="${row.kind}"]`)).not.toBeNull());
      } else {
        for (const action of fixture.retryActions) expect(screen.queryByRole("button", { name: action })).toBeNull();
      }
      // The downloads stay with the failure state.
      expect(screen.getByTestId(TranscriptHeaderActionsTestId.Root.wire)).toBeInTheDocument();
      expect(contentReads(fetchMock)).toEqual([]);
    });
  }
});

it("capability-absent-mounts-content", async () => {
  const bodies = buildPositionedBodies(spec);
  const fetchMock = installRESTFixture(id, metadata(), bodies.content, "positioned host", undefined, (raw) =>
    new URL(raw).pathname.endsWith("/schema/version") ? json({ segmentedReadVersion: "0.1.0", minSegmentedReadVersion: "0.1.0" }) : undefined,
  );
  await renderProductionRoute(id);
  await waitFor(() => expect(screen.getByTestId(SessionDetailV2TestId.ModeContent.wire)).toBeInTheDocument());
  await waitFor(() => expect(contentReads(fetchMock)).toHaveLength(1));
  expect(urls(fetchMock).some((url) => POSITIONED_ROUTE.test(url.pathname))).toBe(false);
});

it("directory-context-mismatch-discarded", async () => {
  // A later directory page that names another revision is discarded: the
  // reader shows its malformed notice and keeps what it loaded.
  const bodies = buildPositionedBodies({ ...spec, directoryPerPage: 2 }, {
    mutateBody: (name, body) =>
      name === "directory page 2" ? { ...body, context: { ...(body as { context: object }).context, revision: "4" } } : body,
  });
  const fetchMock = await mountPositioned(bodies);
  await waitFor(() => expect(document.querySelector('[data-read-failure="malformed"]')).not.toBeNull());
  expect(urls(fetchMock).some((url) => url.pathname.endsWith("/segments") && url.searchParams.get("page") === "2")).toBe(true);
  await waitFor(() => expect(screen.getAllByText(opening).length).toBeGreaterThan(0));
  expect(contentReads(fetchMock)).toEqual([]);
});

it("directory-seam-discontinuity-drops-positions", async () => {
  // A later directory page whose first conversationTurns span does not
  // continue page 1's last span drops conversation positions across the
  // directory, so boundary captions fall back to the segments/bytes form.
  const bodies = buildPositionedBodies({ ...spec, directoryPerPage: 2 }, {
    mutateBody: (name, body) => {
      if (name !== "directory page 2") return body;
      const directory = body as { segments: Array<{ conversationTurns?: { before: number; count: number } }> };
      return {
        ...directory,
        segments: directory.segments.map((segment, index) =>
          index === 0 && segment.conversationTurns
            ? {
                ...segment,
                conversationTurns: {
                  before: segment.conversationTurns.before - 1,
                  count: segment.conversationTurns.count + 1,
                },
              }
            : segment,
        ),
      };
    },
  });
  const fetchMock = await mountPositioned(bodies);
  await waitFor(() => expect(urls(fetchMock).some((url) => url.pathname.endsWith("/segments") && url.searchParams.get("page") === "2")).toBe(true));
  await waitFor(() => expect(screen.getAllByText(opening).length).toBeGreaterThan(0));
  // unstring-allow: copy-query-literal — Fairtrade renders this fallback caption and exports no label for it; the test asserts which caption form appears
  await waitFor(() => expect(screen.getByText(/^2 segments, \d+ (bytes|KiB|MiB|GiB)$/)).toBeInTheDocument());
  expect(screen.getByTestId(SessionDetailV2TestId.ModePositioned.wire)).toBeInTheDocument();
  expect(document.querySelector("[data-read-failure]")).toBeNull();
  expect(contentReads(fetchMock)).toEqual([]);
});

describe("landing", () => {
  for (const row of fixture.landing) {
    it(row.name, async () => {
      const fetchMock = await mountPositioned(buildPositionedBodies({ ...spec, numberAbsent: row.numberAbsent ?? spec.numberAbsent }), row.search);
      await waitFor(() => expect(new Set(segmentReads(fetchMock))).toEqual(new Set(row.expectSegments)));
      const anchors = urls(fetchMock).filter((url) => url.pathname.endsWith("/window")).map((url) => url.searchParams.get("anchor"));
      expect(anchors).toContain(row.expectWindowAnchor);
      if (row.expectText) await waitFor(() => expect(screen.getAllByText(row.expectText!).length).toBeGreaterThan(0));
      if (row.expectSnapped) {
        await waitFor(() => expect(screen.getByTestId(SessionDetailV2TestId.SnappedTurn.wire)).toHaveTextContent(row.expectSnapped!));
        // The line names the row the reader sees by that row's own label.
        if (row.expectOpenedLabel) {
          await waitFor(() => expect(document.querySelector(".txn-turn.txn-active .txn-turnnum")).toHaveTextContent(row.expectOpenedLabel!));
        }
      } else {
        expect(screen.queryByTestId(SessionDetailV2TestId.SnappedTurn.wire)).toBeNull();
      }
      expect(contentReads(fetchMock)).toEqual([]);
    });
  }
});

describe("sources", () => {
  afterEach(resetNextNavigation);

  for (const row of fixture.sources.cases) {
    it(row.name, async () => {
      const bodies = buildPositionedBodies(spec);
      const relationships = (row.navigation ?? []).map(({ kind }) => ({
        kind, targetState: RelationshipTargetState.Known, targetLocalId: fixture.sources.localId, evidence: EvidenceKind.NativeTyped,
      }));
      const fetchMock = await mountPositioned({ ...bodies, content: { ...bodies.content, relationships } }, "", { relationshipNavigation: row.navigation });
      await screen.findAllByText(opening);
      const shown = [...document.querySelectorAll(".txn-context-source")].map((source) => ({
        label: source.querySelector(".txn-context-row span")?.textContent,
        ...(source.querySelector(".txn-context-link") ? { link: source.querySelector(".txn-context-link")?.textContent } : { status: source.querySelector(".txn-context-status")?.textContent }),
      }));
      expect(shown).toEqual(row.rows);
      const links = [...document.querySelectorAll(".txn-context-link")];
      expect(links).toHaveLength(row.opens ? 1 : 0);
      if (row.opens) {
        fireEvent.click(links[0]);
        await waitFor(() => expect(pushedRoutes).toEqual([row.opens]));
      } else {
        expect(document.documentElement.outerHTML).not.toContain(fixture.sources.localId);
      }
      expect(contentReads(fetchMock)).toEqual([]);
    });
  }
});

describe("restore", () => {
  /** One visit: the page mounted in the visit's read, waiting until it shows rows. */
  async function visit(row: RestoreCase, step: RestoreVisit) {
    const turns = step.servedTurns === undefined ? spec.turns : spec.turns.slice(0, step.servedTurns);
    const bodies = buildPositionedBodies({
      ...spec,
      turns,
      ...(row.recordedIndexAbsent ? { recordedIndexAbsent: row.recordedIndexAbsent } : {}),
      ...(row.history ? { history: [{ turns: row.history }] } : {}),
    });
    let fetchMock: ReturnType<typeof vi.fn>;
    if (step.mode === TranscriptReadMode.Positioned) {
      fetchMock = await mountPositioned(bodies, step.search);
    } else {
      // No advertisement: the page reads the whole document.
      fetchMock = installRESTFixture(id, metadata(), bodies.content, "positioned host", undefined, (raw) =>
        new URL(raw).pathname.endsWith("/schema/version") ? json({ segmentedReadVersion: "0.1.0", minSegmentedReadVersion: "0.1.0" }) : undefined,
      );
      await renderProductionRoute(id, step.search);
      await waitFor(() => expect(screen.getByTestId(SessionDetailV2TestId.ModeContent.wire)).toBeInTheDocument());
    }
    await waitFor(() => expect(document.querySelector(".txn-stream .txn-turn")).not.toBeNull());
    return fetchMock;
  }

  for (const row of fixture.restore) {
    it(row.name, async () => {
      if (row.seed) {
        writeTranscriptReadState(id, { ...emptyTranscriptReadState(), ...row.seed });
      }
      if (row.rowTopBase !== undefined) {
        const base = row.rowTopBase;
        vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
          if (this.classList.contains("txn-stream")) {
            return { top: 0, bottom: 600, left: 0, right: 800, width: 800, height: 600, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
          }
          const stream = this.closest(".txn-stream");
          if (stream && this.hasAttribute("data-turn")) {
            const top = base - stream.scrollTop;
            return { top, bottom: top + 40, left: 0, right: 800, width: 800, height: 40, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
          }
          return { top: 0, bottom: 0, left: 0, right: 0, width: 0, height: 0, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
        });
      }
      const visits = [...row.visits];
      const last = visits.pop()!;
      for (const earlier of visits) {
        await visit(row, earlier);
        if (earlier.openHistory) {
          fireEvent.click(await waitFor(() => {
            const toggle = document.querySelector<HTMLElement>(".txn-earlier-toggle");
            expect(toggle).not.toBeNull();
            return toggle!;
          }));
          await waitFor(() => expect(screen.getAllByText(row.history!.at(-1)!.content).length).toBeGreaterThan(0));
        }
        if (earlier.activeText) {
          await waitFor(() => expect(document.querySelector(".txn-turn.txn-active")).toHaveTextContent(earlier.activeText!));
        }
        if (earlier.clickText) {
          fireEvent.click(screen.getAllByText(earlier.clickText)[0]);
          await waitFor(() => expect(document.querySelector(".txn-turn.txn-active")).toHaveTextContent(earlier.clickText!));
        }
        // Leaving the page saves where it was read.
        cleanup();
      }
      const fetchMock = await visit(row, last);
      const anchors = () => urls(fetchMock).filter((url) => url.pathname.endsWith("/window")).map((url) => url.searchParams.get("anchor"));
      if (row.expectWindowAnchor) await waitFor(() => expect(anchors()).toContain(row.expectWindowAnchor));
      if (row.expectNoWindowAnchor) expect(anchors()).not.toContain(row.expectNoWindowAnchor);
      if (row.expectActiveText) {
        await waitFor(() => expect(document.querySelector(".txn-turn.txn-active")).toHaveTextContent(row.expectActiveText!));
      }
      if (row.expectSnapped) {
        await waitFor(() => expect(screen.getByTestId(SessionDetailV2TestId.SnappedTurn.wire)).toHaveTextContent(row.expectSnapped!));
      } else {
        expect(screen.queryByTestId(SessionDetailV2TestId.SnappedTurn.wire)).toBeNull();
      }
      if (row.expectHistoryText) await waitFor(() => expect(screen.getAllByText(row.expectHistoryText!).length).toBeGreaterThan(0));
      if (row.expectScrollTop !== undefined) {
        await waitFor(() => expect(document.querySelector<HTMLElement>(".txn-stream")?.scrollTop).toBe(row.expectScrollTop!));
      }
      if (last.mode === TranscriptReadMode.Positioned) expect(contentReads(fetchMock)).toEqual([]);
    });
  }
});

it(fixture.scrollSave.name, async () => {
  const row = fixture.scrollSave;
  const rectSpy = vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
    if (this.classList.contains("txn-stream")) {
      return { top: 0, bottom: 600, left: 0, right: 800, width: 800, height: 600, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
    }
    const stream = this.closest(".txn-stream");
    if (stream && this.hasAttribute("data-turn")) {
      const index = Number(this.getAttribute("data-turn"));
      const top = (index - 4) * 300 + row.rowTopBase - stream.scrollTop;
      return { top, bottom: top + 40, left: 0, right: 800, width: 800, height: 40, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
    }
    return { top: 0, bottom: 0, left: 0, right: 0, width: 0, height: 0, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
  });
  await mountPositioned(buildPositionedBodies(spec), row.search);
  const stream = await waitFor(() => {
    const el = document.querySelector<HTMLElement>(".txn-stream");
    expect(el?.querySelector(".txn-turn.txn-active")).not.toBeNull();
    return el!;
  });
  Object.defineProperty(stream, "clientHeight", { value: 600, configurable: true });
  Object.defineProperty(stream, "scrollHeight", { value: 2000, configurable: true });

  // Settle any initial scroll-triggered active-turn update from Fairtrade before
  // measuring the host's own per-frame scroll persistence.
  fireEvent.scroll(stream);
  await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));

  const setItemSpy = vi.spyOn(Storage.prototype, "setItem");
  rectSpy.mockClear();
  setItemSpy.mockClear();

  for (let i = 0; i < row.burstEvents; i += 1) {
    stream.scrollTop = row.movedScrollTop + i * 10;
    fireEvent.scroll(stream);
  }
  expect(setItemSpy).toHaveBeenCalledTimes(0);

  await waitFor(() => expect(setItemSpy).toHaveBeenCalledTimes(1));

  // Subsequent scroll events with no change in saved state do not write storage again.
  setItemSpy.mockClear();
  for (let i = 0; i < row.burstEvents; i += 1) {
    fireEvent.scroll(stream);
  }
  await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  expect(setItemSpy).toHaveBeenCalledTimes(0);
});

it("scroll-save-flushes-on-pagehide", async () => {
  const row = fixture.scrollSave;
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
    if (this.classList.contains("txn-stream")) {
      return { top: 0, bottom: 600, left: 0, right: 800, width: 800, height: 600, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
    }
    const stream = this.closest(".txn-stream");
    if (stream && this.hasAttribute("data-turn")) {
      const index = Number(this.getAttribute("data-turn"));
      const top = (index - 4) * 300 + row.rowTopBase - stream.scrollTop;
      return { top, bottom: top + 40, left: 0, right: 800, width: 800, height: 40, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
    }
    return { top: 0, bottom: 0, left: 0, right: 0, width: 0, height: 0, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
  });
  await mountPositioned(buildPositionedBodies(spec), row.search);
  const stream = await waitFor(() => {
    const el = document.querySelector<HTMLElement>(".txn-stream");
    expect(el?.querySelector(".txn-turn.txn-active")).not.toBeNull();
    return el!;
  });
  Object.defineProperty(stream, "clientHeight", { value: 600, configurable: true });
  Object.defineProperty(stream, "scrollHeight", { value: 2000, configurable: true });

  fireEvent.scroll(stream);
  await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));

  const setItemSpy = vi.spyOn(Storage.prototype, "setItem");
  setItemSpy.mockClear();

  for (let i = 0; i < row.burstEvents; i += 1) {
    stream.scrollTop = row.movedScrollTop + i * 10;
    fireEvent.scroll(stream);
  }
  expect(setItemSpy).toHaveBeenCalledTimes(0);

  window.dispatchEvent(new Event("pagehide"));
  expect(setItemSpy).toHaveBeenCalledTimes(1);
});

it("scroll-save-persists-after-stream-remounts", async () => {
  const row = fixture.scrollSave;
  const resizeObserver = class { observe() {} unobserve() {} disconnect() {} };
  vi.stubGlobal("ResizeObserver", resizeObserver);
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
    if (this.classList.contains("txn-stream")) {
      return { top: 0, bottom: 600, left: 0, right: 800, width: 800, height: 600, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
    }
    const stream = this.closest(".txn-stream");
    if (stream && this.hasAttribute("data-turn")) {
      const index = Number(this.getAttribute("data-turn"));
      const top = (index - 4) * 1000 + row.rowTopBase - stream.scrollTop;
      return { top, bottom: top + 40, left: 0, right: 800, width: 800, height: 40, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
    }
    return { top: 0, bottom: 0, left: 0, right: 0, width: 0, height: 0, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
  });
  await mountPositioned(buildPositionedBodies(spec), row.search);
  await waitFor(() => {
    const el = document.querySelector<HTMLElement>(".txn-stream");
    expect(el?.querySelector(".txn-turn.txn-active")).not.toBeNull();
  });

  // Switch to the graph view so the transcript stream unmounts, then switch
  // back so it remounts after the host's initial mount effect has already run.
  await openFlowGraph();
  await waitFor(() => expect(document.querySelector(".react-flow")).not.toBeNull());
  expect(document.querySelector(".txn-stream")).toBeNull();

  pickTranscriptView(TranscriptView.List);
  const remountedStream = await waitFor(() => {
    const el = document.querySelector<HTMLElement>(".txn-stream");
    expect(el?.querySelector(".txn-turn.txn-active")).not.toBeNull();
    return el!;
  });
  Object.defineProperty(remountedStream, "clientHeight", { value: 600, configurable: true });
  Object.defineProperty(remountedStream, "scrollHeight", { value: 2000, configurable: true });

  fireEvent.scroll(remountedStream);
  await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  const before = readTranscriptReadState(id);

  remountedStream.scrollTop = row.movedScrollTop;
  fireEvent.scroll(remountedStream);

  await waitFor(() => expect(readTranscriptReadState(id).turnOffset).toBe(before.turnOffset - row.movedScrollTop));
  expect(readTranscriptReadState(id).activeTurn).toBe(before.activeTurn);
});

describe("restoreGuards", () => {
  for (const row of fixture.restoreGuards) {
    it(row.name, async () => {
      writeTranscriptReadState(id, { ...emptyTranscriptReadState(), activeTurn: 14, turnOffset: 100, readMode: TranscriptReadMode.Positioned });
      vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
        if (this.classList.contains("txn-stream")) {
          return { top: 0, bottom: 600, left: 0, right: 800, width: 800, height: 600, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
        }
        const stream = this.closest(".txn-stream");
        if (stream && this.hasAttribute("data-turn")) {
          const index = Number(this.getAttribute("data-turn"));
          const top = index === 4 ? row.rowTopBase - stream.scrollTop : (index < 4 ? -1000 : 1000);
          return { top, bottom: top + 40, left: 0, right: 800, width: 800, height: 40, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
        }
        return { top: 0, bottom: 0, left: 0, right: 0, width: 0, height: 0, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
      });
      const queued = new Map<number, FrameRequestCallback>();
      let nextFrameId = 1;
      if (row.settleFirst) {
        vi.spyOn(window, "requestAnimationFrame").mockImplementation((cb) => {
          const handle = nextFrameId++;
          queued.set(handle, cb);
          return handle;
        });
        vi.spyOn(window, "cancelAnimationFrame").mockImplementation((handle) => {
          queued.delete(handle);
        });
      }
      const flushQueuedFrame = async (timestamp: number) => {
        const batch = [...queued.entries()];
        queued.clear();
        await act(async () => {
          for (const [, cb] of batch) cb(timestamp);
        });
      };
      await mountPositioned(buildPositionedBodies(spec), "");
      const stream = await waitFor(() => {
        const el = document.querySelector<HTMLElement>(".txn-stream");
        expect(el?.querySelector(".txn-turn.txn-active")).toHaveTextContent(fixture.restoreBudget.expectActiveText);
        return el!;
      });
      Object.defineProperty(stream, "clientHeight", { value: 600, configurable: true });
      Object.defineProperty(stream, "scrollHeight", { value: 2000, configurable: true });
      if (row.event) {
        if (row.settleFirst) {
          // Step two animation frames so the restore effect records the
          // initial scrollTop (frame 1), observes the settled stream and arms
          // onStreamScroll (frame 2), then fire the foreign scroll before the
          // third frame can apply the offset.
          expect(queued.size).toBeGreaterThan(0);
          await flushQueuedFrame(16);
          await flushQueuedFrame(32);
          fireEvent(stream, new Event(row.event, { bubbles: true }));
          let remaining = 0;
          while (queued.size > 0 && remaining < 10) {
            await flushQueuedFrame((remaining + 3) * 16);
            remaining += 1;
          }
        } else {
          fireEvent(stream, new Event(row.event, { bubbles: true }));
        }
      }
      if (!row.settleFirst) {
        await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => requestAnimationFrame(resolve))));
      }
      expect(stream.scrollTop).toBe(0);
    });
  }
});

it(fixture.restoreBudget.name, async () => {
  const row = fixture.restoreBudget;
  writeTranscriptReadState(id, { ...emptyTranscriptReadState(), activeTurn: row.activeTurn, turnOffset: row.turnOffset, readMode: TranscriptReadMode.Positioned });
  let currentTop = row.outOfViewTop;
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
    if (this.classList.contains("txn-stream")) {
      return { top: 0, bottom: 600, left: 0, right: 800, width: 800, height: 600, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
    }
    const stream = this.closest(".txn-stream");
    if (stream && this.hasAttribute("data-turn")) {
      const top = currentTop - stream.scrollTop;
      return { top, bottom: top + 40, left: 0, right: 800, width: 800, height: 40, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
    }
    return { top: 0, bottom: 0, left: 0, right: 0, width: 0, height: 0, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
  });

  const queued = new Map<number, FrameRequestCallback>();
  let nextId = 1;
  vi.spyOn(window, "requestAnimationFrame").mockImplementation((cb) => {
    const handle = nextId++;
    queued.set(handle, cb);
    return handle;
  });
  vi.spyOn(window, "cancelAnimationFrame").mockImplementation((handle) => {
    queued.delete(handle);
  });

  await mountPositioned(buildPositionedBodies(spec), "");
  const stream = await waitFor(() => {
    const el = document.querySelector<HTMLElement>(".txn-stream");
    expect(el?.querySelector(".txn-turn.txn-active")).toHaveTextContent(row.expectActiveText);
    return el!;
  });

  let frames = 0;
  while (queued.size > 0 && frames <= RESTORE_OFFSET_MAX_FRAMES + 10) {
    const batch = [...queued.entries()];
    queued.clear();
    for (const [, cb] of batch) cb(frames * 16);
    frames += 1;
  }

  expect(frames).toBe(RESTORE_OFFSET_MAX_FRAMES);
  expect(queued.size).toBe(0);
  expect(stream.scrollTop).toBe(0);
  expect(document.querySelector(".txn-turn.txn-active")).toHaveTextContent(row.expectActiveText);

  // Moving the row into view after the budget is exhausted does not resume the restore.
  currentTop = row.inViewTop;
  expect(queued.size).toBe(0);
  expect(stream.scrollTop).toBe(0);
});

const carried = (entry: string) => `?entry=${entry}&entryKind=before_redacted_entry&entryRevision=hash-current`;

it("carried-anchor-uses-locator", async () => {
  const fetchMock = await mountPositioned(buildPositionedBodies(spec), carried("entry-middle"));
  await waitFor(() => expect(segmentReads(fetchMock)).toContain("1"));
  const locate = fetchMock.mock.calls.find(([input]) => String(input).includes("/segments/locate"));
  expect(locate?.[1]?.method).toBe("POST");
  expect(JSON.parse(String(locate?.[1]?.body))).toMatchObject({ reference: "entry-middle" });
  await waitFor(() => expect(screen.getAllByText(middle).length).toBeGreaterThan(0));
});

it("locator-no-match-keeps-general-link", async () => {
  const fetchMock = await mountPositioned(buildPositionedBodies(spec), carried("entry-missing"));
  await waitFor(() => expect(fetchMock.mock.calls.some(([input]) => String(input).includes("/segments/locate"))).toBe(true));
  await waitFor(() => expect(screen.getAllByText(opening).length).toBeGreaterThan(0));
  expect(document.querySelector("[data-read-failure]")).toBeNull();
  expect(segmentReads(fetchMock)).toEqual(["0"]);
});

it("saved-labels-keyed-by-recorded-index", async () => {
  // The second row's recorded index is 11; its position is 1. Only the label
  // saved against the recorded index belongs to it.
  const byRecordedIndex = { id: "a-1", typeId: "turn_flag", typeName: "turn_flag", value: "highlight", targetEntryIndex: 11 };
  const byPosition = { id: "a-2", typeId: "turn_flag", typeName: "turn_flag", value: "retry", targetEntryIndex: 1 };
  await mountPositioned(buildPositionedBodies(spec), "", { annotations: [byRecordedIndex, byPosition] });
  await waitFor(() => expect(screen.getAllByText(byRecordedIndex.value).length).toBeGreaterThan(0));
  expect(screen.queryByText(byPosition.value)).toBeNull();
});

describe("downloads", () => {
  for (const row of fixture.downloads.rows) {
    it(row.name, async () => {
      const saved = captureDownloads();
      const fetchMock = await mountPositioned(buildPositionedBodies(spec), fixture.downloads.search);
      await waitFor(() => expect(new Set(segmentReads(fetchMock))).toEqual(new Set(fixture.downloads.loadedSegments)));
      await waitFor(() => expect(screen.getAllByText(last).length).toBeGreaterThan(0));
      fireEvent.click(within(await openMore()).getByRole("menuitem", { name: row.label }));
      await waitFor(() => expect(saved).toHaveLength(1));
      expect(contentReads(fetchMock)).toHaveLength(1);
      expect(saved[0].type).toMatch(new RegExp(`^${row.type}`));
      expect(await saved[0].text()).toBe(readFileSync(testdataPath(row.file), "utf8"));
    });
  }

  it("download-after-v2-page-mount-has-source", async () => {
    const saved = captureDownloads();
    const fetchMock = await mountPositioned(buildPositionedBodies(spec));
    await waitFor(() => expect(screen.getAllByText(opening).length).toBeGreaterThan(0));
    expect(contentReads(fetchMock)).toEqual([]);
    fireEvent.click(within(await openMore()).getByRole("menuitem", { name: TranscriptHeaderActionsLabel.DownloadJSON.wire }));
    await waitFor(() => expect(saved).toHaveLength(1));
    // One authorized read of the whole stored copy, with the viewer's headers.
    const reads = fetchMock.mock.calls.filter(([input]) => String(input).endsWith(`/transcripts/${id}/content`));
    expect(reads).toHaveLength(1);
    expect(reads[0][1]?.cache).toBe("no-store");
  });

  it("download-menu-survives-segment-failure", async () => {
    const saved = captureDownloads();
    const fetchMock = await mountPositioned(buildPositionedBodies(spec), "", { segmentFailure: { status: 409 } });
    await waitFor(() => expect(document.querySelector('[data-read-failure="stale"]')).not.toBeNull());
    expect(contentReads(fetchMock)).toEqual([]);
    fireEvent.click(within(await openMore()).getByRole("menuitem", { name: TranscriptHeaderActionsLabel.DownloadMarkdown.wire }));
    await waitFor(() => expect(saved).toHaveLength(1));
    expect(contentReads(fetchMock)).toHaveLength(1);
  });

  it("download-no-partial-file-on-epoch-change", async () => {
    const saved = captureDownloads();
    let current = true;
    vi.stubGlobal("fetch", vi.fn(async () => {
      // The page moves to another revision while the download is in flight.
      current = false;
      return json(buildPositionedBodies(spec).content);
    }));
    const result = await readTranscriptForDownload(
      { transcriptId: id, format: "json", url: `https://village.test/transcripts/${id}`, storedTitle: spec.title },
      { signal: new AbortController().signal, isCurrent: () => current },
    );
    expect(result).toBe(false);
    expect(saved).toEqual([]);
  });

  it("download-revision-change-mounted-aborts", async () => {
    // The mounted page: a download is in flight when the reader reloads onto
    // another revision. The page aborts the read and saves no file, even when
    // the stored copy answers afterwards.
    const saved = captureDownloads();
    const before = buildPositionedBodies(spec);
    const after = buildPositionedBodies({ ...spec, revision: "4" });
    let reloaded = false;
    let contentSignal: AbortSignal | undefined;
    let answerContent: (() => void) | undefined;
    const routes: MountedRouteHandler = (raw, init) => {
      if (new URL(raw).pathname.endsWith(`/transcripts/${id}/content`)) {
        contentSignal = init?.signal ?? undefined;
        return new Promise<Response>((resolveContent, reject) => {
          answerContent = () => resolveContent(json(before.content));
          contentSignal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")));
        });
      }
      // Revision 3's segments answer stale until the reader reloads onto revision 4.
      return reloaded ? positionedRoutes(after)(raw, init) : positionedRoutes(before, { segmentFailure: { status: 409 } })(raw, init);
    };
    installRESTFixture(id, metadata(), before.content, "positioned host", undefined, routes);
    await renderProductionRoute(id);
    await waitFor(() => expect(document.querySelector('[data-read-failure="stale"]')).not.toBeNull());
    fireEvent.click(within(await openMore()).getByRole("menuitem", { name: TranscriptHeaderActionsLabel.DownloadJSON.wire }));
    await waitFor(() => expect(contentSignal).toBeDefined());
    reloaded = true;
    fireEvent.click(screen.getByRole("button", { name: fixture.downloads.staleReloadAction }));
    await waitFor(() => expect(screen.getAllByText(opening).length).toBeGreaterThan(0));
    expect(document.querySelector("[data-read-failure]")).toBeNull();
    await waitFor(() => expect(contentSignal?.aborted).toBe(true));
    // An answer that arrives anyway is not saved, and the page says the download stopped.
    answerContent?.();
    await act(async () => { await Promise.resolve(); });
    expect(saved).toEqual([]);
    await waitFor(() => expect(screen.getByTestId(SessionDetailV2TestId.DownloadStopped.wire)).toHaveTextContent(fixture.downloads.stoppedLine));
    // The next download clears it.
    fireEvent.click(within(await openMore()).getByRole("menuitem", { name: TranscriptHeaderActionsLabel.DownloadJSON.wire }));
    await waitFor(() => expect(screen.queryByTestId(SessionDetailV2TestId.DownloadStopped.wire)).toBeNull());
  });

  it("download-abort-saves-nothing", async () => {
    const saved = captureDownloads();
    const controller = new AbortController();
    vi.stubGlobal("fetch", vi.fn((_input: RequestInfo | URL, init?: RequestInit) => new Promise<Response>((_resolve, reject) => {
      init?.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")));
    })));
    const pending = readTranscriptForDownload(
      { transcriptId: id, format: "markdown", url: `https://village.test/transcripts/${id}`, storedTitle: spec.title },
      { signal: controller.signal, isCurrent: () => true },
    );
    controller.abort();
    expect(await pending).toBe(false);
    expect(saved).toEqual([]);
  });
});

it("preview-read-only-no-downloads", async () => {
  // The contribute and review pages' preview column reads the same way, with
  // no header actions and so no downloads, and never the page's own query.
  const bodies = buildPositionedBodies(spec);
  const fetchMock = installRESTFixture(id, metadata(), bodies.content, "positioned preview", undefined, positionedRoutes(bodies));
  window.history.replaceState({}, "", "/collectives/c-1/review?turn=14");
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  await act(async () => {
    render(
      <QueryClientProvider client={client}>
        <Suspense fallback={null}>
          <TranscriptPreview transcriptId={id} />
        </Suspense>
      </QueryClientProvider>,
    );
  });
  await waitFor(() => expect(screen.getByTestId(SessionDetailV2TestId.ModePositioned.wire)).toBeInTheDocument());
  await waitFor(() => expect(screen.getAllByText(opening).length).toBeGreaterThan(0));
  expect(screen.queryByTestId(TranscriptHeaderActionsTestId.Root.wire)).toBeNull();
  expect(screen.queryByRole("button", { name: TranscriptHeaderActionsLabel.More.wire })).toBeNull();
  expect(urls(fetchMock).filter((url) => url.pathname.endsWith("/window")).map((url) => url.searchParams.get("anchor"))).toEqual([null]);
  expect(contentReads(fetchMock)).toEqual([]);
  // It opens at the start and saves no reading position over the full page's.
  cleanup();
  expect(readTranscriptReadState(id)).toEqual(emptyTranscriptReadState());
});

it("preview-read-that-ends-says-no-longer-available", async () => {
  // The author makes the transcript private while the preview holds its
  // metadata: a positioned read answers 404, and the preview asks again.
  const bodies = buildPositionedBodies(spec);
  const base = installRESTFixture(id, metadata(), bodies.content, "ended preview", undefined, positionedRoutes(bodies));
  let details = 0;
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const { pathname } = new URL(String(input));
    if (pathname.endsWith("/window")) return json({ error: "Transcript not found" }, { status: 404 });
    if (pathname.endsWith(`/transcripts/${id}`) && ++details > 1) return json({ error: "Transcript not found" }, { status: 404 });
    return (base as unknown as typeof fetch)(input, init);
  }));
  const onUnavailable = vi.fn();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  await act(async () => {
    render(
      <QueryClientProvider client={client}>
        <Suspense fallback={null}>
          <TranscriptPreview transcriptId={id} onUnavailable={onUnavailable} />
        </Suspense>
      </QueryClientProvider>,
    );
  });
  expect(await screen.findByTestId(TranscriptPreviewTestId.Ended.wire)).toBeInTheDocument();
  expect(onUnavailable).toHaveBeenCalledWith(id);
  expect(details).toBe(2);
});

describe("mock-invalid-body-refuses", () => {
  // The shared builder refuses a body Schema's parser refuses, so no mock
  // built on it can start, or answer with it.
  for (const row of fixture.builderRefusals) {
    it(row.name, () => {
      expect(() => {
        const bodies = buildPositionedBodies(spec, {
          mutateBody: (name, body) => (name === row.body ? { ...body, [row.field]: row.value } : body),
        });
        if (row.call?.window !== undefined) bodies.window(row.call.window);
        if (row.call?.locate !== undefined) bodies.locate(row.call.locate);
      }).toThrow(`The positioned mock refused its ${row.body} body`);
    });
  }
});

describe("mock-request-refusals", () => {
  // The mocks answer only requests a real server answers.
  const bodies = buildPositionedBodies(spec);
  for (const row of fixture.requestRefusals) {
    it(row.name, () => {
      const refusal = bodies.requestRefusal(row.route, new URLSearchParams(row.query), row.body);
      expect(refusal?.status).toBe(row.status);
    });
  }
});

describe("graph", () => {
  // The graph engine measures nodes with ResizeObserver, which jsdom lacks.
  const resizeObserver = class { observe() {} unobserve() {} disconnect() {} };

  for (const row of fixture.graph) {
    it(row.name, async () => {
      const answers = { contentStatus: row.contentStatus };
      const served = row.everyPart ? { ...spec, rowsPerSegment: spec.turns.length } : spec;
      const fetchMock = await mountPositioned(buildPositionedBodies(served), "", answers);
      vi.stubGlobal("ResizeObserver", resizeObserver);
      await waitFor(() => expect(screen.getAllByText(opening).length).toBeGreaterThan(0));
      for (const view of row.views) {
        if (view === TranscriptView.List) {
          pickTranscriptView(view);
          continue;
        }
        await openFlowGraph();
        if (row.retry) {
          const retry = await screen.findByRole("button", { name: fixture.graphRetry });
          answers.contentStatus = 200;
          fireEvent.click(retry);
        }
        if (row.expect === GraphOutcome.Graph) {
          await waitFor(() => expect(document.querySelector(".react-flow")).not.toBeNull());
        }
      }
      if (row.searches) {
        fireEvent.click(screen.getByRole("button", { name: new RegExp(`^${fixture.search.box}`) }));
        fireEvent.change(await screen.findByRole("textbox", { name: fixture.search.box }), { target: { value: fixture.search.query } });
        await waitFor(() => expect(document.querySelectorAll(".txn-result").length).toBeGreaterThan(0));
      } else if (row.graphTab) {
        pickTranscriptView(TranscriptView.Graphs);
        const tab = await screen.findByRole("tab", { name: row.graphTab });
        fireEvent.click(tab);
        await waitFor(() => expect(tab).toHaveAttribute("aria-selected", "true"));
      }
      if (row.expect === GraphOutcome.Failure) {
        await waitFor(() => expect(screen.getByText(fixture.graphFailureTitle)).toBeInTheDocument());
        // The list beside it stays positioned and keeps its rows.
        pickTranscriptView(TranscriptView.List);
        await waitFor(() => expect(screen.getAllByText(opening).length).toBeGreaterThan(0));
        expect(screen.getByTestId(SessionDetailV2TestId.ModePositioned.wire)).toBeInTheDocument();
      }
      if (row.expect === GraphOutcome.List) {
        await waitFor(() => expect(segmentReads(fetchMock).length).toBeGreaterThan(0));
        expect(document.querySelector(".react-flow")).toBeNull();
      }
      await waitFor(() => expect(contentReads(fetchMock)).toHaveLength(row.expectContentReads));
      // Nothing more is read once every read the page started has answered.
      await readsSettled(fetchMock);
      expect(contentReads(fetchMock)).toHaveLength(row.expectContentReads);
    });
  }
});

it(fixture.graphRevisionChange.name, async () => {
  const change = fixture.graphRevisionChange;
  const before = buildPositionedBodies(spec);
  const after = buildPositionedBodies({
    ...spec,
    revision: change.revision,
    // One part holds the new revision, so only the graph can start its read.
    rowsPerSegment: spec.turns.length,
    turns: spec.turns.map((turn, position) => (position === spec.turns.length - 1 ? { ...turn, content: change.lastTurn } : turn)),
  });
  let reloaded = false;
  let answerHeader: (() => void) | undefined;
  const routes: MountedRouteHandler = (raw, init) => {
    const path = new URL(raw).pathname;
    if (!reloaded) return positionedRoutes(before, { segmentFailure: { status: 409 } })(raw, init);
    if (path.endsWith("/content")) return json(after.content);
    if (path.endsWith("/header") && !answerHeader) {
      return new Promise<Response>((resolveHeader) => {
        answerHeader = () => resolveHeader(json(after.header));
      });
    }
    return positionedRoutes(after)(raw, init);
  };
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  const fetchMock = installRESTFixture(id, metadata(), before.content, "positioned host", undefined, routes);
  await renderProductionRoute(id);
  const reload = await screen.findByRole("button", { name: fixture.downloads.staleReloadAction });
  reloaded = true;
  fireEvent.click(reload);
  await waitFor(() => expect(answerHeader).toBeDefined());
  await openFlowGraph();
  await waitFor(() => expect(document.querySelector(".react-flow")).not.toBeNull());
  const early = contentReads(fetchMock).length;
  await act(async () => answerHeader?.());
  // The page moved to the new revision with the graph open: one more read, and the graph is drawn.
  await waitFor(() => expect(contentReads(fetchMock)).toHaveLength(early + 1));
  await readsSettled(fetchMock);
  expect(contentReads(fetchMock)).toHaveLength(early + 1);
  await waitFor(() => expect(document.querySelector(".react-flow")).not.toBeNull());
  expect(screen.queryByTestId(SessionDetailV2TestId.GraphLoading.wire)).toBeNull();
  expect(document.querySelector(".tb-graph")).toHaveTextContent(change.lastTurn);
});

describe("search", () => {
  for (const row of fixture.search.cases) {
    it(row.name, async () => {
      const fetchMock = await mountPositioned(buildPositionedBodies(spec));
      await waitFor(() => expect(screen.getAllByText(opening).length).toBeGreaterThan(0));
      fireEvent.click(screen.getByRole("button", { name: new RegExp(`^${fixture.search.box}`) }));
      fireEvent.change(await screen.findByRole("textbox", { name: fixture.search.box }), { target: { value: fixture.search.query } });
      const rest = await screen.findByRole("button", { name: fixture.search.loadRest });
      if (row.expectStatus) expect(rest.parentElement).toHaveTextContent(row.expectStatus);
      const results = () => document.querySelectorAll(".txn-result");
      expect(results()).toHaveLength(0);
      if (row.loadRest) {
        fireEvent.click(rest);
        await waitFor(() => expect(results()).toHaveLength(1));
        expect(screen.queryByRole("button", { name: fixture.search.loadRest })).toBeNull();
      }
      await readsSettled(fetchMock);
      expect(contentReads(fetchMock)).toHaveLength(row.expectContentReads);
    });
  }
});

describe("notes", () => {
  for (const row of fixture.notes.cases) {
    it(row.name, async () => {
      const note = {
        id: "n-1", typeId: NOTE_TYPE_ID, typeName: NOTE_TYPE_ID, value: row.text, targetKind: "entry",
        targetEntryIndex: row.entryIndex, targetEntryEndIndex: row.entryIndex + 1, createdAt: 1_782_000_000_000,
      };
      await mountPositioned(buildPositionedBodies(spec), "", { annotations: [note] });
      const shown = await screen.findByText(row.text);
      expect(screen.getAllByText(row.text)).toHaveLength(1);
      expect(screen.getAllByRole("button", { name: row.button })).toHaveLength(1);
      fireEvent.click(shown);
      expect(screen.getByText(fixture.notes.readers)).toBeInTheDocument();
      for (const name of fixture.notes.writeControls) expect(screen.queryAllByRole("button", { name: new RegExp(name) }), name).toEqual([]);
    });
  }
});

import { afterEach, describe, expect, it, vi } from "vitest";
import { TRANSCRIPT_LIST_ENDPOINT } from "@/lib/transcriptPageRequest";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import type { ComponentProps } from "react";
import type { DiscoverFilters, DiscoverList } from "@peasant-labs/fairtrade/commons";
import type { TranscriptListResponse } from "@/lib/types";
import { profileOwner } from "@/test/publicOwnerFixture";
import { asTranscriptListRow, makeTranscriptFixture } from "@/test/transcriptRowFixture";
import {
  loadSessionPageOrchestrationFixtures,
  type OrchestrationQuery,
  type OrchestrationStep,
} from "@/test/sessionPageOrchestrationFixtures";

// Shared mutable holders visible to the hoisted module mocks below. The page
// consumes useTranscripts, fairtrade's list, the three facet queries and the
// router; we mock exactly those dependencies so the
// test exercises the real page.tsx orchestration (retained rows, aria-busy,
// live status, exact-key retry) without the
// network or the released Fairtrade component. Real-Fairtrade mounted behavior is
// owned by the separate mounted-evidence slice (village#27).
type DiscoverListProps = ComponentProps<typeof DiscoverList>;

const h = vi.hoisted(() => ({
  query: { current: null as unknown },
  onFiltersChange: { current: null as ((next: DiscoverFilters) => void) | null },
  refetch: vi.fn(),
}));

vi.mock("@/lib/queries/transcripts", () => ({
  useTranscripts: () => h.query.current,
}));
vi.mock("@/lib/queries/helperGroups", () => ({
  // This scenario owns the flat list's orchestration; the grouped helper read
  // has its own mounted evidence and contributes nothing here.
  useGroupedTranscripts: () => ({
    data: { items: [] },
    isError: false,
    refreshOrigin: () => {},
    refetch: () => {},
  }),
}));
vi.mock("@/lib/queries/groups", () => ({
  useSearchCollectives: () => ({ data: { collectives: [] } }),
}));
vi.mock("@/lib/queries/tags", () => ({
  usePopularTags: () => ({ data: [] }),
}));
// The corpus harness counts are not part of the orchestration under test: no
// read, so the menu offers no harness.
vi.mock("@/lib/queries/harnessFacets", () => ({
  useHarnessFacets: () => undefined,
}));
vi.mock("next/navigation", () => ({
  useRouter: () => ({ push: vi.fn() }),
}));
vi.mock("@peasant-labs/fairtrade/commons", async (original) => {
  const { createElement } = await import("react");
  return {
    ...(await original<typeof import("@peasant-labs/fairtrade/commons")>()),
    DiscoverList: ({ transcripts, onFiltersChange }: DiscoverListProps) => {
      h.onFiltersChange.current = onFiltersChange;
      // Each response holds one row whose id names its page, so the list says
      // which page's rows it was given.
      return createElement("div", { "data-testid": "discover-list", "data-rows": transcripts.map((row) => row.id).join() });
    },
  };
});

// Imported after the mocks are declared (vi.mock is hoisted regardless).
import ExplorePage from "@/app/explore/ExplorePage";
import { DEFAULT_DISCOVER_FILTERS } from "@peasant-labs/fairtrade/commons";

const fixtures = loadSessionPageOrchestrationFixtures();

// The page the scenario has most recently asked for. A search-text change keeps
// it, so the request key moves while the message does not.
let currentPage = 1;
let currentQuery = "";

const pageRow = (page: number) =>
  asTranscriptListRow({
    transcript: makeTranscriptFixture({ id: `page-${page}` }),
    owner: profileOwner({ id: "user-ada", github_username: "ada" }),
    tags: [], shares: [], attestations: [],
  });

// One stable response object per data id, mirroring TanStack keeping a cached
// object reference across renders.
const dataObjects = new Map<string, TranscriptListResponse>(
  Object.entries(fixtures.data).map(([id, value]) => [
    id,
    { transcripts: [pageRow(value.page)], total: value.total, agent_total: 0, page: value.page, per_page: value.limit, next_items: [] },
  ]),
);

function buildQueryReturn(query: OrchestrationQuery) {
  return {
    data: query.dataId == null ? null : dataObjects.get(query.dataId)!,
    isLoading: query.isLoading,
    isFetching: query.isFetching,
    isPlaceholderData: query.isPlaceholderData,
    isError: query.isError,
    error: query.isError ? new Error("network unavailable") : null,
    refetch: h.refetch,
  };
}

function assertStep(step: OrchestrationStep): void {
  const expectation = step.expect;
  // Names the step in every message: these scenarios run several phases inside
  // one test, so a bare assertion failure would not say which phase broke.
  const location = step.name;

  const alerts = screen.queryAllByRole("alert");
  expect(alerts.length > 0).toBe(expectation.alert);

  if (expectation.status != null) {
    expect(screen.getByTestId("session-list-status").textContent).toBe(expectation.status);
  }

  if (expectation.visibleLoading != null) {
    const loadingCue = screen.queryByTestId("session-list-loading");
    if (expectation.visibleLoading) {
      expect(loadingCue, `${location}: visible loading cue`).not.toBeNull();
      // The cue must be a visible, sighted-user affordance, not a screen-reader
      // only region, and must carry the concise loading text.
      expect(loadingCue!.className).not.toContain("sr-only");
      expect(loadingCue!.textContent).toContain("loading page");
    } else {
      expect(loadingCue).toBeNull();
    }
  }

  if (expectation.renders === "explore") {
    const results = screen.getByTestId("session-list-results");
    expect(screen.getByTestId("discover-list").getAttribute("data-rows")).toBe(`page-${expectation.displayedPage}`);
    if (expectation.ariaBusy != null) {
      expect(results.getAttribute("aria-busy")).toBe(String(expectation.ariaBusy));
    }
  } else if (expectation.renders === "errorSurface") {
    expect(screen.queryByTestId("session-list-results")).toBeNull();
    expect(screen.queryByTestId("discover-list")).toBeNull();
    expect(screen.getByText("the transcripts could not be loaded")).toBeInTheDocument();
    // The actionable body, not merely the heading: a panel that lost its
    // message would still carry the title. It offers the retry in plain
    // words, never the internal path it was asked of, and leaves out a
    // reason that only restates the heading.
    const panel = screen.getAllByRole("alert")[0];
    const text = (panel.textContent ?? "").replace(/\s+/g, " ");
    expect(text).not.toContain(TRANSCRIPT_LIST_ENDPOINT);
    expect(text).toContain("retry now, or come back in a few minutes.");
    expect(text).not.toContain("network unavailable");
    // The retry says only "retry", as the home page's does: the page number
    // is the request's business, not the reader's.
    expect(
      screen.getByRole("button", { name: /^retry(ing)?$/ }),
    ).toBeInTheDocument();
  } else {
    expect(screen.queryByTestId("session-list-results")).toBeNull();
    expect(screen.queryByTestId("discover-list")).toBeNull();
    expect(screen.queryAllByRole("alert").length).toBe(0);
  }

  if (expectation.retryLabel !== undefined || expectation.retryBusy !== undefined) {
    const retry = screen.getByRole("button", { name: /^retry(ing)?$/ });
    if (expectation.retryLabel !== undefined) {
      expect((retry.textContent ?? "").trim(), `${location}: retry label`).toBe(
        expectation.retryLabel,
      );
    }
    if (expectation.retryBusy !== undefined) {
      expect(retry.getAttribute("aria-disabled"), `${location}: retry busy`).toBe(
        expectation.retryBusy ? "true" : null,
      );
      // Never a real `disabled`: it would hand focus back to the document and
      // not return it, so the reader who pressed would lose their place.
      expect(retry.hasAttribute("disabled"), `${location}: retry not truly disabled`).toBe(
        false,
      );
      if (expectation.retryBusy) {
        // Busy REFUSES the press rather than merely announcing it.
        const before = h.refetch.mock.calls.length;
        act(() => {
          fireEvent.click(retry);
        });
        expect(h.refetch.mock.calls.length, `${location}: busy press refused`).toBe(before);
      }
    }
  }

  if (step.action === "clickRetry") {
    const retry = screen.getByRole("button", { name: /retry/i });
    act(() => {
      fireEvent.click(retry);
    });
    if (expectation.refetchCalled) {
      expect(h.refetch).toHaveBeenCalled();
    }
  }
}

afterEach(() => {
  cleanup();
  h.query.current = null;
  h.onFiltersChange.current = null;
  currentPage = 1;
  currentQuery = "";
  h.refetch.mockReset();
});

describe("mounted / session page orchestration", () => {
  for (const scenario of fixtures.scenarios) {
    it(scenario.name, () => {
      let rerenderPage: ReturnType<typeof render>["rerender"] | null = null;

      scenario.steps.forEach((step, index) => {
        h.query.current = buildQueryReturn(step.query);
        h.refetch.mockClear();

        if (index === 0) {
          const view = render(<ExplorePage />);
          rerenderPage = view.rerender;
        } else if (step.setFiltersQuery != null) {
          // Same page, different search text: the request key changes while the
          // failure message stays word-for-word identical, which is the only
          // pair that can tell a memory keyed on its REQUEST from one keyed on
          // its text. During an outage this is the ordinary case.
          const query = step.setFiltersQuery;
          // The surface must be one that OFFERS the control. When the branch is
          // the full error panel or the skeleton, the list is unmounted and an
          // optional call would do nothing while the step still asserted, so a
          // filter change that could not be delivered has to fail here.
          expect(
            h.onFiltersChange.current,
            `${step.name}: the rendered surface offers no filter control, so this step's change could not be delivered`,
          ).not.toBeNull();
          currentQuery = query;
          act(() => {
            h.onFiltersChange.current!({
              ...DEFAULT_DISCOVER_FILTERS,
              query,
              page: currentPage,
            });
          });
        } else if (step.setFiltersPage != null) {
          const page = step.setFiltersPage;
          currentPage = page;
          // Carries the search text rather than resetting it: the loader
          // refuses a step that changes both axes, and a harness that silently
          // reset one would defeat that rule from below.
          expect(
            h.onFiltersChange.current,
            `${step.name}: the rendered surface offers no filter control, so this step's change could not be delivered`,
          ).not.toBeNull();
          act(() => {
            h.onFiltersChange.current!({
              ...DEFAULT_DISCOVER_FILTERS,
              query: currentQuery,
              page,
            });
          });
        } else {
          act(() => {
            rerenderPage?.(<ExplorePage />);
          });
        }

        assertStep(step);
      });
    });
  }
});

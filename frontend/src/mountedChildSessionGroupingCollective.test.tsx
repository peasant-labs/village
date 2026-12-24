import { cleanup, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { act } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { formatCount, providerDisplayName } from "@/lib/ft-ui";
import { makeTranscriptFixture } from "@/test/transcriptRowFixture";
import type { GroupTranscript, UserGroupShare } from "@/lib/types";
import {
  installGroupRouteREST,
  renderGroupDetailRoute,
  type RecordedGroupRequest,
} from "@/test/mountedGroupRoute";
import {
  assertDisclosures,
  chippedParentIDs,
  disclosureFor,
  expandDisclosure,
  flush,
  linkedIDs,
} from "@/test/childSessionDom";
import {
  loadChildSessionGroupingFixtures,
  type ChildSessionGroupingCase,
  type ChildSessionRow,
  type ChildSessionSurface,
} from "@/test/childSessionGroupingFixtures";
import { profileOwner } from "@/test/publicOwnerFixture";
import { resolvedParentTranscriptIDs } from "@/test/parentTranscriptFixture";
import { CollectiveLibraryTestId } from "@/components/group/collectiveLibraryTestId";

/**
 * Mounted evidence for a session that another session started, on the REAL
 * collective routes, with only HTTP controlled.
 *
 *   /collectives/{id}              a collective's contributions, read as a list and
 *                             read by repository; the owner's review queue of a
 *                             curated collective; and a member's own
 *                             contributions to it.
 *
 * These lists do not agree on what a row IS -- a transcript list draws an
 * anchor, a review queue draws a queue item with its own approve and reject
 * actions, a person's contributions draw an unshare action -- so each is read here through its own row reader while the
 * expectations, the labels and the fold itself come from the ONE corpus in
 * src/testdata/child-session-grouping.yaml, shared with the discovery, home,
 * project and library surfaces in src/mountedChildSessionGrouping.test.tsx.
 *
 * Beyond the fold, these are the assertions the collective surfaces owe on
 * their own account: a browse row still states every column its dropped table
 * stated, the owner's select-everything control reaches a folded row, a
 * repository's rows still state the model and the branch they ran on, and a
 * revealed submission can still be approved.
 */

vi.mock("next/navigation", () => ({
  useRouter: () => ({
    push: vi.fn(),
    replace: vi.fn(),
    refresh: vi.fn(),
    back: vi.fn(),
    forward: vi.fn(),
    prefetch: vi.fn(),
  }),
  usePathname: () => "/",
  useSearchParams: () => new URLSearchParams(),
}));

function library(): HTMLElement { const element = document.querySelector<HTMLElement>(`[data-testid="${CollectiveLibraryTestId.Library.wire}"]`); if (!element) throw new Error("the real collective page did not mount its transcript library"); return element; }

const fixtures = loadChildSessionGroupingFixtures();

function casesFor(surface: ChildSessionSurface): ChildSessionGroupingCase[] {
  return fixtures.cases.filter((testCase) => testCase.surfaces.includes(surface));
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  globalThis.localStorage?.clear();
});

// ── the wire rows a case's transcripts arrive as ─────────────────────────────

const GROUP_ID = "collective-1";
/** The signed-in person for every case here. The collective surfaces are
 *  membership-gated, so a viewer is always named. */
const VIEWER = "ada";
/** One remote across every row, so the repository view draws ONE repository and
 *  what is asserted there is the fold inside it. A session and the sessions it
 *  starts share a working tree, so one remote is also the realistic case. */
const REPO_REMOTE = "github.com/ada/commons";

/**
 * Published times descending with the row's position, so the corpus order IS
 * the order the collective's own most-recent-first repository grouping
 * produces. Without this the repository view would reorder the rows and the
 * expectations would be asserting the sort rather than the fold.
 */
const PUBLISHED_BASE = Date.UTC(2026, 7, 20, 12, 0, 0);

function publishedAt(index: number): string {
  return new Date(PUBLISHED_BASE - index * 60_000).toISOString();
}

/** The date a row states, written from the same Intl request the design system
 *  makes of every date in this app -- stated here independently, so dropping
 *  the date from a row fails rather than agreeing with itself. */
function expectedDate(index: number): string {
  return new Date(publishedAt(index)).toLocaleDateString("en-US", {
    month: "short",
    day: "numeric",
    year: "numeric",
  });
}

/** Turns and tokens vary by row, so an assertion cannot pass on a list that
 *  states one row's numbers against every row. */
function expectedTurns(index: number): number {
  return 3 + index;
}

function tokenCount(index: number): number {
  return 1000 * (index + 1) + 500;
}

/** What {@link tokenCount} reads as once the list has shortened it. */
/** The tokens as the row states them: fairtrade's shared count formatter. */
function expectedTokens(index: number): string {
  return `${formatCount(tokenCount(index))} tok`;
}

const ROW_TITLE = (row: ChildSessionRow) => `Session ${row.name}`;
const ROW_PROVIDER = "claude-code";
const ROW_MODEL_NAME = "sonnet-4-5";
/** {@link ROW_MODEL_NAME} as the list writes it out. */
const EXPECTED_MODEL = "Sonnet 4.5";
const ROW_BRANCH = "main";

/** The parent the server resolves for a row, within that row's owner, over
 *  the rows one response carries. */
function resolvedParent(row: ChildSessionRow, rows: readonly ChildSessionRow[]): string | null {
  return (
    resolvedParentTranscriptIDs(
      rows.map((r) => ({ id: r.name, ownerID: r.ownerID, localID: r.localID, parentSessionID: r.parentSessionID })),
    ).get(row.name) ?? null
  );
}

function groupTranscript(row: ChildSessionRow, index: number, rows: readonly ChildSessionRow[]): GroupTranscript {
  return {
    ...makeTranscriptFixture({
      id: row.name,
      local_id: row.localID,
      parent_session_id: row.parentSessionID,
      parent_transcript_id: resolvedParent(row, rows),
      title: ROW_TITLE(row),
      model_provider: ROW_PROVIDER,
      model_name: ROW_MODEL_NAME,
      turn_count: expectedTurns(index),
      conversation_turn_count: null,
      displayed_turn_count: expectedTurns(index),
      token_count: tokenCount(index),
      published_at: publishedAt(index),
      git_branch: ROW_BRANCH,
      git_remote: REPO_REMOTE,
      project_remote_label: "github.com:ada/commons",
    }),
    // The contract narrows these to closed sets; the shared fixture types them as strings.
    license_id: null,
    outcome: null,
    source_format: null,
    subagents: null,
    owner: profileOwner({ id: row.ownerID, github_username: row.ownerID }),
    pull_requests: { count: 0, recent: [] },
    contributed_at: publishedAt(index),
  };
}

function myShare(row: ChildSessionRow, index: number, rows: readonly ChildSessionRow[]): UserGroupShare {
  return {
    id: row.name,
    owner: profileOwner({ id: row.ownerID, github_username: row.ownerID }),
    local_id: row.localID,
    parent_session_id: row.parentSessionID,
    parent_transcript_id: resolvedParent(row, rows),
    title: ROW_TITLE(row),
    model_provider: ROW_PROVIDER,
    model_name: ROW_MODEL_NAME,
    visibility: "shared",
    published_at: publishedAt(index),
    turn_count: expectedTurns(index),
    conversation_turn_count: null,
    displayed_turn_count: expectedTurns(index),
    tokens_in: null,
    tokens_out: null,
    status: "approved",
    shared_at: publishedAt(index),
  };
}

// ── the collective's contributions, read as a list ───────────────────────────

/** The row one transcript is drawn into, found by the row-wide link the list
 *  puts over it. */
function browseRowFor(row: ChildSessionRow): HTMLElement {
  const anchor = document.querySelector<HTMLAnchorElement>(
    `a[aria-label="open transcript ${ROW_TITLE(row)}"]`,
  );
  if (anchor == null) throw new Error(`${row.name} is not drawn on the collective's browse list`);
  return anchor.parentElement!;
}

/** The selection box on one row, root or folded. */
function selectionBoxFor(row: ChildSessionRow): HTMLInputElement {
  return within(browseRowFor(row)).getByRole("checkbox", {
    name: `select transcript ${ROW_TITLE(row)}`,
  }) as HTMLInputElement;
}

async function renderCollectiveDetail(
  fixtureRows: ChildSessionRow[],
  extra: Partial<Parameters<typeof installGroupRouteREST>[0]> = {},
): Promise<RecordedGroupRequest[]> {
  const requests = installGroupRouteREST({
    viewer: VIEWER,
    groupId: GROUP_ID,
    groupName: "commons",
    role: "owner",
    transcripts: fixtureRows.map(groupTranscript),
    ...extra,
  });
  await renderGroupDetailRoute(GROUP_ID);
  await flush();
  if (fixtureRows.length > 0) await userEvent.click(await screen.findByTestId(CollectiveLibraryTestId.DisclosureToggle.wire));
  return requests;
}

describe("a collective's contributions read a started session under the session that started it", () => {
  for (const testCase of casesFor("collective-browse")) {
    it(testCase.name, async () => {
      await renderCollectiveDetail(testCase.rows);
      await waitFor(() => expect(linkedIDs(library()).length).toBeGreaterThan(0));

      // The visible table draws the same rows with its own controls, so the
      // controls are counted inside the library only.
      await assertDisclosures(testCase, library(), testCase.expectedRootRows, linkedIDs, library());
    });
  }

  it("states every column the dropped table stated, on a row and on a folded row alike", async () => {
    const testCase = fixtures.cases.find(
      (c) => c.name === "a-collectives-contributions-read-a-started-session-under-its-starter",
    )!;
    await renderCollectiveDetail(testCase.rows);
    await waitFor(() => expect(linkedIDs(library()).length).toBeGreaterThan(0));

    // Reveal the folded rows, so a folded row is held to the same columns as a
    // row that kept its place. A row that lost its columns on the way into a
    // group would be a worse row for having been folded.
    const group = testCase.expectedGroups[0];
    const { chip, toggle } = disclosureFor(group.parent, library());
    await expandDisclosure(toggle, chip);

    for (const [index, row] of testCase.rows.entries()) {
      const rowElement = browseRowFor(row);
      const text = rowElement.textContent ?? "";
      const where = `${row.name}: the collective's browse row`;
      expect(text, `${where} states its title`).toContain(ROW_TITLE(row));
      expect(text, `${where} states who contributed it`).toContain(row.ownerID);
      expect(text, `${where} states the provider`).toContain(providerDisplayName(ROW_PROVIDER));
      expect(text, `${where} states the turns`).toContain(`${expectedTurns(index)} turns`);
      expect(text, `${where} states the tokens`).toContain(expectedTokens(index));
      expect(text, `${where} states the date`).toContain(expectedDate(index));

      // The row opens the transcript, and the handle leads to that person's
      // library -- the app's own way from a collective into a contributor's
      // work.
      expect(
        rowElement.querySelector('a[aria-label^="open transcript"]')!.getAttribute("href"),
        `${where} links to the transcript`,
      ).toBe(`/transcripts/${row.name}?in=collective:${GROUP_ID}`);
      expect(
        rowElement.querySelector(`a[href="/users/${row.ownerID}"]`),
        `${where} links the contributor's handle`,
      ).not.toBeNull();
    }
  });

  it("lets the owner pick out a folded row, exactly like a row that kept its place", async () => {
    const testCase = fixtures.cases.find(
      (c) => c.name === "a-collectives-contributions-read-a-started-session-under-its-starter",
    )!;
    await renderCollectiveDetail(testCase.rows);
    await waitFor(() => expect(linkedIDs(library()).length).toBeGreaterThan(0));

    const group = testCase.expectedGroups[0];
    const { chip, toggle } = disclosureFor(group.parent, library());
    await expandDisclosure(toggle, chip);

    const foldedRow = testCase.rows.find((row) => row.name === group.children[0])!;
    const box = selectionBoxFor(foldedRow);
    expect(box.checked, `${foldedRow.name} starts unpicked`).toBe(false);

    await act(async () => {
      await userEvent.click(box);
    });
    await flush();

    expect(selectionBoxFor(foldedRow).checked, `${foldedRow.name} is picked out`).toBe(true);
    // The page reports the picked-out rows, which is what the remove action
    // then acts on; a box that ticked without joining the set would remove
    // nothing.
    expect(document.body.textContent, "the page counts the picked-out row").toContain("remove selected (1)");
  });

  it("ticks every row on the page with one control, folded rows included", async () => {
    const testCase = fixtures.cases.find(
      (c) => c.name === "a-collectives-contributions-read-a-started-session-under-its-starter",
    )!;
    const requests = await renderCollectiveDetail(testCase.rows);
    await waitFor(() => expect(linkedIDs(library()).length).toBeGreaterThan(0));

    const group = testCase.expectedGroups[0];
    const { chip, toggle } = disclosureFor(group.parent, library());
    await expandDisclosure(toggle, chip);

    const selectAll = screen.getByRole("checkbox", {
      name: "select all",
    });
    await act(async () => {
      await userEvent.click(selectAll);
    });
    await flush();

    // "Select everything" means everything the page holds. A folded row that
    // stayed unpicked here would be silently left behind by a remove the owner
    // believed covered the page -- which is the regression this asserts.
    for (const row of testCase.rows) {
      expect(
        selectionBoxFor(row).checked,
        `${row.name} is picked out by the select-everything control`,
      ).toBe(true);
    }
    expect(document.body.textContent, "the page counts every row on it").toContain(
      `remove selected (${testCase.rows.length})`,
    );
    await userEvent.click(screen.getByRole("button", { name: `remove selected (${testCase.rows.length})` }));
    expect(requests.filter((request) => request.method === "DELETE")).toEqual([]);
    await userEvent.click(screen.getByRole("button", { name: "yes" }));
    await waitFor(() => expect(requests.filter((request) => request.method === "DELETE").map((request) => new URL(request.url).pathname)).toEqual(testCase.rows.map((row) => `/api/v1/collectives/${GROUP_ID}/transcripts/${row.name}`)));
  });
});

// ── the collective's transcripts table ───────────────────────────────────────

/** The transcripts table the collective page shows first. */
function transcriptsTable(): HTMLElement {
  // The page draws exactly one collective transcripts table; read it by its
  // structure so the query does not restate the caption copy.
  const tables = document.querySelectorAll<HTMLElement>("table.on-ctable");
  expect(tables).toHaveLength(1);
  return tables[0]!;
}

/** The pager's range line under the transcripts table. */
function pagerStatus(): string {
  const status = transcriptsTable().closest(".on-section")?.querySelector('[role="status"]');
  if (status == null) throw new Error("the transcripts table has no pager status");
  return status.textContent ?? "";
}

/** The rows the table draws for a session that started nothing or for a root,
 *  by the transcript each links to, in order. A child row is not among them. */
function tableRootIDs(): string[] {
  return [...transcriptsTable().querySelectorAll<HTMLTableRowElement>("tbody tr:not([data-child-of])")]
    .map((row) => row.querySelector("a.is-title")?.getAttribute("href"))
    .filter((href): href is string => href != null)
    .map((href) => href.replace("/transcripts/", "").split("?")[0]!);
}

/** The child rows the table draws under one root, in order. */
function tableChildIDs(rootID: string): string[] {
  return [...transcriptsTable().querySelectorAll<HTMLTableRowElement>(`tr[data-child-of="${rootID}"]`)].map(
    (row) => row.querySelector("a.is-title")!.getAttribute("href")!.replace("/transcripts/", "").split("?")[0]!,
  );
}

describe("the collective's transcripts table reads a started session under the session that started it", () => {
  for (const testCase of casesFor("collective-table")) {
    it(testCase.name, async () => {
      await renderCollectiveDetail(testCase.rows);
      await waitFor(() => expect(linkedIDs(transcriptsTable()).length).toBeGreaterThan(0));

      // A started session is a row of this table, under its root, drawn only
      // once the root's control is opened. Each control is the shared one.
      expect(tableRootIDs(), `${testCase.name}: the rows on screen, in order`).toEqual(testCase.expectedRootRows);
      const shown = testCase.expectedGroups.filter((group) => testCase.expectedRootRows.includes(group.parent));
      expect(chippedParentIDs(transcriptsTable())).toEqual(shown.map((group) => group.parent).sort());
      for (const group of shown) {
        const { toggle, label } = disclosureFor(group.parent, transcriptsTable());
        expect(label.textContent).toBe(group.label);
        expect(toggle.getAttribute("aria-expanded")).toBe("false");
        expect(tableChildIDs(group.parent)).toEqual([]);
        await act(async () => {
          await userEvent.click(toggle);
        });
        await flush();
        expect(toggle.getAttribute("aria-expanded")).toBe("true");
        expect(label.textContent).toBe(group.label);
        expect(tableChildIDs(group.parent), `${testCase.name}: the rows under ${group.parent}, in server order`).toEqual(group.children);
        expect(document.getElementById(toggle.getAttribute("aria-controls")!)?.getAttribute("data-child-of")).toBe(group.parent);
      }
    });
  }

  it("counts root sessions in the pager's range, not the rows drawn", async () => {
    const testCase = fixtures.cases.find(
      (c) => c.name === "a-collectives-contributions-read-a-started-session-under-its-starter",
    )!;
    await renderCollectiveDetail(testCase.rows);
    await waitFor(() => expect(linkedIDs(transcriptsTable()).length).toBeGreaterThan(0));

    const roots = testCase.expectedRootRows.length;
    expect(pagerStatus()).toBe(`showing 1 to ${roots} of ${roots}`);
  });

  it("states the page's range against a collective larger than the page", async () => {
    const testCase = fixtures.cases.find(
      (c) => c.name === "a-collectives-contributions-read-a-started-session-under-its-starter",
    )!;
    await renderCollectiveDetail(testCase.rows, { totalRootTranscripts: 30 });
    await waitFor(() => expect(linkedIDs(transcriptsTable()).length).toBeGreaterThan(0));

    expect(pagerStatus()).toBe(`showing 1 to ${testCase.expectedRootRows.length} of 30`);
  });

  it("opens a revealed session from the collective", async () => {
    const testCase = fixtures.cases.find(
      (c) => c.name === "a-collectives-contributions-read-a-started-session-under-its-starter",
    )!;
    await renderCollectiveDetail(testCase.rows);
    await waitFor(() => expect(linkedIDs(transcriptsTable()).length).toBeGreaterThan(0));

    const group = testCase.expectedGroups[0];
    const { toggle, label } = disclosureFor(group.parent, transcriptsTable());
    // In a table cell the control states only its count: no trailing
    // show/hide hint. The shared control keeps the label on one line and
    // carries its full text in `title`, which it sets only for a plain string.
    expect(toggle.textContent?.trim()).toBe(label.textContent?.trim());
    expect(label.getAttribute("title")).toBe(label.textContent);
    await act(async () => {
      await userEvent.click(toggle);
    });
    await flush();
    for (const child of group.children) {
      expect(
        transcriptsTable().querySelector(`tr[data-child-of="${group.parent}"] a[href="/transcripts/${child}?in=collective:${GROUP_ID}"]`),
        `${child} opens in the collective`,
      ).not.toBeNull();
    }
  });
});

// ── the same contributions, read by repository ───────────────────────────────

/** Switches the collective's browse panel to its repository view. */
async function showRepositories(): Promise<void> {
  await act(async () => {
    await userEvent.click(screen.getByRole("button", { name: "repos" }));
  });
  await flush();
}

describe("a repository's rows read a started session under the session that started it", () => {
  for (const testCase of casesFor("collective-repos")) {
    it(testCase.name, async () => {
      await renderCollectiveDetail(testCase.rows);
      await waitFor(() => expect(linkedIDs(library()).length).toBeGreaterThan(0));
      await showRepositories();

      await assertDisclosures(testCase, library(), testCase.expectedRootRows, linkedIDs, library());
    });
  }

  it("states the model, the branch and the date under a repository", async () => {
    const testCase = fixtures.cases.find(
      (c) => c.name === "a-collectives-contributions-read-a-started-session-under-its-starter",
    )!;
    await renderCollectiveDetail(testCase.rows);
    await waitFor(() => expect(linkedIDs(library()).length).toBeGreaterThan(0));
    await showRepositories();

    const repositoryLink = within(library()).getByRole("link", { name: "open repository" });
    expect(repositoryLink.closest("button, [role='button']")).toBeNull();
    const repositoryToggle = within(repositoryLink.parentElement!).getByRole("button");
    expect(repositoryToggle).toHaveAttribute("aria-expanded", "true");
    repositoryToggle.focus();
    await userEvent.keyboard("{Enter}");
    expect(repositoryToggle).toHaveAttribute("aria-expanded", "false");
    expect(repositoryLink).toHaveAttribute("href", `https://${REPO_REMOTE}`);
    await userEvent.keyboard(" ");
    expect(repositoryToggle).toHaveAttribute("aria-expanded", "true");

    const group = testCase.expectedGroups[0];
    const { chip, toggle } = disclosureFor(group.parent, library());
    await expandDisclosure(toggle, chip);

    for (const [index, row] of testCase.rows.entries()) {
      const text = browseRowFor(row).textContent ?? "";
      const where = `${row.name}: the row under its repository`;
      expect(text, `${where} states its title`).toContain(ROW_TITLE(row));
      expect(text, `${where} states which model ran`).toContain(EXPECTED_MODEL);
      expect(text, `${where} states the branch`).toContain(ROW_BRANCH);
      expect(text, `${where} states the date`).toContain(expectedDate(index));
    }
  });
});

// ── a member's own contributions to a collective ─────────────────────────────

describe("your contributions read a started contribution under the one that started it", () => {
  for (const testCase of casesFor("my-contributions")) {
    it(testCase.name, async () => {
      await renderCollectiveDetail([], {
        role: "member",
        transcripts: [],
        myShares: testCase.rows.map(myShare),
      });
      await waitFor(() => expect(linkedIDs(library()).length).toBeGreaterThan(0));

      // The collective holds no browsable contributions here; the controls
      // are still read inside the library, the list under test.
      await assertDisclosures(testCase, library(), testCase.expectedRootRows, linkedIDs, library());
    });
  }

  it("keeps the unshare action on a revealed contribution", async () => {
    const testCase = fixtures.cases.find(
      (c) => c.name === "your-contributions-read-a-started-contribution-under-its-starter",
    )!;
    const requests = await renderCollectiveDetail([], {
      role: "member",
      transcripts: [],
      myShares: testCase.rows.map(myShare),
    });
    await waitFor(() => expect(linkedIDs(library()).length).toBeGreaterThan(0));

    const group = testCase.expectedGroups[0];
    const { chip, toggle } = disclosureFor(group.parent, library());
    const revealed = await expandDisclosure(toggle, chip);

    expect(linkedIDs(revealed), "the revealed contribution").toEqual(group.children);
    expect(
      within(revealed).getAllByTitle("withdraw contribution"),
      "a revealed contribution can still be taken back",
    ).toHaveLength(group.children.length);
    await userEvent.click(within(revealed).getAllByTitle("withdraw contribution")[0]);
    await waitFor(() => expect(requests.filter((request) => request.method === "DELETE").map((request) => new URL(request.url).pathname)).toEqual([`/api/v1/transcripts/${group.children[0]}/share/${GROUP_ID}`]));
    await waitFor(() => expect(linkedIDs(library())).not.toContain(group.children[0]));
  });
});

// ── the transcript groups' toolbar ───────────────────────────────────────────

describe("the transcript groups' one toolbar", () => {
  it("lists or groups by repository, filters by contributor, and picks rows out only in the list", async () => {
    const testCase = casesFor("collective-repos")[0];
    await renderCollectiveDetail(testCase.rows);
    await waitFor(() => expect(linkedIDs(library()).length).toBeGreaterThan(0));

    const tools = within(library()).getByRole("group", { name: "view and select transcripts" });
    const views = within(tools).getByRole("group", { name: "show transcripts as" });
    expect(within(views).getByRole("button", { name: "list" })).toHaveAttribute("aria-pressed", "true");
    expect(within(views).getByRole("button", { name: "repos" })).toHaveAttribute("aria-pressed", "false");
    // The contributor filter is fairtrade's select, not a bare native one.
    const contributor = within(tools).getByRole("combobox", { name: "filter transcripts by contributor" });
    expect(contributor).toHaveClass("select");
    expect(contributor.closest(".select-wrap")).not.toBeNull();
    // The owner picks rows out of the list.
    expect(within(tools).getByRole("checkbox", { name: "select all" })).toBeInTheDocument();
    // Every row here is shared with this collective, so no row says so again.
    expect(library().querySelector(".vc-eye")).toBeNull();

    await showRepositories();
    expect(within(views).getByRole("button", { name: "repos" })).toHaveAttribute("aria-pressed", "true");
    // Grouped by repository, rows carry no boxes, so there is nothing to select.
    expect(within(tools).queryByRole("checkbox", { name: "select all" })).toBeNull();
    expect(library().querySelector(".vc-eye")).toBeNull();
  });
});

import { cleanup, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { act } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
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
import { CollectiveHeadLabel, CollectivePageTestId } from "@/components/collective/page/collectiveHeadLabel";
import { WithdrawLabel } from "@/components/collective/page/withdrawLabel";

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
 * their own account: the owner's select-everything control reaches a folded row, a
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

/** The collective's one list, whatever it shows now. */
function list(): HTMLElement {
  return screen.getByTestId(CollectivePageTestId.List.wire);
}

/** The viewer's own transcripts in the collective. */
function yours(): HTMLElement {
  return screen.getByTestId(CollectivePageTestId.Yours.wire);
}

/** Every path the page sent a removal to, in order. */
function deletedPaths(requests: RecordedGroupRequest[]): string[] {
  return requests.filter((request) => request.method === "DELETE").map((request) => new URL(request.url).pathname);
}

/** Where one of the viewer's own transcripts is taken back from the collective. */
function button(inside: HTMLElement, name: string): HTMLElement {
  return within(inside).getByRole("button", { name });
}

function withdrawalPath(transcriptID: string): string {
  return `/api/v1/transcripts/${transcriptID}/share/${GROUP_ID}`;
}

/** Picks one choice in the list's "show" menu. */
async function show(choice: string): Promise<void> {
  await userEvent.click(within(list()).getByRole("button", { name: /^show/ }));
  await userEvent.click(await screen.findByRole("radio", { name: choice }));
  await flush();
}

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

/** The selection box on one row of the table, root or folded. */
function selectionBoxFor(row: ChildSessionRow): HTMLInputElement {
  return within(list()).getByRole("checkbox", { name: `select ${ROW_TITLE(row)}` }) as HTMLInputElement;
}

/** The owner's removal, opened from the head's menu. */
async function startRemoving(): Promise<void> {
  await userEvent.click(screen.getByRole("button", { name: CollectiveHeadLabel.More.wire }));
  await userEvent.click(await screen.findByRole("menuitem", { name: "remove transcripts" }));
  await flush();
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
  return requests;
}

describe("the owner's removal reaches a started session under the session that started it", () => {
  it("lets the owner pick out a folded row, exactly like a row that kept its place", async () => {
    const testCase = fixtures.cases.find(
      (c) => c.name === "a-collectives-contributions-read-a-started-session-under-its-starter",
    )!;
    await renderCollectiveDetail(testCase.rows);
    await waitFor(() => expect(linkedIDs(list()).length).toBeGreaterThan(0));
    await startRemoving();

    const group = testCase.expectedGroups[0];
    await userEvent.click(disclosureFor(group.parent, list()).toggle);
    await flush();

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
    expect(within(list()).getByRole("button", { name: "remove 1 from here" }), "the page counts the picked-out row").toBeEnabled();
  });

  it("ticks every row on the page with one control, folded rows included", async () => {
    const testCase = fixtures.cases.find(
      (c) => c.name === "a-collectives-contributions-read-a-started-session-under-its-starter",
    )!;
    const requests = await renderCollectiveDetail(testCase.rows);
    await waitFor(() => expect(linkedIDs(list()).length).toBeGreaterThan(0));
    await startRemoving();

    const group = testCase.expectedGroups[0];
    await userEvent.click(disclosureFor(group.parent, list()).toggle);
    await flush();

    const selectAll = screen.getByRole("checkbox", {
      name: "select all on this page",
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
    await userEvent.click(screen.getByRole("button", { name: `remove ${testCase.rows.length} from here` }));
    expect(deletedPaths(requests)).toEqual([]);
    await userEvent.click(screen.getByRole("button", { name: "yes" }));
    await waitFor(() => expect(deletedPaths(requests)).toEqual(testCase.rows.map((row) => `/api/v1/collectives/${GROUP_ID}/transcripts/${row.name}`)));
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
  const status = list().querySelector('.on-pager [role="status"]');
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

describe("a repository's rows read a started session under the session that started it", () => {
  for (const testCase of casesFor("collective-repos")) {
    it(testCase.name, async () => {
      await renderCollectiveDetail(testCase.rows);
      await waitFor(() => expect(linkedIDs(list()).length).toBeGreaterThan(0));
      await show("repository");

      await assertDisclosures(testCase, list(), testCase.expectedRootRows, linkedIDs, list());
    });
  }

  it("states the model, the branch and the date under a repository", async () => {
    const testCase = fixtures.cases.find(
      (c) => c.name === "a-collectives-contributions-read-a-started-session-under-its-starter",
    )!;
    await renderCollectiveDetail(testCase.rows);
    await waitFor(() => expect(linkedIDs(list()).length).toBeGreaterThan(0));
    await show("repository");

    const repositoryLink = within(list()).getByRole("link", { name: "open repository" });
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
    const { chip, toggle } = disclosureFor(group.parent, list());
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
      await waitFor(() => expect(linkedIDs(yours()).length).toBeGreaterThan(0));

      // The collective holds no browsable contributions here; the controls
      // are still read inside the viewer's own list, the one under test.
      await assertDisclosures(testCase, yours(), testCase.expectedRootRows, linkedIDs, yours());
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
    await waitFor(() => expect(linkedIDs(yours()).length).toBeGreaterThan(0));

    const group = testCase.expectedGroups[0];
    const { chip, toggle } = disclosureFor(group.parent, yours());
    const revealed = await expandDisclosure(toggle, chip);

    expect(linkedIDs(revealed), "the revealed contribution").toEqual(group.children);
    expect(
      within(revealed).getAllByRole("button", { name: /^withdraw / }),
      "a revealed contribution can still be taken back",
    ).toHaveLength(group.children.length);
    await userEvent.click(within(revealed).getAllByRole("button", { name: /^withdraw / })[0]);
    await userEvent.click(button(revealed, WithdrawLabel.Yes.wire));
    await waitFor(() => expect(deletedPaths(requests)).toEqual([withdrawalPath(group.children[0])]));
    await waitFor(() => expect(linkedIDs(yours())).not.toContain(group.children[0]));
  });
});

// ── the list's one menu ──────────────────────────────────────────────────────

describe("the collective list's one menu", () => {
  /** Two people's rows, and the viewer's own transcripts in the collective. */
  const rows: ChildSessionRow[] = [
    { ...fixtures.cases[0].rows[0], name: "of-bea", localID: "of-bea", parentSessionID: null, ownerID: "bea" },
    { ...fixtures.cases[0].rows[0], name: "of-cal", localID: "of-cal", parentSessionID: null, ownerID: "cal" },
    { ...fixtures.cases[0].rows[0], name: "of-ada", localID: "of-ada", parentSessionID: null, ownerID: `user-${VIEWER}` },
  ];
  const choices = () => within(screen.getByRole("radiogroup", { name: "published by" })).getAllByRole("radio").map((radio) => radio.closest("label")?.textContent);

  it("narrows the page to one person and says the page is all it covers", async () => {
    await renderCollectiveDetail(rows, { myShares: [myShare(rows[2], 2, rows)], totalRootTranscripts: 30 });
    await userEvent.click(within(list()).getByRole("button", { name: /^show/ }));
    expect(choices(), "the viewer is 'you' and is not listed a second time").toEqual(["everyone", "you", "@bea", "@cal"]);

    await userEvent.click(screen.getByRole("radio", { name: "@bea" }));
    await flush();
    expect(tableRootIDs()).toEqual(["of-bea"]);
    expect(pagerStatus()).toBe("1 by @bea on this page");
  });

  it("shows the viewer their own transcripts, those that wait included, and takes one back", async () => {
    const own = [myShare(rows[2], 2, rows), { ...myShare(rows[0], 0, rows), id: "waits", local_id: "waits", title: "Session waits", status: "pending" as const }];
    const requests = await renderCollectiveDetail(rows, { myShares: own });
    await show("you");

    expect(screen.queryByRole("table")).toBeNull();
    expect(linkedIDs(yours())).toEqual(["of-ada", "waits"]);
    expect(within(yours()).getAllByText("waits for approval")).toHaveLength(1);
    const title = "Session waits";
    const waits = within(yours()).getByRole("group", { name: title });
    const withdraw = () => button(waits, `${WithdrawLabel.Action.wire} ${title}`);
    // One click asks; nothing is sent, and `cancel` leaves everything as it was.
    await userEvent.click(withdraw());
    await flush();
    expect(deletedPaths(requests)).toEqual([]);
    await userEvent.click(button(waits, WithdrawLabel.Cancel.wire));
    expect(deletedPaths(requests)).toEqual([]);
    await userEvent.click(withdraw());
    await userEvent.click(button(waits, WithdrawLabel.Yes.wire));
    await waitFor(() => expect(deletedPaths(requests)).toEqual([withdrawalPath("waits")]));
  });

  it("offers no list of their own to somebody who published nothing here", async () => {
    await renderCollectiveDetail(rows.slice(0, 2));
    await userEvent.click(within(list()).getByRole("button", { name: /^show/ }));
    expect(choices()).toEqual(["everyone", "@bea", "@cal"]);
  });
});

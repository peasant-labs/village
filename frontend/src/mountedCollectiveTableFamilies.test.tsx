import { readFileSync } from "node:fs";
import { act, cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { parse } from "yaml";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { GroupTranscript } from "@/lib/types";
import type { PublicOwner } from "@/lib/publicOwner";
import { installGroupRouteREST, renderGroupDetailRoute } from "@/test/mountedGroupRoute";
import { disclosureFor, flush } from "@/test/childSessionDom";
import { makeTranscriptFixture } from "@/test/transcriptRowFixture";
import { anonymousOwner, profileOwner } from "@/test/publicOwnerFixture";
import { testdataPath } from "@/test/testdataPath";

/**
 * A collective's transcripts table, paged by root session, on the REAL
 * /collectives/{id} route with only HTTP controlled. The world and the
 * expectations are src/testdata/collective-table-families.yaml.
 */

vi.mock("next/navigation", () => ({
  useRouter: () => ({ push: vi.fn(), replace: vi.fn(), refresh: vi.fn(), back: vi.fn(), forward: vi.fn(), prefetch: vi.fn() }),
  usePathname: () => "/",
  useSearchParams: () => new URLSearchParams(),
}));

interface WorldRow {
  name: string;
  /** A username, or null for a contributor the viewer may not see. */
  owner: string | null;
  contributedMinutesAgo: number;
}

interface Fixture {
  requiredNames: string[];
  now: string;
  pageSize: number;
  rootCount: number;
  defaultOwner: string | null;
  publishedDaysAgo: number;
  families: { root: WorldRow; children: WorldRow[] }[];
  cases: { name: string; why: string; expect: Record<string, unknown> }[];
}

const fixture = parse(
  readFileSync(testdataPath("collective-table-families.yaml"), "utf8"),
  { strict: true },
) as Fixture;

function expectationOf<T>(name: string): T & { why: string } {
  const found = fixture.cases.find((c) => c.name === name);
  if (!found) throw new Error(`collective-table-families.yaml has no case ${name}`);
  return { ...(found.expect as T), why: found.why };
}

const GROUP_ID = "collective-1";
const NOW = new Date(fixture.now);

function owner(name: string | null): PublicOwner {
  return name === null ? anonymousOwner : profileOwner({ id: `user-${name}`, github_username: name });
}

function wireRow(row: WorldRow, parent: WorldRow | null): GroupTranscript {
  return {
    ...makeTranscriptFixture({
      id: row.name,
      local_id: `sess-${row.name}`,
      parent_session_id: parent ? `sess-${parent.name}` : null,
      parent_transcript_id: parent?.name ?? null,
      title: `Session ${row.name}`,
      published_at: new Date(NOW.getTime() - fixture.publishedDaysAgo * 86_400_000).toISOString(),
    }),
    license_id: null,
    outcome: null,
    source_format: null,
    subagents: null,
    owner: owner(row.owner),
    pull_requests: { count: 0, recent: [] },
    contributed_at: new Date(NOW.getTime() - row.contributedMinutesAgo * 60_000).toISOString(),
  };
}

/** Every root of the world, in served order, each followed by its family. */
function servedRows(): GroupTranscript[][] {
  const families = new Map(fixture.families.map((family) => [family.root.name, family]));
  const pages: GroupTranscript[][] = [];
  for (let n = 1; n <= fixture.rootCount; n += 1) {
    const name = `root-${String(n).padStart(2, "0")}`;
    const family = families.get(name);
    const root = family?.root ?? { name, owner: fixture.defaultOwner, contributedMinutesAgo: 10 * n };
    if ((n - 1) % fixture.pageSize === 0) pages.push([]);
    pages[pages.length - 1]!.push(wireRow(root, null), ...(family?.children ?? []).map((child) => wireRow(child, root)));
  }
  return pages;
}

async function renderWorld(extra: { omitStats?: boolean } = {}) {
  const pages = servedRows();
  const childTotal = fixture.families.reduce((sum, family) => sum + family.children.length, 0);
  const requests = installGroupRouteREST({
    viewer: "ada",
    groupId: GROUP_ID,
    groupName: "commons",
    role: "owner",
    transcripts: pages[0],
    transcriptPages: Object.fromEntries(pages.slice(1).map((page, index) => [(index + 1) * fixture.pageSize, page])),
    totalTranscripts: fixture.rootCount + childTotal,
    totalRootTranscripts: fixture.rootCount,
    ...extra,
  });
  await renderGroupDetailRoute(GROUP_ID);
  await flush();
  await waitFor(() => expect(table().querySelectorAll("tbody tr").length).toBeGreaterThan(1));
  return requests;
}

function table(): HTMLElement {
  const tables = document.querySelectorAll<HTMLElement>("table.on-ctable");
  expect(tables).toHaveLength(1);
  return tables[0]!;
}

function pagerStatus(): string {
  return table().closest(".on-section")?.querySelector('[role="status"]')?.textContent ?? "";
}

function rowOf(id: string): HTMLTableRowElement {
  const link = table().querySelector(`a[href^="/transcripts/${id}?"]`);
  const row = link?.closest("tr");
  if (!row) throw new Error(`the table draws no row for ${id}`);
  return row as HTMLTableRowElement;
}

function childRowIDs(rootID: string): string[] {
  return [...table().querySelectorAll<HTMLTableRowElement>(`tr[data-child-of="${rootID}"]`)].map(
    (row) => row.querySelector("a.is-title")!.getAttribute("href")!.replace("/transcripts/", "").split("?")[0]!,
  );
}

async function expand(rootID: string) {
  const { toggle } = disclosureFor(rootID, table());
  await act(async () => {
    await userEvent.click(toggle);
  });
  await flush();
  return toggle;
}

beforeEach(() => {
  // Only the clock is fixed, so "when" is exact; timers stay real.
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(NOW);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  globalThis.localStorage?.clear();
});

describe("a collective's transcripts table, paged by root session", () => {
  it("holds every case the fixture requires, and no other", () => {
    expect(fixture.cases.map((c) => c.name).sort()).toEqual([...fixture.requiredNames].sort());
  });

  it("two-pages-count-root-sessions", async () => {
    const want = expectationOf<{ firstPage: string; secondOffset: number; secondPage: string }>("two-pages-count-root-sessions");
    const requests = await renderWorld();
    expect(pagerStatus(), want.why).toBe(want.firstPage);
    // Page one draws its 20 roots; their children are not rows until opened.
    expect(table().querySelectorAll("tbody tr:not([data-child-of])")).toHaveLength(fixture.pageSize);

    // unstring-allow: copy-query-literal — fairtrade's Pagination renders this label and exports no member for it
    fireEvent.click(screen.getByRole("button", { name: "next page" }));
    await waitFor(() => {
      expect(requests.some((r) => r.url.endsWith(`/collectives/${GROUP_ID}?limit=${fixture.pageSize}&offset=${want.secondOffset}`))).toBe(true);
    });
    await waitFor(() => expect(pagerStatus()).toBe(want.secondPage));
  });

  it("tab-and-caption-state-roots-and-children", async () => {
    const want = expectationOf<{ text: string; spoken: string }>("tab-and-caption-state-roots-and-children");
    await renderWorld();
    const tab = screen.getByRole("tab", { name: `transcripts ${want.spoken}` });
    expect(tab.querySelector('[aria-hidden="true"]')?.textContent, want.why).toBe(want.text);
    const caption = table().querySelector("caption")!;
    expect(caption.querySelector('[aria-hidden="true"]')?.textContent).toBe(want.text);
    expect(screen.getByRole("table", { name: `transcripts ${want.spoken}` })).toBe(table());
  });

  it("children-hidden-until-expanded-by-keyboard", async () => {
    const want = expectationOf<{ root: string; children: string[] }>("children-hidden-until-expanded-by-keyboard");
    await renderWorld();
    expect(childRowIDs(want.root), want.why).toEqual([]);
    const { toggle } = disclosureFor(want.root, table());
    expect(toggle.getAttribute("aria-expanded")).toBe("false");

    toggle.focus();
    await act(async () => {
      await userEvent.keyboard("{Enter}");
    });
    await flush();
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    expect(childRowIDs(want.root)).toEqual(want.children);
    // The control names a real child row of this table.
    const controlled = document.getElementById(toggle.getAttribute("aria-controls")!);
    expect(controlled?.tagName).toBe("TR");
    expect(controlled?.getAttribute("data-child-of")).toBe(want.root);

    await act(async () => {
      await userEvent.keyboard(" ");
    });
    await flush();
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(childRowIDs(want.root)).toEqual([]);
  });

  it("child-rows-have-five-cells-and-contributed-when", async () => {
    const want = expectationOf<{ root: string; child: string; when: string; rootWhen: string }>("child-rows-have-five-cells-and-contributed-when");
    await renderWorld();
    await expand(want.root);
    const child = rowOf(want.child);
    const cells = within(child).getAllByRole("cell");
    expect(cells, want.why).toHaveLength(5);
    expect(child.querySelector(".on-when")?.textContent).toBe(want.when);
    expect(rowOf(want.root).querySelector(".on-when")?.textContent).toBe(want.rootWhen);
    expect(child.querySelector(`a[href="/transcripts/${want.child}?in=collective:${GROUP_ID}"]`)).not.toBeNull();
  });

  it("absent-stats-still-lists-the-page", async () => {
    const want = expectationOf<{ firstPage: string; text: string }>("absent-stats-still-lists-the-page");
    await renderWorld({ omitStats: true });
    expect(table().querySelectorAll("tbody tr:not([data-child-of])"), want.why).toHaveLength(fixture.pageSize);
    expect(pagerStatus()).toBe(want.firstPage);
    expect(table().querySelector("caption [aria-hidden='true']")?.textContent).toBe(want.text);
  });

  for (const name of [
    "same-owner-child-contributor-is-blank",
    "other-owner-child-contributor-is-shown",
    "anonymous-child-contributor-is-shown",
  ]) {
    it(name, async () => {
      const want = expectationOf<{ root: string; child: string; contributor: string }>(name);
      await renderWorld();
      await expand(want.root);
      const child = rowOf(want.child);
      expect(child.querySelector(".on-handle-cell")?.textContent, want.why).toBe(want.contributor);
      // The phone facts line follows the same rule as the column.
      const facts = child.querySelector(".on-ctable-facts")!;
      expect(facts.firstElementChild?.textContent === want.contributor, want.why).toBe(want.contributor !== "");
    });
  }
});

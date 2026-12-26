import { act, cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { pullRequestCells } from "@/lib/adapters/collective";
import type { GroupTranscript } from "@/lib/types";
import { pushedRoutes, replacedRoutes } from "@/test/nextNavigationMock";
import { CollectiveHeadLabel, CollectivePageTestId } from "@/components/collective/page/collectiveHeadLabel";
import { loadCollectivePageFixtures, loadCollectiveRecoveryFixtures } from "@/test/collectivePageFixtures";
import {
  installCollectivePagesTeardown,
  installCollectiveREST,
  mountCollectivePage,
  mountCollectivePageRecordingDeclarations,
  renderCollectivePage,
  renderCollectivesList,
  renderCollectiveSettings,
  textOf,
} from "@/test/mountedCollectivePages";
import { RequestFailureLabel } from "@/components/requestFailureLabel";

/**
 * The collective page, mounted through its real route, driven by
 * `src/testdata/collective-page.yaml`, and the read and create recovery of the
 * collective pages. The collectives list's own cases are in
 * `src/app/collectives/collectivesList.test.tsx`. Only HTTP is stubbed.
 */

installCollectivePagesTeardown();

const fixtures = loadCollectivePageFixtures();

/** How the collective works, as the line reads: the viewer's place, who reads, who publishes. */
function access(): string[] {
  const line = screen.getByRole("list", { name: "how this collective works" });
  return within(line).getAllByRole("listitem").map((item) => textOf(item).replace(/,$/, ""));
}

/** Opens the head's menu and picks one of its items. */
async function pick(label: string): Promise<void> {
  fireEvent.click(await screen.findByRole("button", { name: CollectiveHeadLabel.More.wire }));
  fireEvent.click(await screen.findByRole("menuitem", { name: label }));
}

/** The head's action row, in order, by accessible name. */
function headerActions(): string[] {
  const bar = document.querySelector(`[data-testid="${CollectivePageTestId.HeadActions.wire}"]`);
  return bar ? [...bar.querySelectorAll("button, a")].map((control) => control.getAttribute("aria-label") ?? textOf(control)) : [];
}

/** Selects a tab by its label and returns its panel, which must then be shown. */
function openTab(label: string): HTMLElement {
  const tab = screen.getByRole("tab", { name: new RegExp(`^${label}`) });
  fireEvent.click(tab);
  expect(tab).toHaveAttribute("aria-selected", "true");
  const panel = document.getElementById(tab.getAttribute("aria-controls") ?? "");
  if (!panel) throw new Error(`the ${label} tab controls no panel`);
  expect(panel).not.toHaveAttribute("hidden");
  return panel;
}

function transcriptRows(): number {
  const table = screen.queryByRole("table", { name: /^transcripts/ });
  return table ? table.querySelectorAll("tbody tr a.is-title").length : 0;
}

describe("the collective page read by a visitor the API answers for", () => {
  it.each(fixtures.signedOutCases.map((c) => [c.name, c] as const))("%s", async (_name, c) => {
    const world = fixtures.signedOutWorld(c);
    installCollectiveREST(world);
    const declarations = await mountCollectivePageRecordingDeclarations(world);

    if (c.expectRestricted !== null) {
      // A signed-in viewer is not sent anywhere: the page draws the refusal.
      expect(await screen.findByRole("heading", { name: c.expectRestricted }), c.why).toBeInTheDocument();
    } else {
      // The page says nothing until the session and the read have answered,
      // then gives the API's answer.
      await waitFor(() => expect(declarations.at(-1)?.readable, c.why).toBe(c.expectDeclared));
    }
    if (c.expectDeclared === null) {
      expect(declarations, "a signed-in viewer's page declares nothing").toEqual([]);
    } else {
      expect(declarations.every((d) => d.pathname === `/collectives/${world.group.id}`)).toBe(true);
      expect(new Set(declarations.map((d) => d.readable)), "the page never changes its word").toEqual(new Set([c.expectDeclared]));
    }

    const links = [...document.querySelectorAll<HTMLAnchorElement>("tbody tr a.is-title")];
    expect(links.map((a) => (a.getAttribute("href") ?? "").split("?")[0]), c.why).toEqual(
      world.transcripts.slice(0, c.expectRowLinks).map((t) => `/transcripts/${t.id}`),
    );
    if (c.expectDeclared === true) await waitFor(() => expect(headerActions()).toEqual(["log in to join"]));
  });
});

describe("the collective page", () => {
  it.each(fixtures.cases.map((c) => [c.name, c] as const))("%s", async (_name, pageCase) => {
    const world = fixtures.worldFor(pageCase);
    const requests = installCollectiveREST(world);
    await renderCollectivePage(world);
    const expected = pageCase.expect;

    expect(access(), pageCase.why).toEqual([expected.yourRole, expected.whoCanRead, expected.whoCanPublish]);
    // The actions wait on the viewer and the repository reads, which land after the page.
    await waitFor(() => expect(headerActions()).toEqual(expected.actions));
    // A curated collective is joined only by an owner's invitation; anybody
    // without a role there is told so where a join button would be.
    expect(screen.queryByTestId("collective-joins-by-invitation") !== null, pageCase.why).toBe(
      world.group.acceptance_mode === "curated" && pageCase.role === "",
    );
    expect(screen.getAllByRole("tab").map(tabLabel)).toEqual(expected.tabs);
    expect(screen.getByRole("tab", { name: /^transcripts/ })).toHaveAttribute("aria-selected", "true");

    // The transcripts tab: the table (with a status column only where approval
    // is a step), or the restricted state when the server withholds the rows.
    expect(transcriptRows()).toBe(expected.transcriptRows);
    const table = screen.queryByRole("table", { name: /^transcripts/ });
    if (table) {
      const headers = within(table).getAllByRole("columnheader").map((th) => textOf(th));
      // No status column: the list holds only approved transcripts.
      expect(headers).toEqual(["transcript", "contributor", "harness", "turns", "when"]);
      // Each row also states who published it and when under its title, the one
      // line a phone shows in place of the other columns.
      for (const row of within(table).getAllByRole("row").slice(1)) {
        const cells = row.querySelectorAll("td");
        const facts = row.querySelector(`[data-testid="${CollectivePageTestId.RowFacts.wire}"]`);
        expect(facts, "a row states its facts under its title").not.toBeNull();
        expect(textOf(facts!)).toBe(`${textOf(cells[1])}${textOf(cells[4])}`);
      }
    }
    if (!pageCase.canRead) expect(screen.getByRole("heading", { name: "data access restricted" })).toBeInTheDocument();

    if (expected.actions.includes("log in to join")) {
      const signIn = screen.getByRole("link", { name: "log in to join" });
      expect(signIn).toHaveAttribute("href", `/login?next=${encodeURIComponent(`/collectives/${world.group.id}`)}`);
      // Nothing the page reads with no account needs one.
      expect(requests.filter((r) => r.path.includes("/repositories") || r.path.includes("/my-shares") || r.path.includes("/pending"))).toEqual([]);
    }
    if (expected.actions.includes("invite people")) {
      expect(screen.getByRole("link", { name: "invite people" })).toHaveAttribute(
        "href",
        `/collectives/${world.group.id}/settings?section=members`,
      );
    }
    if (expected.actions.includes("publish")) {
      expect(screen.getByRole("link", { name: "publish" })).toHaveAttribute("href", `/collectives/${world.group.id}/contribute`);
    }

    // The members tab.
    const members = openTab("members");
    if (expected.memberBreakdown === null) {
      expect(within(members).getByText("the owner keeps the member list private.")).toBeInTheDocument();
      expect(within(members).queryByRole("list", { name: "members" })).toBeNull();
    } else {
      expect(textOf(within(members).getByTestId("collective-member-breakdown"))).toBe(expected.memberBreakdown);
      expect(within(members).getAllByRole("listitem")).toHaveLength(expected.memberCount);
      expect(textOf(screen.getByRole("tab", { name: /^members/ }))).toBe(`members ${expected.memberCount}`);
    }

    // Stats contain only numbers.
    // Somebody who cannot read the transcripts is offered no stats.
    if (pageCase.canRead) {
      const stats = openTab("stats");
      const numbers = within(stats).getByLabelText(`${world.group.name} in numbers`);
      const transcripts = world.totalTranscripts ?? world.transcripts.length;
      expect(within(numbers).getAllByRole("listitem").map(textOf)).toEqual([
        `${transcripts} ${transcripts === 1 ? "transcript" : "transcripts"}`,
        "3 contributors",
        "1h in sessions",
        "400 turns",
        "7 pull requests",
      ]);
    } else {
      expect(screen.queryByLabelText(`${world.group.name} in numbers`)).toBeNull();
    }

    const more = screen.queryByRole("button", { name: CollectiveHeadLabel.More.wire });
    if (expected.overflow.length === 0) {
      expect(more).toBeNull();
      return;
    }
    expect(more).not.toBeNull();
    for (const item of expected.overflow) {
      if (item.route === null) continue;
      await pick(item.label);
      expect(pushedRoutes.at(-1)).toBe(item.route.replace("{id}", world.group.id));
    }
    fireEvent.click(screen.getByRole("button", { name: CollectiveHeadLabel.More.wire }));
    expect(screen.getAllByRole("menuitem").map((row) => textOf(row))).toEqual(expected.overflow.map((item) => item.label));
    fireEvent.click(screen.getByRole("button", { name: CollectiveHeadLabel.More.wire }));

    // The repositories: a window to read them, or the picker for an owner who
    // links them. The org line is then on the settings page.
    await pick("repositories");
    const picker = await screen.findByRole("dialog");
    expect(within(picker).queryByRole("searchbox", { name: "search repos" }) !== null, "manage").toBe(expected.manage);
    if (expected.manage) {
      cleanup();
      window.history.replaceState(null, "", `/collectives/${world.group.id}/settings?section=github`);
      await renderCollectiveSettings(world);
    }
    await waitFor(() => expect(textOf(screen.getByTestId("collective-org-line").querySelector(".on-orgline-text"))).toBe(expected.orgLine));
  });

  it("keeps the title and the menu in the head in a narrow column, and publish beside the list", async () => {
    const pageCase = fixtures.cases.find((c) => c.name === "the-owner-of-a-curated-collective-is-offered-every-owner-action");
    if (!pageCase) throw new Error("the corpus no longer carries the owner who is offered every action");
    const world = fixtures.worldFor(pageCase);
    // jsdom lays nothing out, so the column's width is stated: a tablet's, beside the open sidebar.
    const width = vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(456);
    document.documentElement.style.fontSize = "16px";
    try {
      installCollectiveREST(world);
      await renderCollectivePage(world);
      await waitFor(() => expect(headerActions()).toEqual([CollectiveHeadLabel.More.wire]));
      const list = screen.getByTestId(CollectivePageTestId.List.wire);
      expect(within(list).getByRole("link", { name: "publish" })).toHaveAttribute("href", `/collectives/${world.group.id}/contribute`);
      await pick("invite people");
      expect(pushedRoutes.at(-1)).toBe(`/collectives/${world.group.id}/settings?section=members`);
    } finally {
      width.mockRestore();
      document.documentElement.style.fontSize = "";
    }
  });

  it("joins an open collective with the join route", async () => {
    const pageCase = fixtures.cases.find((c) => c.name === "a-non-member-of-an-open-collective-can-join");
    if (!pageCase) throw new Error("the corpus no longer carries the open collective a non-member can join");
    const world = fixtures.worldFor(pageCase);
    const requests = installCollectiveREST(world);
    await renderCollectivePage(world);

    fireEvent.click(await screen.findByRole("button", { name: "join" }));

    await waitFor(() => {
      expect(requests.filter((r) => r.method !== "GET")).toEqual([
        { method: "POST", path: `/collectives/${world.group.id}/join`, body: null },
      ]);
    });
  });

  it("says why a join failed", async () => {
    const pageCase = fixtures.cases.find((c) => c.name === "a-non-member-of-an-open-collective-can-join");
    if (!pageCase) throw new Error("the corpus no longer carries the open collective a non-member can join");
    const world = fixtures.worldFor(pageCase);
    world.failures = [{ method: "POST", path: `/collectives/${world.group.id}/join`, status: 403, error: "joining is closed" }];
    installCollectiveREST(world);
    await renderCollectivePage(world);

    fireEvent.click(await screen.findByRole("button", { name: "join" }));

    const notice = await screen.findByTestId("collective-notice");
    expect(textOf(notice.querySelector(".fb-toast-title"))).toBe("could not join");
    expect(textOf(notice.querySelector(".fb-toast-msg"))).toBe("joining is closed");
  });

  it("reads the next transcript page with a bounded offset", async () => {
    const pageCase = fixtures.cases.find((c) => c.role === "owner" && c.canRead);
    if (!pageCase) throw new Error("the corpus no longer carries an owner who can read");
    const world = { ...fixtures.worldFor(pageCase), totalTranscripts: 30 };
    const requests = installCollectiveREST(world);
    await renderCollectivePage(world);

    expect(textOf(document.querySelector(".on-pager > span"))).toBe(`showing 1 to ${world.transcripts.length} of 30`);
    // Every world transcript is a root, so the tab reads 30 roots and no child
    // session, drawn as "30 | 0" and named in words.
    const tab = screen.getByRole("tab", { name: "transcripts 30 sessions, 0 child sessions" });
    expect(textOf(tab.querySelector('[aria-hidden="true"]'))).toBe("30 | 0");
    fireEvent.click(screen.getByRole("button", { name: "next page" }));

    await waitFor(() => {
      expect(requests.map((r) => r.path)).toContain(`/collectives/${world.group.id}?limit=20&offset=20`);
    });
  });

  it("waits for the session before it says anything about the collective", async () => {
    const pageCase = fixtures.cases.find((c) => c.role === "owner" && c.canRead);
    if (!pageCase) throw new Error("the corpus no longer carries an owner who can read");
    const world = fixtures.worldFor(pageCase);
    installCollectiveREST(world);
    // Hold the session read: the collective is not asked for until the viewer is known.
    const delegate = globalThis.fetch;
    let release!: () => void;
    const held = new Promise<void>((resolve) => { release = resolve; });
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith("/auth/me")) await held;
      return delegate(input, init);
    }));
    await mountCollectivePage(world);

    expect(screen.getByTestId("collective-loading")).toBeInTheDocument();
    expect(screen.queryByText("collective not found")).toBeNull();
    await act(async () => { release(); });
    const title = await screen.findByRole("heading", { level: 1, name: world.group.name });
    expect(title).toBeInTheDocument();
    // The title is the collective's name alone; its colour lives in the sidebar.
    expect(title.querySelector(".on-swatch")).toBeNull();
    expect(screen.queryByText("collective not found")).toBeNull();
  });

  it("links each pull request a transcript is attached to", async () => {
    const pageCase = fixtures.cases.find((c) => c.role === "owner" && c.canRead);
    if (!pageCase) throw new Error("the corpus no longer carries an owner who can read");
    const world = fixtures.worldFor(pageCase);
    installCollectiveREST(world);
    await renderCollectivePage(world);

    const table = screen.getByRole("table", { name: /^transcripts/ });
    const [owner, name] = world.transcripts[0].pullRequests[0].split("#")[0].split("/");
    for (const label of world.transcripts[0].pullRequests) {
      const number = label.split("#")[1];
      expect(within(table).getByRole("link", { name: `#${number}` })).toHaveAttribute("href", `/pulls/${owner}/${name}/${number}`);
    }
    expect(within(table).getByRole("link", { name: world.transcripts[0].title })).toHaveAttribute(
      "href",
      `/transcripts/${world.transcripts[0].id}?in=collective:${world.group.id}`,
    );
  });
});

describe("the collective page's tabs", () => {
  it.each(fixtures.tabCases.map((c) => [c.name, c] as const))("%s", async (_name, tabCase) => {
    const world = fixtures.tabWorld(tabCase);
    window.history.replaceState(null, "", `/collectives/${world.group.id}${tabCase.search}`);
    const requests = installCollectiveREST(world);
    await renderCollectivePage(world);

    for (const key of tabCase.keys) {
      const current = screen.getAllByRole("tab").find((tab) => tab.getAttribute("aria-selected") === "true")!;
      current.focus();
      fireEvent.keyDown(current, { key });
    }

    const selected = screen.getAllByRole("tab").filter((tab) => tab.getAttribute("aria-selected") === "true");
    expect(selected, tabCase.why).toHaveLength(1);
    expect(selected[0].id).toContain(`-tab-${tabCase.expectSelected}`);
    expect(selected[0]).toHaveAttribute("tabindex", "0");
    if (tabCase.keys.length > 0) expect(selected[0]).toHaveFocus();
    // Exactly one panel is shown, and it is the selected tab's.
    const shown = screen.getAllByRole("tabpanel");
    expect(shown).toHaveLength(1);
    expect(shown[0]).toHaveAttribute("aria-labelledby", selected[0].id);
    expect(window.location.search).toBe(tabCase.expectSearch);
    expect(screen.getAllByRole("tab").some((tab) => tab.id.endsWith("-tab-stats")), "only a reader is offered the stats").toBe(tabCase.canRead);

    const asksForQueue = requests.some((r) => r.path === `/collectives/${world.group.id}/pending`);
    expect(asksForQueue, "only a curated collective's owner reads the queue").toBe(
      world.role === "owner" && world.group.acceptance_mode === "curated",
    );
    expect(replacedRoutes, tabCase.why).toEqual(tabCase.expectReview ? [`/collectives/${world.group.id}/review`] : []);
    if (!tabCase.expectRepositories) {
      expect(screen.queryByRole("dialog"), tabCase.why).toBeNull();
      return;
    }
    // Closing the window leaves the page's own address behind.
    const repositories = await screen.findByRole("dialog", { name: "repositories" });
    fireEvent.click(within(repositories).getByRole("button", { name: "done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(window.location.search).toBe("");
  });
});

describe("what waits for approval", () => {
  it.each(fixtures.waitingCases.map((c) => [c.name, c] as const))("%s", async (_name, c) => {
    const tabCase = { ...fixtures.tabCases[0], role: c.role, acceptance_mode: c.acceptance_mode, canRead: c.canRead, withPending: c.role === "owner" };
    const world = fixtures.tabWorld(tabCase);
    world.myShares = c.mine.map((status, index) => ({ id: `7c000000-0000-4000-8000-00000000000${index + 1}`, title: `Session ${status}`, status }));
    const requests = installCollectiveREST(world);
    await renderCollectivePage(world);

    if (c.expectText === null) {
      await waitFor(() => expect(requests.some((r) => r.path === `/collectives/${world.group.id}/my-shares`)).toBe(true));
      await act(async () => {});
      expect(screen.queryByTestId(CollectivePageTestId.Waiting.wire), c.why).toBeNull();
    } else {
      const line = await screen.findByTestId(CollectivePageTestId.Waiting.wire);
      expect(textOf(line), c.why).toContain(c.expectText);
      if (c.leadsTo === "review") {
        expect(within(line).getByRole("link", { name: "review" })).toHaveAttribute("href", `/collectives/${world.group.id}/review`);
        return;
      }
      fireEvent.click(within(line).getByRole("button", { name: "show" }));
    }
    if (c.canRead && c.leadsTo === null) return;
    // Their own transcripts, each with the way to take it back.
    const yours = await screen.findByTestId(CollectivePageTestId.Yours.wire);
    for (const status of c.mine) expect(within(yours).getByRole("button", { name: `withdraw Session ${status}` })).toBeEnabled();
    expect(within(yours).queryAllByText("waits for approval")).toHaveLength(c.mine.filter((status) => status === "pending").length);
  });
});

describe("the pull request cells", () => {
  it.each(fixtures.pullRequestCases.map((c) => [c.name, c] as const))("%s", (_name, prCase) => {
    const transcripts = prCase.rows.map(
      (row) =>
        ({
          id: row.id,
          pull_requests: {
            count: row.count,
            recent: row.pullRequests.map((label) => {
              const [repo, number] = label.split("#");
              const [owner, name] = repo.split("/");
              return { owner, name, number: Number(number) };
            }),
          },
        }) as GroupTranscript,
    );
    const cells = pullRequestCells(transcripts);

    expect(
      prCase.expect.map((row) => ({ id: row.id, ...cells.byTranscript.get(row.id) })),
      prCase.why,
    ).toEqual(prCase.expect);
    expect(Object.fromEntries(cells.hrefs)).toEqual(prCase.hrefs);
  });
});


describe("collective read and create recovery", () => {
  it.each(loadCollectiveRecoveryFixtures().map((c) => [c.name, c] as const))("%s", async (_name, c) => {
    const world = fixtures.listWorld();
    world.role = "owner";
    world.canRead = true;
    const path = c.operation === "read"
      ? c.surface === "list" ? "/collectives/visible" : `/collectives/${world.group.id}`
      : "/collectives";
    world.failures = c.error ? [{ method: c.operation === "read" ? "GET" : "POST", path, status: 503, error: c.error }] : [];
    const requests = installCollectiveREST(world);
    if (c.surface === "detail") await renderCollectivePage(world, true);
    else if (c.surface === "settings") await renderCollectiveSettings(world, true);
    else await renderCollectivesList();

    if (c.operation === "read") {
      expect(await screen.findByRole("alert")).toHaveTextContent(/collectives? could not be loaded/);
      expect(screen.getByRole("alert")).not.toHaveTextContent(c.error!);
      expect(screen.queryByText("collective not found")).not.toBeInTheDocument();
      // The failed read keeps one h1, the page's own: the collective's name
      // when the app already holds it ("collective" when the failed read was
      // the one that would have named it), or a settings page's section.
      if (c.surface !== "list") {
        const h1s = screen.getAllByRole("heading", { level: 1 }).map((h) => h.textContent);
        expect(h1s).toEqual([c.surface === "settings" ? "general" : "collective"]);
      }
      const before = requests.filter((r) => r.path === path && r.method === "GET").length;
      expect(before).toBeGreaterThan(0);
      world.failures = [];
      fireEvent.click(screen.getByRole("button", { name: RequestFailureLabel.Retry.wire }));
      await waitFor(() => {
        expect(requests.filter((r) => r.path === path && r.method === "GET").length).toBeGreaterThan(before);
        expect(screen.queryByRole("alert")).not.toBeInTheDocument();
      });
      if (c.surface === "list") expect(screen.getByRole("table", { name: /^collectives/ })).toBeInTheDocument();
      else if (c.surface === "detail") expect(screen.getByRole("heading", { level: 1, name: world.group.name })).toBeInTheDocument();
      else expect(screen.getByRole("navigation", { name: "settings sections" })).toBeInTheDocument();
      return;
    }

    // The new-collective dialog: name, then access, then create on the invite step.
    fireEvent.click(screen.getByRole("button", { name: "new collective" }));
    const dialog = await screen.findByRole("dialog", { name: "new collective" });
    fireEvent.change(within(dialog).getByRole("textbox", { name: "name" }), { target: { value: world.group.name } });
    fireEvent.click(within(dialog).getByRole("button", { name: "next" }));
    fireEvent.click(await within(dialog).findByRole("button", { name: "next" }));
    fireEvent.click(await within(dialog).findByRole("button", { name: "create collective" }));
    if (c.operation === "create-retry") {
      expect(await within(dialog).findByRole("alert")).toHaveTextContent(c.error!);
      expect(within(dialog).queryByRole("link", { name: `open ${world.group.name}` })).not.toBeInTheDocument();
      expect(requests.filter((r) => r.method === "POST" && r.path === "/collectives")).toHaveLength(1);
      // The form is kept: back to the first step, the name is still there.
      fireEvent.click(within(dialog).getByRole("button", { name: "back" }));
      fireEvent.click(await within(dialog).findByRole("button", { name: "back" }));
      expect(await within(dialog).findByRole("textbox", { name: "name" })).toHaveValue(world.group.name);
      fireEvent.click(within(dialog).getByRole("button", { name: "next" }));
      fireEvent.click(await within(dialog).findByRole("button", { name: "next" }));
      world.failures = [];
      fireEvent.click(await within(dialog).findByRole("button", { name: "create collective" }));
    }
    // The returned identifier is where "open" leads; nothing navigates on its own.
    expect(await within(dialog).findByRole("link", { name: `open ${world.group.name}` })).toHaveAttribute(
      "href",
      `/collectives/${world.group.id}`,
    );
    expect(pushedRoutes).toEqual([]);
    const writes = requests.filter((r) => r.method === "POST" && r.path === "/collectives");
    expect(writes).toHaveLength(c.operation === "create-retry" ? 2 : 1);
    expect(writes[0].body).toMatchObject({ name: world.group.name });
  });
});


/** A tab's label without its count: a plain count, or the root and child count
 *  with its words for screen readers. */
function tabLabel(tab: HTMLElement): string {
  const copy = tab.cloneNode(true) as HTMLElement;
  within(copy).queryAllByTestId(CollectivePageTestId.RootChildCount.wire).forEach((count) => count.remove());
  return textOf(copy).replace(/\s*[\d,]+$/, "");
}

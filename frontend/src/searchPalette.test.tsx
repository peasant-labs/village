import { readFileSync } from "node:fs";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";
import { parse } from "yaml";
import { NewCollectiveLabel } from "@/components/collectives/newCollectiveLabel";
import { SearchPaletteLabel } from "@/components/shell/searchPaletteNames";
import { testdataPath } from "@/test/testdataPath";
import { assertNamesMatch } from "@/test/fixtureAssertions";
import type { HomeTranscriptCase } from "@/test/homePageFixtures";
import {
  installHomeRouteREST,
  installHomeRouteTeardown,
  renderHeaderAt,
  type MountedHomeFixture,
} from "@/test/mountedHomeRoute";
import { pushedRoutes, resetNextNavigation } from "@/test/nextNavigationMock";

// The palette on the real app chrome, over the reads the app already makes.
type PaletteCase = {
  name: string;
  typed: string;
  groups: Record<string, string[]>;
  marked: string[];
  empty?: string;
};
type PaletteFixture = {
  viewer: string;
  own: HomeTranscriptCase[];
  others: NonNullable<MountedHomeFixture["findable"]>;
  collectives: NonNullable<MountedHomeFixture["findableCollectives"]>;
  waiting: NonNullable<MountedHomeFixture["waiting"]>;
  cases: PaletteCase[];
  refusals: { name: string; path: string; says: string }[];
  opens: { typed: string; row: string; to: string }[];
};

const fixture = parse(readFileSync(testdataPath("search-palette.yaml"), "utf8")) as PaletteFixture;
assertNamesMatch(
  fixture.cases.map((c) => c.name),
  [
    "nothing-typed-lists-recent-pages-and-actions",
    "a-word-finds-transcripts-collectives-and-waiting-pull-requests",
    "a-page-is-found-by-its-name",
    "one-member-is-not-members",
    "a-search-that-matches-nothing-says-so",
  ],
  "search palette cases",
);
assertNamesMatch(
  fixture.refusals.map((c) => c.name),
  ["collectives-that-cannot-be-searched-are-named", "pull-requests-that-cannot-be-searched-are-named"],
  "search palette refusals",
);

// The button says its shortcut after its name.
const OPENER = new RegExp(`^${SearchPaletteLabel.Dialog.wire}`);

installHomeRouteTeardown();
beforeEach(() => resetNextNavigation());

const world: MountedHomeFixture = {
  viewerUsername: fixture.viewer,
  transcripts: fixture.own,
  findable: fixture.others,
  findableCollectives: fixture.collectives,
  waiting: fixture.waiting,
};

async function openPalette(over: Partial<MountedHomeFixture> = {}, at = "/collectives") {
  const backend = installHomeRouteREST({ ...world, ...over });
  await renderHeaderAt(at);
  await screen.findByRole("button", { name: `@${fixture.viewer}` });
  const opener = screen.getByRole("button", { name: OPENER });
  opener.focus();
  fireEvent.click(opener);
  return { backend, opener, dialog: await screen.findByRole("dialog", { name: SearchPaletteLabel.Dialog.wire }) };
}

function type(value: string) {
  fireEvent.change(screen.getByRole("combobox"), { target: { value } });
}

/** Every group on screen: its name, then its rows as `label | meta`, ages left out. */
function groupsOf(dialog: HTMLElement): Record<string, string[]> {
  return Object.fromEntries(
    within(dialog).queryAllByRole("group").map((group) => [
      document.getElementById(group.getAttribute("aria-labelledby")!)!.textContent,
      within(group).getAllByRole("option").map((row) => {
        const label = row.querySelector(".cp-label")!.textContent;
        const meta = row.querySelector(".cp-meta")?.textContent?.split(" · ")[0];
        return meta ? `${label} | ${meta}` : label!;
      }),
    ]),
  );
}

const selected = () => screen.getAllByRole("option", { selected: true }).map((row) => row.querySelector(".cp-label")!.textContent);

describe("the search palette", () => {
  for (const c of fixture.cases) {
    it(c.name, async () => {
      const { dialog } = await openPalette();
      expect(screen.getByRole("combobox")).toHaveFocus();
      type(c.typed);
      await waitFor(() => expect(groupsOf(dialog)).toEqual(c.groups));
      expect([...dialog.querySelectorAll("mark")].map((m) => m.textContent)).toEqual(c.marked);
      if (c.empty) await waitFor(() => expect(dialog).toHaveTextContent(c.empty!));
    });
  }

  for (const open of fixture.opens) {
    it(`opens ${open.to} from “${open.typed}”`, async () => {
      await openPalette();
      type(open.typed);
      fireEvent.click(await screen.findByRole("option", { name: new RegExp(open.row.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")) }));
      expect(pushedRoutes).toEqual([open.to]);
      expect(screen.queryByRole("dialog")).toBeNull();
    });
  }

  it("moves with the arrows, opens with enter, and wraps at neither end", async () => {
    const { dialog } = await openPalette();
    await waitFor(() => expect(Object.keys(groupsOf(dialog))).toContain("recent"));
    const box = screen.getByRole("combobox");
    expect(selected()).toEqual(["Fix flaky ingest test"]);
    fireEvent.keyDown(box, { key: "ArrowUp" });
    expect(selected()).toEqual(["Fix flaky ingest test"]);
    fireEvent.keyDown(box, { key: "ArrowDown" });
    expect(selected()).toEqual(["Retry with the injected clock"]);
    expect(box.getAttribute("aria-activedescendant")).toBe(screen.getByRole("option", { selected: true }).id);
    fireEvent.keyDown(box, { key: "Enter" });
    expect(pushedRoutes).toEqual(["/transcripts/t-clock?in=home"]);
  });

  it("opens and closes with command or control and k, and gives the focus back", async () => {
    installHomeRouteREST(world);
    await renderHeaderAt("/collectives");
    const opener = await screen.findByRole("button", { name: OPENER });
    opener.focus();
    fireEvent.keyDown(window, { key: "k", metaKey: true });
    expect(await screen.findByRole("dialog", { name: SearchPaletteLabel.Dialog.wire })).toBeInTheDocument();
    fireEvent.keyDown(window, { key: "K", ctrlKey: true });
    expect(screen.queryByRole("dialog")).toBeNull();
    fireEvent.keyDown(window, { key: "k", metaKey: true });
    fireEvent.keyDown(await screen.findByRole("combobox"), { key: "Escape" });
    expect(screen.queryByRole("dialog")).toBeNull();
    await waitFor(() => expect(opener).toHaveFocus());
    expect(pushedRoutes).toEqual([]);
  });

  // A list from an earlier opening may name a transcript that has since been
  // withdrawn, so rows wait for an answer given to this opening.
  it("shows no transcript until the server has answered this opening", async () => {
    const { backend, dialog } = await openPalette();
    await waitFor(() => expect(groupsOf(dialog).recent).toHaveLength(3));
    fireEvent.keyDown(screen.getByRole("combobox"), { key: "Escape" });
    backend.hold();
    fireEvent.keyDown(window, { key: "k", metaKey: true });
    const again = await screen.findByRole("dialog", { name: SearchPaletteLabel.Dialog.wire });
    expect(groupsOf(again).recent).toBeUndefined();
    expect(again.textContent).not.toContain("Fix flaky ingest test");
    await act(async () => backend.release());
    await waitFor(() => expect(groupsOf(again).recent).toHaveLength(3));
  });

  it("still offers the pages when the transcripts cannot be read", async () => {
    const { dialog } = await openPalette({ ownerRequestFailure: "always" });
    await waitFor(() => expect(within(dialog).getByRole("alert")).toHaveTextContent("your transcripts could not be loaded"));
    expect(Object.keys(groupsOf(dialog))).toEqual(["go to", "actions"]);
  });

  for (const c of fixture.refusals) {
    it(c.name, async () => {
      const { dialog } = await openPalette({ refused: [c.path] });
      type("zebra");
      await waitFor(() => expect(within(dialog).getByRole("alert")).toHaveTextContent(c.says));
      expect(dialog).not.toHaveTextContent("nothing matches");
    });
  }

  it("claims nothing is missing while the collectives are still being searched", async () => {
    let answer = () => {};
    const { dialog } = await openPalette({ delayed: { "/collectives/search": new Promise<void>((done) => (answer = done)) } });
    type("solo");
    await waitFor(() => expect(groupsOf(dialog).transcripts).toBeUndefined());
    expect(dialog).not.toHaveTextContent("nothing matches");
    expect(screen.getAllByRole("status").map((s) => s.textContent)).toContain("searching");
    await act(async () => answer());
    await waitFor(() => expect(groupsOf(dialog).collectives).toEqual(["Solo Circle | 1 member"]));
  });

  // A members-only collective found earlier may since have closed to this person.
  it("shows no collective until the server has answered this opening", async () => {
    const delayed: Record<string, Promise<void>> = {};
    const { dialog } = await openPalette({ delayed });
    type("solo");
    await waitFor(() => expect(groupsOf(dialog).collectives).toHaveLength(1));
    fireEvent.keyDown(screen.getByRole("combobox"), { key: "Escape" });
    let answer = () => {};
    delayed["/collectives/search"] = new Promise<void>((done) => (answer = done));
    fireEvent.keyDown(window, { key: "k", metaKey: true });
    const again = await screen.findByRole("dialog", { name: SearchPaletteLabel.Dialog.wire });
    type("solo");
    await waitFor(() => expect(groupsOf(again).transcripts).toBeUndefined());
    expect(again).not.toHaveTextContent("Solo Circle");
    await act(async () => answer());
    await waitFor(() => expect(groupsOf(again).collectives).toHaveLength(1));
  });

  it("leaves the focus where the chosen row put it", async () => {
    await openPalette();
    const box = document.body.appendChild(document.createElement("input"));
    const takeFocus = () => box.focus();
    window.addEventListener("peasant-online:search-transcripts", takeFocus);
    try {
      const all = fixture.opens.find((open) => open.to.startsWith("/discover"))!;
      type(all.typed);
      fireEvent.click(await screen.findByRole("option", { name: new RegExp(all.row) }));
      await waitFor(() => expect(screen.queryByRole("combobox")).toBeNull());
      expect(box).toHaveFocus();
    } finally {
      window.removeEventListener("peasant-online:search-transcripts", takeFocus);
      box.remove();
    }
  });

  it("switches the theme and starts a collective in place", async () => {
    await openPalette();
    const before = document.documentElement.getAttribute("data-theme");
    fireEvent.click(await screen.findByRole("option", { name: SearchPaletteLabel.SwitchTheme.wire }));
    expect(document.documentElement.getAttribute("data-theme")).not.toBe(before);
    fireEvent.keyDown(window, { key: "k", metaKey: true });
    fireEvent.click(await screen.findByRole("option", { name: NewCollectiveLabel.Open.wire }));
    expect(await screen.findByRole("dialog", { name: new RegExp(NewCollectiveLabel.Open.wire) })).toBeInTheDocument();
    expect(pushedRoutes).toEqual([]);
  });
});

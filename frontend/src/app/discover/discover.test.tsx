import { describe, expect, it } from "vitest";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import {
  assertCaseNames,
  cardNamed,
  cards,
  installSurfacesREST,
  installSurfacesTeardown,
  readFixture,
  renderDiscoverPage,
  textOf,
  worldFrom,
  type CardRead,
  type WorldCollective,
  type WorldRefusal,
} from "@/test/mountedCollectivesSurfaces";
import { RequestFailureLabel } from "@/components/requestFailureLabel";

/**
 * The real `/discover` route, driven by `src/testdata/discover.yaml`: the
 * collectives a person can join, a search, joining from a card, and the
 * signed-out and empty states. Only HTTP is stubbed.
 */

type ExpectedCard = Omit<CardRead, "message">;

interface ListCase {
  name: string;
  why: string;
  query: string;
  expect: { request?: string; cards?: ExpectedCard[]; noMatch?: boolean };
}

interface JoinCase {
  name: string;
  why: string;
  card: string;
  discoverable: boolean;
  expect: { request: string; consent: boolean; joined: string; action: CardRead["action"]; message: string };
}

const fixture = readFixture("discover.yaml");
const visible = fixture.visible as WorldCollective[];
const base = {
  contributed: fixture.contributed as string[],
  searchable: fixture.searchable as Array<string | WorldCollective>,
  refusals: fixture.refusals as WorldRefusal[],
};
const freshVisible = () => visible.map((row) => ({ ...row }));
const listCases = fixture.listCases as ListCase[];
const joinCases = fixture.joinCases as JoinCase[];
assertCaseNames("discover.yaml listCases", listCases.map((c) => c.name), [
  "an-empty-search-lists-the-collectives-you-have-not-joined",
  "a-search-shows-what-the-server-matched",
  "a-search-with-no-match-says-so",
]);
assertCaseNames("discover.yaml joinCases", joinCases.map((c) => c.name), [
  "joining-an-open-collective-uses-the-join-route",
  "joining-where-only-members-read-does-not-promise-reading",
  "joining-a-public-collective-says-publishing-is-public",
  "a-refused-join-shows-the-server-reason",
  "a-person-who-is-not-discoverable-consents-before-joining",
]);

installSurfacesTeardown();

const withoutMessage = (card: CardRead): ExpectedCard => {
  const { message: _message, ...rest } = card;
  void _message;
  return rest;
};

/** Types a query and presses Enter, which searches without waiting for typing to settle. */
function search(query: string) {
  const box = screen.getByRole("searchbox", { name: "find a collective" });
  fireEvent.change(box, { target: { value: query } });
  fireEvent.keyDown(box, { key: "Enter" });
}

/** The page once its list of collectives is drawn. */
async function openDiscover() {
  await renderDiscoverPage();
  await screen.findByRole("list", { name: "collectives you can join" });
}

describe("the discover page lists", () => {
  it.each(listCases.map((c) => [c.name, c] as const))("%s", async (_name, c) => {
    const requests = installSurfacesREST(worldFrom({ ...base, visible: freshVisible() }));
    await openDiscover();

    if (c.query) search(c.query);

    if (c.expect.cards) {
      const listName = c.query ? `collectives matching ${c.query}` : "collectives you can join";
      await screen.findByRole("list", { name: listName });
      await waitFor(() => expect(cards().map(withoutMessage), c.why).toEqual(c.expect.cards));
    }
    if (c.expect.noMatch) {
      const empty = await screen.findByTestId("discover-no-match");
      expect(within(empty).getByRole("heading", { name: "no collective matches" })).toBeInTheDocument();
      fireEvent.click(within(empty).getByRole("button", { name: "clear search" }));
      await screen.findByRole("list", { name: "collectives you can join" });
      expect(screen.getByRole("searchbox", { name: "find a collective" })).toHaveValue("");
    }
    if (c.expect.request) {
      expect(requests.map((r) => r.path)).toContain(c.expect.request);
    }
  });
});

describe("joining from discover", () => {
  it.each(joinCases.map((c) => [c.name, c] as const))("%s", async (_name, c) => {
    const world = worldFrom({ ...base, visible: freshVisible(), viewer: { id: "user-viewer", username: "alice-dev", discoverable: c.discoverable } });
    const requests = installSurfacesREST(world);
    await openDiscover();

    fireEvent.click(within(cardNamed(c.card)).getByRole("button", { name: `join ${c.card}` }));

    if (c.expect.consent) {
      const consent = await screen.findByRole("dialog");
      expect(consent).toHaveTextContent("who sees your profile");
      // Nothing is sent before the person consents.
      expect(requests.some((r) => r.method === "POST")).toBe(false);
      fireEvent.click(within(consent).getByRole("checkbox"));
      fireEvent.click(within(consent).getByRole("button", { name: /join/ }));
    }

    await waitFor(() => expect(requests.filter((r) => r.method === "POST").map((r) => r.path)).toEqual([c.expect.request]));
    await waitFor(() => {
      const card = cards().find((read) => read.name === c.card);
      expect(card, c.why).toMatchObject({ joined: c.expect.joined, tags: [], action: c.expect.action, message: c.expect.message });
    });
    // The join button is gone, so the same line is announced.
    expect(textOf(screen.getByRole("status"))).toBe(c.expect.joined && `${c.card}: ${c.expect.joined}`);
    if (c.expect.message) {
      expect(within(cardNamed(c.card)).getByRole("alert")).toHaveTextContent(c.expect.message);
    }
  });

  it("keeps one primary action when a search leaves out what was just joined", async () => {
    const after = fixture.afterJoining as { join: string; query: string; primary: string[] };
    installSurfacesREST(worldFrom({ ...base, visible: freshVisible() }));
    await openDiscover();
    const primaries = () => cards().filter((card) => card.action?.primary).map((card) => card.name);
    fireEvent.click(within(cardNamed(after.join)).getByRole("button", { name: `join ${after.join}` }));
    await waitFor(() => expect(primaries()).toEqual([after.join]));
    await waitFor(() => expect(cards().find((card) => card.name === after.join)?.joined).not.toBe(""));
    search(after.query);
    await screen.findByRole("list", { name: `collectives matching ${after.query}` });
    await waitFor(() => expect(primaries()).toEqual(after.primary));
  });

  it("offers no join on an invite-only collective", async () => {
    installSurfacesREST(worldFrom({ ...base, visible: freshVisible() }));
    await openDiscover();
    const curated = visible.find((row) => row.mode === "curated" && row.role === null);
    if (!curated) throw new Error("discover.yaml must hold a curated collective the viewer has not joined");
    const card = cardNamed(curated.name);
    expect(within(card).queryByRole("button", { name: /join/ })).not.toBeInTheDocument();
    expect(within(card).getByRole("link", { name: `view ${curated.name}` })).toHaveAttribute("href", `/collectives/${curated.id}`);
  });
});

describe("the discover page's other states", () => {
  it("says there is nothing to discover when the person belongs to everything they can see", async () => {
    installSurfacesREST(worldFrom({ ...base, visible: freshVisible().filter((row) => row.role !== null) }));
    await renderDiscoverPage();
    const empty = await screen.findByTestId("discover-empty");
    expect(within(empty).getByRole("button", { name: "new collective" })).toBeInTheDocument();
    expect(within(empty).getByRole("link", { name: "your collectives" })).toHaveAttribute("href", "/collectives");
  });

  it("reports a failed read and reads again on retry", async () => {
    const world = worldFrom({
      ...base,
      visible: freshVisible(),
      refusals: [{ method: "GET", path: "/collectives/visible", status: 503, error: "the collectives service is unavailable" }],
    });
    const requests = installSurfacesREST(world);
    await renderDiscoverPage();
    expect(await screen.findByRole("alert")).toHaveTextContent("the collectives could not be loaded");
    world.refusals = [];
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: RequestFailureLabel.Retry.wire }));
    });
    await screen.findByRole("list", { name: "collectives you can join" });
    expect(requests.filter((r) => r.path === "/collectives/visible").length).toBeGreaterThan(1);
  });

  it("offers a signed-out visitor the sign-in page, coming back here", async () => {
    installSurfacesREST(worldFrom({ ...base, signedIn: false, visible: freshVisible() }));
    await renderDiscoverPage();
    const signedOut = await screen.findByTestId("discover-signed-out");
    expect(within(signedOut).getByRole("link", { name: "log in" })).toHaveAttribute("href", "/login?next=%2Fdiscover");
    expect(screen.queryByRole("searchbox")).not.toBeInTheDocument();
  });

  it("writes its chrome in lowercase", async () => {
    installSurfacesREST(worldFrom({ ...base, visible: freshVisible() }));
    await openDiscover();
    const box = screen.getByRole("searchbox", { name: "find a collective" });
    // The search box says what it finds; the heading stands alone, with no
    // sentence explaining the page beside it.
    expect(box.getAttribute("placeholder")).toBe("collective name or github org");
    const heading = screen.getByRole("heading", { level: 1, name: "discover" });
    expect(heading.parentElement!.querySelectorAll("p")).toHaveLength(0);
    for (const card of cards()) {
      const chrome = [card.members, card.who, card.read, card.transcripts, card.action?.label ?? "", ...card.tags];
      expect(chrome.join(" "), textOf(cardNamed(card.name))).toBe(chrome.join(" ").toLowerCase());
    }
  });
});

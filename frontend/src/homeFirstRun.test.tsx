import { readFileSync } from "node:fs";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { parse } from "yaml";
import { assertExactKeys, assertNamesMatch } from "@/test/fixtureAssertions";
import type { HomeCollectiveCase } from "@/test/homePageFixtures";
import { HomeFirstRunTestId } from "@/components/home/homeFirstRunNames";
import { testdataPath } from "@/test/testdataPath";
import { installHomeRouteREST, installHomeRouteTeardown, renderAppRoute } from "@/test/mountedHomeRoute";

// Home for somebody who has published nothing, on the real root route.
type FirstRunFixture = {
  title: string;
  lede: string;
  steps: string[];
  redaction: string[];
  commands: { where: string; command: string }[];
  links: { name: string; href: string; newTab: boolean }[];
  cases: { name: string; collectives: HomeCollectiveCase[] }[];
  never: string[];
};

const fixture = parse(readFileSync(testdataPath("home-first-run.yaml"), "utf8")) as FirstRunFixture;
assertExactKeys(fixture, ["title", "lede", "steps", "redaction", "commands", "links", "cases", "never"], "home-first-run");
assertNamesMatch(
  fixture.cases.map((c) => c.name),
  ["somebody-in-no-collective", "somebody-already-in-a-collective"],
  "home first run cases",
);

const writeText = vi.fn(async () => {});

installHomeRouteTeardown();
beforeEach(() => {
  writeText.mockClear();
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
});
afterEach(() => {
  Reflect.deleteProperty(navigator, "clipboard");
});

async function mountEmptyHome(collectives: HomeCollectiveCase[] = []) {
  installHomeRouteREST({ viewerUsername: "newcomer", transcripts: [], collectives });
  await renderAppRoute("/");
  return await screen.findByTestId(HomeFirstRunTestId.Root.wire);
}

describe("home before the first publish", () => {
  for (const c of fixture.cases) {
    it(`teaches publishing in order: ${c.name}`, async () => {
      const page = await mountEmptyHome(c.collectives);

      // One title for the page: the library's own heading waits for a library.
      expect(screen.getAllByRole("heading", { level: 1 }).map((h) => h.textContent)).toEqual([fixture.title]);
      expect(page).toHaveTextContent(fixture.lede);
      const steps = within(page).getByRole("list");
      expect(within(steps).getAllByRole("heading", { level: 2 }).map((h) => h.textContent)).toEqual(fixture.steps);
      expect(screen.queryByRole("searchbox")).toBeNull();

      for (const link of fixture.links) {
        const a = within(page).getByRole("link", { name: new RegExp(link.name) });
        expect(a).toHaveAttribute("href", link.href);
        if (link.newTab) expect(a).toHaveAttribute("target", "_blank");
        else expect(a).not.toHaveAttribute("target");
      }
      for (const words of fixture.redaction) expect(page).toHaveTextContent(words);
      for (const words of fixture.never) expect(page.textContent).not.toContain(words);
    });
  }

  it("copies each command exactly, and says so", async () => {
    const page = await mountEmptyHome();
    for (const { where, command } of fixture.commands) {
      expect(page).toHaveTextContent(where);
      const copy = within(page).getByRole("button", { name: `copy ${command}` });
      await act(async () => {
        fireEvent.click(copy);
      });
      expect(writeText).toHaveBeenLastCalledWith(command);
      await waitFor(() => expect(copy).toHaveTextContent("copied"));
    }
  });

  it("offers no copy button where the browser has no clipboard", async () => {
    Reflect.deleteProperty(navigator, "clipboard");
    const page = await mountEmptyHome();
    expect(within(page).queryAllByRole("button")).toEqual([]);
    for (const { command } of fixture.commands) expect(page).toHaveTextContent(command);
  });
});

import { readFileSync } from "node:fs";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { parse } from "yaml";
import { ProfileLibraryLabel, ProfileLibraryTestId } from "@/components/profile/profileLibraryLabel";
import { assertExactKeys, assertNamesMatch } from "@/test/fixtureAssertions";
import {
  installMountedProfileTeardown,
  installProfileRESTFixture,
  LIBRARY_PROJECT,
  renderProfileRoute,
  type MountedProfileFixture,
} from "@/test/mountedProfileRoute";
import { testdataPath } from "@/test/testdataPath";

/**
 * The real profile route, driven by `src/testdata/profile-library.yaml`: every
 * transcript the profile counts can be reached from it. Only HTTP is stubbed.
 */

interface LibraryCase {
  name: string;
  total: number;
  projects: number;
  presses: Array<{ refused: boolean }>;
  expect: { rows: number; says: string | null; button: string | null; first_project: string; projects: number | null };
}

const { cases } = parse(readFileSync(testdataPath("profile-library.yaml"), "utf8")) as { cases: LibraryCase[] };
assertNamesMatch(cases.map((c) => c.name), [
  "a-library-read-whole-says-nothing-at-its-end",
  "a-library-of-exactly-one-read-says-nothing-at-its-end",
  "a-longer-library-says-how-much-is-shown",
  "the-rest-is-one-press-away",
  "a-very-long-library-continues-one-read-at-a-time",
  "a-failed-continuation-keeps-the-rows-and-offers-it-again",
  "trying-again-reaches-the-rest",
], "profile library");
for (const c of cases) {
  assertExactKeys(c, ["name", "total", "projects", "presses", "expect"], c.name);
  assertExactKeys(c.expect, ["rows", "says", "button", "first_project", "projects"], `${c.name} expect`);
}

const PERSON = "alice-dev";
const rowLinks = () => [...document.querySelectorAll<HTMLAnchorElement>('a[href^="/transcripts/library-"]')];
const shownIDs = () => new Set(rowLinks().map((link) => link.getAttribute("href")));

installMountedProfileTeardown();

describe("a person's published library", () => {
  it.each(cases.map((c) => [c.name, c] as const))("%s", async (_name, c) => {
    const world: MountedProfileFixture = {
      profileUsername: PERSON,
      viewerUsername: null,
      contributions: [],
      library: Array.from({ length: c.total }, (_, index) => [`library-${index}`, `project-${index % c.projects}`]),
    };
    installProfileRESTFixture(world);
    await renderProfileRoute(PERSON);
    await waitFor(() => expect(rowLinks().length).toBeGreaterThan(0));

    for (const { refused } of c.presses) {
      world.refusedPages = refused ? [2] : [];
      const button = within(screen.getByTestId(ProfileLibraryTestId.End.wire)).getByRole("button");
      button.focus();
      fireEvent.click(button);
      await waitFor(() => {
        const end = screen.getByTestId(ProfileLibraryTestId.End.wire);
        expect(within(end).queryByRole("button", { name: ProfileLibraryLabel.Loading.wire })).toBeNull();
        if (refused) expect(within(end).getByRole("alert")).toBeInTheDocument();
        else expect(within(end).queryByRole("alert")).toBeNull();
      });
    }

    await waitFor(() => expect(shownIDs().size).toBe(c.expect.rows));
    const end = screen.queryByTestId(ProfileLibraryTestId.End.wire);
    expect(end?.querySelector("p")?.textContent ?? null).toBe(c.expect.says);
    expect(end?.querySelector("button")?.textContent ?? null).toBe(c.expect.button);
    // Pressing the last `show more` doesn't leave a keyboard reader nowhere.
    if (c.presses.length > 0) expect(end?.contains(document.activeElement)).toBe(true);

    expect(screen.getAllByRole("link", { name: LIBRARY_PROJECT })[0].parentElement).toHaveTextContent(`${LIBRARY_PROJECT}${c.expect.first_project}`);
    const numbers = screen.getByLabelText(ProfileLibraryLabel.Numbers.wire);
    expect(within(numbers).getByText(ProfileLibraryLabel.Transcripts.wire).nextElementSibling).toHaveTextContent(String(c.total));
    expect(within(numbers).queryByText(ProfileLibraryLabel.Projects.wire)?.nextElementSibling?.textContent ?? null).toBe(
      c.expect.projects === null ? null : String(c.expect.projects),
    );
  });
});

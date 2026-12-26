import { readFileSync } from "node:fs";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { parse } from "yaml";
import { ProfileLibraryLabel } from "@/components/profile/profileLibraryLabel";
import { deleteQuestionLabel, openTranscriptLabel, TranscriptRowLabel, TranscriptRowTestId } from "@/components/transcript/transcriptRowLabel";
import type { Transcript } from "@/lib/types";
import { assertNamesMatch } from "@/test/fixtureAssertions";
import {
  installMountedProfileTeardown,
  installProfileRESTFixture,
  renderProfileRoute,
  type MountedProfileFixture,
} from "@/test/mountedProfileRoute";
import { testdataPath } from "@/test/testdataPath";

/**
 * The real profile route, driven by `src/testdata/profile-own-view.yaml`: the
 * totals that count private transcripts are the person's own to read, and a row
 * says in words who can read it. Only HTTP is stubbed.
 */

interface NumbersCase {
  name: string;
  viewer: string | null;
  stats?: MountedProfileFixture["stats"];
  memberships?: number;
  agent_total?: number;
  asks: boolean;
  says: string[];
  notice?: string;
}
interface ReadersCase { name: string; viewer: string | null; visibility: Transcript["visibility"]; shares?: string[]; says: string | null }

const { numbers, readers } = parse(readFileSync(testdataPath("profile-own-view.yaml"), "utf8")) as { numbers: NumbersCase[]; readers: ReadersCase[] };
assertNamesMatch(numbers.map((c) => c.name), [
  "the-owner-reads-every-total",
  "one-of-each-is-singular",
  "a-zero-of-the-owners-is-left-out",
  "another-person-reads-the-public-counts-only",
  "a-signed-out-visitor-reads-the-public-counts-only",
  "automated-sessions-are-listed-apart-from-the-projects",
  "totals-that-fail-say-so-and-keep-the-rest",
], "profile numbers");
assertNamesMatch(readers.map((c) => c.name), [
  "a-public-row",
  "a-private-row",
  "a-row-one-collective-holds",
  "a-row-several-collectives-hold",
  "a-row-whose-collectives-are-not-named",
], "profile row readers");

const PERSON = "alice-dev";
/** Reads only the signed-in person may make, whosever profile it is. */
const OWN_READS = ["/users/me/stats", "/users/me/collectives/contributions", "/collectives"];

installMountedProfileTeardown();

describe("the numbers on a profile", () => {
  it.each(numbers.map((c) => [c.name, c] as const))("%s", async (_name, c) => {
    const requested = installProfileRESTFixture({
      profileUsername: PERSON,
      viewerUsername: c.viewer,
      contributions: [],
      library: [["one", "project"], ["two", "project"], ["three", "project"]],
      agentTotal: c.agent_total,
      stats: c.stats,
      memberships: c.memberships,
    });
    await renderProfileRoute(PERSON);
    const line = await screen.findByLabelText(ProfileLibraryLabel.Numbers.wire);
    await waitFor(() => {
      const said = [...line.querySelectorAll("div")].map((figure) => `${figure.querySelector("dd")?.textContent} ${figure.querySelector("dt")?.textContent}`);
      expect(said).toEqual(c.says);
    });
    // Not merely unseen: nobody else's page may have asked for them either.
    expect(OWN_READS.filter((path) => requested.includes(path))).toEqual(c.asks ? OWN_READS : []);
    if (c.notice) await screen.findByText(c.notice);
    expect(document.body.textContent?.includes("could not be loaded")).toBe(c.notice !== undefined);
  });
});

describe("a row of a profile", () => {
  it.each(readers.map((c) => [c.name, c] as const))("%s", async (_name, c) => {
    installProfileRESTFixture({
      profileUsername: PERSON,
      viewerUsername: c.viewer,
      contributions: [],
      library: [["one", "project"]],
      libraryRows: { one: { visibility: c.visibility, shares: c.shares } },
    });
    await renderProfileRoute(PERSON);
    const row = (await screen.findByRole("link", { name: openTranscriptLabel("one") })).parentElement!;
expect(within(row).queryByTestId(TranscriptRowTestId.Readers.wire)?.textContent ?? null).toBe(c.says);
  });

  it("moves the keyboard to the question about deleting, and back when it is called off", async () => {
    installProfileRESTFixture({ profileUsername: PERSON, viewerUsername: PERSON, contributions: [], library: [["one", "project"]] });
    await renderProfileRoute(PERSON);
    fireEvent.click(await screen.findByRole("button", { name: TranscriptRowLabel.Delete.wire }));
    const question = screen.getByRole("group", { name: deleteQuestionLabel("one") });
    expect(question).toHaveFocus();
    fireEvent.click(within(question).getByRole("button", { name: TranscriptRowLabel.Cancel.wire }));
    expect(screen.getByRole("button", { name: TranscriptRowLabel.Delete.wire })).toHaveFocus();
  });
});

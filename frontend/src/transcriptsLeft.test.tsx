import { readFileSync } from "node:fs";
import { act, cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { parse } from "yaml";
import { HomeTestId } from "@/app/homeTestId";
import { HomeWaitingLabel } from "@/components/home/homeWaitingNames";
import { HIDDEN_LEFT_STORAGE_KEY } from "@/lib/transcriptsLeft";
import { assertNamesMatch } from "@/test/fixtureAssertions";
import type { HomeCollectiveCase } from "@/test/homePageFixtures";
import { installHomeRouteREST, installHomeRouteTeardown, renderAppRoute } from "@/test/mountedHomeRoute";
import { testdataPath } from "@/test/testdataPath";

/**
 * The line on home about transcripts still in a collective their owner is not a
 * member of, on the real route, driven by `src/testdata/transcripts-left.yaml`.
 */

interface Visit {
  viewer?: string;
  holds: Record<string, { approved?: number; pending?: number; withdrawn?: number }>;
  in?: Record<string, HomeCollectiveCase["role"]>;
  refused?: string;
  lines: string[];
  links?: string[];
  waiting?: string[];
  hide?: string;
  then?: string[];
}

interface LeftCase {
  name: string;
  storageBlocked?: true;
  stored?: string;
  visits: Visit[];
}

const corpus = parse(readFileSync(testdataPath("transcripts-left.yaml"), "utf8")) as {
  viewer: string;
  collectives: Record<string, { id: string; name: string }>;
  cases: LeftCase[];
};
assertNamesMatch(corpus.cases.map((c) => c.name), [
  "transcripts-left-in-a-collective-have-a-line",
  "one-transcript-is-singular",
  "a-waiting-transcript-is-in-this-line-and-not-in-the-waiting-one",
  "only-waiting-ones-have-a-line-too",
  "transcripts-that-came-out-leave-no-line",
  "a-member-has-no-line",
  "an-invited-person-is-not-a-member-yet",
  "a-member-again-loses-the-line",
  "a-long-name-is-said-whole",
  "two-collectives-have-a-line-each",
  "more-than-two-share-a-line-and-one-hide",
  "a-hidden-line-returns-when-the-number-grows",
  "hiding-one-collective-keeps-the-other",
  "hidden-for-one-account-is-not-hidden-for-another",
  "blocked-storage-hides-until-the-page-is-left",
  "unreadable-storage-hides-nothing",
  "storage-of-another-shape-hides-nothing",
  "unread-memberships-claim-nothing",
  "unread-contributions-claim-nothing",
], "transcripts-left.yaml");

installHomeRouteTeardown();
afterEach(() => vi.restoreAllMocks());

const textOf = (el: Element) => (el.textContent ?? "").replace(/\s+/g, " ").trim();
const leftLines = () => screen.queryAllByTestId(HomeTestId.LeftLine.wire);
const waitingLines = () => screen.queryAllByTestId(HomeTestId.WaitingLine.wire);

/** A device that refuses every read and write, as some privacy settings do. */
function blockStorage() {
  const refuse = () => {
    throw new DOMException("storage is blocked", "SecurityError");
  };
  vi.spyOn(Storage.prototype, "getItem").mockImplementation(refuse);
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(refuse);
}

async function visitHome(visit: Visit) {
  const collective = (key: string) => {
    const found = corpus.collectives[key];
    if (!found) throw new Error(`transcripts-left.yaml: no collective ${key}`);
    return found;
  };
  const { requested } = installHomeRouteREST({
    viewerUsername: visit.viewer ?? corpus.viewer,
    transcripts: [],
    contributions: Object.entries(visit.holds).map(([key, held]) => ({
      ...collective(key),
      approved: held.approved ?? 0,
      pending: held.pending ?? 0,
      withdrawn: held.withdrawn ?? 0,
    })),
    collectives: Object.entries(visit.in ?? {}).map(([key, role]) => ({ ...collective(key), role, members: 3 })),
    // The prefix would also match the other collective routes, which home never asks.
    refused: visit.refused ? [visit.refused] : [],
  });
  await renderAppRoute("/");
  // Both reads have answered, so a line that is missing is missing for good.
  await waitFor(() => expect(requested).toEqual(expect.arrayContaining(["/collectives", "/users/me/collectives/contributions"])));
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
}

it.each(corpus.cases.map((c) => [c.name, c] as const))("%s", async (_name, c) => {
  if (c.stored !== undefined) globalThis.localStorage.setItem(HIDDEN_LEFT_STORAGE_KEY, c.stored);
  if (c.storageBlocked) blockStorage();

  for (const visit of c.visits) {
    await visitHome(visit);
    await waitFor(() => expect(leftLines().map(textOf)).toEqual(visit.lines));
    if (visit.links) {
      expect(leftLines().flatMap((line) => within(line).getAllByRole("link").map((link) => link.getAttribute("href")))).toEqual(visit.links);
    }
    if (visit.waiting) expect(waitingLines().map(textOf)).toEqual(visit.waiting);

    if (visit.hide !== undefined) {
      const line = leftLines().find((el) => textOf(el).includes(visit.hide!));
      if (!line) throw new Error(`${c.name}: no line says ${visit.hide}`);
      fireEvent.click(within(line).getByRole("button"));
      expect(leftLines().map(textOf)).toEqual(visit.then);
      // The pressed button is gone, so the keyboard stays where the line was.
      const said = screen.getByText(HomeWaitingLabel.Hidden.wire);
      expect(said).toHaveFocus();
    }
    cleanup();
    vi.unstubAllGlobals();
  }
});

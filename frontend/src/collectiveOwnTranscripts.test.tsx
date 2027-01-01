import { readFileSync } from "node:fs";
import { VillageCollectiveDataAccess } from "@peasant-labs/schema";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { parse } from "yaml";
import { CollectivePageTestId } from "@/components/collective/page/collectiveHeadLabel";
import { RequestFailureLabel } from "@/components/requestFailureLabel";
import { loadCollectivePageFixtures } from "@/test/collectivePageFixtures";
import { assertNamesMatch } from "@/test/fixtureAssertions";
import { installCollectivePagesTeardown, installCollectiveREST, renderCollectivePage } from "@/test/mountedCollectivePages";
import { testdataPath } from "@/test/testdataPath";

/**
 * The reader's own transcripts on a collective's page, on the real route, driven
 * by `src/testdata/collective-own-transcripts.yaml`.
 */

type OwnRead = "flat" | "grouped";

interface OwnCase {
  name: string;
  role: string | null;
  canRead: boolean;
  mine: number;
  others?: number;
  failing?: OwnRead[];
  held?: OwnRead[];
  drawn: string[];
  afterwards?: string[];
}

const { cases } = parse(readFileSync(testdataPath("collective-own-transcripts.yaml"), "utf8")) as { cases: OwnCase[] };
assertNamesMatch(cases.map((c) => c.name), [
  "own-transcripts-stand-above-the-restricted-box",
  "a-contributor-who-cannot-read-finds-their-own-first",
  "nothing-of-theirs-leaves-the-box-alone",
  "a-signed-out-reader-gets-the-box-without-waiting",
  "a-failed-read-says-so-first",
  "a-failed-read-of-the-helper-threads-says-so-first-too",
  "neither-is-drawn-while-their-own-are-loading",
  "neither-is-drawn-while-one-read-is-loading",
  "neither-is-drawn-while-one-read-is-loading-and-the-other-failed",
  "the-box-comes-alone-once-nothing-of-theirs-is-found",
  "a-reader-of-the-list-does-not-wait",
  "a-member-of-an-empty-collective-keeps-their-own-below",
], "collective-own-transcripts.yaml");

installCollectivePagesTeardown();
const pages = loadCollectivePageFixtures();

const PARTS = new Map<string | undefined, string>([
  [CollectivePageTestId.Restricted.wire, "restricted"],
  [CollectivePageTestId.List.wire, "list"],
]);

/** The parts of the transcripts tab, from top to bottom. */
function drawn(): string[] {
  const marked = screen.getByRole("tabpanel").querySelectorAll<HTMLElement>("[data-testid], [data-failure-panel], .on-yours-item");
  return [...marked].flatMap((element) => {
    if (element.dataset.failurePanel !== undefined) return ["failure"];
    if (element.classList.contains("on-yours-item")) return ["own"];
    return PARTS.get(element.dataset.testid) ?? [];
  });
}

const settle = () => act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)); });

/** Holds and fails the reader's own reads as a case says; `release` lets the held ones answer. */
function standBeforeOwnReads(groupID: string, failing: Set<OwnRead>, held: Set<OwnRead>) {
  const answer = globalThis.fetch;
  const asked: OwnRead[] = [];
  const waiting: (() => void)[] = [];
  vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input), "https://village.test");
    if (!url.pathname.endsWith(`/collectives/${groupID}/my-shares`)) return answer(input, init);
    const read: OwnRead = url.searchParams.has("view") ? "grouped" : "flat";
    asked.push(read);
    const fails = failing.delete(read);
    if (held.has(read)) await new Promise<void>((resolve) => waiting.push(resolve));
    return fails ? new Response("{}", { status: 503 }) : answer(input, init);
  });
  return {
    asked,
    release: () => {
      held.clear();
      waiting.splice(0).forEach((resolve) => resolve());
    },
  };
}

it.each(cases.map((c) => [c.name, c] as const))("%s", async (_name, c) => {
  const world = pages.worldFor({ ...pages.cases[0], role: c.role ?? "", canRead: c.canRead, signedIn: c.role !== null });
  world.group = { ...world.group, data_access: VillageCollectiveDataAccess.MembersOnly };
  world.transcripts = world.transcripts.slice(0, c.others ?? 0);
  world.myShares = Array.from({ length: c.mine }, (_, i) => ({ id: `own-${i}`, title: `session ${i}`, status: "approved" }));
  installCollectiveREST(world);
  const held = new Set(c.held);
  const reads = standBeforeOwnReads(world.group.id, new Set(c.failing), held);

  await renderCollectivePage(world);
  if (c.role !== null) await waitFor(() => expect(new Set(reads.asked)).toEqual(new Set<OwnRead>(["flat", "grouped"])));
  await settle();
  await waitFor(() => expect(drawn()).toEqual(c.drawn));
  if (c.afterwards === undefined) return;

  if (c.held === undefined) {
    c.failing?.forEach((read) => held.add(read));
    fireEvent.click(within(screen.getByRole("tabpanel")).getByRole("button", { name: new RegExp(`^${RequestFailureLabel.Retry.wire}`) }));
    await settle();
    expect(drawn(), "nothing moves while the retry is on its way").toEqual(c.drawn);
  }
  reads.release();
  await waitFor(() => expect(drawn()).toEqual(c.afterwards));
});

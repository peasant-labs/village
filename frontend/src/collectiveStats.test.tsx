import { readFileSync } from "node:fs";
import { screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { parse } from "yaml";
import { CollectiveStatsLabel, collectiveTotalsLabel } from "@/components/collective/page/collectiveStatsLabel";
import { contributionWeeks } from "@/lib/adapters/collectiveStats";
import type { CollectiveTabId } from "@/lib/collectiveSections";
import type { GroupTranscriptStats } from "@/lib/types";
import { loadCollectivePageFixtures } from "@/test/collectivePageFixtures";
import { installCollectivePagesTeardown, installCollectiveREST, renderCollectivePage, textOf } from "@/test/mountedCollectivePages";
import { profileOwner } from "@/test/publicOwnerFixture";
import { testdataPath } from "@/test/testdataPath";

/**
 * The stats tab of the collective page, mounted through its real route and
 * driven by `src/testdata/collective-stats.yaml`. Only HTTP is stubbed.
 */

type Row = [name: string, count: number];
interface StatsCase {
  name: string;
  why: string;
  stats: { transcripts: number; roots?: number; contributors: number; durationMs: number; turns: number; pullRequests: number };
  /** null for a server that does not state them. */
  weekly: Row[] | null;
  models: Row[];
  contributors: Row[];
  /** No charts are expected when only the totals are stated. */
  expect: { totals: string[]; note?: string; aside?: string; bars?: number[]; barNames?: Record<string, string>; harnesses?: Row[]; people?: Row[] };
}
const fixture = parse(readFileSync(testdataPath("collective-stats.yaml"), "utf8")) as {
  now: string;
  weekOfMoment: { timeZones: string[]; moments: { now: string; runningWeek: string }[] };
  requiredNames: string[];
  cases: StatsCase[];
};

installCollectivePagesTeardown();
const { TZ } = process.env;
afterEach(() => {
  vi.useRealTimers();
  if (TZ === undefined) delete process.env.TZ;
  else process.env.TZ = TZ;
});

it("retains every named case", () => {
  expect(fixture.cases.map((c) => c.name).sort()).toEqual([...fixture.requiredNames].sort());
});

const TAB: CollectiveTabId = "stats";

async function openStats(c: StatsCase): Promise<{ panel: HTMLElement; collective: string }> {
  vi.useFakeTimers({ toFake: ["Date"], now: new Date(fixture.now) });
  window.history.replaceState(null, "", `?tab=${TAB}`);
  const pages = loadCollectivePageFixtures();
  const world = pages.worldFor(pages.cases[0]);
  world.counts = {
    stats: {
      total_transcripts: c.stats.transcripts,
      total_root_transcripts: c.stats.roots ?? c.stats.transcripts,
      contributor_count: c.stats.contributors,
      total_turns: c.stats.turns,
      total_duration_ms: c.stats.durationMs,
      total_tokens: 0,
      pull_request_count: c.stats.pullRequests,
      ...(c.weekly && { weekly_transcripts: c.weekly.map(([week_start, transcripts]) => ({ week_start, transcripts })) }),
    } as GroupTranscriptStats,
    models: c.models.map(([model_provider, transcript_count]) => ({ model_provider, transcript_count })),
    contributors: c.contributors.map(([username, transcript_count]) => ({ contributor: profileOwner({ id: username, github_username: username }), transcript_count })),
  };
  installCollectiveREST(world);
  await renderCollectivePage(world);
  screen.getByRole("tab", { name: TAB }).click();
  return { panel: await screen.findByRole("tabpanel", { name: TAB }), collective: world.group.name };
}

const rowsOf = (list: HTMLElement): Row[] =>
  within(list)
    .getAllByRole("listitem")
    .map((item) => [textOf(item.querySelector("bdi")!), Number(textOf(item.querySelector(".gan-m-value")!))]);

describe("the collective's stats", () => {
  it.each(fixture.cases.map((c) => [c.name, c] as const))("%s", async (_name, c) => {
    const { panel, collective } = await openStats(c);
    expect(within(within(panel).getByRole("list", { name: collectiveTotalsLabel(collective) })).getAllByRole("listitem").map(textOf), c.why).toEqual(c.expect.totals);
    expect(panel.querySelector(".pub-line")?.textContent, c.why).toBe(c.expect.note);
    if (c.expect.harnesses === undefined) {
      expect(within(panel).queryAllByRole("region")).toEqual([]);
      return;
    }
    expect(rowsOf(within(panel).getByRole("region", { name: CollectiveStatsLabel.Harness.wire }))).toEqual(c.expect.harnesses);
    expect(rowsOf(within(panel).getByRole("region", { name: CollectiveStatsLabel.Contributor.wire }))).toEqual(c.expect.people);
    const chart = within(panel).queryByRole("region", { name: CollectiveStatsLabel.Weekly.wire });
    expect(chart === null, c.why).toBe(c.expect.bars === undefined);
    if (!chart) return;
    expect(chart).toHaveTextContent(c.expect.aside!);
    const names = within(chart).getAllByRole("img").map((bar) => bar.getAttribute("aria-label") ?? "");
    expect(names.map((name) => Number.parseInt(name, 10)), c.why).toEqual(c.expect.bars);
    for (const [place, name] of Object.entries(c.expect.barNames ?? {})) expect(names[Number(place)]).toBe(name);
  });

  it("starts every week on the UTC Monday, whatever the browser's time zone", () => {
    const day = (date: Date) => [date.getFullYear(), date.getMonth() + 1, date.getDate()].map((part) => String(part).padStart(2, "0")).join("-");
    for (const zone of fixture.weekOfMoment.timeZones) {
      process.env.TZ = zone;
      expect(Intl.DateTimeFormat().resolvedOptions().timeZone, "the zone took effect").toBe(zone);
      for (const { now, runningWeek } of fixture.weekOfMoment.moments) {
        const weeks = contributionWeeks([{ week_start: runningWeek, transcripts: 3 }], new Date(now));
        expect([day(weeks.at(-1)!.start), weeks.at(-1)!.value], `${zone} at ${now}`).toEqual([runningWeek, 3]);
        expect(weeks.map((week) => week.start.getDay() + week.start.getHours()), "every bar is a Monday at midnight").toEqual(weeks.map(() => 1));
      }
    }
  });
});

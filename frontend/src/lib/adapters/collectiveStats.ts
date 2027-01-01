/**
 * What the collective's stats tab draws, from the counts the server states. Every
 * number here is the collective's own total, never a count of the rows a page holds.
 */
import { CollectiveStatsLabel } from "@/components/collective/page/collectiveStatsLabel";
import { formatRecordedDuration, ownerHandle } from "@/lib/format";
import { formatInteger, providerDisplayName } from "@/lib/ft-ui";
import { isHarness } from "@/lib/harness";
import { publicProfile } from "@/lib/publicOwner";
import type { GroupContributor, GroupModelBreakdown, GroupTranscriptStats } from "@/lib/types";

const DAY_MS = 86_400_000;
const WEEK_MS = 7 * DAY_MS;

/** How many weeks the chart shows, the running one last. */
export const WEEKS_SHOWN = 12;

export interface WeekBar {
  /** The Monday, as this browser's own midnight: the chart names a day by its local date. */
  start: Date;
  /** The first moment after the week. */
  end: Date;
  value: number;
}

/** The Monday, UTC, of the week a moment is in. */
function mondayOf(moment: number): number {
  const day = Math.floor(moment / DAY_MS);
  // 1970-01-01 was a Thursday, three days after a Monday
  return (day - ((day + 3) % 7)) * DAY_MS;
}

/** The same calendar day at this browser's midnight. */
function localDay(utcMidnight: number): Date {
  const day = new Date(utcMidnight);
  return new Date(day.getUTCFullYear(), day.getUTCMonth(), day.getUTCDate());
}

/** The last weeks up to the running one. The server leaves an empty week out; here it is a zero. */
export function contributionWeeks(weekly: GroupTranscriptStats["weekly_transcripts"], now: Date): WeekBar[] {
  const counts = new Map(weekly.map((week) => [Date.parse(week.week_start), week.transcripts]));
  const running = mondayOf(now.getTime());
  return Array.from({ length: WEEKS_SHOWN }, (_, index) => {
    const start = running - (WEEKS_SHOWN - 1 - index) * WEEK_MS;
    return { start: localDay(start), end: localDay(start + WEEK_MS), value: counts.get(start) ?? 0 };
  });
}

/** The totals over the chart. */
export function collectiveTotals(stats: GroupTranscriptStats): { label: string; value: string }[] {
  const total = (count: number, one: string, many: string) => ({ label: count === 1 ? one : many, value: formatInteger(count) });
  return [
    total(stats.total_transcripts, "transcript", "transcripts"),
    total(stats.contributor_count, "contributor", "contributors"),
    { label: "in sessions", value: formatRecordedDuration(stats.total_duration_ms) },
    total(stats.total_turns, "turn", "turns"),
    total(stats.pull_request_count, "pull request", "pull requests"),
  ];
}

/** The transcripts each harness recorded. A value outside the known harnesses keeps its own name. */
export function harnessRows(models: readonly GroupModelBreakdown[]) {
  return models.map(({ model_provider: harness, transcript_count: value }) => ({
    key: harness,
    label: isHarness(harness) ? providerDisplayName(harness) : harness,
    chrome: isHarness(harness),
    value,
  }));
}

/**
 * The transcripts each contributor gave. The server lists only the people this viewer may see, so
 * the transcripts of the others are one row that names nobody, and the rows add up to the total.
 */
export function contributorRows(contributors: readonly GroupContributor[], total: number) {
  const rows = contributors.map((contributor, index) => {
    const profile = publicProfile(contributor.contributor);
    return { key: profile?.id ?? `anonymous-${index}`, label: ownerHandle(contributor.contributor), value: contributor.transcript_count, muted: false };
  });
  const unnamed = total - rows.reduce((sum, row) => sum + row.value, 0);
  return unnamed > 0 ? [...rows, { key: "unnamed", label: CollectiveStatsLabel.NotListed.wire, value: unnamed, muted: true }] : rows;
}

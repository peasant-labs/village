"use client";

import { MetricsBucket, MetricTotals, PeriodBars, RankedBars } from "@peasant-labs/fairtrade/analytics";
import { CollectiveStatsLabel, collectiveTotalsLabel, includesChildSessions } from "@/components/collective/page/collectiveStatsLabel";
import { rootChildCounts } from "@/lib/adapters/collective";
import { collectiveTotals, contributionWeeks, contributorRows, harnessRows, WEEKS_SHOWN } from "@/lib/adapters/collectiveStats";
import { formatInteger, ProviderIcon } from "@/lib/ft-ui";
import { isHarness } from "@/lib/harness";
import type { GroupContributor, GroupModelBreakdown, GroupTranscriptStats } from "@/lib/types";

/**
 * The collective in numbers: its totals, what was contributed each week, and
 * who and what it came from. The same drawings as the local app's metrics page.
 */
export default function CollectiveStats({
  name,
  stats,
  models,
  contributors,
  now,
}: {
  name: string;
  stats: GroupTranscriptStats;
  models: readonly GroupModelBreakdown[];
  contributors: readonly GroupContributor[];
  now: Date;
}) {
  // A server older than this page states no weeks. The chart is left out then: a chart of zeros
  // would be wrong, and a page that failed over it would hide the transcripts too.
  const weekly: GroupTranscriptStats["weekly_transcripts"] | undefined = stats.weekly_transcripts;
  const weeks = weekly && contributionWeeks(weekly, now);
  const { children } = rootChildCounts(stats);
  return (
    <div className="on-section gan-m">
      <MetricTotals label={collectiveTotalsLabel(name)} items={collectiveTotals(stats)} />
      {children > 0 && <p className="pub-line">{includesChildSessions(children)}</p>}
      {stats.total_transcripts > 0 && (
        <>
          {weeks && (
            <PeriodBars
              title={CollectiveStatsLabel.Weekly.wire}
              aside={`${formatInteger(weeks.reduce((sum, week) => sum + week.value, 0))} in ${WEEKS_SHOWN} weeks`}
              bucket={MetricsBucket.Week}
              periods={weeks}
              unit={["transcript", "transcripts"]}
            />
          )}
          <div className="gan-m-pair">
            <RankedBars
              title={CollectiveStatsLabel.Harness.wire}
              rows={harnessRows(models).map((row) => ({ ...row, icon: isHarness(row.key) ? <ProviderIcon harness={row.key} accent /> : undefined }))}
            />
            <RankedBars title={CollectiveStatsLabel.Contributor.wire} rows={contributorRows(contributors, stats.total_transcripts)} />
          </div>
        </>
      )}
    </div>
  );
}

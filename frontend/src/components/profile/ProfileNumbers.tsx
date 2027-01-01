import type { UserStats } from "@/lib/queries/account";
import { formatCount } from "@/lib/ft-ui";
import { ProfileLibraryLabel } from "./profileLibraryLabel";

/** What only the person themselves is told: the counts include private transcripts. */
export interface OwnTotals {
  stats?: UserStats;
  collectives?: number;
}

interface ProfileNumbersProps {
  transcripts: number;
  /** Null while transcripts are still to come: a count of what is read so far is no total. */
  projects: number | null;
  /** Automated sessions are listed after the projects, so the projects are those of the rest. */
  hasAgentSessions: boolean;
  /** Null for every other reader of the profile. */
  own: OwnTotals | null;
}

/** The counts under a person's name, in one line that wraps. A zero of the person's own is left out. */
export default function ProfileNumbers({ transcripts, projects, hasAgentSessions, own }: ProfileNumbersProps) {
  const label = ProfileLibraryLabel;
  const figures = [
    { label: transcripts === 1 ? label.Transcript : label.Transcripts, value: transcripts.toLocaleString("en-US") },
    ...(projects === null ? [] : [{
      label: hasAgentSessions ? label.MainProjects : projects === 1 ? label.Project : label.Projects,
      value: projects.toLocaleString("en-US"),
    }]),
    ...(own?.collectives ? [{ label: own.collectives === 1 ? label.Collective : label.Collectives, value: own.collectives.toLocaleString("en-US") }] : []),
    ...(own?.stats?.pull_request_count ? [{
      label: own.stats.pull_request_count === 1 ? label.PullRequest : label.PullRequests,
      value: own.stats.pull_request_count.toLocaleString("en-US"),
    }] : []),
    ...(own?.stats?.total_tokens ? [{ label: label.Tokens, value: formatCount(own.stats.total_tokens) }] : []),
  ];
  return (
    <dl className="on-stats on-profile-stats" aria-label={label.Numbers.wire}>
      {figures.map((figure) => (
        <div key={figure.label.wire} className="on-stat"><dt>{figure.label.wire}</dt><dd>{figure.value}</dd></div>
      ))}
    </dl>
  );
}

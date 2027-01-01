import { closed } from "@peasant-labs/fairtrade/closed-value";
import { VillageProjectNameSource } from "@peasant-labs/schema";
import {
  assertNameSourceExhaustive,
  type GroupTranscript,
  type NameSource,
  type TranscriptRow,
} from "@/lib/types";
import { publicProfile, type PublicOwner, type PublicProfile } from "@/lib/publicOwner";

/**
 * Format a model identifier into a human-readable name.
 * e.g. "claude-opus-4-5-20251101" → "Claude Opus 4.5"
 */
export function formatModelName(
  modelName: string | null | undefined,
  provider: string | null | undefined
): string {
  if (!modelName) {
    if (provider) {
      return provider.charAt(0).toUpperCase() + provider.slice(1).toLowerCase();
    }
    return "";
  }

  let s = modelName;

  // Strip date suffix (8+ digits at end after a dash)
  s = s.replace(/-\d{8,}$/, "");

  // Split on dashes
  const parts = s.split("-");

  // Combine adjacent digit groups into version numbers (e.g. ["4", "5"] → "4.5")
  const result: string[] = [];
  let i = 0;
  while (i < parts.length) {
    if (
      i + 1 < parts.length &&
      /^\d+$/.test(parts[i]) &&
      /^\d+$/.test(parts[i + 1])
    ) {
      result.push(`${parts[i]}.${parts[i + 1]}`);
      i += 2;
    } else {
      result.push(parts[i]);
      i++;
    }
  }

  // Title-case each word
  return result
    .map((w) => (w ? w.charAt(0).toUpperCase() + w.slice(1) : w))
    .join(" ");
}

/**
 * Human-readable explanation of a {@link NameSource} tier, for a tooltip or
 * `title` attribute next to a rendered project name — so a viewer can tell
 * an owner-chosen name from one the resolver inferred. This is the one live
 * consumer that must handle every {@link NameSource} member: the `default`
 * branch calls {@link assertNameSourceExhaustive}, so adding a tier to the
 * union without adding a `case` here fails the BUILD (see
 * `NameSource`'s doc comment and the compile-time mutation this proves in
 * the slice's completion report).
 */
export function describeNameSource(source: NameSource): string {
  switch (source) {
    case VillageProjectNameSource.Override:
      return "Renamed by the project owner";
    case VillageProjectNameSource.Consented:
      return "From the transcript's stored project name";
    case VillageProjectNameSource.Remote:
      return "From the transcript's git remote";
    case VillageProjectNameSource.Path:
      return "From the project's redacted local path";
    case VillageProjectNameSource.Privacy:
      return "Auto-generated from the project's privacy-safe identity";
    default:
      return assertNameSourceExhaustive(source);
  }
}

/** One project's transcripts, grouped and ready to render. */
export interface ProjectGroup<T> {
  project: string;
  project_hash: string;
  items: T[];
}

/**
 * The result of {@link groupByProject}: the real groups to render, plus any
 * items that could not be grouped because they arrived with no
 * `project_hash` despite the wire contract guaranteeing one (see
 * `Transcript.project_hash`'s doc comment for the guarantee's provenance).
 * `malformed` is expected to always be empty; a non-empty array is evidence
 * of a genuine backend contract violation, not a normal UI state, and
 * callers should surface it as a scoped, non-crashing notice rather than
 * silently dropping the affected transcripts or hiding the rest of a
 * person's project list behind a page-level crash.
 */
export interface ProjectGroupingResult<T> {
  groups: ProjectGroup<T>[];
  malformed: T[];
}

/**
 * Group transcript list items by project identity.
 *
 * Keyed on `project_hash` — a project has no row of its own; it IS the
 * distinct `(owner, project_hash)` pair. Two transcripts sharing a hash
 * always collapse into ONE group and render the ONE server-resolved
 * `project_display_name`, even when their raw `project_name` columns
 * disagree (one consented, one a Peasant privacy label) — that
 * mixed-name-same-hash case is exactly what the old name-keyed grouping got
 * wrong. Two different guards cover two different regressions here, and
 * they are NOT interchangeable. This function's parameter type no longer
 * carries a raw `project_name` field at all, so a regression that keys on
 * THAT specific, no-longer-present field is a compile-time type error. A
 * regression that keys on a field the type DOES still carry —
 * `project_display_name`, for instance — compiles cleanly; nothing about
 * the type shape rules it out. That class of regression is caught only at
 * runtime, by the fixture cases above (a distinct-hashes-same-display-name
 * case is exactly the kind of row that diverges under a display-name key
 * but not under a hash key). Do not read the compile-time point as
 * covering the general "no regression to name-keyed grouping" claim, and
 * do not treat the fixture coverage above as redundant with it — it is
 * doing real, non-overlapping work. There is no "Other" fallback: an item
 * with no `project_hash` is not folded into a synthetic bucket alongside
 * real projects — it is
 * reported back separately via {@link ProjectGroupingResult.malformed} so
 * the caller can render it as an anomaly, not a project.
 *
 * This function never throws. A missing `project_hash` is a genuine
 * contract violation (see `Transcript.project_hash`'s doc comment), but a
 * rendering-layer function crashing an entire person's project list over
 * one malformed row would turn a cosmetic problem into an outage; the
 * caller decides how to surface `malformed` (e.g. a notice scoped to just
 * that anomaly) while every well-formed group still renders normally.
 *
 * Returns groups sorted by most recent transcript, with transcripts within
 * each group sorted by `published_at` descending.
 */
export function groupByProject<
  T extends {
    transcript: {
      project_hash: string | null;
      project_display_name: string | null;
      published_at: string;
    };
  }
>(items: T[]): ProjectGroupingResult<T> {
  const groups = new Map<string, { displayName: string; items: T[] }>();
  const malformed: T[] = [];

  for (const item of items) {
    // A null hash is withheld (an anonymous owner, never on a person's own
    // library); an empty one is a contract violation. Neither is a project,
    // so both are reported apart rather than thrown -- see this function's
    // doc comment.
    const hash = item.transcript.project_hash;
    if (!hash) {
      malformed.push(item);
      continue;
    }
    if (!groups.has(hash)) {
      groups.set(hash, { displayName: item.transcript.project_display_name ?? hash, items: [] });
    }
    groups.get(hash)!.items.push(item);
  }

  // Sort transcripts within each group by published_at desc
  for (const group of groups.values()) {
    group.items.sort((a, b) =>
      publishedAtDescending(a.transcript.published_at, b.transcript.published_at)
    );
  }

  // Sort groups by most recent transcript
  const sortedGroups = Array.from(groups.entries())
    .map(([project_hash, group]) => ({
      project: group.displayName,
      project_hash,
      items: group.items,
    }))
    .sort((a, b) =>
      publishedAtDescending(
        a.items[0].transcript.published_at,
        b.items[0].transcript.published_at
      )
    );

  return { groups: sortedGroups, malformed };
}

/**
 * Most recently published first, for two `published_at` values off the wire.
 *
 * One comparator, because the home page sorted its recent list one way while
 * this file grouped the SAME rows another: a timestamp that does not parse
 * sorted last in one place and produced an unspecified order in the other. A
 * value that does not parse sorts last rather than throwing or scrambling the
 * rows around it.
 *
 * Two unparseable values keep the order they arrived in. That arm cannot be
 * told from returning any other non-negative number, because a sort never moves
 * a pair on a non-negative comparison; only a negative return would reorder.
 */
export function publishedAtDescending(a: string, b: string): number {
  const at = Date.parse(a);
  const bt = Date.parse(b);
  if (Number.isNaN(at) && Number.isNaN(bt)) return 0;
  if (Number.isNaN(at)) return 1;
  if (Number.isNaN(bt)) return -1;
  return bt - at;
}

/**
 * A group of a collective's transcripts that all belong to the same
 * repository, keyed off each transcript's git remote (with a project-name
 * fallback). Carries pre-aggregated rollups so the UI can render the repo
 * card without re-walking the transcript list.
 */
export interface RepoGroup<T> {
  /** Stable grouping key — the raw git remote when present, else a synthetic key. */
  key: string;
  /** Human-readable repo name derived from the remote/project. */
  name: string;
  /** Raw git remote, or null when the transcripts had no attributable remote. */
  remote: string | null;
  /** True when this is the catch-all bucket for transcripts with no git context. */
  unattributed: boolean;
  transcripts: T[];
  transcriptCount: number;
  /** Distinct contributors the viewer may identify (by profile id). */
  contributorCount: number;
  /** Sessions whose owner is anonymous to the viewer. They carry no id, so
   *  they are counted as sessions: how many people they belong to is unknown,
   *  and merging them into one contributor would claim one person. */
  anonymousSessionCount: number;
}

const UNATTRIBUTED_KEY = "__unattributed__";

/**
 * A transcript's token total: the legacy `token_count` when present, else
 * `tokens_in` plus `tokens_out` with a missing side counted as zero, and null
 * when all three are absent. A publish stores the split and leaves
 * `token_count` null. This restates the order the server applies for
 * `sort=tokens` (`discoveryTokenTotalSQL` in the backend's transcripts.go);
 * the two change together.
 */
export function transcriptTokenTotal(t: {
  token_count: number | null;
  tokens_in: number | null;
  tokens_out: number | null;
}): number | null {
  if (t.token_count != null) return t.token_count;
  if (t.tokens_in == null && t.tokens_out == null) return null;
  return (t.tokens_in ?? 0) + (t.tokens_out ?? 0);
}

/**
 * Total tokens for a transcript, as {@link transcriptTokenTotal}, with an
 * absent total read as zero — matching the collective data browser.
 */
export function transcriptTokens(t: {
  token_count: number | null;
  tokens_in: number | null;
  tokens_out: number | null;
}): number {
  return transcriptTokenTotal(t) ?? 0;
}

/** What the contract's repository label ("host:owner/repo") starts with for a
 *  repository on GitHub, the host whose name goes without saying. */
const GITHUB_LABEL_PREFIX = "github.com:";

/** The contract's repository label as people write it: "acme/ingest-api" on
 *  GitHub, "gitlab.example.corp/acme/ingest-api" anywhere else. */
function repositoryName(label: string): string {
  return label.startsWith(GITHUB_LABEL_PREFIX) ? label.slice(GITHUB_LABEL_PREFIX.length) : label.replace(":", "/");
}

/**
 * Group a collective's transcripts by repository.
 *
 * The repo key is derived from each transcript's `git_remote` (the same field
 * the local peasant app uses to relate transcripts to repos/commits). When a
 * transcript carries no remote, it falls into a single "Unattributed" bucket.
 * Groups are sorted by transcript count descending (Unattributed always last),
 * and transcripts within a group are sorted by `published_at` descending.
 */
export function groupByRepo<
  T extends {
    owner: PublicOwner;
    git_remote: string | null;
    project_name: string | null;
    // The remote-derived label ("host:owner/repo"), NOT the resolved
    // project identity — see the label-selection comment below for why
    // this axis must not read project_display_name. "" (never null) when
    // no remote is known — see the field's doc comment in @/lib/types.
    project_remote_label: string | null;
    published_at: string;
  }
>(items: T[]): RepoGroup<T>[] {
  const buckets = new Map<string, T[]>();

  for (const item of items) {
    const remote = item.git_remote?.trim() || null;
    // Key on the raw remote so two transcripts with the same remote but
    // different project-name fallbacks still land together. Transcripts with
    // no remote collapse into the shared Unattributed bucket.
    const key = remote ?? UNATTRIBUTED_KEY;
    if (!buckets.has(key)) buckets.set(key, []);
    buckets.get(key)!.push(item);
  }

  const groups: RepoGroup<T>[] = Array.from(buckets.entries()).map(
    ([key, groupItems]) => {
      const unattributed = key === UNATTRIBUTED_KEY;
      const remote = unattributed ? null : key;

      groupItems.sort(
        (a, b) =>
          new Date(b.published_at).getTime() -
          new Date(a.published_at).getTime()
      );

      const contributors = new Set(
        groupItems.flatMap((i) => {
          const profile = publicProfile(i.owner);
          return profile ? [profile.id] : [];
        }),
      );
      const anonymousSessionCount = groupItems.filter((i) => publicProfile(i.owner) === null).length;

      // Repo grouping is a DIFFERENT axis from project identity, and its
      // label must stay on that axis too. This bucket keys on the raw
      // git_remote, and its "Unattributed" fallback is NOT the deleted
      // project-level "unattributed" concept — it fires only when a
      // transcript carries no remote at all, independent of project_hash.
      // An earlier revision of this function labelled the attributed
      // bucket with `project_display_name` (the resolved PROJECT identity
      // — override > consented > remote > privacy), which is the wrong
      // field here: that resolution folds in an owner's rename or a
      // consented project name, neither of which describes THIS remote —
      // two transcripts sharing one git_remote could carry different
      // project_hash values (e.g. a fork, or a rename of the on-disk
      // folder) and therefore different resolved project names, which
      // would make the bucket's label disagree with its own grouping key.
      // `project_remote_label` is the field actually derived FROM the
      // remote (`host:owner/repo`, schema.RemoteLabel), so it is the one
      // that can never desync from a bucket keyed on that same remote.
      // Falls back to the raw remote (the bucket key itself) only in the
      // rare case a legacy/malformed remote parses to no label at all.
      const name = unattributed
        ? "Unattributed"
        : repositoryName(groupItems[0].project_remote_label ?? "") || remote || "Unattributed";

      return {
        key,
        name,
        remote,
        unattributed,
        transcripts: groupItems,
        transcriptCount: groupItems.length,
        contributorCount: contributors.size,
        anonymousSessionCount,
      };
    }
  );

  // Sort by transcript count desc; the Unattributed bucket always sinks last
  // so attributed repos lead the list.
  return groups.sort((a, b) => {
    if (a.unattributed !== b.unattributed) return a.unattributed ? 1 : -1;
    return b.transcriptCount - a.transcriptCount;
  });
}

/**
 * The heading for a project the server withheld (the owner is anonymous to
 * the viewer), where a heading needs text. Anywhere a project is optional, a
 * withheld one is simply not shown.
 */
export const HIDDEN_PROJECT_LABEL = "hidden project";

/**
 * One collective-browse transcript as a transcript list reads it: the
 * transcript and the owner the server resolved for this viewer.
 */
export function collectiveTranscriptRow(t: GroupTranscript): TranscriptRow {
  return { transcript: t, owner: t.owner };
}

/**
 * How a transcript author is attributed: their username, or "anon".
 *
 * The server has already decided what this viewer may see, so this only
 * renders it. An anonymous owner, an owner of a kind this app does not know,
 * and a missing owner all read as "anon", with no profile to link or draw.
 */
export function resolveAttribution(owner: PublicOwner | null | undefined): {
  anonymous: boolean;
  label: string;
  profile: PublicProfile | null;
} {
  const profile = publicProfile(owner);
  return profile
    ? { anonymous: false, label: profile.username, profile }
    : { anonymous: true, label: "anon", profile: null };
}

/** An owner as a handle: `@username`, or a bare "anon" that names nobody. */
export function ownerHandle(owner: PublicOwner | null | undefined): string {
  const attribution = resolveAttribution(owner);
  return attribution.anonymous ? attribution.label : `@${attribution.label}`;
}

/**
 * Returns a human-readable tooltip string for a visibility level.
 */
export function visibilityTooltip(
  visibility: string,
  shares?: { group_name: string }[]
): string {
  switch (visibility) {
    case "public":
      return "Visible to everyone";
    case "shared": {
      if (shares && shares.length > 0) {
        const names = shares.map((s) => s.group_name).join(", ");
        return `Shared with: ${names}`;
      }
      return "Shared with specific collectives";
    }
    case "private":
      return "Only visible to you";
    default:
      return visibility;
  }
}

const MINUTE_MS = 60_000;
const HOUR_MS = 60 * MINUTE_MS;
const DAY_MS = 24 * HOUR_MS;

/**
 * How long ago an ISO timestamp was, in the short words a list column has room
 * for: `just now`, `12m ago`, `2h ago`, `yesterday`, `3d ago`, `last week`,
 * `5w ago`, and past eight weeks the date itself.
 *
 * `now` is a parameter so a caller that renders a whole list reads one clock
 * for every row, and so the rule can be tested without faking time. A value
 * that does not parse states nothing (an empty string) rather than a wrong
 * age; a timestamp in the future, which only a skewed clock produces, reads as
 * `just now`.
 */
export function formatRelativeTime(iso: string, now: number = Date.now()): string {
  const at = Date.parse(iso);
  if (Number.isNaN(at)) return "";
  const age = now - at;
  if (age < MINUTE_MS) return "just now";
  if (age < HOUR_MS) return `${Math.floor(age / MINUTE_MS)}m ago`;
  if (age < DAY_MS) return `${Math.floor(age / HOUR_MS)}h ago`;
  if (age < 2 * DAY_MS) return "yesterday";
  if (age < 7 * DAY_MS) return `${Math.floor(age / DAY_MS)}d ago`;
  if (age < 14 * DAY_MS) return "last week";
  if (age < 56 * DAY_MS) return `${Math.floor(age / (7 * DAY_MS))}w ago`;
  return new Date(at).toLocaleDateString("en-US", {
    month: "short",
    day: "numeric",
    year: "numeric",
    timeZone: "UTC",
  });
}

/**
 * A recorded duration for a summary line: whole hours once there is at least
 * one (`31h`), whole minutes below that (`45m`), and `0m` for nothing. A total
 * across many sessions is read at a glance, so it is rounded down rather than
 * spelled to the second.
 */
export function formatRecordedDuration(ms: number): string {
  if (!Number.isFinite(ms) || ms < MINUTE_MS) return "0m";
  if (ms < HOUR_MS) return `${Math.floor(ms / MINUTE_MS)}m`;
  return `${Math.floor(ms / HOUR_MS).toLocaleString("en-US")}h`;
}

/** The words {@link formatTimeLeft} uses where a count of days doesn't fit. */
export const TimeLeft = {
  Expired: closed("expired", "the time has passed"),
  Today: closed("today", "less than a day is left"),
  Tomorrow: closed("tomorrow", "one whole day is left"),
} as const;

/**
 * How long something has left, for a column headed "expires": `today` inside
 * the last day, `tomorrow`, then `in 12 days`. A time already past reads
 * `expired`, which only a list read just before the server dropped the row
 * shows. A value that does not parse states nothing.
 */
export function formatTimeLeft(iso: string, now: number = Date.now()): string {
  const at = Date.parse(iso);
  if (Number.isNaN(at)) return "";
  const left = at - now;
  if (left <= 0) return TimeLeft.Expired.wire;
  if (left < DAY_MS) return TimeLeft.Today.wire;
  const days = Math.floor(left / DAY_MS);
  return days === 1 ? TimeLeft.Tomorrow.wire : `in ${days} days`;
}

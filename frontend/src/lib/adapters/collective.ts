/**
 * The collective pages' view models: what the fairtrade collectives views
 * (`CollectivesView`, `CollectiveDetailView`, `CollectiveSettingsView`) and the
 * repo picker read, built from the wire. Every function here is pure; the pages
 * fetch and write, and pass the results through.
 *
 * The copy in the three policy boxes restates what the server already decided
 * (`data_access`, `acceptance_mode`, `your_role`, `can_read`). It decides
 * nothing: if the server's rule changes, this copy is what has to move with it.
 */
import type { ComponentProps } from "react";
import { ReadChoiceLabel } from "@/lib/collectivePolicyLabel";
import {
  zVillageUpdateGroupRequest,
  type VillageAvailableRepository,
  type VillageCollectiveSearchResult,
  type VillageUpdateGroupRequest,
} from "@peasant-labs/schema";
import type { CollectiveDetailView, CollectivesView } from "@peasant-labs/fairtrade/commons";
import { ownerHandle } from "@/lib/format";
import { publicProfile } from "@/lib/publicOwner";
import { formatCount } from "@/lib/ft-ui";
import type {
  Group,
  GroupMember,
  GroupTranscript,
  GroupTranscriptStats,
  LinkedRepository,
  VisibleGroup,
} from "@/lib/types";

type ListData = NonNullable<NonNullable<ComponentProps<typeof CollectivesView>>["data"]>;
type DetailData = NonNullable<NonNullable<ComponentProps<typeof CollectiveDetailView>>["data"]>;

export type CollectiveRow = NonNullable<ListData["collectives"]>[number];
export type CollectiveData = NonNullable<DetailData["collective"]>;
// The settings view's own data type is untyped from fairtrade 0.0.35; the
// create form on the collectives view carries the same policy choice type.
export type PolicyChoice = NonNullable<ListData["whoCanPublish"]>[number];
export type CollectiveTranscriptRow = NonNullable<CollectiveData["transcripts"]>[number];

/** The caller's standing in a collective, as `GET /collectives/{id}` states it. */
export type CollectiveRole = "" | "pending" | "contributor" | "member" | "owner";

/** A role that belongs to the collective, as opposed to a pending request. */
export function isMemberRole(role: string | null | undefined): boolean {
  return role === "owner" || role === "member" || role === "contributor";
}

// ── time ─────────────────────────────────────────────────────────────────────

/**
 * When something happened, relative to `now`: `12m ago`, `2h ago`, `yesterday`,
 * `3d ago`, `last week`, then the date. An unreadable timestamp says nothing.
 */
export function relativeWhen(iso: string | null | undefined, now: Date): string | undefined {
  if (!iso) return undefined;
  const then = new Date(iso);
  if (Number.isNaN(then.getTime())) return undefined;
  const minutes = Math.floor((now.getTime() - then.getTime()) / 60_000);
  if (minutes < 1) return "just now";
  if (minutes < 60) return `${minutes}m ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ago`;
  const days = Math.floor(hours / 24);
  if (days === 1) return "yesterday";
  if (days < 7) return `${days}d ago`;
  if (days < 14) return "last week";
  return then.toLocaleDateString("en-US", {
    month: "short",
    day: "numeric",
    year: then.getFullYear() === now.getFullYear() ? undefined : "numeric",
  });
}

/** "member for 5mo" / "joined today", from the caller's join date. */
export function memberSince(iso: string | null | undefined, now: Date): string | null {
  if (!iso) return null;
  const joined = new Date(iso);
  if (Number.isNaN(joined.getTime())) return null;
  const days = Math.floor((now.getTime() - joined.getTime()) / 86_400_000);
  if (days < 1) return "joined today";
  if (days < 31) return `member for ${days}d`;
  const months = Math.floor(days / 30);
  if (months < 12) return `member for ${months}mo`;
  return `member for ${Math.floor(months / 12)}y`;
}

// ── the collectives list ─────────────────────────────────────────────────────

/** The caller's standing on one list row: their role, and whether they contributed. */
export interface RowStanding {
  memberRole: string | null;
  hasContributed: boolean;
}

/**
 * One row of the collectives table from a collective the caller may see. The
 * role cell states the caller's role when they belong, and adds `contributed`
 * when the collective holds or is reviewing something of theirs; a collective
 * the caller only sees states nothing there.
 */
export function collectiveListRow(group: VisibleGroup, standing: RowStanding, now: Date): CollectiveRow {
  return {
    id: group.id,
    name: group.name,
    desc: group.description,
    role: [standing.memberRole, standing.hasContributed ? "contributed" : null]
      .filter(Boolean)
      .join(" · "),
    since: memberSince(group.member_since, now),
    mode: group.acceptance_mode,
    members: group.member_count,
    transcripts: group.transcript_count,
    org: group.linked_github_org,
  };
}

/**
 * The table rows for a search. A result the caller can already see keeps the
 * row the list draws for it (role, joining); one the list does not hold states
 * only what the search answered, so nothing is claimed about how it is joined.
 */
export function searchResultRows(
  results: readonly VillageCollectiveSearchResult[],
  listed: readonly CollectiveRow[],
): CollectiveRow[] {
  const byId = new Map(listed.map((row) => [row.id, row]));
  return results.map(
    (result) =>
      byId.get(result.id) ?? {
        id: result.id,
        name: result.name,
        desc: result.description,
        role: "",
        members: result.member_count,
        transcripts: result.transcript_count,
        org: result.linked_github_org,
      },
  );
}

// ── the three policy chips ───────────────────────────────────────────────────

export interface PolicyInput {
  name: string;
  acceptanceMode: string;
  dataAccess: string;
  linkedOrg: string | null;
  role: string;
  canRead: boolean;
}

/**
 * Who can read the transcripts published to the collective (`data_access`), in
 * the few words a policy chip holds.
 */
export function whoCanReadText({ dataAccess }: PolicyInput): string {
  switch (dataAccess) {
    case "public":
      return "public can read";
    case "contributors":
      return "members and contributors read";
    default:
      return "members read";
  }
}

/**
 * Who can join and publish (`acceptance_mode`), as the join and share handlers
 * decide it, written from the viewer's side: the owner of a curated collective
 * is the one who approves.
 */
export function whoCanPublishText({ acceptanceMode, linkedOrg, role }: PolicyInput): string {
  switch (acceptanceMode) {
    case "verified_only":
      return linkedOrg ? `members of the ${linkedOrg} github org publish` : "members of a verified github org publish";
    case "curated":
      return role === "owner" ? "you approve each session" : "the owner approves each session";
    default:
      return "public can join and publish";
  }
}

/** The caller's role in words (`your_role`, and `can_read` for a contributor). */
export function yourRoleText({ role, canRead, acceptanceMode }: PolicyInput): string {
  switch (role) {
    case "owner":
      return "you are the owner";
    case "member":
      return "you are a member";
    case "contributor":
      return canRead ? "you are a contributor" : "you publish here but cannot read";
    case "pending":
      return "your request is waiting for the owner";
    default:
      return acceptanceMode === "curated" ? "the owner invites members" : "you are not a member";
  }
}

// ── stats and members ────────────────────────────────────────────────────────

/** The members that belong to the collective, owner first; a pending request is not a member. */
export function collectiveMembers(members: readonly GroupMember[]): GroupMember[] {
  const order: Record<string, number> = { owner: 0, member: 1, contributor: 2 };
  return members
    .filter((member) => isMemberRole(member.role))
    .sort((a, b) => (order[a.role] ?? 3) - (order[b.role] ?? 3));
}

/** "1 owner, 7 members, 4 contributors", leaving out a role nobody holds. */
export function memberBreakdown(members: readonly GroupMember[]): string {
  const counts = { owner: 0, member: 0, contributor: 0 };
  for (const member of members) {
    if (member.role in counts) counts[member.role as keyof typeof counts] += 1;
  }
  const part = (count: number, one: string, many: string) =>
    count > 0 ? `${count} ${count === 1 ? one : many}` : null;
  return [
    part(counts.owner, "owner", "owners"),
    part(counts.member, "member", "members"),
    part(counts.contributor, "contributor", "contributors"),
  ]
    .filter(Boolean)
    .join(", ");
}

/** The stats line: transcripts, members, tokens, and the pull requests linked. */
export function collectiveStats(
  stats: GroupTranscriptStats | undefined,
  memberCount: number,
): { value: number | string; label: string }[] {
  return [
    { value: stats?.total_transcripts ?? 0, label: "transcripts" },
    { value: memberCount, label: "members" },
    { value: formatCount(Number(stats?.total_tokens ?? 0)), label: "tokens" },
    { value: stats?.pull_request_count ?? 0, label: "pull requests linked" },
  ];
}

// ── the transcripts table and its pull requests ─────────────────────────────

const repoKey = (owner: string, name: string) => `${owner}/${name}`;

/** Each row's pull request labels and repository line, and where each label leads. */
export interface PullRequestCells {
  byTranscript: Map<string, { labels: string[]; repo: string | null }>;
  hrefs: Map<string, string>;
}

/**
 * The pull request cells of the transcripts table. A row names its pull
 * requests `#42, #45` with the repository beneath when they share one
 * repository and no other row on the page uses the same number for a different
 * repository; otherwise each label carries its repository (`acme/web#31`), so
 * every label leads to exactly one pull request. When a transcript is attached
 * to more pull requests than the row names, the repository line says how many.
 */
export function pullRequestCells(transcripts: readonly GroupTranscript[]): PullRequestCells {
  const shortTargets = new Map<string, Set<string>>();
  for (const t of transcripts) {
    const repos = new Set(t.pull_requests.recent.map((pr) => repoKey(pr.owner, pr.name)));
    if (repos.size !== 1) continue;
    for (const pr of t.pull_requests.recent) {
      const label = `#${pr.number}`;
      const targets = shortTargets.get(label) ?? new Set<string>();
      targets.add(repoKey(pr.owner, pr.name));
      shortTargets.set(label, targets);
    }
  }

  const byTranscript = new Map<string, { labels: string[]; repo: string | null }>();
  const hrefs = new Map<string, string>();
  for (const t of transcripts) {
    const recent = t.pull_requests.recent;
    const repos = [...new Set(recent.map((pr) => repoKey(pr.owner, pr.name)))];
    const short =
      repos.length === 1 && recent.every((pr) => shortTargets.get(`#${pr.number}`)?.size === 1);
    const labels = recent.map((pr) => {
      const label = short ? `#${pr.number}` : `${repoKey(pr.owner, pr.name)}#${pr.number}`;
      hrefs.set(
        label,
        `/pulls/${encodeURIComponent(pr.owner)}/${encodeURIComponent(pr.name)}/${pr.number}`,
      );
      return label;
    });
    const more = t.pull_requests.count > recent.length ? `${t.pull_requests.count} pull requests` : null;
    const repo = [short ? repos[0] : null, more].filter(Boolean).join(", ") || null;
    byTranscript.set(t.id, { labels, repo });
  }
  return { byTranscript, hrefs };
}

/**
 * One row of the transcripts table, root or child. `ownerProfileID` is the
 * contributor's profile id when the viewer may see who it is, and null for an
 * anonymous contributor; it is what a child row compares against its root.
 */
export type CollectiveTableRow = CollectiveTranscriptRow & { ownerProfileID: string | null };

/** One row of the transcripts table. "when" is the time the transcript was
 *  contributed to this collective, not the time it was published. */
export function collectiveTranscriptRow(
  t: GroupTranscript,
  cells: PullRequestCells,
  now: Date,
): CollectiveTableRow {
  const prs = cells.byTranscript.get(t.id);
  return {
    ownerProfileID: publicProfile(t.owner)?.id ?? null,
    id: t.id,
    title: t.title || "untitled",
    harness: t.model_provider,
    turns: t.displayed_turn_count ?? undefined,
    author: ownerHandle(t.owner),
    pullRequests: prs?.labels ?? [],
    repo: prs?.repo ?? null,
    when: relativeWhen(t.contributed_at, now),
  };
}

/**
 * Whether a child row states its contributor. It is left blank only when the
 * child and its root are the same person: both contributors are profiles the
 * viewer may see and their ids are equal. An anonymous contributor carries no
 * id (a stable id would link one person's transcripts), so two anonymous rows
 * cannot be known to be the same person, and an anonymous child always shows
 * its label.
 */
export function childStatesContributor(root: CollectiveTableRow, child: CollectiveTableRow): boolean {
  return child.ownerProfileID === null || child.ownerProfileID !== root.ownerProfileID;
}

/**
 * The transcripts count of a collective: root sessions, and the sessions they
 * started. Read from the collective's stats only, never from the rows of a
 * page, so the tab and the caption agree with the pager on every page. The
 * child count is never below zero, even if the server's counts disagree.
 */
export function rootChildCounts(stats: { total_transcripts: number; total_root_transcripts: number }): {
  roots: number;
  children: number;
} {
  const roots = Math.max(0, stats.total_root_transcripts);
  return { roots, children: Math.max(0, stats.total_transcripts - roots) };
}

/**
 * The one statement of a root and child count: the text drawn (`4 | 8`) and
 * the words a screen reader reads instead ("4 sessions, 8 child sessions"). The
 * tab and the table caption both use it, so the two cannot drift.
 */
export function rootChildCountText(roots: number, children: number): { text: string; spoken: string } {
  const n = (count: number) => count.toLocaleString("en-US");
  return {
    text: `${n(roots)} | ${n(children)}`,
    spoken: `${n(roots)} ${roots === 1 ? "session" : "sessions"}, ${n(children)} child ${children === 1 ? "session" : "sessions"}`,
  };
}

// ── the github org and the repo picker ───────────────────────────────────────

/** One owner in the repo picker (fairtrade `RepoPickerOwner`). */
export interface RepoPickerOwner {
  id: string;
  login: string;
  kind: "org" | "user";
  avatarUrl?: string;
  repos: { id: string; name: string; private?: boolean; note?: string }[];
}

function publisherNote(count: number): string | undefined {
  if (count <= 0) return undefined;
  return count === 1 ? "1 member publishes from it" : `${count} members publish from it`;
}

/**
 * The repo picker's owners: the repositories the GitHub App offers the
 * collective, grouped by owner with the linked org first, plus any linked
 * repository the App no longer offers, so it can still be unlinked. A repository
 * is identified by `owner/name`.
 */
export function repoPickerOwners(
  available: readonly VillageAvailableRepository[],
  linked: readonly LinkedRepository[],
  linkedOrg: string | null,
): RepoPickerOwner[] {
  const owners = new Map<string, RepoPickerOwner>();
  const add = (owner: string, repo: RepoPickerOwner["repos"][number]) => {
    const key = owner.toLowerCase();
    let entry = owners.get(key);
    if (!entry) {
      const isOrg = !!linkedOrg && key === linkedOrg.toLowerCase();
      entry = {
        id: key,
        login: owner,
        kind: isOrg ? "org" : "user",
        avatarUrl: isOrg ? undefined : `https://avatars.githubusercontent.com/${encodeURIComponent(owner)}`,
        repos: [],
      };
      owners.set(key, entry);
    }
    if (!entry.repos.some((existing) => existing.id.toLowerCase() === repo.id.toLowerCase())) {
      entry.repos.push(repo);
    }
  };
  for (const repo of available) {
    const id = repoKey(repo.owner, repo.name);
    // The row sits under its owner, so it names the repository alone.
    add(repo.owner, { id, name: repo.name, private: repo.is_private, note: publisherNote(repo.publisher_count) });
  }
  for (const repo of linked) {
    const id = repoKey(repo.owner, repo.name);
    add(repo.owner, { id, name: repo.name, private: repo.is_private });
  }
  const orgKey = linkedOrg?.toLowerCase();
  return [...owners.values()].sort((a, b) => {
    if (a.id === orgKey) return -1;
    if (b.id === orgKey) return 1;
    return a.login.localeCompare(b.login);
  });
}

/** The linked repositories as the picker identifies them, matched to the picker's own ids. */
export function linkedRepoIds(linked: readonly LinkedRepository[], owners: readonly RepoPickerOwner[]): string[] {
  const ids = new Map<string, string>();
  for (const owner of owners) for (const repo of owner.repos) ids.set(repo.id.toLowerCase(), repo.id);
  return linked.map((repo) => {
    const id = repoKey(repo.owner, repo.name);
    return ids.get(id.toLowerCase()) ?? id;
  });
}

/**
 * The github org line. `null` says nothing is linked. It counts the org's own
 * repositories: how many are linked, of every one the picker lists under the
 * org (what the App offers, and any linked one it no longer offers), so the
 * count can never pass the total. A repository linked from another owner is
 * not the org's and is left out of both. The `of M` total is the owner's
 * alone: only the owner may read what the App offers, so a member sees the org
 * without it.
 */
export function orgSummary(
  linkedOrg: string | null,
  linked: readonly LinkedRepository[] | undefined,
  owners: readonly RepoPickerOwner[] | undefined,
): CollectiveData["org"] {
  if (!linkedOrg) return null;
  const org = linkedOrg.toLowerCase();
  const total = owners?.find((owner) => owner.id === org)?.repos.length;
  return {
    login: linkedOrg,
    linked: linked?.filter((repo) => repo.owner.toLowerCase() === org).length,
    total: total && total > 0 ? total : undefined,
  };
}

// ── the settings page ────────────────────────────────────────────────────────

/** The fields a settings change writes, as `CollectiveSettingsView` names them. */
export type CollectiveSettingKey =
  | "name"
  | "purpose"
  | "mode"
  | "access"
  | "memberLeaves"
  | "showOnPullRequests";

/**
 * The PATCH body for one settings change: exactly the one field the change
 * writes, proven by the contract's parser before anything is sent. The server
 * keeps every field the body leaves out. An empty name is refused here, before
 * the request, because a collective needs a name.
 */
export function settingPatch(key: CollectiveSettingKey, value: unknown): VillageUpdateGroupRequest {
  switch (key) {
    case "name": {
      const name = String(value ?? "").trim();
      if (!name) throw new Error("a collective needs a name.");
      return zVillageUpdateGroupRequest.parse({ name });
    }
    case "purpose":
      return zVillageUpdateGroupRequest.parse({ description: String(value ?? "") });
    case "mode":
      return zVillageUpdateGroupRequest.parse({ acceptance_mode: value });
    case "access":
      return zVillageUpdateGroupRequest.parse({ data_access: value });
    case "memberLeaves":
      return zVillageUpdateGroupRequest.parse({ transcript_deletion_policy: value });
    case "showOnPullRequests":
      return zVillageUpdateGroupRequest.parse({ post_prompts_check: Boolean(value) });
    default:
      throw new Error(`no setting is named ${JSON.stringify(key)}.`);
  }
}

/**
 * One choice card on the settings page's access section: the value it writes,
 * its name, one line on what it means, and (for the join choices) who it suits.
 */
export interface PolicyCard {
  value: string;
  label: string;
  help: string;
  note?: string;
}

/**
 * The join choices, with the linked org named when there is one, least
 * permissive first: the most approval comes first and the public last.
 */
export function whoCanPublishChoices(linkedOrg: string | null): PolicyCard[] {
  return [
    {
      value: "curated",
      label: "sessions you approve",
      help: "people you invite publish, and each session waits for your approval.",
      note: "good for evals and classes",
    },
    {
      value: "verified_only",
      label: linkedOrg ? `the ${linkedOrg} github org` : "your github org",
      help: linkedOrg
        ? `only members of the ${linkedOrg} github org can join and publish.`
        : "only members of your github organization can join and publish.",
      note: "good for company teams",
    },
    {
      value: "open",
      label: PUBLIC_CHOICE_LABEL,
      help: WHO_CAN_PUBLISH_HELP_PUBLIC,
      note: "good for open research",
    },
  ];
}

/** The open join choice's name: the public joins and publishes. */
export const PUBLIC_CHOICE_LABEL = "public";

/** What the open join choice means. */
export const WHO_CAN_PUBLISH_HELP_PUBLIC = "the public can join and publish straight away.";

/**
 * The read choices, on the wire's `data_access` values, least permissive
 * first. `public` opens to every reader, signed in or not, only what a
 * contributor submitted while the collective was public: the server records
 * that on each submission and decides each read from it, and its help text
 * restates that decision.
 */
export const WHO_CAN_READ_HELP_PUBLIC =
  "the public can read what is contributed while this is chosen, signed in or not. what was contributed before stays with members.";

export function whoCanReadChoices(): PolicyCard[] {
  return [
    { value: "members_only", label: ReadChoiceLabel.MembersOnly.wire, help: "only members read what is published here." },
    {
      value: "contributors",
      label: ReadChoiceLabel.Contributors.wire,
      help: "everyone who publishes here can also read the rest.",
    },
    { value: "public", label: ReadChoiceLabel.Public.wire, help: WHO_CAN_READ_HELP_PUBLIC },
  ];
}

/**
 * What happens to a leaving member's transcripts, on the wire's deletion-policy
 * values: the row asks "what happens to the transcripts they published here",
 * and each choice answers it in a few words, short enough for a phone.
 */
export const MEMBER_LEAVES_CHOICES: PolicyChoice[] = [
  { value: "user_choice", label: "the member decides" },
  { value: "mandatory", label: "removed when they leave" },
];

/** A member as the settings list shows it: `@handle`, their name, their role. */
export function settingsMember(member: GroupMember): { handle: string; name?: string; role: string } {
  return {
    handle: ownerHandle(member.member),
    name: publicProfile(member.member)?.display_name ?? undefined,
    role: member.role,
  };
}

/** The member a settings row names, found by the `@handle` the row shows. An
 *  anonymous member has no handle, so no handle finds one. */
export function memberByHandle(members: readonly GroupMember[], handle: string): GroupMember | undefined {
  const login = handle.replace(/^@/, "").toLowerCase();
  return members.find((member) => publicProfile(member.member)?.username.toLowerCase() === login);
}

/** The group fields the settings view reads, from the group the server returned. */
export function settingsCollective(group: Group): Pick<CollectiveData, "id" | "name" | "purpose" | "mode" | "access" | "memberLeaves"> {
  return {
    id: group.id,
    name: group.name,
    purpose: group.description ?? "",
    mode: group.acceptance_mode,
    access: group.data_access,
    memberLeaves: group.transcript_deletion_policy,
  };
}

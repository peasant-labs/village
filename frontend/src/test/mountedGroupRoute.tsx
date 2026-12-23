import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { Suspense, type ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render } from "@testing-library/react";
import { afterEach, vi } from "vitest";
import { parse } from "yaml";
import { AuthProvider } from "@/providers/AuthProvider";
import GroupDetailPage from "@/app/collectives/[id]/page";
import type { VillageSessionListItem, VillageSessionListPayload } from "@peasant-labs/schema";
import type { PendingShare } from "@/lib/review/types";
import GroupContributePage from "@/app/collectives/[id]/contribute/page";
import type { Group, GroupMember, GroupTranscript, UserGroupShare, User } from "@/lib/types";
import type { ContributableTranscript } from "@/lib/contribute/types";
import { profileOwner } from "@/test/publicOwnerFixture";
import { publicProfile } from "@/lib/publicOwner";

/**
 * Mount support for the REAL `/collectives/{id}/contribute` route, with REST stubbed
 * at `fetch`, mirroring `src/test/mountedProjectRoute.tsx`. The route mounts
 * inside the `AuthProvider` the contribute page's own membership gate reads
 * from, so a test asserts what a signed-in member or a non-member visitor
 * actually sees.
 */

// ── Fixture rows ─────────────────────────────────────────────────────────

/** A row's viewer role in the collective, or `null` for a non-member/signed-out
 *  viewer. */
export type ContributeNavRole = "owner" | "member" | null;

export interface ContributeNavRow {
  name: string;
  why: string;
  role: ContributeNavRole;
}

export interface ContributeNavFixtures {
  rows: ContributeNavRow[];
}

/**
 * Required-NAME manifest (never a bare count): the fixture file must carry
 * exactly these rows, no more, no fewer. Deleting a row, or adding an
 * unlisted one, fails the load rather than silently changing which cases
 * run.
 */
const requiredRowNames = [
  "contribute_page_member_panel",
  "contribute_page_non_member_notice",
  "contribute_page_waits_for_the_session",
  "contribute_page_not_found_only_on_a_404",
  "contribute_page_read_failure_is_not_not_found",
] as const;

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return value != null && typeof value === "object" && !Array.isArray(value);
}

function assertString(value: unknown, location: string): string {
  if (typeof value !== "string") {
    throw new Error(`${location} must be a string, got ${JSON.stringify(value)}`);
  }
  return value;
}

/** Loads and validates `src/testdata/groups-contribute-nav.yaml` against the required-name manifest. */
export function loadGroupsContributeNavFixtures(): ContributeNavFixtures {
  const fixturePath = resolve(process.cwd(), "src/testdata/groups-contribute-nav.yaml");
  const parsed: unknown = parse(readFileSync(fixturePath, "utf8"), { strict: true });
  if (!isPlainObject(parsed)) {
    throw new Error("groups-contribute-nav fixture root must be an object");
  }
  const rawRows = parsed.rows;
  if (!Array.isArray(rawRows) || rawRows.length === 0) {
    throw new Error("groups-contribute-nav fixture must have a non-empty rows array");
  }

  const rows: ContributeNavRow[] = rawRows.map((rawRow, index) => {
    if (!isPlainObject(rawRow)) throw new Error(`rows[${index}] must be an object`);
    const name = assertString(rawRow.name, `rows[${index}].name`);
    const why = assertString(rawRow.why, `rows[${index}].why`);
    const rawRole = rawRow.role;
    if (rawRole !== null && rawRole !== "member" && rawRole !== "owner") {
      throw new Error(
        `rows[${index}] ("${name}").role must be "owner", "member" or null, got ${JSON.stringify(rawRole)}`
      );
    }
    return { name, why, role: rawRole as ContributeNavRole };
  });

  const names = rows.map((r) => r.name);
  if (new Set(names).size !== names.length) {
    throw new Error(`groups-contribute-nav fixture row names must be unique: ${names.join(", ")}`);
  }
  const missing = requiredRowNames.filter((n) => !names.includes(n));
  if (missing.length > 0) {
    throw new Error(`groups-contribute-nav fixture is missing required row(s): ${missing.join(", ")}`);
  }
  const unexpected = names.filter((n) => !(requiredRowNames as readonly string[]).includes(n));
  if (unexpected.length > 0) {
    throw new Error(
      `groups-contribute-nav fixture has row(s) not in the required-name manifest: ${unexpected.join(", ")}`
    );
  }

  return { rows };
}

// ── Route fixture ────────────────────────────────────────────────────────

/**
 * One pending submission as `GET /collectives/{id}/pending` answers it.
 *
 * This is the WIRE type, not a second copy of it, so a fixture row cannot
 * drift from what the route actually serves. The three identity columns are
 * what the review queue folds on: a queue holds rows from several publishers,
 * and a session id is unique per owner rather than globally, so the owner is
 * part of the match. The project and branch columns are what the review page
 * groups by.
 */
export type PendingShareFixtureRow = PendingShare;

/**
 * One page of the saved helper members a group's own opaque scope answers with,
 * as `GET /transcript-groups/{groupId}/members` serves it. The page and limit
 * are echoed from the request, so a mount that asked for a different page or
 * size cannot silently receive this one.
 */
export interface HelperMemberPageFixture {
  members: VillageSessionListItem[];
  limit: number;
  total: number;
}

export interface GroupRouteFixture {
  /** Signed-in viewer's GitHub username, or `null` for an anonymous one (`/auth/me` answers 401). */
  viewer: string | null;
  groupId: string;
  groupName: string;
  /** `your_role` the `/collectives/{id}` payload reports, or `null` for a non-member. */
  role: "contributor" | "member" | "owner" | null;
  /** How the collective accepts contributions. `curated` is what opens the
   *  owner's review queue; the default keeps every existing case's `open`
   *  collective unchanged. */
  acceptanceMode?: "open" | "verified_only" | "curated";
  /** The collective's contributions, served on `/collectives/{id}` and read by both
   *  the browse list and the repository view. */
  transcripts?: GroupTranscript[];
  /** The collective's transcript count, when it holds more than the first page
   *  carries. Defaults to the number of `transcripts`. */
  totalTranscripts?: number;
  /** The collective's root-session count. Defaults to the rows of
   *  `transcripts` that name no parent transcript, which is the server's
   *  count for a fixture whose every parent is in `transcripts`. */
  totalRootTranscripts?: number;
  /** Later pages of the flat read, keyed by the `offset` the page asks for
   *  (counted in root sessions). Without it every read answers `transcripts`. */
  transcriptPages?: Record<number, GroupTranscript[]>;
  /** Leave `stats` out of the flat read, as a response from an older server
   *  might. */
  omitStats?: boolean;
  /** `GET /collectives/{id}/pending`, the owner's review queue of a curated
   *  collective. */
  pendingShares?: PendingShareFixtureRow[];
  /** `GET /collectives/{id}/my-shares`, this person's own contributions. */
  myShares?: UserGroupShare[];
  /** `GET /collectives/{id}/my-shares?view=grouped`, the same contributions with the
   *  saved helper groups the server grouped under each owner row. The panel
   *  reads it as a supplement; omitting it serves one empty grouped page. */
  groupedMyShares?: (page: number) => VillageSessionListPayload;
  /** `GET /transcript-groups/{groupId}/members?scope=...`, the saved helper
   *  members one expanded group serves, keyed by that group's opaque scope. */
  helperMembers?: Record<string, HelperMemberPageFixture>;
  /** `GET /collectives/{id}/contributable`, what the contribute tree offers. */
  contributable?: ContributableTranscript[];
}

export function makeUser(username: string): User {
  return {
    id: `user-${username}`,
    github_id: 1,
    github_username: username,
    display_name: username,
    avatar_url: null,
    created_at: "2026-01-01T00:00:00Z",
    updated_at: "2026-01-01T00:00:00Z",
    is_discoverable: true,
    username_chosen: true,
    provider_username: username,
  };
}

function makeGroup(fixture: GroupRouteFixture): Group {
  return {
    id: fixture.groupId,
    name: fixture.groupName,
    description: null,
    linked_github_org: null,
    display_members: true,
    transcript_deletion_policy: "user_choice",
    creator: profileOwner({ id: "user-owner", github_username: "collective-owner" }),
    created_at: "2026-01-01T00:00:00Z",
    updated_at: "2026-01-01T00:00:00Z",
    acceptance_mode: fixture.acceptanceMode ?? "open",
    data_access: "members_only",
    role: fixture.role ?? "",
    member_since: fixture.role ? "2026-01-02T00:00:00Z" : null,
  };
}

function makeMember(fixture: GroupRouteFixture): GroupMember {
  const username = fixture.viewer ?? "owner";
  return {
    role: fixture.role ?? "owner",
    joined_at: "2026-01-02T00:00:00Z",
    member: profileOwner({ id: `user-${username}`, github_username: username }),
    github_orgs: [],
  };
}

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

/**
 * An empty grouped my-shares page at the page size the panel requests. A
 * fixture that names no grouped contributions serves this, so the panel reads a
 * well-formed empty page rather than a flat array it cannot decode.
 */
const EMPTY_GROUPED_MY_SHARES: VillageSessionListPayload = {
  items: [],
  page: 1,
  limit: 100,
  totalItems: 0,
  ordinarySessionTotal: 0,
  helperThreadTotal: 0,
};

/** One request the mounted route made, with its parsed body, so a test asserts
 *  WHAT was sent rather than only that something was. */
export interface RecordedGroupRequest {
  method: string;
  url: string;
  body: unknown;
}

/**
 * Stubs `fetch` for one group-route fixture: `/auth/me`, `/collectives/{id}`,
 * `/collectives/{id}/my-shares` (fired unconditionally for a signed-in viewer by
 * `useMyGroupShares`), `/collectives/{id}/pending` (the owner's review queue of a
 * curated collective), `/collectives/{id}/repositories`, `/collectives/{id}/contributable`,
 * the `PATCH /collectives/{id}/shares/{transcriptId}` a moderator's decision sends,
 * and `/transcripts?owner=...` (fired by the contribute page's `useTranscripts`
 * for a member).
 *
 * Answers with the array it RECORDS every request into, so a test can assert
 * the decision a moderator's click actually sent, and for which submission.
 */
export function installGroupRouteREST(fixture: GroupRouteFixture): RecordedGroupRequest[] {
  const group = makeGroup(fixture);
  const members = [makeMember(fixture)];
  const requests: RecordedGroupRequest[] = [];

  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    const method = (init?.method ?? "GET").toUpperCase();
    requests.push({
      method,
      url,
      body: typeof init?.body === "string" ? JSON.parse(init.body) : null,
    });
    if (method === "DELETE" && /\/transcripts\/[^/]+\/share\/[^/]+$/.test(new URL(url).pathname)) {
      const transcriptID = new URL(url).pathname.split("/").at(-3);
      fixture.myShares = (fixture.myShares ?? []).filter((share) => share.id !== transcriptID);
      return json({ status: "removed" });
    }
    if (method === "DELETE" && /\/collectives\/[^/]+\/transcripts\/[^/]+$/.test(new URL(url).pathname)) {
      const transcriptID = new URL(url).pathname.split("/").at(-1);
      fixture.transcripts = (fixture.transcripts ?? []).filter((row) => row.id !== transcriptID);
      return json({ status: "removed" });
    }
    if (method === "PATCH" && /\/shares\/[^/]+$/.test(url)) {
      return json({ ok: true });
    }

    if (url.endsWith("/auth/me")) {
      if (fixture.viewer == null) return json({ error: "unauthenticated" }, 401);
      return json(makeUser(fixture.viewer));
    }
    if (url.includes("/my-shares")) {
      // The panel reads the grouped variant as a supplement to the flat one;
      // only the `view=grouped` opt-in gets the grouped page.
      const params = new URL(url, "https://village.test").searchParams;
      if (params.get("view") === "grouped") {
        const page = Number(params.get("page") ?? 1);
        return json(fixture.groupedMyShares?.(page) ?? { ...EMPTY_GROUPED_MY_SHARES, page });
      }
      return json(fixture.myShares ?? []);
    }
    if (url.includes("/transcript-groups/")) {
      const params = new URL(url, "https://village.test").searchParams;
      const spec = fixture.helperMembers?.[params.get("scope") ?? ""];
      // No declared page for this scope is the fail-closed 409 the host states.
      if (spec == null) return json({ error: "unknown scope" }, 409);
      return json({
        members: spec.members,
        page: Number(params.get("page") ?? 1),
        limit: spec.limit,
        total: spec.total,
      });
    }
    if (url.includes("/pending")) {
      return json(fixture.pendingShares ?? []);
    }
    if (url.includes("/repositories")) {
      // The repository-link feature is optional server-side and answers 501
      // when it is not configured, which the panel renders as its own notice.
      return json({ error: "not configured" }, 501);
    }
    if (url.includes("/transcripts?")) {
      return json({ transcripts: [], total: 0, agent_total: 0, page: 1, per_page: 100, next_items: [] });
    }
    // Fired by the tree-based contribute page's `useContributable`
    // (village#66). Empty by default: the panel's own empty state ("all
    // your transcripts are already shared...") covers this fixture's
    // member-view assertion the same way the interim single-panel shell did.
    if (url.includes("/contributable")) {
      return json({ group_id: fixture.groupId, transcripts: fixture.contributable ?? [] });
    }
    // The detail payload, with or without the paging query the "browse all"
    // control adds; both answer from the same list, which is what the real
    // endpoint does.
    if (new RegExp(`/collectives/${fixture.groupId}(\\?|$)`).test(url)) {
      const params = new URL(url, "https://village.test").searchParams;
      if (params.get("view") === "grouped") {
        // The grouped reader validates UUIDs strictly; the fixture's short ids
        // are not UUIDs, so this branch serves valid ones.
        const uuid = (n: number) => `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`;
        const groupTranscripts = fixture.transcripts ?? [];
        return json({
          group: { ...group, id: uuid(1), creator: profileOwner({ id: uuid(2), github_username: "collective-owner" }) },
          members: members.map((member, index) => ({
            ...member,
            member: member.member.kind === "profile" ? { ...member.member, id: uuid(index + 3) } : member.member,
          })),
          stats: {
            total_transcripts: groupTranscripts.length,
            total_root_transcripts: fixture.totalRootTranscripts ?? groupTranscripts.filter((t) => t.parent_transcript_id == null).length,
            weekly_transcripts: [],
            contributor_count: new Set(groupTranscripts.map((t, index) => publicProfile(t.owner)?.id ?? `anonymous-${index}`)).size,
            total_turns: 0,
            total_duration_ms: 0,
            total_tokens: 0,
            pull_request_count: 0,
          },
          models: [],
          contributors: [],
          can_read: fixture.role != null,
          your_role: fixture.role ?? "",
          transcriptList: { ...EMPTY_GROUPED_MY_SHARES, page: Number(params.get("page") ?? 1) },
          pending_members: [],
        });
      }
      const groupTranscripts = fixture.transcripts ?? [];
      const offset = Number(params.get("offset") ?? 0);
      const served = offset > 0 && fixture.transcriptPages ? (fixture.transcriptPages[offset] ?? []) : groupTranscripts;
      const stats = {
        total_transcripts: fixture.totalTranscripts ?? groupTranscripts.length,
        total_root_transcripts: fixture.totalRootTranscripts ?? groupTranscripts.filter((t) => t.parent_transcript_id == null).length,
        weekly_transcripts: [],
        contributor_count: new Set(groupTranscripts.map((t, index) => publicProfile(t.owner)?.id ?? `anonymous-${index}`)).size,
        total_turns: 0,
        total_duration_ms: 0,
        total_tokens: 0,
      };
      return json({
        group,
        members,
        transcripts: served,
        ...(fixture.omitStats ? {} : { stats }),
        models: [],
        contributors: [],
        can_read: fixture.role != null,
        your_role: fixture.role ?? "",
        pending_members: [],
      });
    }
    throw new Error(`group-route fixture received an unexpected ${method} request to ${url}`);
  });
  vi.stubGlobal("fetch", fetchMock);
  return requests;
}

function Providers({ children, queryClient }: { children: ReactNode; queryClient?: QueryClient }) {
  const client = queryClient ?? new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return (
    <QueryClientProvider client={client}>
      <AuthProvider>
        <Suspense fallback={<div>loading</div>}>{children}</Suspense>
      </AuthProvider>
    </QueryClientProvider>
  );
}

/** Renders the real `/collectives/{id}` route. */
export async function renderGroupDetailRoute(id: string, existingClient?: QueryClient): Promise<QueryClient> {
  const queryClient = existingClient ?? new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  await act(async () => {
    render(
      <Providers queryClient={queryClient}>
        <GroupDetailPage params={Promise.resolve({ id })} />
      </Providers>,
    );
  });
  return queryClient;
}

/** Renders the real `/collectives/{id}/contribute` route. */
export async function renderGroupContributeRoute(id: string): Promise<void> {
  await act(async () => {
    render(
      <Providers>
        <GroupContributePage params={Promise.resolve({ id })} />
      </Providers>,
    );
  });
}

/** Shared teardown: unmount, drop the `fetch` stub, reset the document theme. */
export function installGroupRouteTeardown(): void {
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    globalThis.localStorage?.clear();
    document.documentElement.setAttribute("data-theme", "dark");
  });
}

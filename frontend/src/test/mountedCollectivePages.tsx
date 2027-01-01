import { Suspense, type ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, vi } from "vitest";
import type { VillageCollectiveInvitation, VillageCollectiveInvitationSent, VillageCollectiveSearchResult } from "@peasant-labs/schema";
import type { PendingShare } from "@/lib/review/types";
import { AuthProvider } from "@/providers/AuthProvider";
import { SignedOutDeclarationContext, type SignedOutDeclaration } from "@/components/shell/signedOutDeclaration";
import GroupsPage from "@/app/collectives/page";
import GroupDetailPage from "@/app/collectives/[id]/page";
import GroupSettingsPage from "@/app/collectives/[id]/settings/page";
import { resetNextNavigation } from "@/test/nextNavigationMock";
import { makeTranscriptFixture } from "@/test/transcriptRowFixture";
import type { Group, GroupContributor, GroupMember, GroupModelBreakdown, GroupTranscript, GroupTranscriptStats, User, UserGroupShare, VisibleGroup } from "@/lib/types";
import { anonymousOwner, profileOwner } from "@/test/publicOwnerFixture";

/**
 * Mount support for the collective pages: the collectives list, a collective,
 * and its settings, each through its REAL route with REST stubbed at `fetch`.
 * The stub is a small stateful world: a link, an unlink, a settings write or a
 * member change lands in it, so a later read answers what the server would.
 * Every request is recorded, so a test asserts the route and body a control
 * sent rather than the props the page computed.
 */

export interface WorldMember {
  id: string;
  username: string;
  name: string | null;
  role: GroupMember["role"];
  /** The person hides their profile, so the server names nobody. */
  hidden?: boolean;
}

export interface WorldTranscript {
  id: string;
  title: string;
  author: string;
  /** `owner/name#number`, most recent first. */
  pullRequests: string[];
  pullRequestCount: number;
}

export interface WorldRepo {
  repo: string;
  private: boolean;
  publishers: number;
}

/** A refused request: which write it is, and what the server answers. */
export interface WorldFailure {
  /** Match on the method and the path after `/api/v1`, with ids filled in. */
  method?: string;
  path?: string;
  /** Match the Nth write (1-based) the page sends, whatever its route. */
  write?: number;
  status: number;
  error: string;
}

/** One of the viewer's own transcripts in the collective. */
export interface WorldShare {
  id: string;
  title: string;
  status: UserGroupShare["status"];
}

export interface CollectiveWorld {
  /** The signed-in viewer, or null for somebody reading signed out (`/auth/me` answers 401). */
  viewer: { id: string; username: string } | null;
  group: Group;
  role: string;
  canRead: boolean;
  members: WorldMember[];
  transcripts: WorldTranscript[];
  totalTranscripts?: number;
  /** What the collective read counts, for a case about the counts; the rest get fixed ones. */
  counts?: { stats: GroupTranscriptStats; models: GroupModelBreakdown[]; contributors: GroupContributor[] };
  linked: string[];
  available: WorldRepo[];
  failures?: WorldFailure[];
  visible?: VisibleGroup[];
  searchable?: VillageCollectiveSearchResult[];
  /** `GET /collectives/{id}/pending`: what waits for the owner's approval. */
  pending?: PendingShare[];
  /** `GET /collectives/{id}/my-shares`: what the viewer published here. */
  myShares?: WorldShare[];
  /** `GET /collectives/{id}/invitations`: the open invitations the owner sees. */
  invitations?: VillageCollectiveInvitationSent[];
  /** `GET /users/me/invitations`: the viewer's own pending invitations. */
  myInvitations?: VillageCollectiveInvitation[];
}

export interface RecordedRequest {
  method: string;
  /** The path after `/api/v1`, query included. */
  path: string;
  body: unknown;
}

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

export function makeViewer(id: string, username: string): User {
  return {
    id,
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

/** A complete collective row with the fields a case does not state filled in. */
export function makeGroup(overrides: Partial<Group> & Pick<Group, "id" | "name">): Group {
  return {
    description: null,
    acceptance_mode: "open",
    data_access: "members_only",
    linked_github_org: null,
    display_members: true,
    transcript_deletion_policy: "user_choice",
    post_prompts_check: true,
    prompts_check_mode: "informational",
    creator: profileOwner({ id: "0a000000-0000-4000-8000-000000000001", github_username: "collective-owner" }),
    created_at: "2026-01-01T00:00:00Z",
    updated_at: "2026-01-01T00:00:00Z",
    role: "",
    member_since: null,
    ...overrides,
  } as Group;
}

function groupMember(member: WorldMember): GroupMember {
  return {
    member: member.hidden ? anonymousOwner : profileOwner({ id: member.id, github_username: member.username, display_name: member.name }),
    github_orgs: [],
    joined_at: "2026-01-02T00:00:00Z",
    role: member.role,
  };
}

function groupTranscript(t: WorldTranscript, world: CollectiveWorld): GroupTranscript {
  const author = world.members.find((m) => m.username === t.author);
  const recent = t.pullRequests.slice(0, 3).map((label) => {
    const match = /^([^/]+)\/([^#]+)#(\d+)$/.exec(label);
    if (!match) throw new Error(`pull request "${label}" is not owner/name#number`);
    return { owner: match[1], name: match[2], number: Number(match[3]) };
  });
  const base = makeTranscriptFixture({ id: t.id, title: t.title });
  return {
    ...base,
    contributed_at: base.published_at,
    owner: profileOwner({ id: author?.id ?? `user-${t.author}`, github_username: t.author }),
    pull_requests: { count: t.pullRequestCount, recent },
  } as GroupTranscript;
}

function linkedRow(world: CollectiveWorld, repo: string) {
  const [owner, name] = repo.split("/");
  return {
    id: `linked-${repo}`,
    group_id: world.group.id,
    owner,
    name,
    is_private: world.available.find((r) => r.repo === repo)?.private ?? false,
    installation_id: 4242,
    linked_by: profileOwner({ id: world.viewer?.id ?? "user-owner", github_username: world.viewer?.username ?? "collective-owner" }),
    created_at: "2026-01-03T00:00:00Z",
    last_synced_at: null,
  };
}

/** A grouped read that holds no helper thread. */
function emptyGroupedList(url: URL) {
  return {
    items: [],
    page: Number(url.searchParams.get("page") ?? 1),
    limit: Number(url.searchParams.get("limit") ?? 100),
    totalItems: 0,
    ordinarySessionTotal: 0,
    helperThreadTotal: 0,
  };
}

/** One of the viewer's own transcripts in the collective, as `my-shares` answers it. */
function ownShare({ id, title, status }: WorldShare, world: CollectiveWorld): UserGroupShare {
  if (!world.viewer) throw new Error("only a signed-in viewer has transcripts of their own");
  return {
    id,
    title,
    status,
    owner: profileOwner({ id: world.viewer.id, github_username: world.viewer.username }),
    local_id: `local-${id}`,
    parent_session_id: null,
    parent_transcript_id: null,
    model_provider: "claude-code",
    model_name: null,
    visibility: "private",
    published_at: "2026-01-03T00:00:00Z",
    shared_at: "2026-01-04T00:00:00Z",
    turn_count: 1,
    conversation_turn_count: null,
    displayed_turn_count: 1,
    tokens_in: null,
    tokens_out: null,
  };
}

/**
 * Stubs `fetch` with the world and returns every request the page made, in
 * order. A request the world has no route for fails the test.
 */
export function installCollectiveREST(world: CollectiveWorld): RecordedRequest[] {
  const requests: RecordedRequest[] = [];
  let writes = 0;
  const id = world.group.id;

  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input), "https://village.test");
    const path = url.pathname.replace(/^\/api\/v1/, "");
    const method = (init?.method ?? "GET").toUpperCase();
    let body: unknown = null;
    if (typeof init?.body === "string") body = JSON.parse(init.body);
    requests.push({ method, path: `${path}${url.search}`, body });

    if (method !== "GET") writes += 1;
    const failure = (world.failures ?? []).find(
      (f) =>
        (f.write === undefined || (method !== "GET" && f.write === writes)) &&
        (f.method === undefined || f.method === method) &&
        (f.path === undefined || f.path === path),
    );
    if (failure) return json({ error: failure.error }, failure.status);

    if (path === "/auth/me") {
      if (!world.viewer) return json({ error: "not signed in" }, 401);
      return json(makeViewer(world.viewer.id, world.viewer.username));
    }
    if (path === "/auth/orgs") return json([]);
    if (path === "/collectives" && method === "POST") {
      return json({ ...world.group, ...(body as object) });
    }
    if (path === "/collectives/visible") return json(world.visible ?? []);
    if (path === "/users/me/collectives/contributions") return json({ collectives: [] });
    if (path === "/users/me/invitations" && method === "GET") return json({ invitations: world.myInvitations ?? [] });
    if (path === "/collectives/search") {
      const q = (url.searchParams.get("q") ?? "").toLowerCase();
      const hits = (world.searchable ?? []).filter(
        (c) => c.name.toLowerCase().includes(q) || (c.linked_github_org ?? "").toLowerCase().includes(q),
      );
      return json({ collectives: hits });
    }

    const base = `/collectives/${id}`;
    if (path === base && method === "GET") {
      const limit = Number(url.searchParams.get("limit") ?? 20);
      const offset = Number(url.searchParams.get("offset") ?? 0);
      const transcripts = world.canRead
        ? world.transcripts.slice(offset, offset + limit).map((t) => groupTranscript(t, world))
        : [];
      const detail = {
        group: world.group,
        members: world.members.map(groupMember),
        stats: world.counts?.stats ?? {
          total_transcripts: world.totalTranscripts ?? world.transcripts.length,
          // Every world transcript is a root session: none names a parent.
          total_root_transcripts: world.totalTranscripts ?? world.transcripts.length,
          contributor_count: 3,
          total_turns: 400,
          total_duration_ms: 3_600_000,
          total_tokens: 1_200_000,
          pull_request_count: 7,
          weekly_transcripts: [],
        },
        models: world.counts?.models ?? [],
        contributors: world.counts?.contributors ?? [],
        can_read: world.canRead,
        your_role: world.role,
      };
      return json(url.searchParams.get("view") === "grouped" ? { ...detail, transcriptList: emptyGroupedList(url) } : { ...detail, transcripts });
    }
    if (path === base && method === "DELETE") {
      return json({ status: "deleted" });
    }
    if (path === base && method === "PATCH") {
      world.group = { ...world.group, ...(body as Partial<Group>) };
      return json(world.group);
    }
    if (path === `${base}/my-shares`) return json(url.searchParams.get("view") === "grouped" ? emptyGroupedList(url) : (world.myShares ?? []).map((share) => ownShare(share, world)));
    if (path === `${base}/join` && method === "POST") return json({ status: "joined", role: "contributor" });
    if (path === `${base}/pending` && method === "GET") {
      if (world.role !== "owner") return json({ error: "Owner access required" }, 403);
      return json(world.pending ?? []);
    }
    if (path === `${base}/shares` && method === "PATCH") {
      if (world.role !== "owner") return json({ error: "Owner access required" }, 403);
      const asked = (body as { transcript_ids: string[] }).transcript_ids;
      const queued = new Set((world.pending ?? []).map((row) => row.transcript_id));
      const decided = asked.filter((id) => queued.has(id));
      world.pending = (world.pending ?? []).filter((row) => !decided.includes(row.transcript_id));
      return json({ decided, already_decided: asked.filter((id) => !queued.has(id)) });
    }
    if (path === `${base}/repositories` && method === "GET") {
      return json({ repositories: world.linked.map((repo) => linkedRow(world, repo)) });
    }
    if (path === `${base}/repositories/available` && method === "GET") {
      if (world.role !== "owner") return json({ error: "Owner access required" }, 403);
      return json({
        repositories: world.available.map((r) => {
          const [owner, name] = r.repo.split("/");
          return { owner, name, is_private: r.private, publisher_count: r.publishers };
        }),
      });
    }
    if (path === `${base}/repositories` && method === "POST") {
      const { owner, name } = body as { owner: string; name: string };
      const repo = `${owner}/${name}`;
      if (!world.linked.includes(repo)) world.linked = [...world.linked, repo];
      return json(linkedRow(world, repo), 201);
    }
    const unlink = path.match(new RegExp(`^${base}/repositories/([^/]+)/([^/]+)$`));
    if (unlink && method === "DELETE") {
      const repo = `${decodeURIComponent(unlink[1])}/${decodeURIComponent(unlink[2])}`;
      world.linked = world.linked.filter((r) => r !== repo);
      return json({ status: "unlinked" });
    }
    const role = path.match(new RegExp(`^${base}/members/([^/]+)/role$`));
    if (role && method === "PATCH") {
      const next = (body as { role: GroupMember["role"] }).role;
      world.members = world.members.map((m) => (m.id === role[1] ? { ...m, role: next } : m));
      return json({ status: "updated", role: next });
    }
    const member = path.match(new RegExp(`^${base}/members/([^/]+)$`));
    if (member && method === "DELETE") {
      world.members = world.members.filter((m) => m.id !== member[1]);
      return json({ status: "removed" });
    }
    if (path === `${base}/invitations` && method === "GET") {
      if (world.role !== "owner") return json({ error: "Owner access required" }, 403);
      return json({ invitations: world.invitations ?? [] });
    }
    if (path === `${base}/invitations` && method === "POST") return json({ status: "invited" }, 202);
    const invitation = path.match(new RegExp(`^${base}/invitations/([^/]+)$`));
    if (invitation && method === "DELETE") {
      const known = (world.invitations ?? []).some((row) => row.id === invitation[1]);
      if (!known) return json({ error: "no open invitation with this id" }, 404);
      world.invitations = (world.invitations ?? []).filter((row) => row.id !== invitation[1]);
      return json({ status: "revoked" });
    }
    throw new Error(`the collective world has no route for ${method} ${path}${url.search}`);
  });
  vi.stubGlobal("fetch", fetchMock);
  return requests;
}

function Providers({ children }: { children: ReactNode }) {
  const client = new QueryClient({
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

/** Renders the real `/collectives` route and waits for its heading. */
export async function renderCollectivesList(): Promise<void> {
  await act(async () => {
    render(
      <Providers>
        <GroupsPage />
      </Providers>,
    );
  });
  await screen.findByRole("heading", { name: "collectives" });
}

/** Puts the address on `path` (keeping any query a test already set), as a browser on that page would. */
function arriveAt(path: string): void {
  if (window.location.pathname !== path) window.history.replaceState(null, "", `${path}${window.location.search}`);
}

/**
 * Renders the real `/collectives/{id}` route and waits until the collective and the
 * viewer have both arrived: the policy chips are drawn from the one and the
 * header actions from the other.
 */
export async function renderCollectivePage(world: CollectiveWorld, expectReadFailure = false): Promise<void> {
  arriveAt(`/collectives/${world.group.id}`);
  await act(async () => {
    render(
      <Providers>
        <GroupDetailPage params={Promise.resolve({ id: world.group.id })} />
      </Providers>,
    );
  });
  if (expectReadFailure) {
    await screen.findByRole("alert");
    return;
  }
  await screen.findByRole("heading", { name: world.group.name });
  await waitFor(() => {
    if (!document.querySelector(".on-access")) throw new Error("how the collective works has not rendered");
  });
}

/** Renders the real `/collectives/{id}/settings` route and waits for its sections. */
export async function renderCollectiveSettings(world: CollectiveWorld, expectReadFailure = false): Promise<void> {
  arriveAt(`/collectives/${world.group.id}/settings`);
  await act(async () => {
    render(
      <Providers>
        <GroupSettingsPage params={Promise.resolve({ id: world.group.id })} />
      </Providers>,
    );
  });
  if (expectReadFailure) {
    await screen.findByRole("alert");
    return;
  }
  await screen.findByRole("navigation", { name: "settings sections" });
}

/** Renders the real `/collectives/{id}` route and waits for nothing: for the states before it has an answer. */
export async function mountCollectivePage(world: CollectiveWorld): Promise<void> {
  arriveAt(`/collectives/${world.group.id}`);
  await act(async () => {
    render(
      <Providers>
        <GroupDetailPage params={Promise.resolve({ id: world.group.id })} />
      </Providers>,
    );
  });
}

/**
 * Renders the real `/collectives/{id}` route inside the app frame's declaration
 * context and waits for nothing. Returns every declaration the page made to the
 * frame, in order, as the frame would receive them.
 */
export async function mountCollectivePageRecordingDeclarations(world: CollectiveWorld): Promise<SignedOutDeclaration[]> {
  const declarations: SignedOutDeclaration[] = [];
  const record = (declaration: SignedOutDeclaration) => {
    declarations.push(declaration);
  };
  arriveAt(`/collectives/${world.group.id}`);
  await act(async () => {
    render(
      <Providers>
        <SignedOutDeclarationContext.Provider value={record}>
          <GroupDetailPage params={Promise.resolve({ id: world.group.id })} />
        </SignedOutDeclarationContext.Provider>
      </Providers>,
    );
  });
  return declarations;
}

/** Renders the real `/collectives/{id}/settings` route and waits for nothing: for the states that draw no sections. */
export async function mountCollectiveSettings(world: CollectiveWorld): Promise<void> {
  arriveAt(`/collectives/${world.group.id}/settings`);
  await act(async () => {
    render(
      <Providers>
        <GroupSettingsPage params={Promise.resolve({ id: world.group.id })} />
      </Providers>,
    );
  });
}

/** Shared teardown: unmount, drop the `fetch` stub, reset the URL and the recorded navigation. */
export function installCollectivePagesTeardown(): void {
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    globalThis.localStorage?.clear();
    window.history.replaceState(null, "", "/");
    resetNextNavigation();
    document.documentElement.setAttribute("data-theme", "dark");
  });
}

/** An element's visible text with its whitespace collapsed. */
export function textOf(element: Element | null | undefined): string {
  return (element?.textContent ?? "").replace(/\s+/g, " ").trim();
}

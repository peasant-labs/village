import { Suspense } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render } from "@testing-library/react";
import { afterEach, vi } from "vitest";
import { AuthProvider } from "@/providers/AuthProvider";
import UserProfilePage from "@/app/users/[username]/page";
import { asTranscriptListRow, makeTranscriptFixture } from "@/test/transcriptRowFixture";
import type {
  CollectiveSubmissionPair,
  ContributedCollective,
  ShareEvent,
  Transcript,
  User,
} from "@/lib/types";
import { profileOwner } from "@/test/publicOwnerFixture";
import { withResolvedParents } from "@/test/parentTranscriptFixture";

/**
 * Support for tests that mount the REAL profile route
 * (`UserProfilePage` inside the real `AuthProvider`) with REST mocked, the way
 * `mountedProductionRoute.tsx` does for the transcript route.
 *
 * The signed-in identity comes from the same `GET /auth/me` the app calls, so
 * "who is looking at this profile" is decided by the production code under
 * test rather than by a stubbed hook. That matters here: the contributed-
 * collectives section exists only on one's own profile, and a test that told
 * the component who the viewer was could not observe the app getting it wrong.
 */

/** The name every project of the stubbed library is shown under. */
export const LIBRARY_PROJECT = "village";

export interface MountedProfileFixture {
  /** The profile being viewed. */
  profileUsername: string;
  /** The signed-in viewer, or null for an anonymous visitor (`/auth/me` 401s). */
  viewerUsername: string | null;
  /** `GET /users/me/collectives/contributions`. */
  contributions: ContributedCollective[];
  /**
   * `GET /users/me/collectives/{groupId}/submissions`, keyed by collective id
   * — the owner-only PAIRS source. Includes a pair whose latest event is a
   * withdrawal (`retracted`/`revoked`); that pair has no row in the legacy
   * current-state list but MUST have one here.
   *
   * A collective id with NO key here 404s, matching the real server's
   * disposition for "the owner has no pairs for this collective" (never a 200
   * with `[]`) — omit the key to model the genuinely-empty case rather than
   * supplying an empty array, which the real backend cannot produce.
   */
  submissionsByGroupId?: Record<string, CollectiveSubmissionPair[]>;
  /** `GET /users/me/collectives/{groupId}/transcripts/{transcriptId}/events`. */
  eventsByGroupAndTranscript?: Record<string, ShareEvent[]>;
  /**
   * Rows for `GET /transcripts?owner=…`, as `[id, projectHash]`. An EMPTY hash
   * models the backend contract violation the page must report: `project_hash`
   * is a required identity column, so a row without one cannot be grouped.
   */
  library?: Array<[string, string]>;
  /** What the listed transcripts carry beyond their identity, by id. */
  libraryRows?: Record<string, { visibility: Transcript["visibility"]; shares?: string[] }>;
  /** How many automated sessions the same list counts apart from its rows. */
  agentTotal?: number;
  /** `GET /users/me/stats`; the signed-in person's own totals, or the status it is refused with. */
  stats?: { pull_request_count: number; total_tokens: number } | number;
  /** How many collectives `GET /collectives` lists for the signed-in person. */
  memberships?: number;
  /** Pages of that list the server refuses for now. */
  refusedPages?: number[];
  /**
   * Rows for the same endpoint, stated with the identity the library's fold
   * reads: the id the recording harness used and the harness id of the session
   * that started this one. `library` cannot say either, so a case about a
   * session another session started supplies these instead. Supplying both is
   * refused, because two answers to "what is in this person's library" could
   * disagree.
   */
  libraryIdentities?: Array<{
    id: string;
    projectHash: string;
    localID: string;
    parentSessionID: string | null;
  }>;
  /**
   * `GET /users/{username}/orgs` — the organizations the viewed profile has
   * linked. Only visible organizations can appear, because the server sends
   * only those; there is deliberately no "hidden org" to model here.
   */
  publicOrgs?: Array<{ org_login: string; avatar_url: string | null }>;
  /**
   * When set, `GET /users/{username}` answers this status instead of the
   * profile, which is how the route's own not-found state is reached.
   */
  profileStatus?: number;
}

function userFixture(username: string): User {
  return {
    id: `user-${username}`,
    github_id: 1,
    github_username: username,
    display_name: username,
    avatar_url: null,
    created_at: "2026-01-01T00:00:00.000Z",
    updated_at: "2026-01-01T00:00:00.000Z",
    is_discoverable: true,
    username_chosen: true,
    provider_username: username,
  };
}

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

/** The key `eventsByGroupAndTranscript` is indexed by. */
export function eventKey(groupId: string, transcriptId: string): string {
  return `${groupId}/${transcriptId}`;
}

/**
 * Stubs `fetch` for every call the profile route makes, and RECORDS the request
 * paths so a test can assert that an endpoint was never reached — which is how
 * "no section for this viewer" is proven to be an absence of the request too,
 * not merely an absence of pixels.
 *
 * An unexpected request throws, so a new fetch introduced on this route shows
 * up as a named failure rather than as a silent hang.
 */
export function installProfileRESTFixture(fixture: MountedProfileFixture): string[] {
  const requested: string[] = [];
  const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input);
    const path = url.slice(url.indexOf("/api/v1") + "/api/v1".length);
    requested.push(path);

    if (path === "/auth/me") {
      return fixture.viewerUsername == null
        ? json({ error: "not signed in" }, 401)
        : json(userFixture(fixture.viewerUsername));
    }
    if (path === "/users/me/stats") {
      return typeof fixture.stats === "number"
        ? json({ error: "refused" }, fixture.stats)
        : json({ total_transcripts: 0, total_duration_ms: 0, total_turns: 0, pull_request_count: 0, total_tokens: 0, ...fixture.stats });
    }
    if (path === "/collectives") {
      return json(Array.from({ length: fixture.memberships ?? 0 }, (_, index) => ({ id: `collective-${index}`, name: `collective ${index}` })));
    }
    if (path === "/users/me/collectives/contributions") {
      return json({ collectives: fixture.contributions });
    }
    const eventsMatch = path.match(
      /^\/users\/me\/collectives\/([^/]+)\/transcripts\/([^/]+)\/events$/,
    );
    if (eventsMatch) {
      return json(
        fixture.eventsByGroupAndTranscript?.[eventKey(eventsMatch[1], eventsMatch[2])] ?? [],
      );
    }
    const submissionsMatch = path.match(/^\/users\/me\/collectives\/([^/]+)\/submissions$/);
    if (submissionsMatch) {
      const pairs = fixture.submissionsByGroupId?.[submissionsMatch[1]];
      // The real server 404s rather than serving `[]` when the owner has no
      // pairs here (see the field doc above); a missing key models that.
      if (pairs === undefined) return json({ error: "not found" }, 404);
      return json(pairs);
    }
    if (path.startsWith("/transcripts?")) {
      // The grouped helper read is a separate, opt-in view of the same route;
      // answering it here keeps the flat library request unchanged. Its own
      // page/limit are echoed because the grouped query validates the response
      // against the page it requested.
      if (path.includes("view=grouped")) {
        const groupedQuery = new URLSearchParams(path.slice(path.indexOf("?") + 1));
        return json({
          items: [],
          page: Number(groupedQuery.get("page") ?? 1),
          limit: Number(groupedQuery.get("limit") ?? 20),
          totalItems: 0,
          ordinarySessionTotal: 0,
          helperThreadTotal: 0,
        });
      }
      if (fixture.library != null && fixture.libraryIdentities != null) {
        throw new Error(
          "mounted profile route fixture states the library twice (library and libraryIdentities); one response " +
            "cannot have two answers",
        );
      }
      const specs =
        fixture.libraryIdentities ??
        (fixture.library ?? []).map(([id, projectHash]) => ({
          id,
          projectHash,
          localID: id,
          parentSessionID: null,
        }));
      const listed = specs.map(({ id, projectHash, localID, parentSessionID }) => ({
        transcript: makeTranscriptFixture({
          id,
          local_id: localID,
          parent_session_id: parentSessionID,
          title: id,
          project_hash: projectHash,
          project_name: "village",
          project_display_name: LIBRARY_PROJECT,
          ...(fixture.libraryRows?.[id] && { visibility: fixture.libraryRows[id].visibility }),
        }),
        tags: [],
        owner: profileOwner(userFixture(fixture.profileUsername)),
        shares: (fixture.libraryRows?.[id]?.shares ?? []).map((name) => ({
          transcript_id: id,
          group_id: name,
          group_name: name,
          acceptance_mode: "open" as const,
          status: "approved" as const,
          shared_at: "2026-08-20T10:00:00Z",
        })),
      }));
      // The server resolves each row's parent within this one owner.
      const resolved = withResolvedParents(listed.map((item) => item.transcript));
      const rows = listed.map((item, index) =>
        asTranscriptListRow({ ...item, transcript: resolved[index] }),
      );
      const query = new URLSearchParams(path.slice(path.indexOf("?") + 1));
      const page = Number(query.get("page") ?? 1);
      const perPage = Number(query.get("per_page") ?? 25);
      if (fixture.refusedPages?.includes(page)) return json({ error: "refused" }, 500);
      const next = rows.slice(page * perPage, (page + 1) * perPage);
      return json({
        transcripts: rows.slice((page - 1) * perPage, page * perPage),
        total: rows.length,
        agent_total: fixture.agentTotal ?? 0,
        per_page: perPage,
        next_items: next.map((row) => ({ project_hash: row.transcript.project_hash })),
        page,
      });
    }
    if (path.startsWith("/users/")) {
      // The profile's linked organizations answer as their own list; they are
      // not a user, so the catch-all below would hand back the wrong shape.
      if (/\/orgs$/.test(path)) return json(fixture.publicOrgs ?? []);
      if (fixture.profileStatus != null) return json({ error: "not found" }, fixture.profileStatus);
      // The public profile only, as the server sends it to any viewer.
      return json(profileOwner(userFixture(fixture.profileUsername)));
    }
    throw new Error(`mounted profile route fixture received an unexpected request to ${url}`);
  });
  vi.stubGlobal("fetch", fetchMock);
  return requested;
}

/** Renders the real profile route for `username` behind a fresh, retry-disabled client. */
export async function renderProfileRoute(username: string): Promise<void> {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  await act(async () => {
    render(
      <QueryClientProvider client={client}>
        <AuthProvider>
          <Suspense fallback={<div>loading mounted profile</div>}>
            <UserProfilePage params={Promise.resolve({ username })} />
          </Suspense>
        </AuthProvider>
      </QueryClientProvider>,
    );
  });
}

/** Shared teardown; call once at module scope in each mounted-profile test file. */
export function installMountedProfileTeardown(): void {
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    globalThis.localStorage?.clear();
    document.documentElement.setAttribute("data-theme", "dark");
  });
}

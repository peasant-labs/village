import { Suspense } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render } from "@testing-library/react";
import { afterEach, vi } from "vitest";
import { AuthProvider } from "@/providers/AuthProvider";
import type { Harness, VillageTranscriptPullRequest } from "@peasant-labs/schema";
import type { NameSource } from "@/lib/types";
import type { SessionOrigin } from "@/lib/sessionOrigin";
import TranscriptDetailPage from "@/app/transcripts/[id]/TranscriptDetailPage";
import { profileOwner } from "@/test/publicOwnerFixture";
import type { PublicOwner } from "@/lib/publicOwner";

/**
 * Shared support for tests that mount the REAL production route
 * (`TranscriptDetailPage` -> `SessionDetailV2` -> fairtrade's `TranscriptViewer`) with REST
 * mocked, rather than rendering `SessionDetailV2` with hand-built props. `mountedObservedModelRoute.test.tsx`
 * and `titleHeroAndBreadcrumb.test.tsx` each declared their own copies of this REST mock, the
 * route render, and the teardown; kept in one place so a third mounted-route test does not add a
 * third copy.
 */

/** The transcript-metadata REST shape (`GET /transcripts/{id}`) every mounted-route fixture
 *  installs. Each caller supplies its own field values — only the request-matching mechanics
 *  below are shared. */
export interface MountedRouteTranscriptMetadata {
  transcript: {
    id: string;
    local_id: string;
    model_provider?: Harness;
    visibility: string;
    title: string | null;
    description: string | null;
    /** `null` serves a withheld repository: the owner is anonymous to the
     *  viewer, so every repository field below answers null too. */
    project_name: string | null;
    /** This transcript's current public representation revision. Callers that
     *  exercise a carried branch-point anchor supply it; others omit it. */
    content_hash?: string | null;
    /** The resolved project identity fields. Optional: a caller that does
     *  not exercise project-identity behavior gets sensible defaults from
     *  {@link installRESTFixture} (`project_display_name` falls back to
     *  `project_name`, matching this fixture's earlier, name-only behavior
     *  exactly, so existing callers need no changes). A caller that DOES
     *  exercise it (e.g. the mixed-name-same-hash or breadcrumb href cases)
     *  supplies these explicitly. */
    project_hash?: string | null;
    project_display_name?: string | null;
    project_name_source?: NameSource | null;
    /** `""` when the project has no known git remote; null when withheld. */
    project_remote_label?: string | null;
    git_branch?: string | null;
    git_remote?: string | null;
    /** Who drove the session; omitted by fixtures that do not exercise it. */
    session_origin?: SessionOrigin;
  };
  /** The owner's account fields, served as their public profile, or an
   *  anonymous owner, served as is. */
  owner:
    | {
        id: string;
        /** Defaults to `"fixture-owner"` when omitted — see
         *  `project_hash` above for why callers that don't exercise the
         *  breadcrumb href need not set this. */
        github_username?: string;
      }
    | PublicOwner;
  enriched_shares: unknown[];
  /** The approved memberships `GET /transcripts/{id}/collectives` serves to
   *  THIS viewer. Defaults to the empty list the server sends whenever the
   *  collective-visibility rule or the owner's contributor opt-in withholds
   *  everything — which is also what a transcript in no collective gets, by
   *  design. Callers that do not exercise the memberships omit it. */
  viewer_collectives?: Array<{ id: string; name: string }>;
  /** The pull requests `GET /transcripts/{id}/pulls` serves to this viewer.
   *  Defaults to none; callers that do not exercise the list omit it. */
  pull_requests?: VillageTranscriptPullRequest[];
  /** The viewer-authorized relationship navigation the metadata read serves.
   *  Omitted when the fixture exercises no source/starter links. */
  relationshipNavigation?: unknown[];
}

const DEFAULT_PROJECT_HASH = "0".repeat(64);
const DEFAULT_OWNER_USERNAME = "fixture-owner";

/** Fills in the resolved project-identity fields (and the owner username the
 *  breadcrumb href needs) with defaults that reproduce this fixture's
 *  earlier, name-only behavior, so existing mounted-route fixtures that
 *  predate the resolved-name wire fields keep passing unmodified. */
function withProjectIdentityDefaults(
  metadata: MountedRouteTranscriptMetadata,
): Omit<MountedRouteTranscriptMetadata, "owner"> & { owner: PublicOwner } {
  const owner = metadata.owner;
  const withheld = metadata.transcript.project_name === null;
  return {
    ...metadata,
    transcript: withheld
      ? {
          ...metadata.transcript,
          project_hash: null,
          project_display_name: null,
          project_name_source: null,
          project_remote_label: null,
          git_branch: null,
          git_remote: null,
        }
      : {
      ...metadata.transcript,
      project_hash: metadata.transcript.project_hash ?? DEFAULT_PROJECT_HASH,
      project_display_name:
        metadata.transcript.project_display_name ?? metadata.transcript.project_name,
      project_name_source: metadata.transcript.project_name_source ?? "consented",
      project_remote_label: metadata.transcript.project_remote_label ?? "",
    },
    // The wire's owner: a public profile, or the anonymous owner as given.
    owner:
      "kind" in owner
        ? owner
        : profileOwner({ id: owner.id, github_username: owner.github_username ?? DEFAULT_OWNER_USERNAME }),
  };
}

/** A signed-in viewer for a mounted route rendered with `signedIn`: who
 *  `GET /auth/me` answers as, and the GitHub orgs `GET /auth/orgs` lists. */
export interface MountedRouteViewer {
  id: string;
  github_username: string;
  orgs: Array<{ org_login: string; org_id: number; avatar_url: string | null; visible: boolean }>;
}

/** A test's own routes, asked first: it answers a request by returning a
 *  `Response`, or declines it with `undefined` so the fixture's reads answer.
 *  Mutations (a share, a withdrawal) and stateful reads live here, next to the
 *  test that drives them. */
export type MountedRouteHandler = (
  url: string,
  init: RequestInit | undefined,
) => Response | undefined | Promise<Response | undefined>;

/** Stubs `fetch` to serve exactly the four REST calls `TranscriptDetailPage` makes for one
 *  transcript id: metadata, content, annotations, and the caller's groups — plus, with a
 *  `viewer`, the session and org reads a signed-in viewer's page makes. `fixtureLabel` names
 *  the calling test file in the "unexpected request" error so a failure identifies its source. */
export function installRESTFixture(
  transcriptID: string,
  metadata: MountedRouteTranscriptMetadata,
  detail: unknown,
  fixtureLabel: string,
  viewer?: MountedRouteViewer,
  routes?: MountedRouteHandler,
): ReturnType<typeof vi.fn> {
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    // Resolved per request, so a test that changes what it serves is answered
    // with the change, as the server would.
    const resolvedMetadata = withProjectIdentityDefaults(metadata);
    const url = String(input);
    const answered = await routes?.(url, init);
    if (answered) return answered;
    if (viewer != null && url.endsWith("/auth/me")) {
      return new Response(
        JSON.stringify({
          id: viewer.id,
          github_id: 1,
          github_username: viewer.github_username,
          display_name: viewer.github_username,
          avatar_url: null,
          created_at: "2026-01-01T00:00:00.000Z",
          updated_at: "2026-01-01T00:00:00.000Z",
          is_discoverable: true,
          username_chosen: true,
          provider_username: viewer.github_username,
        }),
        { status: 200, headers: { "content-type": "application/json" } },
      );
    }
    if (viewer != null && url.endsWith("/auth/orgs")) {
      return new Response(JSON.stringify(viewer.orgs), {
        status: 200,
        headers: { "content-type": "application/json" },
      });
    }
    if (url.endsWith(`/transcripts/${transcriptID}/content`)) {
      return new Response(JSON.stringify(detail), { status: 200, headers: { "content-type": "application/json" } });
    }
    if (url.endsWith(`/transcripts/${transcriptID}/collectives`)) {
      // Always 200 with a list, never a refusal: a refusal status would
      // itself confirm that memberships exist and are being withheld.
      return new Response(
        JSON.stringify({
          collectives: (resolvedMetadata.viewer_collectives ?? []).map((c) => ({
            ...c,
            description: null,
            linked_github_org: null,
            shared_at: "2026-08-01T00:00:00.000Z",
          })),
        }),
        { status: 200, headers: { "content-type": "application/json" } },
      );
    }
    if (url.endsWith(`/transcripts/${transcriptID}/pulls`)) {
      return new Response(JSON.stringify({ pull_requests: resolvedMetadata.pull_requests ?? [] }), {
        status: 200,
        headers: { "content-type": "application/json" },
      });
    }
    if (url.endsWith(`/transcripts/${transcriptID}/annotations`)) {
      return new Response(JSON.stringify({ annotations: [] }), { status: 200, headers: { "content-type": "application/json" } });
    }
    if (url.endsWith(`/transcripts/${transcriptID}`)) {
      return new Response(JSON.stringify(resolvedMetadata), { status: 200, headers: { "content-type": "application/json" } });
    }
    if (url.endsWith("/collectives")) {
      return new Response(JSON.stringify([]), { status: 200, headers: { "content-type": "application/json" } });
    }
    throw new Error(`${fixtureLabel} fixture received an unexpected request to ${url}`);
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

/** Renders the real `TranscriptDetailPage` route for `transcriptID` behind a fresh,
 *  retry-disabled QueryClient — the same mount every mounted-route test asserts against.
 *  `search` (e.g. `?entry=…`) is installed on the live jsdom location first, so the
 *  production component's `window.location.search` read sees the same URL a real router
 *  push would leave behind. */
export async function renderProductionRoute(
  transcriptID: string,
  search = "",
  options: { signedIn?: boolean; client?: QueryClient } = {},
): Promise<QueryClient> {
  if (typeof window !== "undefined") {
    window.history.replaceState({}, "", `/transcripts/${transcriptID}${search}`);
  }
  const client = options.client ?? new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  const route = (
    <Suspense fallback={<div>loading mounted transcript</div>}>
      <TranscriptDetailPage params={Promise.resolve({ id: transcriptID })} />
    </Suspense>
  );
  await act(async () => {
    render(
      <QueryClientProvider client={client}>
        {/* A signed-in mount sits inside the provider the app shell mounts,
            so the page reads its viewer from the same `/auth/me` answer. */}
        {options.signedIn ? <AuthProvider>{route}</AuthProvider> : route}
      </QueryClientProvider>,
    );
  });
  return client;
}

/** Registers the shared teardown (call once at module scope in each mounted-route test file):
 *  unmount, drop the `fetch` stub, clear localStorage, and reset the document theme so no test
 *  leaks state into the next. */
export function installMountedRouteTeardown(): void {
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    globalThis.localStorage?.clear();
    globalThis.sessionStorage?.clear();
    if (typeof window !== "undefined") window.history.replaceState({}, "", "/");
    document.documentElement.setAttribute("data-theme", "dark");
  });
}

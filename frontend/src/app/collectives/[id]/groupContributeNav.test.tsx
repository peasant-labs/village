import { describe, expect, it, vi } from "vitest";
import { act, screen, within } from "@testing-library/react";
import type { VillageErrorResponse } from "@peasant-labs/schema";
import { ContributePageTestId } from "@/components/contribute/contributeTestId";
import {
  installGroupRouteREST,
  installGroupRouteTeardown,
  loadGroupsContributeNavFixtures,
  renderGroupContributeRoute,
} from "@/test/mountedGroupRoute";
import { RequestFailureLabel } from "@/components/requestFailureLabel";

/**
 * Mounts the REAL `/collectives/{id}/contribute` route to prove the dedicated route
 * renders the selection panel for a member and a membership notice for
 * everyone else. How the collective page reaches this route and the review
 * route is covered by the overflow cases in `src/testdata/collective-page.yaml`.
 */
vi.mock("next/navigation", () => ({
  useRouter: () => ({ push: vi.fn() }),
}));

installGroupRouteTeardown();

// Loading the fixture here (module scope) makes a renamed/deleted/added row
// fail every test in this file immediately -- the required-name manifest
// check inside loadGroupsContributeNavFixtures is the mutation guard.
const fixtures = loadGroupsContributeNavFixtures();
const rowNames = new Set(fixtures.rows.map((r) => r.name));

/** Holds `/auth/me` until the returned function is called; every other request goes through. */
function holdSession(): () => void {
  const delegate = globalThis.fetch;
  let release!: () => void;
  const held = new Promise<void>((resolve) => { release = resolve; });
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    if (String(input).endsWith("/auth/me")) await held;
    return delegate(input, init);
  }));
  return release;
}

/** What the API says when it cannot read a collective. */
const READ_FAILURE = { error: "the collective could not be read" } satisfies VillageErrorResponse;

/** Answers the collective's own read with an error status; every other request goes through. */
function answerCollective(groupId: string, status: number): void {
  const delegate = globalThis.fetch;
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    if (new RegExp(`/collectives/${groupId}$`).test(String(input))) {
      return new Response(JSON.stringify(READ_FAILURE), { status, headers: { "content-type": "application/json" } });
    }
    return delegate(input, init);
  }));
}

describe("groups contribute navigation", () => {
  it("contribute_page_member_panel: a member sees the moved selection panel", async () => {
    expect(rowNames.has("contribute_page_member_panel")).toBe(true);
    installGroupRouteREST({
      viewer: "alice",
      groupId: "grp-nav-3",
      groupName: "acme collective",
      role: "member",
    });

    await renderGroupContributeRoute("grp-nav-3");

    expect(await screen.findByTestId("contribute-member-panel")).toBeInTheDocument();
    // The heading keeps the collective's name in its own case, so the name is
    // a separate element inside it: the heading's accessible name is asserted.
    expect(screen.getByRole("heading", { level: 1, name: "publish to acme collective" })).toBeInTheDocument();
    expect(screen.queryByTestId("contribute-non-member-notice")).not.toBeInTheDocument();
  });

  it("contribute_page_non_member_notice: a non-member sees a notice and a back link", async () => {
    expect(rowNames.has("contribute_page_non_member_notice")).toBe(true);
    installGroupRouteREST({
      viewer: "bob",
      groupId: "grp-nav-4",
      groupName: "acme collective",
      role: null,
    });

    await renderGroupContributeRoute("grp-nav-4");

    expect(await screen.findByTestId("contribute-non-member-notice")).toBeInTheDocument();
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    expect(screen.getByRole("link", { name: /back to acme collective/ })).toHaveAttribute(
      "href",
      "/collectives/grp-nav-4",
    );
    expect(screen.queryByTestId("contribute-member-panel")).not.toBeInTheDocument();
  });

  it("contribute_page_waits_for_the_session: no verdict shows before the session and the collective answer", async () => {
    expect(rowNames.has("contribute_page_waits_for_the_session")).toBe(true);
    installGroupRouteREST({ viewer: "bob", groupId: "grp-nav-5", groupName: "acme collective", role: null });
    // Hold the session read: the collective is not asked for until the viewer is known.
    const release = holdSession();

    await renderGroupContributeRoute("grp-nav-5");

    expect(screen.getByTestId(ContributePageTestId.Loading.wire)).toBeInTheDocument();
    expect(screen.queryByTestId(ContributePageTestId.NonMemberNotice.wire)).toBeNull();
    await act(async () => { release(); });
    // The settled notice names the collective it read: its link goes back to it,
    // where a "not found" notice links to the list of collectives.
    const notice = await screen.findByTestId(ContributePageTestId.NonMemberNotice.wire);
    expect(within(notice).getByRole("link")).toHaveAttribute("href", "/collectives/grp-nav-5");
  });

  it("contribute_page_not_found_only_on_a_404: a missing collective says so", async () => {
    expect(rowNames.has("contribute_page_not_found_only_on_a_404")).toBe(true);
    installGroupRouteREST({ viewer: "bob", groupId: "grp-nav-6", groupName: "acme collective", role: null });
    answerCollective("grp-nav-6", 404);

    await renderGroupContributeRoute("grp-nav-6");

    const notice = await screen.findByTestId(ContributePageTestId.NonMemberNotice.wire);
    expect(within(notice).getByRole("link")).toHaveAttribute("href", "/collectives");
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("contribute_page_read_failure_is_not_not_found: a failed read says what broke", async () => {
    expect(rowNames.has("contribute_page_read_failure_is_not_not_found")).toBe(true);
    installGroupRouteREST({ viewer: "bob", groupId: "grp-nav-7", groupName: "acme collective", role: null });
    answerCollective("grp-nav-7", 500);

    await renderGroupContributeRoute("grp-nav-7");

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("this collective could not be loaded");
    expect(screen.getByRole("button", { name: RequestFailureLabel.Retry.wire })).toBeEnabled();
    expect(screen.queryByTestId(ContributePageTestId.NonMemberNotice.wire)).toBeNull();
  });
});

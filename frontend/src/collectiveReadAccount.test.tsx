import { act, cleanup, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { clearAuthTokenCookie, setAuthTokenCookie } from "@/lib/api";
import type { GroupTranscript } from "@/lib/types";
import { makeTranscriptFixture } from "@/test/transcriptRowFixture";
import { installGroupRouteREST, renderGroupDetailRoute, type GroupRouteFixture } from "@/test/mountedGroupRoute";
import { loadCollectiveReadAccountFixtures } from "@/test/collectiveReadAccountFixtures";
import { profileOwner } from "@/test/publicOwnerFixture";

afterEach(() => { cleanup(); vi.unstubAllGlobals(); clearAuthTokenCookie(); });
for (const testCase of loadCollectiveReadAccountFixtures()) {
  it(testCase.name, async () => {
    const row: GroupTranscript = { ...makeTranscriptFixture({ id: "private-session", title: "initial-private", visibility: "private" }), license_id: null, outcome: null, source_format: null, subagents: null, owner: profileOwner({ id: "user-ada", github_username: "ada" }), pull_requests: { count: 0, recent: [] }, contributed_at: "2026-01-01T00:00:00Z" };
    const world: GroupRouteFixture = { groupId: "read-collective", groupName: "read collective", viewer: "ada", role: "owner", transcripts: [row] };
    installGroupRouteREST(world);
    const delegate = globalThis.fetch;
    let hold = false;
    let release!: () => void;
    const held = new Promise<void>((resolve) => { release = resolve; });
    const reads: (string | null)[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input));
      const flat = url.pathname === `/api/v1/collectives/${world.groupId}` && !url.search;
      if (flat) reads.push(new Headers(init?.headers).get("Authorization"));
      const response = await delegate(input, init);
      if (url.pathname === `/api/v1/collectives/${world.groupId}` && !url.search) {
        if (hold) await held;
      }
      return response;
    }));
    setAuthTokenCookie("initial-credential");
    const client = await renderGroupDetailRoute(world.groupId);
    await screen.findByText("initial-private");
    const original = client.getQueryCache().findAll({ queryKey: ["group", world.groupId] }).find((query) => query.queryKey[2] === "flat" && query.state.status === "success")!;
    expect(original).toBeDefined();
    const priorReads = reads.length;
    if (testCase.timing === "remount-changed" || testCase.timing === "remount-same") {
      cleanup();
      // A real warm mount starts with the existing /auth/me cache, so both
      // compared mounts start at epoch zero rather than comparing hydration.
      await renderGroupDetailRoute(world.groupId, client);
      await screen.findByText("initial-private");
      const cached = client.getQueryCache().findAll({ queryKey: ["group", world.groupId] }).find((query) => query.getObserversCount() > 0 && query.queryKey[2] === "flat")!;
      expect(JSON.stringify(cached.state.data)).toContain("initial-private");
      const warmReads = reads.length;
      cleanup();
      if (testCase.timing === "remount-changed") setAuthTokenCookie("replacement-credential");
      row.title = "current-private-response";
      hold = true;
      const remountedClient = await renderGroupDetailRoute(world.groupId, client);
      expect(remountedClient).toBe(client);
      await waitFor(() => expect(reads.length).toBe(warmReads + 1));
      expect(screen.queryByText("initial-private")).toBeNull();
      expect(screen.queryByText("current-private-response")).toBeNull();
      const replacement = client.getQueryCache().findAll({ queryKey: ["group", world.groupId] }).find((query) => query.getObserversCount() > 0 && query.queryKey[2] === "flat")!;
      expect(replacement.queryKey.at(-1)).not.toBe(cached.queryKey.at(-1));
      await act(async () => { release(); });
      await screen.findByText("current-private-response");
      expect(JSON.stringify(client.getQueryCache().getAll().map((query) => query.queryKey))).not.toContain("credential");
      return;
    }
    row.title = "late-private-response";
    hold = testCase.timing === "after-dispatch";
    if (testCase.timing === "before-dispatch") setAuthTokenCookie("replacement-credential");
    const pending = client.refetchQueries({ queryKey: original.queryKey, exact: true });
    if (testCase.timing === "before-dispatch") expect(reads.length).toBe(priorReads);
    if (testCase.timing === "after-dispatch") {
      await waitFor(() => expect(reads.length).toBe(priorReads + 1));
      setAuthTokenCookie("replacement-credential");
    }
    await act(async () => { release(); await pending; });
    expect(JSON.stringify(original.state.data)).not.toContain("late-private-response");
    expect(original.state.error?.message).toMatch(/signed-in account changed/);
    // Returning to the original credential creates a fresh scope, rather than
    // reusing an earlier credential's cached response.
    const priorVersion = original.queryKey.at(-1);
    await waitFor(() => {
      const replacement = client.getQueryCache().findAll({ queryKey: ["group", world.groupId] }).find((query) => query.getObserversCount() > 0 && query.queryKey[2] === "flat");
      expect(replacement?.queryKey.at(-1)).not.toBe(priorVersion);
      expect(replacement?.state.status).toBe("success");
    });
    setAuthTokenCookie("initial-credential");
    row.title = "current-private-response";
    await act(async () => { await client.invalidateQueries({ queryKey: ["group", world.groupId] }); });
    await screen.findByText("current-private-response");
    const current = client.getQueryCache().findAll({ queryKey: ["group", world.groupId] }).find((query) => query.getObserversCount() > 0 && query.queryKey[2] === "flat")!;
    expect(current.queryKey.at(-1)).not.toBe(priorVersion);
    expect(JSON.stringify(client.getQueryCache().getAll().map((query) => query.queryKey))).not.toContain("credential");
  });
}

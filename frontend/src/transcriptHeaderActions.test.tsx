import { Suspense } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { VillageShareStatus, VillageTranscriptVisibility, type SessionDetailPayload } from "@peasant-labs/schema";
import { RequestFailureLabel } from "@/components/requestFailureLabel";
import { ManageAccessLabel, TranscriptHeaderActionsLabel } from "@/components/transcript/transcriptHeaderActionsNames";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import TranscriptPreview from "@/components/contribute/TranscriptPreview";
import {
  installMountedRouteTeardown,
  installRESTFixture,
  renderProductionRoute,
  type MountedRouteHandler,
  type MountedRouteTranscriptMetadata,
  type MountedRouteViewer,
} from "@/test/mountedProductionRoute";
import {
  loadTranscriptHeaderActionsFixtures,
  type ManageAccessCase,
  type HeaderViewer,
} from "@/test/transcriptHeaderActionsFixtures";
import { audience, audienceWords } from "@/test/transcriptAudienceMenu";

// The transcript page's header actions, mounted through the real route with
// only the REST layer faked: which entries each viewer is offered, what the
// owner's `manage access` popup sends and shows once each request settles,
// and what `download markdown` writes into the file.
const fx = loadTranscriptHeaderActionsFixtures();
const { content } = fx;
const API_PREFIX = /^.*\/api\/v1/;

function sessionDetail(): SessionDetailPayload {
  return {
    id: "session-header-actions",
    harness: "claude-code",
    startTime: "2026-08-21T09:00:00.000Z",
    endTime: "2026-08-21T09:02:00.000Z",
    durationMins: 2,
    totalTokens: 200,
    tokensIn: 120,
    tokensOut: 80,
    turnCount: 2,
    toolCallCount: 0,
    project: "village",
    model: "anthropic/claude-fable-5",
    // Carried so the page can prove it hides the outcome chip.
    outcome: "resolved",
    turns: [
      { index: 0, role: "user", content: "why is ingest dropping commits?", timestamp: "2026-08-21T09:00:00.000Z", depth: 0 },
      { index: 1, role: "assistant", content: "Looking at the detector now.", timestamp: "2026-08-21T09:01:00.000Z", depth: 0 },
    ],
  };
}

const shareOf = (g: { id: string; name: string }, status: VillageShareStatus) => ({
  transcript_id: content.transcriptId, group_id: g.id, group_name: g.name, acceptance_mode: "open", status, shared_at: "2026-08-22T00:00:00.000Z",
});

function metadata(visibility: "shared" | "private" | "public" = "shared"): MountedRouteTranscriptMetadata {
  return {
    transcript: {
      id: content.transcriptId,
      local_id: "session-header-actions",
      visibility,
      title: content.title,
      description: null,
      project_name: "village",
    },
    owner: { id: content.ownerId, github_username: content.ownerUsername },
    enriched_shares: content.collectives.map((c) => shareOf(c, VillageShareStatus.Approved)),
    viewer_collectives: content.collectives.map((c) => ({ ...c })),
  };
}

function viewerFor(viewer: HeaderViewer): MountedRouteViewer | undefined {
  if (viewer === "owner") return { id: content.ownerId, github_username: content.ownerUsername, orgs: [] };
  if (viewer === "reader") return { id: content.readerId, github_username: content.readerUsername, orgs: [] };
  return undefined;
}

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });

/** What else the owner holds in the collective a case removes, and whether the next read of it fails. */
interface HeldAlongside {
  leave: Array<{ id: string; parent_transcript_id: string | null }>;
  stay: Array<{ id: string; parent_transcript_id: string | null }>;
  failNext: boolean;
  failAfterRemoval: boolean;
}

function heldAlongside({ alongside, countFailsAfter = false }: ManageAccessCase): HeldAlongside {
  const { leave, stay, othersLeave } = alongside ?? { leave: 0, stay: 0, othersLeave: 0 };
  const rows = (kind: string, count: number, parent: string | null) =>
    Array.from({ length: count }, (_, i) => ({ id: `${kind}-${i}`, parent_transcript_id: parent }));
  return {
    leave: [...rows("subagent", leave, content.transcriptId), ...rows("leaving-too", othersLeave, "another-transcript")],
    stay: rows("other-subagent", stay, "another-transcript"),
    failNext: false,
    failAfterRemoval: countFailsAfter,
  };
}

/** The owner's side of the share routes: the collectives the owner belongs to,
 *  and a share or withdrawal that changes the served audience in place, the
 *  way the server's own reads would answer afterwards. */
function audienceRoutes(served: MountedRouteTranscriptMetadata, answer: number, log: string[], held?: HeldAlongside): MountedRouteHandler {
  const pending = new Set<string>();
  // The detail read serves the author every submission with its status.
  const serveShares = () => {
    served.enriched_shares = [
      ...served.viewer_collectives!.map((c) => shareOf(c, VillageShareStatus.Approved)),
      ...content.groups.filter((g) => pending.has(g.id)).map((g) => shareOf(g, VillageShareStatus.Pending)),
    ];
  };
  serveShares();
  return (url, init) => {
    const method = init?.method ?? "GET";
    const path = url.replace(API_PREFIX, "");
    if (method === "GET" && path === "/collectives") {
      return json(
        content.groups.map((g) => ({
          id: g.id,
          name: g.name,
          acceptance_mode: g.acceptance_mode,
          member_count: g.member_count,
          role: "member",
        })),
      );
    }
    if (method === "GET" && path === "/users/me/collectives/contributions") {
      return json({ collectives: content.groups
        .filter((g) => pending.has(g.id) || served.viewer_collectives!.some((c) => c.id === g.id))
        .map((g) => ({ id: g.id, name: g.name, approved_count: served.viewer_collectives!.some((c) => c.id === g.id) ? 1 : 0,
          pending_count: pending.has(g.id) ? 1 : 0, rejected_attempt_count: 0, withdrawn_attempt_count: 0 })) });
    }
    const ownShares = path.match(/^\/collectives\/([^/]+)\/my-shares$/);
    if (method === "GET" && ownShares) {
      const id = ownShares[1];
      const approved = served.viewer_collectives!.some((c) => c.id === id);
      if (held?.failNext) {
        held.failNext = false;
        return json({ error: "your shares could not be read" }, 500);
      }
      const own = approved || pending.has(id) ? [{ id: content.transcriptId, parent_transcript_id: null }, ...(held?.leave ?? [])] : [];
      return json([...own, ...(held?.stay ?? [])].map((row) => ({ ...row, status: pending.has(id) ? "pending" : "approved" })));
    }
    if (method === "POST" && path === `/transcripts/${content.transcriptId}/share`) {
      log.push(`POST ${path} ${String(init?.body)}`);
      if (answer !== 200) return json({ error: "share failed" }, answer);
      const { group_ids } = JSON.parse(String(init?.body)) as { group_ids: string[] };
      for (const id of group_ids) {
        // A live submission is not opened twice.
        if (pending.has(id) || served.viewer_collectives!.some((c) => c.id === id)) continue;
        const group = content.groups.find((g) => g.id === id)!;
        if (group.takes === "approved") served.viewer_collectives!.push({ id, name: group.name });
        if (group.takes === "pending") pending.add(id);
      }
      if (served.transcript.visibility === "private") served.transcript.visibility = "shared";
      serveShares();
      return json(content.groups.filter((g) => pending.has(g.id) || served.viewer_collectives!.some((c) => c.id === g.id))
        .map((g) => ({ group_id: g.id, group_name: g.name, shared_at: "2026-08-22T00:00:00.000Z" })));
    }
    const unshare = path.match(new RegExp(`^/transcripts/${content.transcriptId}/share/([^/]+)$`));
    if (method === "DELETE" && unshare) {
      log.push(`DELETE ${path}`);
      if (answer !== 200) return json({ error: "unshare failed" }, answer);
      const at = served.viewer_collectives!.findIndex((c) => c.id === unshare[1]);
      if (at >= 0) served.viewer_collectives!.splice(at, 1);
      pending.delete(unshare[1]);
      serveShares();
      if (held) held.failNext = held.failAfterRemoval;
      return json({ status: "unshared" });
    }
    return undefined;
  };
}

async function mount(viewer: HeaderViewer, served = metadata(), routes?: MountedRouteHandler) {
  const fetchMock = installRESTFixture(
    content.transcriptId,
    served,
    sessionDetail(),
    "transcript-header-actions",
    viewerFor(viewer),
    routes,
  );
  if (viewer === "preview") {
    // The contribute page's preview column: the real preview component, which
    // mounts the same viewer adapter with `variant="preview"`.
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    await act(async () => {
      render(
        <QueryClientProvider client={client}>
          <Suspense fallback={null}>
            <TranscriptPreview transcriptId={content.transcriptId} />
          </Suspense>
        </QueryClientProvider>,
      );
    });
  } else {
    await renderProductionRoute(content.transcriptId, "", { signedIn: viewer !== "signed-out" });
  }
  await waitFor(() => expect(document.querySelector(".txn-title")).not.toBeNull());
  if (viewer === "owner") {
    // The owner's rows appear once `/auth/me` names the owner.
    await waitFor(() => expect(screen.getByRole("button", { name: "more" })).toBeInTheDocument());
  }
  return fetchMock;
}

async function openMore(): Promise<HTMLElement> {
  fireEvent.click(screen.getByRole("button", { name: "more" }));
  return screen.findByRole("menu");
}

function closeMore() {
  fireEvent.click(screen.getByRole("button", { name: "more" }));
}

function menuLabels(menu: HTMLElement): string[] {
  return within(menu)
    .getAllByRole("menuitem")
    .map((item) => item.textContent?.trim() ?? "");
}

/** Every header entry on screen, in the order a person meets them: the `more`
 *  trigger, and the rows the menu opens. */
async function readHeaderEntries(): Promise<string[]> {
  const entries: string[] = [];
  const actions = document.querySelector<HTMLElement>('[data-testid="transcript-header-actions"]');
  if (!actions) return entries;
  // One control: anything else beside the menu is an entry nobody listed.
  expect(within(actions).getAllByRole("button")).toHaveLength(1);
  if (within(actions).queryByRole("button", { name: "more" })) {
    entries.push("more");
    const menu = await openMore();
    for (const label of menuLabels(menu)) {
      entries.push(label);
    }
    closeMore();
  }
  return entries;
}

function accessRows(name = "who can read it"): string[] {
  const list = screen.queryByRole("list", { name });
  if (!list) return [];
  return within(list)
    .getAllByRole("listitem")
    .map((row) => {
      const name = row.querySelector(".pub-access-name")?.textContent?.trim() ?? "";
      const note = row.querySelector(".pub-access-note")?.textContent?.trim();
      return note ? `${name} · ${note}` : name;
    });
}

const writeText = vi.fn(async () => {});

beforeEach(() => {
  writeText.mockClear();
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
});

afterEach(() => {
  Reflect.deleteProperty(navigator, "clipboard");
});

installMountedRouteTeardown();

describe("mounted transcript route: header actions per viewer", () => {
  for (const c of fx.cases) {
    it(c.name, async () => {
      const fetchMock = await mount(c.viewer, metadata(c.visibility));
      if (c.viewer === "preview") {
        expect(await screen.findByTestId("preview-open-full-link")).toBeInTheDocument();
      }

      if (c.viewer !== "preview") {
        const home = document.querySelector('nav[aria-label="breadcrumb"] a[href="/"]');
        expect(home !== null).toBe(c.viewer !== "signed-out");
      }
      const entries = await readHeaderEntries();
      expect(entries).toEqual(c.expectEntries);

      // The composite's own share/more tail and its outcome chip stay off.
      const menus = [...document.querySelectorAll<HTMLElement>(".txn-actions .menu-trigger:not([aria-label='more'])")];
      expect(menus.filter((menu) => !audience()?.contains(menu))).toEqual([]);
      expect(document.body.textContent).not.toMatch(/resolved/);

      await waitFor(() => expect(audienceWords()).toBe(c.expectAudience));

      // The address is copied, never spelled out in the header.
      expect(document.querySelector('[data-testid="transcript-header-actions"] a')).toBeNull();

      if (c.expectEntries.includes("copy link")) {
        const url = `${window.location.origin}/transcripts/${content.transcriptId}`;
        fireEvent.click(within(await openMore()).getByRole("menuitem", { name: "copy link" }));
        await waitFor(() => expect(writeText).toHaveBeenCalledWith(url));
      }

      const collectiveReads = fetchMock.mock.calls.filter((call) =>
        String(call[0]).endsWith(`/transcripts/${content.transcriptId}/collectives`),
      );
      expect(collectiveReads, "the state comes from the transcript's own answer").toEqual([]);
    });
  }
});

describe("mounted transcript route: the owner's manage access popup", () => {
  for (const c of fx.manageAccessCases) {
    it(c.name, async () => {
      const served = metadata(c.visibility);
      const log: string[] = [];
      const held = heldAlongside(c);
      const fetchMock = await mount("owner", served, audienceRoutes(served, c.answer, log, held));

      const menu = await openMore();
      fireEvent.click(within(menu).getByRole("menuitem", { name: "manage access" }));
      const dialog = await screen.findByRole("dialog", { name: "manage access" });
      const isPrivate = c.visibility === VillageTranscriptVisibility.Private;
      await waitFor(() => expect(accessRows(isPrivate ? ManageAccessLabel.HeldList.wire : undefined)).toEqual(content.collectives.map((g) => g.name)));
      await waitFor(() => expect(dialog.contains(document.activeElement)).toBe(true));
      const readsBefore = fetchMock.mock.calls.filter((call) => String(call[0]).endsWith("/collectives")).length;

      if (c.action === "remove") {
        held.failNext = c.countFailsBefore ?? false;
        fireEvent.click(within(dialog).getByRole("button", { name: `remove ${c.collective}` }));
      } else {
        await waitFor(() =>
          expect(within(dialog).getByRole("button", { name: `add ${c.collective}` })).toBeInTheDocument(),
        );
        fireEvent.click(within(dialog).getByRole("button", { name: `add ${c.collective}` }));
        if (c.visibility === "private") {
          const confirm = await screen.findByRole("dialog", { name: /^publish 1 transcript to / });
          expect(log).toHaveLength(0);
          fireEvent.click(within(confirm).getByRole("checkbox"));
          fireEvent.click(within(confirm).getByRole("button", { name: "publish" }));
          await screen.findByRole("dialog", { name: "manage access" });
        }
      }

      // The request settles, then the list is read again and shows the answer.
      await waitFor(() => expect(log).toHaveLength(1));
      expect(log[0]).toBe(c.expectRequest.replace("{transcriptId}", content.transcriptId));
      await waitFor(() => expect(accessRows()).toEqual(c.expectAccess));
      const readsAfter = fetchMock.mock.calls.filter((call) => String(call[0]).endsWith("/collectives")).length;
      expect(readsAfter).toBeGreaterThan(readsBefore);

      if (c.expectMessage) {
        await waitFor(() => expect(within(screen.getByRole("dialog", { name: "manage access" })).getByText(c.expectMessage!)).toBeInTheDocument());
      } else {
        expect(within(dialog).queryByRole("alert")).toBeNull();
        expect(within(dialog).queryByText(/did not take it/)).toBeNull();
      }

      fireEvent.click(within(screen.getByRole("dialog", { name: "manage access" })).getByRole("button", { name: "done" }));
      await waitFor(() => expect(screen.queryByRole("dialog", { name: "manage access" })).toBeNull());
      await waitFor(() => expect(audienceWords()).toBe(c.expectAudience));
      if (c.reopen) {
        const menu = await openMore();
        fireEvent.click(within(menu).getByRole("menuitem", { name: "manage access" }));
        await screen.findByRole("dialog", { name: "manage access" });
        await waitFor(() => expect(accessRows()).toEqual(c.expectAccess));
      }
    });
  }
});

describe("mounted transcript route: download markdown", () => {
  it("writes the transcript into a markdown file", async () => {
    const saved: Blob[] = [];
    const names: string[] = [];
    vi.spyOn(URL, "createObjectURL").mockImplementation((blob) => {
      saved.push(blob as Blob);
      return "blob:transcript";
    });
    vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => {});
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
      names.push(this.download);
    });

    try {
      await mount(fx.download.viewer);
      const menu = await openMore();
      fireEvent.click(within(menu).getByRole("menuitem", { name: "download markdown" }));

      expect(names).toEqual([fx.download.expectFileName]);
      expect(saved).toHaveLength(1);
      expect(saved[0].type).toMatch(/^text\/markdown/);
      const lines = (await saved[0].text()).split("\n").filter((line) => line.trim() !== "");
      // Every expected line is in the file, in the expected order.
      let from = 0;
      for (const expected of fx.download.expectLines) {
        const at = lines.indexOf(expected, from);
        expect(at, `"${expected}" after line ${from} of:\n${lines.join("\n")}`).toBeGreaterThanOrEqual(from);
        from = at + 1;
      }
    } finally {
      click.mockRestore();
      vi.restoreAllMocks();
    }
  });
});


describe("mounted transcript route: raw downloads", () => {
  for (const c of fx.rawDownloads) {
    it(c.name, async () => {
      const saved: Blob[] = [];
      const names: string[] = [];
      vi.spyOn(URL, "createObjectURL").mockImplementation((blob) => { saved.push(blob as Blob); return "blob:transcript"; });
      vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => {});
      vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) { names.push(this.download); });
      try {
        await mount("signed-out");
        const menu = await openMore();
        fireEvent.click(within(menu).getByRole("menuitem", { name: `download ${c.format}` }));
        expect(names).toEqual([c.expectFileName]);
        expect(saved).toHaveLength(1);
        const text = await saved[0].text();
        if (c.format === "json") expect(JSON.parse(text)).toEqual(sessionDetail());
        else expect(text.trim().split("\n").map((line) => JSON.parse(line))).toEqual(sessionDetail().turns);
      } finally { vi.restoreAllMocks(); }
    });
  }
});


describe("mounted transcript route: audience read recovery", () => {
  for (const c of fx.readRecovery) {
    it(c.name, async () => {
      const served = metadata();
      const log: string[] = [];
      const base = audienceRoutes(served, 200, log);
      let fail = true;
      const paths = c.paths.map((path) => path.replace("{transcriptId}", content.transcriptId));
      await mount("owner", served, (url, init) => {
        if (fail && (init?.method ?? "GET") === "GET" && paths.includes(url.replace(API_PREFIX, ""))) {
          return json({ error: "read failed" }, 500);
        }
        return base(url, init);
      });
      fireEvent.click(within(await openMore()).getByRole("menuitem", { name: "manage access" }));
      const dialog = await screen.findByRole("dialog", { name: "manage access" });
      await waitFor(() => expect(within(dialog).getByRole("alert")).toHaveTextContent(c.message));
      expect(within(dialog).queryByRole("button", { name: "add Infra Guild" })).toBeNull();
      fail = false;
      const retry = within(dialog).getByRole("button", { name: RequestFailureLabel.Retry.wire });
      expect(retry).toHaveAccessibleDescription(c.message);
      fireEvent.click(retry);
      await waitFor(() => expect(within(dialog).queryByRole("alert")).toBeNull());
      await waitFor(() => expect(accessRows()).toEqual(content.collectives.map((g) => g.name)));
      expect(await within(dialog).findByRole("button", { name: "add Infra Guild" })).toBeInTheDocument();
      expect(log).toEqual([]);
    });
  }
});

it(fx.consentCancel.name, async () => {
  const served = metadata("private");
  const log: string[] = [];
  await mount("owner", served, audienceRoutes(served, 200, log));
  fireEvent.click(within(await openMore()).getByRole("menuitem", { name: "manage access" }));
  const dialog = await screen.findByRole("dialog", { name: "manage access" });
  fireEvent.click(await within(dialog).findByRole("button", { name: `add ${fx.consentCancel.collective}` }));
  const confirm = await screen.findByRole("dialog", { name: /^publish 1 transcript to / });
  await waitFor(() => expect(confirm.contains(document.activeElement)).toBe(true));
  expect(within(confirm).getByRole("button", { name: "publish" })).toBeDisabled();
  fireEvent.click(within(confirm).getByRole("button", { name: "cancel" }));
  const restored = await screen.findByRole("dialog", { name: "manage access" });
  await waitFor(() => expect(restored.contains(document.activeElement)).toBe(true));
  expect(log).toEqual([]);
  expect(served.transcript.visibility).toBe("private");
  // The question came in between, and the button that opened the dialog still gets the focus back.
  fireEvent.keyDown(document.activeElement!, { key: "Escape" });
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  await waitFor(() => expect(screen.getByRole("button", { name: TranscriptHeaderActionsLabel.More.wire })).toHaveFocus());
});

it(fx.departedCollective.name, async () => {
  const served = metadata();
  const log: string[] = [];
  const base = audienceRoutes(served, 200, log);
  await mount("owner", served, (url, init) => {
    const path = url.replace(API_PREFIX, "");
    if (path === "/collectives" && (init?.method ?? "GET") === "GET") {
      return json(content.groups.filter((g) => g.id !== fx.departedCollective.id).map((g) => ({ ...g, role: "member" })));
    }
    if (path === `/transcripts/${content.transcriptId}/collectives`) return json({ collectives: [] });
    return base(url, init);
  });
  fireEvent.click(within(await openMore()).getByRole("menuitem", { name: "manage access" }));
  const dialog = await screen.findByRole("dialog", { name: "manage access" });
  const remove = await within(dialog).findByRole("button", { name: `remove ${fx.departedCollective.collective}` });
  fireEvent.click(remove);
  await waitFor(() => expect(log).toEqual([`DELETE /transcripts/${content.transcriptId}/share/${fx.departedCollective.id}`]));
  await waitFor(() => expect(accessRows()).toEqual([content.collectives[0].name]));
});

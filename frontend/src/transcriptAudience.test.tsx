import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import {
  Harness,
  VillageCollectiveAcceptanceMode,
  VillageCollectiveDataAccess,
  VillageCollectiveViewerRole,
  VillageShareStatus,
  VillageTranscriptVisibility,
  type SessionDetailPayload,
} from "@peasant-labs/schema";
import { describe, expect, it } from "vitest";
import { HttpMethod } from "../scripts/visual/httpMethod.mjs";
import { RequestFailureLabel } from "@/components/requestFailureLabel";
import { AudienceLabel } from "@/components/transcript/audienceState";
import { ManageAccessLabel, TranscriptHeaderActionsLabel } from "@/components/transcript/transcriptHeaderActionsNames";
import {
  installMountedRouteTeardown,
  installRESTFixture,
  renderProductionRoute,
  type MountedRouteTranscriptMetadata,
} from "@/test/mountedProductionRoute";
import { loadTranscriptAudienceFixtures, type TranscriptAudienceCase } from "@/test/transcriptAudienceFixtures";
import { audience, audienceTrigger, audienceWords, openAudience, rowsOf } from "@/test/transcriptAudienceMenu";
import { VIEWS_BEHIND_MORE, viewName } from "@/test/transcriptViewerNames";
import { pickViewBehindMore, viewTabs } from "@/test/transcriptViews";
import { holdFrames } from "@/test/heldFrames";

/**
 * Who can read a transcript, in the header of its owner's page, mounted through
 * its real route with only REST faked.
 */

const fx = loadTranscriptAudienceFixtures();
const caseNamed = (name: string) => fx.cases.find((c) => c.name === name)!;
const OWNER = { id: "author-1", github_username: "author", orgs: [] };
const READER = { id: "reader-1", github_username: "reader", orgs: [] };
const AT = "2026-08-22T00:00:00.000Z";

installMountedRouteTeardown();

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });

const detail: SessionDetailPayload = {
  id: "session-audience",
  harness: Harness.ClaudeCode,
  startTime: AT,
  endTime: AT,
  durationMins: 0,
  totalTokens: 0,
  tokensIn: 0,
  tokensOut: 0,
  turnCount: 1,
  toolCallCount: 0,
  project: "village",
  model: "anthropic/claude-fable-5",
  turns: [{ index: 0, role: "user", content: "why is ingest dropping commits?", timestamp: AT, depth: 0 }],
};

/** Mounts the page. While `server.down`, the transcript's own read fails. */
async function mount(c: TranscriptAudienceCase, viewer: typeof OWNER | null = OWNER) {
  const server = { down: false };
  const idOf = (name: string) => fx.collectives.find((g) => g.name === name)!.id;
  let { accepted, waiting } = c;
  const share = (name: string, status: VillageShareStatus) => ({
    transcript_id: fx.transcriptId,
    group_id: idOf(name),
    group_name: name,
    acceptance_mode: VillageCollectiveAcceptanceMode.Open,
    status,
    shared_at: AT,
  });
  const shares = () => [
    ...accepted.map((name) => share(name, VillageShareStatus.Approved)),
    ...waiting.map((name) => share(name, VillageShareStatus.Pending)),
  ];
  const served: MountedRouteTranscriptMetadata = {
    transcript: {
      id: fx.transcriptId,
      local_id: detail.id,
      visibility: c.visibility,
      title: "Fix flaky ingest test",
      description: null,
      project_name: "village",
    },
    owner: { id: OWNER.id, github_username: OWNER.github_username },
    enriched_shares: shares(),
    viewer_collectives: accepted.map((name) => ({ id: idOf(name), name })),
  };
  /** What the server answers after the owner takes the transcript out: a shared one that nobody
   *  holds any more is private. */
  const takeOut = (id: string) => {
    accepted = accepted.filter((name) => idOf(name) !== id);
    waiting = waiting.filter((name) => idOf(name) !== id);
    served.enriched_shares = shares();
    served.viewer_collectives = accepted.map((name) => ({ id: idOf(name), name }));
    if (shares().length === 0 && served.transcript.visibility === VillageTranscriptVisibility.Shared) {
      served.transcript.visibility = VillageTranscriptVisibility.Private;
    }
  };
  installRESTFixture(fx.transcriptId, served, detail, "transcript-audience", viewer ?? undefined, (url, init) => {
    const path = url.replace(/^.*\/api\/v1/, "");
    if (server.down && path === `/transcripts/${fx.transcriptId}`) {
      return json({ error: "read failed" }, 500);
    }
    const [, taken] = path.match(new RegExp(`^/transcripts/${fx.transcriptId}/share/(.+)$`)) ?? [];
    if (taken && init?.method === HttpMethod.Delete) {
      takeOut(taken);
      return json({ status: "unshared" });
    }
    const [, mine] = path.match(/^\/collectives\/(.+)\/my-shares$/) ?? [];
    if (mine) {
      return json(shares().filter((s) => s.group_id === mine).map((s) => ({ id: fx.transcriptId, status: s.status })));
    }
    if (path === "/collectives") {
      return json(fx.collectives.map((g) => ({
        ...g,
        acceptance_mode: VillageCollectiveAcceptanceMode.Open,
        data_access: VillageCollectiveDataAccess.MembersOnly,
        member_count: 3,
        role: c.left.includes(g.name) ? null : VillageCollectiveViewerRole.Member,
      })));
    }
    if (path === "/users/me/collectives/contributions") {
      return json({
        collectives: fx.collectives.map((g) => ({
          ...g,
          description: null,
          linked_github_org: null,
          approved_count: accepted.includes(g.name) ? 1 : 0,
          pending_count: waiting.includes(g.name) ? 1 : 0,
          rejected_attempt_count: 0,
          withdrawn_attempt_count: 0,
        })),
      });
    }
    return undefined;
  });
  const client = await renderProductionRoute(fx.transcriptId, "", { signedIn: viewer !== null });
  await waitFor(() => expect(document.querySelector(".txn-title")).not.toBeNull());
  if (viewer === OWNER) await waitFor(() => expect(audience()).not.toBeNull());
  return { client, server };
}

const notLoaded = () => within(audience()!).queryByRole("alert")?.textContent ?? null;

describe("who can read the transcript, to its owner", () => {
  it.each(fx.cases.map((c) => [c.name, c] as const))("%s", async (_name, c) => {
    await mount(c);
    if (c.expectState === null) {
      expect(notLoaded()).toBe(AudienceLabel.NotLoaded.wire);
      expect(audience()).toHaveTextContent(new RegExp(`^${AudienceLabel.NotLoaded.wire}$`));
      return;
    }
    expect(audienceWords()).toBe(c.expectState);
    expect(audienceTrigger()).toHaveAccessibleName(`who can read it: ${c.expectState}`);
    const menu = await openAudience();
    expect(rowsOf(menu)).toEqual(c.expectRows);
    expect(audience()).toHaveTextContent(c.expectSays!);
  });

  it.each(fx.cases.filter((c) => c.everyTab).map((c) => [c.visibility, c] as const))(
    "a %s transcript keeps its state on every tab",
    async (_visibility, c) => {
      await mount(c);
      const stays = (view: string) => expect(audienceWords(), `on ${view}`).toBe(c.expectState);
      const tabs = viewTabs().getAllByRole("tab");
      expect(tabs.length).toBeGreaterThan(1);
      for (const tab of tabs) {
        fireEvent.click(tab);
        stays(tab.textContent!);
      }
      // The other views are in the menu beside the tabs, and one gets a tab while it is open.
      for (const view of VIEWS_BEHIND_MORE) {
        await pickViewBehindMore(view);
        expect(viewTabs().getByRole("tab", { name: viewName(view) })).toHaveAttribute("aria-selected", "true");
        stays(view.wire);
      }
    },
  );

  it.each(fx.removals.map((r) => [r.name, r] as const))("follows a removal in manage access: %s", async (_name, r) => {
    await mount(caseNamed(r.from));
    fireEvent.click(within(await openAudience()).getByRole("menuitem", { name: ManageAccessLabel.Title.wire }));
    const dialog = await screen.findByRole("dialog", { name: ManageAccessLabel.Title.wire });
    for (const step of r.steps) {
      fireEvent.click(await within(dialog).findByRole("button", { name: `remove ${step.remove}` }));
      await waitFor(() => expect(within(dialog).queryByRole("button", { name: `remove ${step.remove}` })).toBeNull());
      await waitFor(() => expect(audienceWords()).toBe(step.expectState));
    }
    // The menu names what still holds it, and no longer what was taken out.
    fireEvent.keyDown(document.activeElement!, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog", { name: ManageAccessLabel.Title.wire })).toBeNull());
    expect(rowsOf(await openAudience())).toEqual([ManageAccessLabel.Title.wire]);
  });

  it("nobody else is shown a state", async () => {
    await mount(caseNamed("one-collective-goes-by-its-name"), READER);
    expect(await screen.findByRole("button", { name: TranscriptHeaderActionsLabel.More.wire })).toBeInTheDocument();
    expect(audience()).toBeNull();
  });

  it("a signed-out reader is shown no state", async () => {
    await mount(caseNamed("public-says-anyone"), null);
    expect(audience()).toBeNull();
  });

  it("says it could not be loaded when the answer cannot be read again, and retries", async () => {
    const c = caseNamed("private-says-only-you");
    const { client, server } = await mount(c);
    expect(audienceWords()).toBe(c.expectState);
    server.down = true;
    await act(async () => { await client.invalidateQueries(); });
    await waitFor(() => expect(notLoaded()).toBe(AudienceLabel.NotLoaded.wire));
    expect(audience()).not.toHaveTextContent(AudienceLabel.OnlyYou.wire);
    const retry = within(audience()!).getByRole("button", { name: RequestFailureLabel.Retry.wire });
    expect(retry).toHaveAccessibleDescription(AudienceLabel.NotLoaded.wire);
    server.down = false;
    fireEvent.click(retry);
    await waitFor(() => expect(audienceWords()).toBe(c.expectState));
  });

  it("opens and closes from the keyboard and gives the focus back", async () => {
    await mount(caseNamed("one-collective-goes-by-its-name"));
    const trigger = audienceTrigger();
    trigger.focus();
    fireEvent.keyDown(trigger, { key: "ArrowDown" });
    const menu = await within(audience()!).findByRole("menu");
    await waitFor(() => expect(within(menu).getAllByRole("menuitem")[0]).toHaveFocus());
    fireEvent.keyDown(document.activeElement!, { key: "Escape" });
    await waitFor(() => expect(trigger).toHaveAttribute("aria-expanded", "false"));
    expect(trigger).toHaveFocus();
  });

  it("gives the focus back after manage access closes", async () => {
    await mount(caseNamed("one-collective-goes-by-its-name"));
    const trigger = audienceTrigger();
    trigger.focus();
    fireEvent.click(within(await openAudience()).getByRole("menuitem", { name: ManageAccessLabel.Title.wire }));
    const dialog = await screen.findByRole("dialog", { name: ManageAccessLabel.Title.wire });
    await waitFor(() => expect(dialog.contains(document.activeElement)).toBe(true));
    fireEvent.keyDown(document.activeElement!, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog", { name: ManageAccessLabel.Title.wire })).toBeNull());
    await waitFor(() => expect(trigger).toHaveFocus());
  });

  // A slow browser draws a frame after the dialog is on the page and before its effects ran.
  it("gives the focus back when a frame comes before the dialog has settled", async () => {
    await mount(caseNamed("one-collective-goes-by-its-name"));
    const trigger = audienceTrigger();
    const row = within(await openAudience()).getByRole("menuitem", { name: ManageAccessLabel.Title.wire });
    const name = { name: ManageAccessLabel.Title.wire };
    const frames = holdFrames(() => screen.queryByRole("dialog", name) !== null);
    try {
      fireEvent.click(row);
      expect(trigger).toHaveFocus();
      frames.draw();
      frames.draw();
      await waitFor(() => expect(frames.drawnEarly()).toBe(true));
    } finally {
      frames.stop();
    }
    const dialog = await screen.findByRole("dialog", name);
    await waitFor(() => expect(dialog.contains(document.activeElement)).toBe(true));
    fireEvent.keyDown(document.activeElement!, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog", name)).toBeNull());
    await waitFor(() => expect(trigger).toHaveFocus());
  });
});

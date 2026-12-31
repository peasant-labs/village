import { fireEvent, screen, waitFor, within } from "@testing-library/react";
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
import { ConfirmContributeTestId } from "@/components/transcript/confirmContributeTestId";
import { confirmLabel, consentLabel } from "@/components/transcript/confirmContributeLabel";
import {
  ManageAccessLabel,
  TranscriptApprovalTestId,
} from "@/components/transcript/transcriptHeaderActionsNames";
import { AudienceLabel } from "@/components/transcript/audienceState";
import {
  installMountedRouteTeardown,
  installRESTFixture,
  renderProductionRoute,
  type MountedRouteTranscriptMetadata,
} from "@/test/mountedProductionRoute";
import { loadPrivateAudienceFixtures, type PrivateAudienceCase } from "@/test/privateAudienceFixtures";
import { audience, audienceTrigger, audienceWords, openAudience, rowsOf } from "@/test/transcriptAudienceMenu";

/**
 * The transcript page of a private transcript, to its author, mounted through
 * its real route with only REST faked: its header says nobody else can read it,
 * names the collectives that hold it, and asks before opening it to them again.
 */

const fx = loadPrivateAudienceFixtures();
const AUTHOR = { id: "author-1", github_username: "author", orgs: [] };
const SHARED_AT = "2026-08-22T00:00:00.000Z";
const idOf = (name: string) => fx.collectives.find((c) => c.name === name)!.id;

installMountedRouteTeardown();

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });

const detail: SessionDetailPayload = {
  id: "session-private",
  harness: Harness.ClaudeCode,
  startTime: SHARED_AT,
  endTime: SHARED_AT,
  durationMins: 0,
  totalTokens: 0,
  tokensIn: 0,
  tokensOut: 0,
  turnCount: 0,
  toolCallCount: 0,
  project: "village",
  model: "anthropic/claude-fable-5",
  turns: [],
};

const member = (id: string, username: string, display_name: string | null) => ({
  role: VillageCollectiveViewerRole.Member,
  joined_at: SHARED_AT,
  github_orgs: [],
  member: { kind: "profile", id, username, display_name, avatar_url: null },
});

type World = Pick<PrivateAudienceCase, "accepted" | "waiting" | "left" | "public" | "owned" | "answer" | "curated" | "contributors">;

/** Mounts the page and returns the requests that changed something, as
 *  `METHOD path body`. A share opens the transcript, as the server's does. */
async function mount(world: World): Promise<string[]> {
  const writes: string[] = [];
  let waiting = [...world.waiting];
  const share = (name: string, status: VillageShareStatus) => ({
    transcript_id: fx.transcriptId,
    group_id: idOf(name),
    group_name: name,
    acceptance_mode: VillageCollectiveAcceptanceMode.Open,
    status,
    shared_at: SHARED_AT,
  });
  const shares = () => [
    ...world.accepted.map((name) => share(name, VillageShareStatus.Approved)),
    ...waiting.map((name) => share(name, VillageShareStatus.Pending)),
  ];
  const served: MountedRouteTranscriptMetadata = {
    transcript: {
      id: fx.transcriptId,
      local_id: detail.id,
      visibility: VillageTranscriptVisibility.Private,
      title: "a private session",
      description: null,
      project_name: "village",
    },
    owner: { id: AUTHOR.id, github_username: AUTHOR.github_username },
    enriched_shares: shares(),
    viewer_collectives: world.accepted.map((name) => ({ id: idOf(name), name })),
  };

  installRESTFixture(fx.transcriptId, served, detail, "private-audience", AUTHOR, (url, init) => {
    const path = url.replace(/^.*\/api\/v1/, "");
    if (path.startsWith(`/transcripts/${fx.transcriptId}/share`)) {
      writes.push([init?.method, path, init?.body].filter(Boolean).join(" "));
      if (world.answer !== 200) return json({ error: "refused" }, world.answer);
      if (init?.body) served.transcript.visibility = VillageTranscriptVisibility.Shared;
      else waiting = waiting.filter((name) => !path.endsWith(idOf(name)));
      served.enriched_shares = shares();
      return json([]);
    }
    const policies = ({ name }: { name: string }) => ({
      acceptance_mode: world.curated?.includes(name) ? VillageCollectiveAcceptanceMode.Curated : VillageCollectiveAcceptanceMode.Open,
      data_access: world.public.includes(name) ? VillageCollectiveDataAccess.Public
        : world.contributors?.includes(name) ? VillageCollectiveDataAccess.Contributors : VillageCollectiveDataAccess.MembersOnly,
    });
    const listed = fx.collectives.find((c) => world.contributors?.includes(c.name) && path.startsWith(`/collectives/${c.id}?`));
    if (listed) {
      return json({ group: { ...listed, ...policies(listed), display_members: true }, your_role: VillageCollectiveViewerRole.Member, members: [member(AUTHOR.id, AUTHOR.github_username, null), member("maya-1", "maya", "Maya")] });
    }
    if (path === "/collectives") {
      return json(fx.collectives.map((c) => ({
        ...c,
        ...policies(c),
        member_count: world.contributors?.includes(c.name) ? 2 : 3,
        role: world.owned.includes(c.name) ? VillageCollectiveViewerRole.Owner
          : world.left.includes(c.name) ? null : VillageCollectiveViewerRole.Member,
      })));
    }
    // The author's counters leave a private transcript out.
    if (path === "/users/me/collectives/contributions") return json({ collectives: [] });
    if (path.endsWith("/my-shares")) return json([]);
    return undefined;
  });
  await renderProductionRoute(fx.transcriptId, "", { signedIn: true });
  return writes;
}

/** Presses `share again` in the state's menu once the author's collectives are read. */
async function chooseShareAgain(): Promise<void> {
  const row = () => within(audience()!).getByRole("menuitem", { name: AudienceLabel.ShareAgain.wire });
  await openAudience();
  await waitFor(() => expect(row()).not.toHaveAttribute("aria-disabled"));
  fireEvent.click(row());
}

describe("a private transcript, to its author", () => {
  it.each(fx.cases.map((c) => [c.name, c] as const))("%s", async (_name, c) => {
    const writes = await mount(c);
    await waitFor(() => expect(audienceWords()).toBe(c.expectState));
    const trigger = audienceTrigger();
    trigger.focus();
    const menu = await openAudience();
    expect(rowsOf(menu)).toEqual([
      ...c.expectClosedTo,
      ...(c.expectClosedTo.length > 0 ? [AudienceLabel.ShareAgain.wire] : []),
      ManageAccessLabel.Title.wire,
    ]);
    // The heading is a line of its own, never the end of the sentence before it.
    const heading = within(audience()!).queryByText(AudienceLabel.ClosedTo.wire);
    expect(heading !== null).toBe(c.expectClosedTo.length > 0);
    if (c.expectClosedTo.length === 0) return;
    expect(screen.queryByTestId(TranscriptApprovalTestId.Bar.wire)).toBeNull();
    await chooseShareAgain();
    if (c.expectTarget === null) {
      // The author belongs to none of them, so they choose where to share it.
      expect(await screen.findByRole("dialog", { name: ManageAccessLabel.Title.wire })).toBeInTheDocument();
      return;
    }

    const readers = await screen.findByTestId(ConfirmContributeTestId.Readers.wire);
    const confirm = readers.closest<HTMLElement>('[role="dialog"]')!;
    expect(confirm).toHaveAccessibleName(`publish 1 transcript to ${c.expectTarget}?`);
    // The names arrive after the question does.
    await waitFor(() => expect(readers.textContent).toBe(c.expectReaders));
    expect(within(confirm).queryByTestId(ConfirmContributeTestId.Reopened.wire)?.textContent ?? null).toBe(c.expectReopened);
    expect(writes, "nothing is sent before consent").toEqual([]);

    // The question starts unticked, which it settles when it takes the focus. A tick before that is undone.
    await waitFor(() => expect(confirm).toContainElement(document.activeElement as HTMLElement));
    const consent = within(confirm).getByRole("checkbox", { name: consentLabel(1) });
    fireEvent.click(consent);
    expect(consent).toBeChecked();
    fireEvent.click(within(confirm).getByRole("button", { name: confirmLabel(1) }));
    await waitFor(() => expect(writes).toEqual([
      `POST /transcripts/${fx.transcriptId}/share ${JSON.stringify({ group_ids: [idOf(c.expectTarget!)] })}`,
    ]));
    await waitFor(() => expect(screen.queryByTestId(ConfirmContributeTestId.Readers.wire)).toBeNull());
    if (c.answer !== 200) {
      expect(await screen.findByText(AudienceLabel.NotShared.wire)).toBeInTheDocument();
      expect(audienceWords()).toBe(c.expectState);
      await waitFor(() => expect(trigger).toHaveFocus());
      return;
    }
    await waitFor(() => expect(audienceWords()).not.toContain(AudienceLabel.OnlyYou.wire));
    // The state changed its words, not its place: whoever pressed it is still on it.
    await waitFor(() => expect(trigger).toHaveFocus());
    // Shared again, an owner of a collective it waits in may decide it.
    const decides = c.owned.some((name) => c.waiting.includes(name));
    expect(screen.queryAllByTestId(TranscriptApprovalTestId.Bar.wire)).toHaveLength(decides ? 1 : 0);
  });

  it(fx.withdrawal.name, async () => {
    const { collective } = fx.withdrawal;
    const writes = await mount({ accepted: [], waiting: [collective], left: [collective], public: [], owned: [], answer: 200 });
    await waitFor(() => expect(audience()).not.toBeNull());
    await chooseShareAgain();
    const held = await screen.findByRole("list", { name: ManageAccessLabel.HeldList.wire });
    fireEvent.click(within(held).getByRole("button", { name: `remove ${collective}` }));
    await waitFor(() => expect(writes).toEqual([`DELETE /transcripts/${fx.transcriptId}/share/${idOf(collective)}`]));
    await waitFor(() => expect(screen.queryByRole("list", { name: ManageAccessLabel.HeldList.wire })).toBeNull());
  });
});

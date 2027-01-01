import { readFileSync } from "node:fs";
import { VillageCollectiveViewerRole, type VillageContributedCollectivesResponse } from "@peasant-labs/schema";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, renderHook, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { parse } from "yaml";
import { HttpMethod } from "../scripts/visual/httpMethod.mjs";
import LeaveCollectiveDialog from "@/components/group/LeaveCollectiveDialog";
import { assertExactKeys, assertNamesMatch } from "@/test/fixtureAssertions";
import { loadCollectiveSettingsFixtures } from "@/test/collectiveSettingsFixtures";
import { testdataPath } from "@/test/testdataPath";
import { removeMemberLabel } from "@/lib/peopleActionLabel";
import { LeaveLabel } from "@/lib/leavingCopy";
import { loadHiddenLeft } from "@/lib/transcriptsLeft";
import { useMyCollectiveContributions } from "@/lib/queries/collectives";
import { useRemoveGroupMember } from "@/lib/queries/groups";
import { CollectiveHeadLabel } from "@/components/collective/page/collectiveHeadLabel";
import { loadCollectivePageFixtures } from "@/test/collectivePageFixtures";
import {
  installCollectivePagesTeardown,
  installCollectiveREST,
  renderCollectivePage,
  renderCollectiveSettings,
} from "@/test/mountedCollectivePages";

/**
 * What leaving a collective, and removing a member, say about the member's
 * transcripts, driven by `src/testdata/leaving-collective.yaml`.
 */

installCollectivePagesTeardown();

type Policy = "user_choice" | "mandatory";

interface LeaveCase {
  name: string;
  mode: string;
  org: string | null;
  policy: Policy;
  count: number | null;
  body: string;
  offers_choice: boolean;
  ask: boolean;
  button: string;
  retract: boolean;
}

interface RemoveCase {
  name: string;
  policy: Policy;
  body: string;
}

interface RememberCase {
  name: string;
  policy: Policy;
  published: number | null;
  ask: boolean;
  hidden: number | null;
}

const REQUIRED_LEAVE = [
  "an-open-collective-with-nothing-of-theirs",
  "an-open-collective-that-keeps-their-transcripts",
  "a-person-who-takes-their-transcripts-out",
  "a-collective-that-takes-them-out",
  "a-count-that-can-not-be-read-still-offers-the-choice",
  "a-count-that-can-not-be-read-still-says-whose-come-out",
];
const REQUIRED_REMOVE = ["the-transcripts-stay", "the-transcripts-come-out"];
const REQUIRED_REMEMBER = [
  "leaving-them-there-counts-as-hidden",
  "taking-them-out-hides-nothing",
  "a-collective-that-takes-them-out-hides-nothing",
  "nothing-published-hides-nothing",
  "an-unread-number-hides-nothing",
];

const corpus = parse(readFileSync(testdataPath("leaving-collective.yaml"), "utf8")) as {
  collective: string;
  consent: string;
  member: string;
  setting: { label: string; help: string; choices: string[] };
  menu: string;
  leave: LeaveCase[];
  remove: RemoveCase[];
  remember: RememberCase[];
};
assertExactKeys(corpus, ["collective", "consent", "member", "setting", "menu", "leave", "remove", "remember"], "leaving-collective.yaml");
assertNamesMatch(corpus.leave.map((c) => c.name), REQUIRED_LEAVE, "leaving-collective.yaml leave");
assertNamesMatch(corpus.remove.map((c) => c.name), REQUIRED_REMOVE, "leaving-collective.yaml remove");
assertNamesMatch(corpus.remember.map((c) => c.name), REQUIRED_REMEMBER, "leaving-collective.yaml remember");

/** The dialog's body as a person reads it: one space between its blocks. */
function bodyOf(dialog: HTMLElement): string {
  const blocks = [...dialog.querySelectorAll<HTMLElement>(".cns-body p, .cns-body .cns-consent-label")];
  return blocks.map((el) => (el.textContent ?? "").replace(/\s+/g, " ").trim()).join(" ");
}

describe("leaving a collective", () => {
  it.each(corpus.leave.map((c) => [c.name, c] as const))("%s", (_name, c) => {
    const onConfirm = vi.fn();
    render(
      <LeaveCollectiveDialog
        open
        onClose={vi.fn()}
        onConfirm={onConfirm}
        collectiveName={corpus.collective}
        policy={c.policy}
        acceptanceMode={c.mode}
        linkedOrg={c.org}
        shareCount={c.count}
      />,
    );
    const dialog = screen.getByRole("dialog", { name: `leave ${corpus.collective}?` });
    expect(bodyOf(dialog)).toBe(c.body);

    const consent = within(dialog).getByRole("checkbox", { name: corpus.consent });
    const choice = within(dialog).getAllByRole("checkbox").filter((box) => box !== consent);
    expect(choice).toHaveLength(c.offers_choice ? 1 : 0);
    if (c.ask) fireEvent.click(choice[0]);

    const confirm = within(dialog).getByRole("button", { name: c.button });
    expect(confirm, "leaving waits for consent").toBeDisabled();
    fireEvent.click(consent);
    fireEvent.click(confirm);
    expect(onConfirm.mock.calls).toEqual([[c.retract]]);
  });
});

describe("removing a member", () => {
  const settings = loadCollectiveSettingsFixtures();

  it("the setting names both cases and offers both choices", async () => {
    const world = settings.worldFor(settings.cases[0]);
    window.history.replaceState(null, "", `/collectives/${world.group.id}/settings?section=members`);
    installCollectiveREST(world);
    await renderCollectiveSettings(world);
    const choice = screen.getByRole("combobox", { name: corpus.setting.label });
    expect(within(choice).getAllByRole("option").map((option) => option.textContent)).toEqual(corpus.setting.choices);
    expect(screen.getByText(corpus.setting.help)).toBeInTheDocument();
  });

  it.each(corpus.remove.map((c) => [c.name, c] as const))("%s", async (_name, c) => {
    const world = settings.worldFor(settings.cases[0]);
    world.group = { ...world.group, transcript_deletion_policy: c.policy };
    window.history.replaceState(null, "", `/collectives/${world.group.id}/settings?section=members`);
    installCollectiveREST(world);
    await renderCollectiveSettings(world);

    const remove = removeMemberLabel(corpus.member);
    fireEvent.click(screen.getByRole("button", { name: remove }));
    const dialog = await screen.findByRole("dialog", { name: `${remove}?` });
    expect(bodyOf(dialog)).toBe(c.body);
  });
});

describe("what this device keeps for home after leaving", () => {
  const pages = loadCollectivePageFixtures();
  const aMember = pages.cases.find((c) => c.role === VillageCollectiveViewerRole.Member)!;

  it.each(corpus.remember.map((c) => [c.name, c] as const))("%s", async (_name, c) => {
    const world = pages.worldFor(aMember);
    const { id } = world.group;
    world.group = { ...world.group, transcript_deletion_policy: c.policy };
    world.myShares = Array.from({ length: c.published ?? 0 }, (_, i) => ({ id: `own-${i}`, title: `session ${i}`, status: "approved" }));
    if (c.published === null) world.failures = [{ method: "GET", path: `/collectives/${id}/my-shares`, status: 503, error: "unavailable" }];
    const requests = installCollectiveREST(world);
    await renderCollectivePage(world);

    fireEvent.click(screen.getByRole("button", { name: CollectiveHeadLabel.More.wire }));
    fireEvent.click(await screen.findByRole("menuitem", { name: corpus.menu }));
    const dialog = await screen.findByRole("dialog");
    const consent = within(dialog).getByRole("checkbox", { name: LeaveLabel.consent });
    if (c.ask) fireEvent.click(within(dialog).getAllByRole("checkbox").find((box) => box !== consent)!);
    fireEvent.click(consent);
    const viewer = world.viewer!.id;
    expect(loadHiddenLeft(viewer), "nothing is kept before the person has left").toEqual({});
    fireEvent.click(within(dialog).getByRole("button", { name: new RegExp(`^${LeaveLabel.leave}$|^${LeaveLabel.leaveAndTakeOut}$`) }));

    await waitFor(() => expect(requests.some((r) => r.method === HttpMethod.Delete)).toBe(true));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(loadHiddenLeft(viewer)).toEqual(c.hidden === null ? {} : { [id]: c.hidden });
  });

  it("reads again what each collective holds, before home opens", async () => {
    const world = pages.worldFor(aMember);
    const reads: string[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      reads.push(String(input));
      return new Response(JSON.stringify({ collectives: [] } satisfies VillageContributedCollectivesResponse), { headers: { "content-type": "application/json" } });
    }));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const wrapper = ({ children }: { children: React.ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
    const contributionReads = () => reads.filter((url) => url.endsWith("/users/me/collectives/contributions")).length;

    const home = renderHook(() => useMyCollectiveContributions(true), { wrapper });
    await waitFor(() => expect(home.result.current.isSuccess).toBe(true));
    home.unmount();
    expect(contributionReads()).toBe(1);

    const leave = renderHook(() => useRemoveGroupMember(), { wrapper });
    await act(async () => {
      await leave.result.current.mutateAsync({ groupId: world.group.id, userId: world.viewer!.id, retract: true });
    });
    await waitFor(() => expect(contributionReads()).toBe(2));
  });
});

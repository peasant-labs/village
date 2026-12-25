import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { VillageCollectiveAcceptanceMode, VillageCollectiveDataAccess, type SessionDetailPayload } from "@peasant-labs/schema";
import { PublicReadNotice } from "@/components/collective/publicReadNotice";
import ConfirmContributeDialog from "@/components/transcript/ConfirmContributeDialog";
import TranscriptEditDialog from "@/components/transcript/TranscriptEditDialog";
import { clearAuthTokenCookie, setAuthTokenCookie } from "@/lib/api";
import { DisclosureCheck, DisclosureSurface, loadDisclosureFixtures, type DisclosureCase } from "@/test/integrityDisclosureFixtures";
import { installRESTFixture, renderProductionRoute } from "@/test/mountedProductionRoute";

// Every place a transcript becomes readable by anyone besides its owner carries
// the same disclosure line. Mounted surfaces only: the manage access dialog on
// the real transcript route, the contribute confirmation, and the edit dialog's
// public choice.

const fixtures = loadDisclosureFixtures();
const json = (body: unknown) => new Response(JSON.stringify(body), { headers: { "content-type": "application/json" } });
const detail: SessionDetailPayload = { id: "disclosure-session", harness: "claude-code", startTime: "2026-10-29T09:00:00Z", endTime: "2026-10-29T09:00:00Z", durationMins: 0, totalTokens: 0, tokensIn: 0, tokensOut: 0, turnCount: 0, toolCallCount: 0, project: "village", model: "anthropic/claude-fable-5", turns: [] };

afterEach(() => { cleanup(); vi.unstubAllGlobals(); clearAuthTokenCookie(); });

const flat = (el: Element) => (el.textContent ?? "").replace(/\s+/g, " ").trim();

async function mountSurface(c: DisclosureCase): Promise<HTMLElement> {
  if (c.surface === DisclosureSurface.ContributeConfirm || c.surface === DisclosureSurface.ContributeConfirmMany) {
    const transcripts = [{ id: "t1", title: "a session", privateNow: true }];
    if (c.surface === DisclosureSurface.ContributeConfirmMany) transcripts.push({ id: "t2", title: "another session", privateNow: false });
    render(
      <ConfirmContributeDialog
        open
        onClose={() => {}}
        onConfirm={() => {}}
        transcripts={transcripts}
        collective={{ name: "lab", dataAccess: VillageCollectiveDataAccess.MembersOnly, acceptanceMode: VillageCollectiveAcceptanceMode.Open }}
      />,
    );
    return screen.findByRole("dialog");
  }
  if (c.surface === DisclosureSurface.ShareChoice || c.surface === DisclosureSurface.AlreadyPublic) {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <TranscriptEditDialog open onClose={() => {}} transcriptId="t1" initialTitle="a session" initialVisibility={c.surface === DisclosureSurface.ShareChoice ? "shared" : "public"} />
      </QueryClientProvider>,
    );
    return screen.findByRole("dialog");
  }
  if (c.surface === DisclosureSurface.MakePublic) {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <TranscriptEditDialog open onClose={() => {}} transcriptId="t1" initialTitle="a session" initialVisibility="private" />
      </QueryClientProvider>,
    );
    const dialog = await screen.findByRole("dialog");
    expect(dialog.textContent).not.toContain(fixtures.linkLabel);
    fireEvent.click(within(dialog).getByRole("button", { name: /public/ }));
    return dialog;
  }
  return openManageAccess(c.visibility, []);
}

/** Opens the manage access dialog on the real transcript route, with the
 *  viewer's collectives as `/collectives` answers them. */
async function openManageAccess(visibility: string, collectives: unknown[]): Promise<HTMLElement> {
  const viewer = { id: "owner", github_username: "Owner", orgs: [] };
  const metadata = { transcript: { id: "disclosed", local_id: detail.id, visibility, title: "disclosed session", description: null, project_name: "village" }, owner: viewer, enriched_shares: [], viewer_collectives: [] };
  installRESTFixture(metadata.transcript.id, metadata, detail, "manage access disclosure", viewer, (url) => {
    const path = new URL(url).pathname.replace(/^\/api\/v1/, "");
    if (path === "/collectives") return json(collectives);
    if (path === "/users/me/collectives/contributions") return json({ collectives: [] });
  });
  setAuthTokenCookie("disclosure-credential");
  await renderProductionRoute(metadata.transcript.id, "", { signedIn: true });
  fireEvent.click(await screen.findByRole("button", { name: "more" }));
  fireEvent.click(await screen.findByRole("menuitem", { name: "manage access" }));
  return screen.findByRole("dialog", { name: "manage access" });
}

// Before an owner adds a transcript to a public collective, the picker says
// that anyone can read what they share there: the server opens a submission to
// every reader only when it was made while the collective was public, so the
// `add` is the consent. A members-only collective says nothing of the kind.
it("the-picker-says-anyone-can-read-a-public-collective-before-add", async () => {
  const collective = (id: string, name: string, dataAccess: VillageCollectiveDataAccess) =>
    ({ id, name, role: "member", acceptance_mode: VillageCollectiveAcceptanceMode.Open, data_access: dataAccess, member_count: 3 });
  const open = collective("g-public", "open lab", VillageCollectiveDataAccess.Public);
  const closed = collective("g-members", "closed lab", VillageCollectiveDataAccess.MembersOnly);
  const dialog = await openManageAccess("shared", [open, closed]);
  await screen.findByText(open.name);
  expect(flat(dialog).split(PublicReadNotice.Note.wire)).toHaveLength(2);
  const closedName = screen.getByText(closed.name);
  expect(flat(closedName.closest("li") ?? closedName.parentElement!)).not.toContain(PublicReadNotice.Note.wire);
});

for (const c of fixtures.cases) {
  it(c.name, async () => {
    const dialog = await mountSurface(c);
    const text = flat(dialog);
    switch (c.check) {
      case DisclosureCheck.Shown:
        expect(text).toContain(`${fixtures.line} ${fixtures.linkLabel}`);
        break;
      case DisclosureCheck.ShownMany:
        expect(text).toContain(`${fixtures.lineMany} ${fixtures.linkLabel}`);
        expect(text).not.toContain(fixtures.line);
        break;
      case DisclosureCheck.Link: {
        const link = within(dialog).getByRole("link", { name: fixtures.linkLabel });
        expect(link).toHaveAttribute("href", fixtures.href);
        break;
      }
      case DisclosureCheck.NoMiddleDot:
        expect(fixtures.line).not.toContain("\u00b7");
        expect(text).not.toContain("\u00b7");
        break;
      case DisclosureCheck.NoAccessClaim:
        for (const phrase of fixtures.forbidden) expect(text).not.toContain(phrase);
        break;
      case DisclosureCheck.SaysPublic:
        expect(text).toContain(fixtures.publicLine);
        break;
    }
  });
}

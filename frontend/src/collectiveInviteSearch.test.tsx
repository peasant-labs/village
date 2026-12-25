import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { PeopleActionLabel } from "@/lib/peopleActionLabel";
import { InviteSearchAnswer, loadCollectiveInviteSearchFixtures } from "@/test/collectiveInviteSearchFixtures";
import { loadCollectiveSettingsFixtures } from "@/test/collectiveSettingsFixtures";
import { installCollectivePagesTeardown, installCollectiveREST, renderCollectiveSettings } from "@/test/mountedCollectivePages";
installCollectivePagesTeardown();
const settings = loadCollectiveSettingsFixtures();
for (const testCase of loadCollectiveInviteSearchFixtures()) {
  it(testCase.name, async () => {
    const world = settings.worldFor(settings.cases[0]);
    const requests = installCollectiveREST(world);
    const delegate = globalThis.fetch;
    const searches: string[] = [];
    let attempts = 0;
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input));
      if (url.origin === "https://api.github.com") {
        searches.push(url.searchParams.get("q") ?? "");
        if (testCase.search === InviteSearchAnswer.Refused) return new Response(null, { status: 403 });
        const items = testCase.search === InviteSearchAnswer.Nobody ? [] : [{ login: testCase.handle, avatar_url: "" }];
        return new Response(JSON.stringify({ items }), { headers: { "content-type": "application/json" } });
      }
      if (init?.method === "POST" && url.pathname.endsWith("/invitations")) {
        attempts += 1;
        if (testCase.fail && attempts === 1) return new Response(JSON.stringify({ error: "invitation unavailable" }), { status: 500, headers: { "content-type": "application/json" } });
      }
      return delegate(input, init);
    }));
    // The search lives in the members section, beside the invite field.
    window.history.replaceState(null, "", `/collectives/${world.group.id}/settings?section=members`);
    await renderCollectiveSettings(world);
    fireEvent.click(screen.getByRole("button", { name: PeopleActionLabel.FindUser.wire }));
    const dialog = await screen.findByRole("dialog", { name: PeopleActionLabel.InviteDialog.wire });
    fireEvent.change(within(dialog).getByRole("combobox"), { target: { value: testCase.query } });
    const invite = within(dialog).getByRole("button", { name: PeopleActionLabel.Invite.wire });
    expect(invite).toBeDisabled();
    if (testCase.says) {
      await waitFor(() => expect(within(dialog).getByRole("status")).toHaveTextContent(testCase.says!));
      expect(within(dialog).queryByRole("menuitem")).toBeNull();
      expect(invite).toBeDisabled();
      expect(attempts).toBe(0);
      return;
    }
    const result = await within(dialog).findByRole("menuitem", { name: testCase.handle });
    expect(searches).toEqual([testCase.query]);
    expect(attempts).toBe(0);
    // The typed text alone invites nobody, even with the person on screen.
    expect(invite).toBeDisabled();
    fireEvent.click(result);
    expect(invite).toBeEnabled();
    expect(within(dialog).getByRole("combobox")).toHaveValue(testCase.handle);
    fireEvent.click(within(dialog).getByRole("button", { name: PeopleActionLabel.Invite.wire }));
    if (testCase.fail) {
      await waitFor(() => expect(within(dialog).getByRole("alert")).toHaveTextContent(`@${testCase.handle} was not invited. try again.`));
      fireEvent.click(within(dialog).getByRole("button", { name: PeopleActionLabel.Invite.wire }));
    }
    await waitFor(() => expect(requests.filter((request) => request.method === "POST")).toEqual([{ method: "POST", path: `/collectives/${world.group.id}/invitations`, body: { username: testCase.handle } }]));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: PeopleActionLabel.InviteDialog.wire })).toBeNull());
    expect(screen.getByTestId("collective-notice")).toHaveTextContent(`if @${testCase.handle} has a peasant online account they'll see it. we don't say whether they do.`);
  });
}

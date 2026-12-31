import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { VillageCollectiveDataAccess, VillageCollectiveViewerRole } from "@peasant-labs/schema";
import ConfirmContributeDialog from "@/components/transcript/ConfirmContributeDialog";
import { ConfirmContributeLabel, confirmLabel, consentLabel } from "@/components/transcript/confirmContributeLabel";
import { ConfirmContributeTestId } from "@/components/transcript/confirmContributeTestId";
import { AuthProvider } from "@/providers/AuthProvider";
import { profileOwner } from "@/test/publicOwnerFixture";
import { loadPublishReadersPeople, PeopleReads, type ReadersPeopleCase } from "@/test/publishReadersPeopleFixtures";

const COLLECTIVE = "lab-1";
const VIEWER = { id: "viewer", github_username: "me", orgs: [] };

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });

/** Answers the two collective reads as the server would for the case, and
 *  returns the collective reads that were made. */
function serve(c: ReadersPeopleCase): string[] {
  const reads: string[] = [];
  const person = (id: string, username: string, name: string | null, role: string) => ({
    role,
    joined_at: "2026-01-01T00:00:00Z",
    member: profileOwner({ id, github_username: username, display_name: name }),
    github_orgs: [],
  });
  const listed = c.others.filter((other) => !other.hidden || c.you === VillageCollectiveViewerRole.Owner);
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
    const path = new URL(String(input), "http://village.test").pathname.replace(/^\/api\/v1/, "");
    if (path === "/auth/me") return json(VIEWER);
    reads.push(path);
    if (c.reads === PeopleReads.Waiting) return new Promise<Response>(() => {});
    if (path === `/collectives/${COLLECTIVE}`) {
      if (c.reads === PeopleReads.Failed) return json({ error: "unavailable" }, 500);
      return json({
        group: {
          id: COLLECTIVE,
          name: "lab",
          data_access: c.reads === PeopleReads.PolicyChanged ? VillageCollectiveDataAccess.Contributors : c.data_access,
          display_members: !c.private_list,
        },
        members: [
          ...listed.map((other, i) => person(`other-${i}`, other.username ?? `user-${i}`, other.name, other.role)),
          ...(c.reads === PeopleReads.YouMissing ? [] : [person(VIEWER.id, VIEWER.github_username, "My Own Name", c.you)]),
        ],
        your_role: c.you,
      });
    }
    if (path === "/collectives") {
      if (c.reads === PeopleReads.CountFailed) return json({ error: "unavailable" }, 500);
      const everyone = 1 + c.others.length;
      const oneFewer = c.reads === PeopleReads.CountBehind || c.reads === PeopleReads.YouMissing;
      return json([
        { id: "another", name: "another", member_count: 40, role: "member" },
        { id: COLLECTIVE, name: "lab", member_count: oneFewer ? everyone - 1 : everyone, role: c.you },
      ]);
    }
    throw new Error(`unexpected request to ${path}`);
  }));
  return reads;
}

async function mount(c: ReadersPeopleCase, onConfirm = vi.fn()) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <AuthProvider>
        <ConfirmContributeDialog
          open
          onClose={() => {}}
          onConfirm={onConfirm}
          transcripts={Array.from({ length: c.transcripts }, (_, i) => ({ id: `t${i}`, title: `session ${i}`, privateNow: true }))}
          collective={{ id: COLLECTIVE, name: "lab", dataAccess: c.data_access, acceptanceMode: c.acceptance_mode }}
        />
      </AuthProvider>
    </QueryClientProvider>,
  );
  await waitFor(() => expect(client.getQueryData(["me"])).toBeTruthy());
  if (c.reads !== PeopleReads.Waiting) await waitFor(() => expect(client.isFetching()).toBe(0));
  await act(async () => {});
  return onConfirm;
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("who the publish confirm names", () => {
  for (const c of loadPublishReadersPeople()) {
    it(c.name, async () => {
      const reads = serve(c);
      const onConfirm = await mount(c);
      const line = screen.getByTestId(ConfirmContributeTestId.Readers.wire);
      await waitFor(() => expect((line.textContent ?? "").replace(/\s+/g, " ").trim()).toBe(c.says));

      const link = within(line).queryByRole("link", { name: ConfirmContributeLabel.SeeMembers.wire });
      if (c.see_members) {
        expect(link).toHaveAttribute("href", `/collectives/${COLLECTIVE}?tab=members`);
        // In its own tab: following it must not lose what was chosen.
        expect(link).toHaveAttribute("target", "_blank");
      } else {
        expect(link).toBeNull();
      }
      if (c.data_access === VillageCollectiveDataAccess.Public) expect(reads).toEqual([]);

      // Whatever the reads did, publishing only waits for the person.
      fireEvent.click(screen.getByRole("checkbox", { name: consentLabel(c.transcripts) }));
      fireEvent.click(screen.getByRole("button", { name: confirmLabel(c.transcripts) }));
      expect(onConfirm).toHaveBeenCalledTimes(1);
    });
  }
});

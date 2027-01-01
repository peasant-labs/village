import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { SessionDetailPayload } from "@peasant-labs/schema";
import { describe, expect, it } from "vitest";
import { RequestFailureLabel } from "@/components/requestFailureLabel";
import {
  installMountedRouteTeardown,
  installRESTFixture,
  renderProductionRoute,
  type MountedRouteTranscriptMetadata,
} from "@/test/mountedProductionRoute";
import { pushedRoutes } from "@/test/nextNavigationMock";
import { rowsOf } from "@/test/transcriptAudienceMenu";
import { loadTranscriptPullRequestsFixtures } from "@/test/transcriptPullRequestsFixtures";

// The pull requests a transcript is bound to, mounted through the real route
// with `GET /transcripts/{id}/pulls` faked: none, one, several, and a failed read.
const fx = loadTranscriptPullRequestsFixtures();

const detail: SessionDetailPayload = {
  id: "session-pull-requests",
  harness: "claude-code",
  startTime: "2026-08-21T09:00:00.000Z",
  endTime: "2026-08-21T09:02:00.000Z",
  durationMins: 2,
  totalTokens: 200,
  tokensIn: 120,
  tokensOut: 80,
  turnCount: 1,
  toolCallCount: 0,
  project: "village",
  model: "anthropic/claude-fable-5",
  turns: [{ index: 0, role: "user", content: "fix the flaky ingest test", timestamp: "2026-08-21T09:00:00.000Z", depth: 0 }],
};

installMountedRouteTeardown();

describe("mounted transcript route: pull request list", () => {
  for (const c of fx.cases) {
    it(c.name, async () => {
      const transcriptID = `pulls-${c.name}`;
      const metadata: MountedRouteTranscriptMetadata = {
        transcript: {
          id: transcriptID,
          local_id: "session-pull-requests",
          visibility: "shared",
          title: "Fix flaky ingest test",
          description: null,
          project_name: "village",
        },
        owner: { id: "fixture-owner" },
        enriched_shares: [],
        pull_requests: c.pullRequests,
      };
      // A signed-in reader, whose rows open the pull request's page (signed
      // out they are plain text: `signed-out-transcript.yaml`).
      const reader = { id: "fixture-reader", github_username: "fixture-reader", orgs: [] };
      // While set, a read of the list waits for it: a retry still on its way.
      let held: Promise<void> | null = null;
      const fetchMock = installRESTFixture(transcriptID, metadata, detail, "transcript-pull-requests", reader, async (url) => {
        if (c.status === 200 || !url.endsWith(`/transcripts/${transcriptID}/pulls`)) return undefined;
        await held;
        return new Response(JSON.stringify({ error: "read failed" }), { status: c.status });
      });
      await renderProductionRoute(transcriptID, "", { signedIn: true });
      await waitFor(() => expect(document.querySelector(".txn-title")).not.toBeNull());
      await waitFor(() =>
        expect(fetchMock.mock.calls.some((call) => String(call[0]).endsWith(`/transcripts/${transcriptID}/pulls`))).toBe(true),
      );

      if (c.status !== 200) {
        const section = await screen.findByTestId("transcript-pull-requests");
        const alert = within(section).getByRole("alert");
        expect(alert).toHaveTextContent("pull requests not loaded");
        // A few words on the line, not the notice a page shows for its own content.
        expect(section).not.toHaveClass("on-notice");
        const reads = () => fetchMock.mock.calls.filter((call) => String(call[0]).endsWith("/pulls")).length;
        const before = reads();
        const retry = within(section).getByRole("button", { name: RequestFailureLabel.Retry.wire });
        expect(retry).toHaveAccessibleDescription("pull requests not loaded");
        let answer = () => {};
        held = new Promise((resolve) => { answer = resolve; });
        retry.focus();
        fireEvent.click(retry);
        await waitFor(() => expect(reads()).toBeGreaterThan(before));
        // The line, its words and the focus stay while the answer is on its way,
        // and after it fails again.
        await waitFor(() => expect(retry).toHaveTextContent(RequestFailureLabel.Retrying.wire));
        expect(alert).toBeInTheDocument();
        expect(retry).toHaveFocus();
        answer();
        await waitFor(() => expect(retry).toHaveTextContent(new RegExp(`^${RequestFailureLabel.Retry.wire}$`)));
        expect(alert).toBeInTheDocument();
        expect(retry).toHaveFocus();
        return;
      }

      if (c.pullRequests.length === 0) {
        // Nothing bound: nothing on the line of facts.
        await waitFor(() => expect(document.querySelector(".txn-prs")).toBeNull());
        expect(screen.queryByTestId("transcript-pull-requests")).toBeNull();
        return;
      }

      const section = await screen.findByTestId("transcript-pull-requests");
      expect(section.closest(".txn-facts"), "it stands on the line of facts").not.toBeNull();
      const [first] = c.pullRequests;
      if (c.pullRequests.length === 1) {
        expect(section).toHaveTextContent(new RegExp(`^${c.expectShown!.replace(/ /, "\\s*")}$`));
        const link = within(section).getByRole("link", { name: `pull request ${first.owner}/${first.name}#${first.number}` });
        expect(link).toHaveAttribute("href", `/pulls/${first.owner}/${first.name}/${first.number}`);
        expect(link).toHaveAttribute("title", first.title ?? `${first.owner}/${first.name}#${first.number}`);
        return;
      }
      const trigger = within(section).getByRole("button", { name: c.expectShown! });
      fireEvent.click(trigger);
      const menu = await within(section).findByRole("menu");
      expect(rowsOf(menu)).toEqual(c.expectRows);
      fireEvent.click(within(menu).getAllByRole("menuitem")[1]);
      const [, second] = c.pullRequests;
      expect(pushedRoutes.at(-1)).toBe(`/pulls/${second.owner}/${second.name}/${second.number}`);
    });
  }
});

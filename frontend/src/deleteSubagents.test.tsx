import { readFileSync } from "node:fs";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { VillageContributableView } from "@peasant-labs/schema";
import { parse } from "yaml";
import { RequestFailureLabel } from "@/components/requestFailureLabel";
import { COUNTING_SUBAGENTS, deleteQuestionLabel, openTranscriptLabel, SUBAGENTS_NOT_COUNTED, TranscriptRowLabel } from "@/components/transcript/transcriptRowLabel";
import { AGENT_ORIGIN } from "@/lib/sessionOrigin";
import { assertNamesMatch } from "@/test/fixtureAssertions";
import { installMountedProfileTeardown, installProfileRESTFixture, renderProfileRoute } from "@/test/mountedProfileRoute";
import { profileOwner } from "@/test/publicOwnerFixture";
import { testdataPath } from "@/test/testdataPath";
import { asTranscriptListRow, makeTranscriptFixture } from "@/test/transcriptRowFixture";

/**
 * Deleting a transcript from the real profile route, driven by
 * `src/testdata/delete-subagents.yaml`. Only HTTP is stubbed: the list answers
 * from what is published, and the DELETE takes the subagents as the server does.
 */

interface Published { id: string; parent?: string; agent?: boolean }
interface CountCase { name: string; published: Published[]; filler?: number; last?: Published[]; says: string | null }
interface ChangeCase { name: string; after?: Published[]; fails?: boolean; deletes: boolean; says: string | null }
interface FailureCase { name: string; status: number; gone: boolean; says: string | null }

const { counts, changes, failures } = parse(readFileSync(testdataPath("delete-subagents.yaml"), "utf8")) as { counts: CountCase[]; changes: ChangeCase[]; failures: FailureCase[] };
assertNamesMatch(counts.map((c) => c.name), [
  "none-says-nothing",
  "one-is-singular",
  "every-depth-is-counted",
  "sessions-the-list-leaves-out-are-counted",
  "sessions-that-name-each-other-are-not-subagents",
  "a-list-of-several-requests-is-read-to-its-end",
], "subagent counts");
assertNamesMatch(changes.map((c) => c.name), [
  "the-same-ones-are-deleted",
  "another-one-in-its-place-is-asked-about-again",
  "one-more-is-asked-about-again",
  "none-left-is-asked-about-again",
  "a-count-that-fails-deletes-nothing",
  "a-transcript-that-is-gone-leaves-the-list",
], "changed subagents");
assertNamesMatch(failures.map((c) => c.name), [
  "nothing-was-deleted",
  "they-are-gone-but-their-content-could-not-be-removed",
  "somebody-deleted-them-first",
], "failed deletions");

const PERSON = "alice-dev";
/** The one transcript of `FAMILY` a deletion of the first one leaves. */
const UNRELATED: Published = { id: "unrelated" };
const FAMILY: Published[] = [{ id: "root" }, { id: "child", parent: "root" }, UNRELATED];

installMountedProfileTeardown();

/** The published transcripts behind the list and the DELETE route. */
function install(published: Published[]) {
  installProfileRESTFixture({ profileUsername: PERSON, viewerUsername: PERSON, contributions: [] });
  const rest = globalThis.fetch;
  const server = { published, refuseCount: false, unlisted: 0, answer: { status: 200, gone: true }, deleted: [] as string[] };
  let listed = false;
  vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input), "http://app.test");
    const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });
    // The page's only request with a method of its own is the deletion.
    if (init?.method !== undefined) {
      expect(init.method).toBe("DELETE");
      server.deleted.push(url.pathname.split("/").at(-1)!);
      if (server.answer.gone) server.published = server.published.filter((row) => row === UNRELATED);
      return json(server.answer.status === 200 ? { status: "deleted" } : { error: "refused" }, server.answer.status);
    }
    if (!url.pathname.endsWith("/transcripts") || url.searchParams.get("view") === VillageContributableView.Grouped) return rest(input, init);
    if (listed && server.refuseCount) return json({ error: "refused" }, 500);
    listed = true;
    const page = Number(url.searchParams.get("page") ?? 1);
    const size = Number(url.searchParams.get("per_page") ?? 25);
    const agents = url.searchParams.get("origin") === AGENT_ORIGIN;
    const rows = server.published.filter((row) => (row.agent ?? false) === agents).map((row) => asTranscriptListRow({
      transcript: { ...makeTranscriptFixture({ id: row.id, local_id: row.id, title: row.id, project_name: "village" }), parent_transcript_id: row.parent ?? null },
      tags: [],
      owner: profileOwner({ id: `user-${PERSON}`, github_username: PERSON }),
      shares: [],
    }));
    return json({
      transcripts: rows.slice((page - 1) * size, page * size),
      next_items: rows.slice(page * size, (page + 1) * size),
      // Rows the server counts and has not sent: the list changed between two reads.
      total: rows.length + server.unlisted,
      agent_total: server.published.filter((row) => row.agent).length,
      page,
      per_page: size,
    });
  });
  return server;
}

async function ask() {
  const row = (await screen.findByRole("link", { name: openTranscriptLabel("root") })).parentElement!;
  fireEvent.click(within(row).getByRole("button", { name: TranscriptRowLabel.Delete.wire }));
  return within(row).getByRole("group", { name: deleteQuestionLabel("root") });
}
const yes = (question: HTMLElement) => within(question).getByRole("button", { name: TranscriptRowLabel.Confirm.wire });

describe("the question before a deletion", () => {
  it.each(counts.map((c) => [c.name, c] as const))("%s", async (_name, c) => {
    const filler = Array.from({ length: c.filler ?? 0 }, (_, index) => ({ id: `filler-${index}` }));
    install([...c.published, ...filler, ...(c.last ?? [])]);
    await renderProfileRoute(PERSON);
    const question = await ask();
    expect(question).toHaveFocus();
    // Nothing can be deleted before the number is known.
    expect(yes(question)).toBeDisabled();
    expect(within(question).getByRole("status")).toHaveTextContent(COUNTING_SUBAGENTS);
    await waitFor(() => expect(yes(question)).toBeEnabled());
    expect(within(question).getByRole("status").textContent).toBe(c.says ?? "");
  });

  it("does not delete while the number cannot be read, and asks again", async () => {
    const server = install(FAMILY);
    await renderProfileRoute(PERSON);
    await screen.findByRole("link", { name: openTranscriptLabel("root") });
    server.refuseCount = true;
    const question = await ask();
    await waitFor(() => expect(within(question).getByRole("status")).toHaveTextContent(SUBAGENTS_NOT_COUNTED));
    expect(within(question).queryByRole("button", { name: TranscriptRowLabel.Confirm.wire })).toBeNull();
    server.refuseCount = false;
    fireEvent.click(within(question).getByRole("button", { name: RequestFailureLabel.Retry.wire }));
    await waitFor(() => expect(yes(question)).toBeEnabled());
    expect(within(question).getByRole("status")).toHaveTextContent("this also deletes its 1 subagent transcript.");
    expect(server.deleted).toEqual([]);
  });

  it("shows no number for a list that changed while it was read", async () => {
    const server = install(FAMILY);
    await renderProfileRoute(PERSON);
    await screen.findByRole("link", { name: openTranscriptLabel("root") });
    server.unlisted = 1;
    const question = await ask();
    await waitFor(() => expect(within(question).getByRole("status").textContent).toBe(SUBAGENTS_NOT_COUNTED));
    expect(within(question).queryByRole("button", { name: TranscriptRowLabel.Confirm.wire })).toBeNull();
  });

  it.each(changes.map((c) => [c.name, c] as const))("counts again on yes: %s", async (_name, c) => {
    const server = install(FAMILY);
    await renderProfileRoute(PERSON);
    const question = await ask();
    await waitFor(() => expect(yes(question)).toBeEnabled());
    server.published = [...(c.after ?? FAMILY), ...(c.after ? [UNRELATED] : [])];
    server.refuseCount = c.fails ?? false;
    fireEvent.click(yes(question));
    expect(yes(question)).toBeDisabled();
    if (c.says === null) await waitFor(() => expect(screen.queryByRole("link", { name: openTranscriptLabel("root") })).toBeNull());
    else await waitFor(() => expect(within(question).getByRole("status").textContent).toBe(c.says));
    expect(server.deleted).toEqual(c.deletes ? ["root"] : []);
  });

  it("deletes after the second yes, with the number it then shows", async () => {
    const server = install(FAMILY);
    await renderProfileRoute(PERSON);
    const question = await ask();
    await waitFor(() => expect(yes(question)).toBeEnabled());
    server.published = [...FAMILY, { id: "late", parent: "root" }];
    fireEvent.click(yes(question));
    await waitFor(() => expect(yes(question)).toBeEnabled());
    expect(question).toHaveFocus();
    fireEvent.click(yes(question));
    await waitFor(() => expect(server.deleted).toEqual(["root"]));
  });

  it("deletes nothing when it is called off while counting again", async () => {
    const server = install(FAMILY);
    await renderProfileRoute(PERSON);
    const question = await ask();
    await waitFor(() => expect(yes(question)).toBeEnabled());
    fireEvent.click(yes(question));
    fireEvent.click(within(question).getByRole("button", { name: TranscriptRowLabel.Cancel.wire }));
    await new Promise((resolve) => setTimeout(resolve, 100));
    expect(server.deleted).toEqual([]);
  });

  it("sends one request, and the rows are gone", async () => {
    const server = install(FAMILY);
    await renderProfileRoute(PERSON);
    const question = await ask();
    await waitFor(() => expect(yes(question)).toBeEnabled());
    fireEvent.click(yes(question));
    await waitFor(() => expect(screen.queryByRole("link", { name: openTranscriptLabel("root") })).toBeNull());
    expect(screen.getByRole("link", { name: openTranscriptLabel(UNRELATED.id) })).toBeInTheDocument();
    expect(server.deleted).toEqual(["root"]);
  });
});

describe("a deletion that fails", () => {
  it.each(failures.map((c) => [c.name, c] as const))("%s", async (_name, c) => {
    const server = install(FAMILY);
    server.answer = c;
    await renderProfileRoute(PERSON);
    const question = await ask();
    await waitFor(() => expect(yes(question)).toBeEnabled());
    fireEvent.click(yes(question));
    if (c.says === null) {
      await waitFor(() => expect(screen.queryByRole("link", { name: openTranscriptLabel("root") })).toBeNull());
      expect(screen.queryByRole("alert")).toBeNull();
      return;
    }
    expect(await within(question).findByRole("alert")).toHaveTextContent(c.says);
    await waitFor(() => expect(yes(question)).toBeEnabled());
  });
});

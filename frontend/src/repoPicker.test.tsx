import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { CollectiveHeadLabel } from "@/components/collective/page/collectiveHeadLabel";
import { loadRepoPickerFixtures, type PickerStep } from "@/test/collectivePageFixtures";
import {
  installCollectivePagesTeardown,
  installCollectiveREST,
  renderCollectivePage,
  renderCollectiveSettings,
  textOf,
  type CollectiveWorld,
  type RecordedRequest,
} from "@/test/mountedCollectivePages";

/**
 * The repository picker a collective's menu opens, and the inline one in its
 * github settings section, through the real routes and fairtrade, driven by
 * `src/testdata/repo-picker.yaml`. Each case asserts the calls the save made,
 * in order, and the message the owner is shown.
 */

installCollectivePagesTeardown();

const fixtures = loadRepoPickerFixtures();

/** A repository's checkbox, found by the name its row shows: the repository
 *  alone, since the row sits under its owner (every case has one owner). */
function checkboxFor(dialog: HTMLElement, repo: string): HTMLInputElement {
  const name = repo.slice(repo.indexOf("/") + 1);
  const row = [...dialog.querySelectorAll(".rpk-repo-row")].find(
    (label) => textOf(label.querySelector(".rpk-repo-name")) === name,
  );
  const box = row?.querySelector<HTMLInputElement>('input[type="checkbox"]');
  if (!box) throw new Error(`the picker shows no repository named ${repo}`);
  return box;
}

/** Another owner links `repo`, and this page reads the list again the way it
 *  does when somebody comes back to the tab. */
async function linkMeanwhile(world: CollectiveWorld, requests: RecordedRequest[], repo: string): Promise<void> {
  const reads = () => requests.filter((r) => r.path.endsWith("/repositories")).length;
  const before = reads();
  world.linked = [...world.linked, repo];
  await act(async () => { window.dispatchEvent(new Event("visibilitychange")); });
  await waitFor(() => expect(reads()).toBeGreaterThan(before));
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)); });
}

function perform(dialog: HTMLElement, step: Exclude<PickerStep, { linkedMeanwhile: string }>): void {
  if ("tick" in step || "untick" in step) {
    const repo = "tick" in step ? step.tick : step.untick;
    const box = checkboxFor(dialog, repo);
    if (box.checked === "tick" in step) throw new Error(`${repo} is already ${box.checked ? "ticked" : "unticked"}`);
    fireEvent.click(box);
  } else if ("selectAll" in step) {
    fireEvent.click(within(dialog).getByRole("button", { name: "select all" }));
  } else if ("clear" in step) {
    fireEvent.click(within(dialog).getByRole("button", { name: "clear" }));
  } else {
    fireEvent.change(within(dialog).getByRole("searchbox", { name: "search repos" }), { target: { value: step.search } });
  }
}

/** The two pickers, by the name each one is announced with. */
const DIALOG = { name: "link repositories from acme" };
const INLINE = { name: "repositories" };

function save(picker: HTMLElement): void {
  fireEvent.click(within(picker).getByRole("button", { name: /^save/ }));
}

/** The link and unlink calls, as `{ method, repo }`, in the order they were sent. */
function repositoryWrites(requests: RecordedRequest[]): { method: string; repo: string }[] {
  return requests
    .filter((r) => r.method !== "GET" && r.path.includes("/repositories"))
    .map((r) => {
      if (r.method === "POST") {
        const body = r.body as { owner: string; name: string };
        return { method: r.method, repo: `${body.owner}/${body.name}` };
      }
      const [owner, name] = r.path.split("/repositories/")[1].split("/").map(decodeURIComponent);
      return { method: r.method, repo: `${owner}/${name}` };
    });
}

/** The repository connection summary, updated after saving. */
function orgLine(): string {
  return textOf(screen.getByTestId("collective-org-line").querySelector(".on-orgline-text"));
}

describe("the repo picker", () => {
  it.each(fixtures.cases.map((c) => [c.name, c] as const))("%s", async (_name, pickerCase) => {
    const world = fixtures.worldFor(pickerCase);
    const requests = installCollectiveREST(world);
    await renderCollectivePage(world);

    fireEvent.click(await screen.findByRole("button", { name: CollectiveHeadLabel.More.wire }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "repositories" }));
    await screen.findByRole("dialog", DIALOG);
    // Read again each time: a list that changed mounts the picker again.
    const picker = () => screen.getByRole("dialog", DIALOG);
    for (const step of pickerCase.steps) {
      if ("linkedMeanwhile" in step) await linkMeanwhile(world, requests, step.linkedMeanwhile);
      else perform(picker(), step);
    }
    save(picker());

    const notice = await screen.findByTestId("collective-notice");
    await waitFor(() => expect(textOf(notice.querySelector(".fb-toast-title"))).toBe(pickerCase.expect.title));
    expect(textOf(notice.querySelector(".fb-toast-msg")), pickerCase.why).toBe(pickerCase.expect.message);
    expect(repositoryWrites(requests)).toEqual(pickerCase.expect.calls);
    expect(screen.queryByRole("dialog"), "saving closes the window").toBeNull();
  });
});

describe("the inline repo picker in collective github settings", () => {
  it.each(fixtures.cases.map((c) => [c.name, c] as const))("%s", async (_name, pickerCase) => {
    const world = fixtures.worldFor(pickerCase);
    window.history.replaceState(null, "", `/collectives/${world.group.id}/settings?section=github`);
    const requests = installCollectiveREST(world);
    await renderCollectiveSettings(world);

    await screen.findByRole("region", INLINE);
    const picker = () => screen.getByRole("region", INLINE);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "manage repositories" })).not.toBeInTheDocument();
    for (const step of pickerCase.steps) {
      if ("linkedMeanwhile" in step) await linkMeanwhile(world, requests, step.linkedMeanwhile);
      else perform(picker(), step);
    }
    save(picker());

    if (pickerCase.failOn) {
      expect(await within(picker()).findByRole("alert")).toHaveTextContent(`${pickerCase.expect.title}: ${pickerCase.expect.message}`);
    } else {
      expect(await screen.findByRole("status")).toHaveTextContent(pickerCase.expect.title);
    }
    expect(repositoryWrites(requests)).toEqual(pickerCase.expect.calls);
    await waitFor(() => expect(orgLine()).toBe(pickerCase.expect.orgLine));
  });
});

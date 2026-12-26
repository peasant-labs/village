import { readFileSync } from "node:fs";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { parse } from "yaml";
import LeaveCollectiveDialog from "@/components/group/LeaveCollectiveDialog";
import { assertExactKeys, assertNamesMatch } from "@/test/fixtureAssertions";
import { loadCollectiveSettingsFixtures } from "@/test/collectiveSettingsFixtures";
import { testdataPath } from "@/test/testdataPath";
import { removeMemberLabel } from "@/lib/peopleActionLabel";
import {
  installCollectivePagesTeardown,
  installCollectiveREST,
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

const REQUIRED_LEAVE = [
  "an-open-collective-with-nothing-of-theirs",
  "an-open-collective-that-keeps-their-transcripts",
  "a-person-who-takes-their-transcripts-out",
  "a-collective-that-takes-them-out",
  "a-count-that-can-not-be-read-still-offers-the-choice",
  "a-count-that-can-not-be-read-still-says-whose-come-out",
];
const REQUIRED_REMOVE = ["the-transcripts-stay", "the-transcripts-come-out"];

const corpus = parse(readFileSync(testdataPath("leaving-collective.yaml"), "utf8")) as {
  collective: string;
  consent: string;
  member: string;
  setting: { label: string; help: string; choices: string[] };
  leave: LeaveCase[];
  remove: RemoveCase[];
};
assertExactKeys(corpus, ["collective", "consent", "member", "setting", "leave", "remove"], "leaving-collective.yaml");
assertNamesMatch(corpus.leave.map((c) => c.name), REQUIRED_LEAVE, "leaving-collective.yaml leave");
assertNamesMatch(corpus.remove.map((c) => c.name), REQUIRED_REMOVE, "leaving-collective.yaml remove");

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

import { readFileSync } from "node:fs";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { parse } from "yaml";
import { assertExactKeys, assertNamesMatch } from "@/test/fixtureAssertions";
import { testdataPath } from "@/test/testdataPath";
import {
  installAttachmentSurfacesTeardown,
  installGroupSettingsREST,
  renderGroupSettingsRoute,
} from "@/test/mountedAttachmentSurfaces";
import {
  installSurfacesREST,
  installSurfacesTeardown,
  renderCollectivesPage,
  worldFrom,
} from "@/test/mountedCollectivesSurfaces";
import { CollectivePolicyLabel } from "@/lib/collectivePolicyLabel";
import { NewCollectiveLabel } from "@/components/collectives/newCollectiveLabel";

// The order of the policy cards, least permissive first, on the real settings
// route and in the real new-collective dialog. Driven by
// `src/testdata/policy-card-order.yaml`.

interface OrderCase {
  name: string;
  group: string;
  labels: string[];
}

const fixture = parse(readFileSync(testdataPath("policy-card-order.yaml"), "utf8"), {
  strict: true,
}) as { settingsCases: OrderCase[]; dialogCases: OrderCase[]; dialogDefaults: Record<string, string> };
assertExactKeys(fixture, ["settingsCases", "dialogCases", "dialogDefaults"], "policy-card-order root");
assertNamesMatch(
  fixture.settingsCases.map((c) => c.name),
  ["settings-publish-cards-run-least-to-most-permissive", "settings-read-cards-run-least-to-most-permissive"],
  "policy-card-order settingsCases",
);
assertNamesMatch(
  fixture.dialogCases.map((c) => c.name),
  ["dialog-publish-cards-run-least-to-most-permissive", "dialog-read-cards-run-least-to-most-permissive"],
  "policy-card-order dialogCases",
);
const GROUPS: string[] = [CollectivePolicyLabel.WhoCanPublish.wire, CollectivePolicyLabel.WhoCanRead.wire];
for (const c of [...fixture.settingsCases, ...fixture.dialogCases]) {
  assertExactKeys(c, ["name", "group", "labels"], `policy-card-order case ${c.name}`);
  if (!GROUPS.includes(c.group)) throw new Error(`policy-card-order case ${c.name}: ${c.group} is not a policy group`);
}
assertExactKeys(fixture.dialogDefaults, GROUPS, "policy-card-order dialogDefaults");

installAttachmentSurfacesTeardown();
installSurfacesTeardown();

const GROUP_ID = "66666666-6666-6666-6666-666666666666";

/** The cards' names in one group, in the order drawn. */
function cardNames(group: HTMLElement): string[] {
  return [...group.querySelectorAll("button b")].map((b) => b.textContent?.trim() ?? "");
}

async function openDialog(): Promise<HTMLElement> {
  installSurfacesREST(worldFrom({}));
  await renderCollectivesPage();
  fireEvent.click(await screen.findByRole("button", { name: NewCollectiveLabel.Open.wire }));
  const dialog = await screen.findByRole("dialog", { name: NewCollectiveLabel.Open.wire });
  fireEvent.change(within(dialog).getByRole("textbox", { name: NewCollectiveLabel.Name.wire }), {
    target: { value: "Order Check" },
  });
  fireEvent.click(within(dialog).getByRole("button", { name: NewCollectiveLabel.Next.wire }));
  await within(dialog).findByRole("radiogroup", { name: CollectivePolicyLabel.WhoCanPublish.wire });
  return dialog;
}

describe("policy cards run from least to most permissive: settings", () => {
  for (const c of fixture.settingsCases) {
    it(c.name, async () => {
      installGroupSettingsREST({
        id: GROUP_ID,
        ownerUsername: "owner",
        postPromptsCheck: true,
        promptsCheckMode: "informational",
        linkedGithubOrg: "acme",
      });
      window.history.replaceState(null, "", `/collectives/${GROUP_ID}/settings?section=access`);
      await renderGroupSettingsRoute(GROUP_ID);
      const group = await screen.findByRole("group", { name: c.group });
      expect(cardNames(group)).toEqual(c.labels);
      window.history.replaceState(null, "", "/");
    });
  }
});

describe("policy cards run from least to most permissive: new-collective dialog", () => {
  for (const c of fixture.dialogCases) {
    it(c.name, async () => {
      const dialog = await openDialog();
      const group = within(dialog).getByRole("radiogroup", { name: c.group });
      expect(cardNames(group)).toEqual(c.labels);
      // The dialog starts on the least permissive card of the group.
      await waitFor(() =>
        expect([...group.querySelectorAll('[aria-checked="true"] b')].map((b) => b.textContent?.trim())).toEqual([
          fixture.dialogDefaults[c.group],
        ]),
      );
      expect(fixture.dialogDefaults[c.group]).toBe(c.labels[0]);
    });
  }
});

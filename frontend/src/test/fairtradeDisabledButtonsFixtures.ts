import { readFileSync } from "node:fs";
import { parse } from "yaml";
import { assertExactKeys, assertNamesMatch } from "@/test/fixtureAssertions";
import { testdataPath } from "@/test/testdataPath";

/**
 * Loader for `src/testdata/fairtrade-disabled-buttons.yaml`, the corpus behind
 * `src/fairtradeDisabledButtons.test.ts`. Deletion protection is the
 * required-NAME manifest below, never a count.
 */

export interface ClassCase {
  name: string;
  why: string;
  classes: string;
}

export interface FairtradeDisabledButtonsFixtures {
  refused: ClassCase[];
  allowed: ClassCase[];
  walked: string[];
}

const requiredRefused = [
  "a-disabled-fade",
  "an-arbitrary-disabled-fade",
  "an-important-disabled-fade",
  "an-aria-disabled-fade",
  "a-fade-inside-a-disabled-group-button",
  "a-fade-among-cn-arguments",
  "a-fade-after-a-breakpoint",
  "a-dark-only-fade",
  "a-fade-on-hover-while-disabled",
  "a-fade-while-disabled-on-hover",
  "an-arbitrary-opacity-property",
  "an-important-suffix-fade",
  "a-fade-inside-a-named-disabled-group",
  "a-fade-inside-an-aria-disabled-group",
  "a-fade-inside-any-disabled-ancestor",
  "an-arbitrary-disabled-variant",
  "a-data-disabled-fade",
  "a-bare-data-disabled-fade",
  "an-aria-disabled-value-fade",
  "a-not-enabled-fade",
  "a-fade-in-an-apply-rule",
];
const requiredAllowed = [
  "a-hover-fade",
  "a-disabled-cursor",
  "a-label-beside-a-disabled-input",
  "a-plain-opacity",
  "a-fade-beside-a-disabled-peer",
  "a-disabled-colour",
  "an-enabled-fade-in",
];
const requiredWalked = [
  "src/components/transcript/TranscriptEditDialog.tsx",
  "src/components/transcript/ContributePicker.tsx",
  "src/components/transcript/TranscriptList.tsx",
  "src/components/group/CollectiveTranscriptLibrary.tsx",
  "src/components/group/CommitTimeline.tsx",
  "src/app/online.css",
  "src/app/layout.tsx",
];

export function loadFairtradeDisabledButtonsFixtures(): FairtradeDisabledButtonsFixtures {
  const parsed = parse(readFileSync(testdataPath("fairtrade-disabled-buttons.yaml"), "utf8"), {
    strict: true,
  }) as FairtradeDisabledButtonsFixtures;
  assertExactKeys(parsed, ["refused", "allowed", "walked"], "fairtrade-disabled-buttons fixture root");
  for (const [list, label] of [
    [parsed.refused, "refused"],
    [parsed.allowed, "allowed"],
  ] as const) {
    list.forEach((c, i) => assertExactKeys(c, ["name", "why", "classes"], `fairtrade-disabled-buttons ${label}[${i}]`));
  }
  assertNamesMatch(parsed.refused.map((c) => c.name), requiredRefused, "fairtrade-disabled-buttons refused");
  assertNamesMatch(parsed.allowed.map((c) => c.name), requiredAllowed, "fairtrade-disabled-buttons allowed");
  assertNamesMatch(parsed.walked, requiredWalked, "fairtrade-disabled-buttons walked");
  return parsed;
}

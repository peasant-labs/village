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
];
const requiredAllowed = ["a-hover-fade", "a-disabled-cursor", "a-label-beside-a-disabled-input", "a-plain-opacity"];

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
  if (parsed.walked.length === 0) {
    throw new Error("fairtrade-disabled-buttons walked must name at least one production file the walk reaches");
  }
  return parsed;
}

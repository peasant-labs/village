import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { parse } from "yaml";
import type { VillageTranscriptPullRequest } from "@peasant-labs/schema";
import { assertExactKeys, assertNamesMatch } from "@/test/fixtureAssertions";

/** Loader for `src/testdata/transcript-pull-requests.yaml`. */

export interface TranscriptPullRequestsCase {
  name: string;
  status: number;
  pullRequests: VillageTranscriptPullRequest[];
  expectShown: string | null;
  expectRows: string[];
}

export interface TranscriptPullRequestsFixtures {
  cases: TranscriptPullRequestsCase[];
}

const requiredCaseNames = [
  "no-pull-requests-shows-no-section",
  "one-pull-request-shows-it-alone",
  "one-detached-pull-request-says-so",
  "several-are-a-count-whose-menu-names-them",
  "a-failed-read-says-so-and-offers-a-retry",
] as const;

const rowKeys = ["owner", "name", "number", "title", "head_ref", "state"];

export function loadTranscriptPullRequestsFixtures(): TranscriptPullRequestsFixtures {
  const path = resolve(process.cwd(), "src/testdata/transcript-pull-requests.yaml");
  const parsed: unknown = parse(readFileSync(path, "utf8"), { strict: true });
  if (parsed == null || typeof parsed !== "object" || Array.isArray(parsed)) {
    throw new Error("transcript-pull-requests fixture root must be an object");
  }
  assertExactKeys(parsed, ["cases"], "fixture root");
  const fixtures = parsed as TranscriptPullRequestsFixtures;
  assertNamesMatch(fixtures.cases.map((c) => c.name), requiredCaseNames, "transcript-pull-requests cases");
  for (const c of fixtures.cases) {
    assertExactKeys(
      c,
      ["name", "status", "pullRequests", "expectShown", "expectRows"],
      `case ${c.name}`,
    );
    for (const pr of c.pullRequests) assertExactKeys(pr, rowKeys, `case ${c.name} pull request #${pr.number}`);
    if (c.expectRows.length !== (c.pullRequests.length > 1 ? c.pullRequests.length : 0)) {
      throw new Error(`case ${c.name}: the menu names every pull request, and only when there are several`);
    }
  }
  return fixtures;
}

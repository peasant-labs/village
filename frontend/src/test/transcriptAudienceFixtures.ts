import { readFileSync } from "node:fs";
import { parse } from "yaml";
import { VillageTranscriptVisibility } from "@peasant-labs/schema";
import { assertExactKeys, assertNamesMatch } from "@/test/fixtureAssertions";

/** Loader for `src/testdata/transcript-audience.yaml`. */

export interface TranscriptAudienceCase {
  name: string;
  /** Not the contract's type: one case serves a value this page does not know. */
  visibility: string;
  accepted: string[];
  waiting: string[];
  /** Of those, the ones the owner no longer belongs to. */
  left: string[];
  everyTab: boolean;
  expectState: string | null;
  expectSays: string | null;
  expectRows: string[];
}

export interface TranscriptAudienceFixtures {
  transcriptId: string;
  collectives: { id: string; name: string }[];
  cases: TranscriptAudienceCase[];
}

// Vite rewrites a literal `new URL(…, import.meta.url)` to an http address in
// jsdom, so the base is named first.
const HERE = import.meta.url;
const CASES = new URL("../testdata/transcript-audience.yaml", HERE);

const requiredCaseNames = [
  "public-says-anyone",
  "public-still-says-what-waits",
  "one-collective-goes-by-its-name",
  "a-collective-the-owner-left-is-still-named",
  "several-collectives-are-a-count",
  "a-waiting-share-says-so-in-the-state",
  "a-waiting-share-beside-an-accepted-one-is-counted",
  "more-collectives-than-the-menu-names",
  "shared-with-no-collective",
  "private-says-only-you",
  "a-visibility-the-page-does-not-know",
] as const;

export function loadTranscriptAudienceFixtures(): TranscriptAudienceFixtures {
  const parsed: unknown = parse(readFileSync(CASES, "utf8"), { strict: true });
  if (parsed == null || typeof parsed !== "object") throw new Error("transcript-audience fixture root must be an object");
  assertExactKeys(parsed, ["transcriptId", "collectives", "cases"], "transcript-audience root");
  const fixtures = parsed as TranscriptAudienceFixtures;
  assertNamesMatch(fixtures.cases.map((c) => c.name), requiredCaseNames, "transcript-audience cases");
  const known = new Set(fixtures.collectives.map((c) => c.name));
  for (const c of fixtures.cases) {
    assertExactKeys(
      c,
      ["name", "visibility", "accepted", "waiting", "left", "everyTab", "expectState", "expectSays", "expectRows"],
      `transcript-audience case ${c.name}`,
    );
    for (const name of [...c.accepted, ...c.waiting, ...c.left]) {
      if (!known.has(name)) throw new Error(`transcript-audience case ${c.name}: unknown collective ${name}`);
    }
  }
  assertNamesMatch(
    fixtures.cases.filter((c) => c.everyTab).map((c) => c.visibility),
    Object.values(VillageTranscriptVisibility),
    "visibilities checked on every tab",
  );
  return fixtures;
}

import { readFileSync } from "node:fs";
import { parse } from "yaml";
import { assertExactKeys, assertNamesMatch } from "@/test/fixtureAssertions";

/** Loader for `src/testdata/private-audience.yaml`. */

export interface PrivateAudienceCase {
  name: string;
  accepted: string[];
  waiting: string[];
  left: string[];
  public: string[];
  owned: string[];
  curated?: string[];
  contributors?: string[];
  answer: number;
  expectState: string;
  expectClosedTo: string[];
  expectTarget: string | null;
  expectReaders: string | null;
  expectReopened: string | null;
}

export interface PrivateAudienceFixtures {
  transcriptId: string;
  collectives: { id: string; name: string }[];
  cases: PrivateAudienceCase[];
  withdrawal: { name: string; collective: string };
}

// Vite rewrites a literal `new URL(…, import.meta.url)` to an http address in
// jsdom, so the base is named first.
const HERE = import.meta.url;
const CASES = new URL("../testdata/private-audience.yaml", HERE);

const requiredCaseNames = [
  "accepted-then-private-is-not-readable-by-the-collective",
  "waiting-then-private-names-the-collective",
  "sharing-again-names-every-collective-it-opens-to",
  "sharing-again-to-a-public-collective-says-anyone-can-read-it",
  "a-collective-the-author-left-is-named-but-not-the-target",
  "an-author-who-left-every-collective-chooses-where",
  "a-failed-share-keeps-saying-private",
  "private-with-no-collective-says-only-that",
  "an-author-who-owns-the-collective-is-not-offered-a-decision",
  "sharing-again-to-an-invitation-only-collective-names-members-who-join",
  "sharing-again-to-an-open-collective-names-anyone-who-joins",
  "a-waiting-submission-to-a-collective-that-is-open-now",
] as const;

export function loadPrivateAudienceFixtures(): PrivateAudienceFixtures {
  const parsed: unknown = parse(readFileSync(CASES, "utf8"), { strict: true });
  if (parsed == null || typeof parsed !== "object") throw new Error("private-audience fixture root must be an object");
  assertExactKeys(parsed, ["transcriptId", "collectives", "cases", "withdrawal"], "private-audience root");
  const fixtures = parsed as PrivateAudienceFixtures;
  assertNamesMatch(fixtures.cases.map((c) => c.name), requiredCaseNames, "private-audience cases");
  const known = new Set(fixtures.collectives.map((c) => c.name));
  for (const c of fixtures.cases) {
    assertExactKeys(
      c,
      ["name", "accepted", "waiting", "left", "public", "owned", "answer", "expectState", "expectClosedTo", "expectTarget", "expectReaders", "expectReopened",
        ...["curated", "contributors"].filter((key) => key in c)],
      `private-audience case ${c.name}`,
    );
    for (const name of [...c.accepted, ...c.waiting, ...c.left, ...c.public, ...c.owned, ...(c.curated ?? []), ...(c.contributors ?? [])]) {
      if (!known.has(name)) throw new Error(`private-audience case ${c.name}: unknown collective ${name}`);
    }
  }
  assertExactKeys(fixtures.withdrawal, ["name", "collective"], "private-audience withdrawal");
  assertNamesMatch([fixtures.withdrawal.name], ["a-private-waiting-submission-can-still-be-withdrawn"], "private-audience withdrawal");
  return fixtures;
}

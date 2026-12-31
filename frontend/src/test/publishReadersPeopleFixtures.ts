import { readFileSync } from "node:fs";
import { parse } from "yaml";
import { closed } from "@peasant-labs/fairtrade/closed-value";
import { VillageCollectiveAcceptanceMode, VillageCollectiveDataAccess } from "@peasant-labs/schema";
import type { GroupMember } from "@/lib/types";
import { assertNamesMatch } from "@/test/fixtureAssertions";
import { testdataPath } from "@/test/testdataPath";

/** Loader for who the publish confirm names: src/testdata/publish-readers-people.yaml. */

/** How the two collective reads end. */
export const PeopleReads = {
  Answered: closed("answered", "both are answered"),
  Waiting: closed("waiting", "neither is answered yet"),
  Failed: closed("failed", "the collective's own read fails"),
  CountFailed: closed("count_failed", "the read that carries the member count fails"),
  CountBehind: closed("count_behind", "the count is one person fewer than the list"),
  YouMissing: closed("you_missing", "neither read has the viewer in the collective"),
  PolicyChanged: closed("policy_changed", "the collective now lets other people read"),
} as const;
export type PeopleReads = (typeof PeopleReads)[keyof typeof PeopleReads];

export interface ReaderPerson {
  name: string | null;
  username?: string;
  role: GroupMember["role"];
  hidden?: boolean;
}

export interface ReadersPeopleCase {
  name: string;
  data_access: VillageCollectiveDataAccess;
  acceptance_mode: VillageCollectiveAcceptanceMode;
  you: GroupMember["role"];
  others: ReaderPerson[];
  transcripts: number;
  private_list: boolean;
  reads: PeopleReads;
  says: string;
  see_members: boolean;
}

const DEFAULTS = {
  acceptance_mode: VillageCollectiveAcceptanceMode.Open,
  others: [],
  transcripts: 1,
  private_list: false,
  reads: PeopleReads.Answered.wire,
  see_members: false,
} as const;

const REQUIRED_KEYS = ["name", "data_access", "you", "says"];

const REQUIRED_CASES = [
  "only-you",
  "only-you-many",
  "only-you-where-publishers-read",
  "only-you-in-a-curated-collective",
  "names-two-others",
  "names-two-others-many",
  "names-one-other",
  "names-five-people",
  "six-people-are-counted",
  "six-people-are-counted-many",
  "a-person-without-a-display-name-goes-by-their-username",
  "a-hidden-person-is-counted-where-everyone-reads",
  "only-hidden-people-beside-you",
  "hidden-people-count-toward-the-number",
  "publishers-read-many",
  "a-contributor-of-a-members-only-collective-is-not-named",
  "contributors-are-not-counted-in-a-members-only-collective",
  "a-hidden-person-who-may-not-read-keeps-the-policy-line",
  "only-contributors-beside-you-keeps-the-policy-line",
  "the-owner-sees-everyone",
  "a-private-member-list-names-nobody",
  "a-private-member-list-names-people-to-its-owner",
  "curated-names-people-after-its-owners",
  "curated-counts-people-after-its-owners-many",
  "a-public-collective-names-nobody",
  "the-policy-line-while-the-people-load",
  "the-policy-line-when-the-people-cannot-be-read",
  "the-policy-line-when-the-count-cannot-be-read",
  "the-policy-line-when-the-count-and-the-list-disagree",
  "the-policy-line-when-the-policy-changed",
  "the-policy-line-when-you-are-not-in-the-list",
  "a-verified-collective-is-joined-by-contributors-too",
  "only-you-in-a-verified-collective",
  "a-contributor-beside-one-member-of-a-private-list",
  "a-contributor-beside-members-many",
  "only-you-in-a-curated-collective-where-publishers-read",
] as const;

export function loadPublishReadersPeople(): ReadersPeopleCase[] {
  const file = "publish-readers-people.yaml";
  type RawCase = Partial<Omit<ReadersPeopleCase, "reads"> & { reads: string }>;
  const { cases } = parse(readFileSync(testdataPath(file), "utf8")) as { cases: RawCase[] };
  assertNamesMatch(cases.map((c) => c.name ?? ""), REQUIRED_CASES, file);
  return cases.map((c) => {
    for (const key of REQUIRED_KEYS) if (!(key in c)) throw new Error(`${file} ${c.name}: ${key} is missing`);
    for (const key of Object.keys(c)) if (!REQUIRED_KEYS.includes(key) && !(key in DEFAULTS)) throw new Error(`${file} ${c.name}: unknown field ${key}`);
    const loaded = { ...DEFAULTS, ...c };
    const reads = Object.values(PeopleReads).find((r) => r.wire === loaded.reads);
    if (!reads) throw new Error(`${file} ${c.name}: unknown reads ${loaded.reads}`);
    return { ...loaded, reads } as ReadersPeopleCase;
  });
}

import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { parse } from "yaml";
import { closed } from "@peasant-labs/fairtrade/closed-value";
import type { VillageTranscriptVisibility } from "@peasant-labs/schema";
import { assertExactKeys, assertNamesMatch } from "@/test/fixtureAssertions";

/** Loaders for the integrity disclosure corpora: the share-surface line and the privacy section. */

/** The mounted surface a disclosure case renders. */
export const DisclosureSurface = {
  ManageAccess: closed("manage_access", "the manage access dialog on the transcript route"),
  ContributeConfirm: closed("contribute_confirm", "the contribute confirmation for one transcript"),
  ContributeConfirmMany: closed("contribute_confirm_many", "the contribute confirmation for more than one transcript"),
  MakePublic: closed("make_public", "the edit dialog after choosing public on a private transcript"),
  ShareChoice: closed("share_choice", "the edit dialog of a shared transcript"),
  AlreadyPublic: closed("already_public", "the edit dialog of a public transcript"),
} as const;
export type DisclosureSurface = (typeof DisclosureSurface)[keyof typeof DisclosureSurface];

/** What a disclosure case asserts about the rendered surface. */
export const DisclosureCheck = {
  Shown: closed("shown", "the line for one transcript is shown"),
  ShownMany: closed("shown_many", "the line for more than one transcript is shown"),
  Link: closed("link", "the line links to the privacy notice"),
  NoMiddleDot: closed("no_middle_dot", "the copy has no middle dot"),
  NoAccessClaim: closed("no_access_claim", "the copy never claims nobody can read the transcript"),
  SaysPublic: closed("says_public", "the surface says what public means"),
} as const;
export type DisclosureCheck = (typeof DisclosureCheck)[keyof typeof DisclosureCheck];

type RawDisclosureCase = { name: string; surface: string; visibility: VillageTranscriptVisibility; check: string };

export type DisclosureCase = {
  name: string;
  surface: DisclosureSurface;
  visibility: VillageTranscriptVisibility;
  check: DisclosureCheck;
};

type RawDisclosureFixtures = {
  line: string;
  lineMany: string;
  linkLabel: string;
  href: string;
  publicLine: string;
  forbidden: string[];
  cases: RawDisclosureCase[];
};

export type DisclosureFixtures = Omit<RawDisclosureFixtures, "cases"> & { cases: DisclosureCase[] };

/** The member of `set` whose wire value the fixture names. */
function memberOf<M extends { wire: string }>(set: Record<string, M>, wire: string, where: string): M {
  const member = Object.values(set).find((m) => m.wire === wire);
  if (!member) throw new Error(`${where}: unknown value ${JSON.stringify(wire)}`);
  return member;
}

const REQUIRED_DISCLOSURE = [
  "disclosure_line_shown_private",
  "disclosure_line_shown_public",
  "links_to_privacy_integrity",
  "copy_has_no_middle_dot",
  "copy_never_claims_no_access",
  "disclosure_on_contribute_confirm",
  "disclosure_on_contribute_confirm_many",
  "disclosure_on_make_public",
  "disclosure_on_share_choice",
  "disclosure_on_already_public",
  "public_is_explained_in_manage_access",
  "public_is_explained_in_the_edit_dialog",
] as const;

export function loadDisclosureFixtures(): DisclosureFixtures {
  const path = resolve(__dirname, "../testdata/manage-access-disclosure.yaml");
  const raw = parse(readFileSync(path, "utf8")) as RawDisclosureFixtures;
  assertExactKeys(raw, ["line", "lineMany", "linkLabel", "href", "publicLine", "forbidden", "cases"], "manage-access-disclosure.yaml");
  raw.cases.forEach((c, i) => assertExactKeys(c, ["name", "surface", "visibility", "check"], `cases[${i}]`));
  assertNamesMatch(raw.cases.map((c) => c.name), REQUIRED_DISCLOSURE, "manage-access-disclosure cases");
  return {
    ...raw,
    cases: raw.cases.map((c, i) => ({
      ...c,
      surface: memberOf(DisclosureSurface, c.surface, `cases[${i}].surface`),
      check: memberOf(DisclosureCheck, c.check, `cases[${i}].check`),
    })),
  };
}

export type PrivacyIntegrityCase = { name: string; contains: string[]; absent: string[] };

export type PrivacyIntegrityFixtures = {
  heading: string;
  noticeUpdated: string;
  cases: PrivacyIntegrityCase[];
};

const REQUIRED_PRIVACY = [
  "integrity_region_present",
  "heading_is_lowercase",
  "says_no_person_reads",
  "says_stores_nothing_logs_no_content",
  "says_only_the_result_is_kept",
  "says_editing_does_not_clear_a_flag",
  "says_what_a_flag_shows_readers",
  "says_flags_can_be_false_positives",
  "never_claims_no_access",
  "notice_date_bumped",
] as const;

export function loadPrivacyIntegrityFixtures(): PrivacyIntegrityFixtures {
  const path = resolve(__dirname, "../testdata/privacy-integrity.yaml");
  const raw = parse(readFileSync(path, "utf8")) as PrivacyIntegrityFixtures;
  assertExactKeys(raw, ["heading", "noticeUpdated", "cases"], "privacy-integrity.yaml");
  raw.cases.forEach((c, i) => assertExactKeys(c, ["name", "contains", "absent"], `cases[${i}]`));
  assertNamesMatch(raw.cases.map((c) => c.name), REQUIRED_PRIVACY, "privacy-integrity cases");
  return raw;
}

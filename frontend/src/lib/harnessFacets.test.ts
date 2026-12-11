import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { parse } from "yaml";
import { describe, expect, it } from "vitest";
import type { Harness } from "@peasant-labs/schema";
import { adaptExplore } from "@/lib/adapters/explore";
import { buildHarnessFacets } from "@/lib/queries/harnessFacets";
import { assertExactKeys, assertNamesMatch } from "@/test/fixtureAssertions";
import type { TranscriptListResponse } from "@/lib/types";

/** The facets corpus, named once. */
const FACETS_FIXTURE = "src/testdata/explore-harness-facets.yaml";
/** The fixture's marker for a read that produced no facets. */
const ABSENT = "absent";

type FacetCase = {
  name: string;
  totals: Array<{ harness: Harness; total: number }> | typeof ABSENT;
  facets: Array<{ harness: Harness; count: number }> | typeof ABSENT;
};

const requiredCases = [
  "positive-counts-in-order",
  "zero-totals-are-left-out",
  "empty-corpus-gives-an-empty-list",
  "failed-read-leaves-the-field-out",
] as const;

function cases(): FacetCase[] {
  const parsed = parse(readFileSync(resolve(process.cwd(), FACETS_FIXTURE), "utf8"), { strict: true }) as {
    cases: FacetCase[];
  };
  assertExactKeys(parsed, ["cases"], "explore harness facets root");
  assertNamesMatch(parsed.cases.map((c) => c.name), requiredCases, "explore harness facets");
  for (const c of parsed.cases) assertExactKeys(c, ["name", "totals", "facets"], `explore harness facets ${c.name}`);
  return parsed.cases;
}

const emptyList = { transcripts: [], next_items: [], total: 0, agent_total: 0, page: 1, per_page: 25 } as unknown as TranscriptListResponse;

describe("Explore's corpus-wide harness facets", () => {
  for (const c of cases()) {
    it(c.name, () => {
      const facets = c.totals === ABSENT ? undefined : buildHarnessFacets(c.totals);
      if (c.facets === ABSENT) expect(facets).toBeUndefined();
      else expect(facets).toEqual(c.facets);
      const payload = adaptExplore(emptyList, { collectives: [] }, [], facets);
      // Presence is the signal fairtrade reads: an absent read must not set the
      // field at all, and a read with no positive count must set an empty list.
      expect(Object.prototype.hasOwnProperty.call(payload, "harnessFacets")).toBe(c.facets !== ABSENT);
    });
  }
});

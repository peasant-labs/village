import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { parse } from "yaml";
import { describe, expect, it } from "vitest";
import type { Harness } from "@peasant-labs/schema";
import { buildHarnessFacets } from "@/lib/queries/harnessFacets";
import { assertExactKeys, assertNamesMatch } from "@/test/fixtureAssertions";

/** The facets corpus, named once. */
const FACETS_FIXTURE = "src/testdata/explore-harness-facets.yaml";

type FacetCase = {
  name: string;
  totals: Array<{ harness: Harness; total: number }>;
  facets: Array<{ harness: Harness; count: number }>;
};

const requiredCases = [
  "positive-counts-in-order",
  "zero-totals-are-left-out",
  "empty-corpus-gives-an-empty-list",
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

describe("discover's corpus-wide harness counts", () => {
  for (const c of cases()) {
    it(c.name, () => {
      expect(buildHarnessFacets(c.totals)).toEqual(c.facets);
    });
  }
});

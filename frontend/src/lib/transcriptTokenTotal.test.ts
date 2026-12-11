import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { parse } from "yaml";
import { describe, expect, it } from "vitest";
import { transcriptTokenTotal, transcriptTokens } from "@/lib/format";
import { assertExactKeys, assertNamesMatch } from "@/test/fixtureAssertions";

/** The token-total corpus, named once. */
const TOKEN_TOTAL_FIXTURE = "src/testdata/transcript-token-total.yaml";

interface TokenTotalCase {
  name: string;
  token_count: number | null;
  tokens_in: number | null;
  tokens_out: number | null;
  total: number | null;
}

// Every arm of the total keeps a row; a named set, never a count.
const requiredCases = [
  "split-both",
  "split-input-only",
  "split-output-only",
  "explicit-zero",
  "legacy-token-count",
  "legacy-wins-over-split",
  "all-absent",
] as const;

function cases(): TokenTotalCase[] {
  const parsed = parse(readFileSync(resolve(process.cwd(), TOKEN_TOTAL_FIXTURE), "utf8"), {
    strict: true,
  }) as { cases: TokenTotalCase[] };
  assertExactKeys(parsed, ["cases"], "transcript token total root");
  assertNamesMatch(parsed.cases.map((c) => c.name), requiredCases, "transcript token total");
  for (const c of parsed.cases) {
    assertExactKeys(c, ["name", "token_count", "tokens_in", "tokens_out", "total"], `transcript token total ${c.name}`);
  }
  return parsed.cases;
}

describe("a transcript's token total", () => {
  for (const c of cases()) {
    it(c.name, () => {
      const row = { token_count: c.token_count, tokens_in: c.tokens_in, tokens_out: c.tokens_out };
      expect(transcriptTokenTotal(row)).toBe(c.total);
      expect(transcriptTokens(row)).toBe(c.total ?? 0);
    });
  }
});

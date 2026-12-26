import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import YAML from "yaml";
import { describe, expect, it } from "vitest";

import { discoverRow } from "./explore";
import type { PublicOwner } from "@/lib/publicOwner";
import { assertExactKeys, assertNamesMatch } from "@/test/fixtureAssertions";
import { makeTranscriptFixture } from "@/test/transcriptRowFixture";

const FIXTURE = "src/testdata/discover-row-publisher.yaml";

interface PublisherCase {
  name: string;
  owner: PublicOwner;
  publisher: string;
  profileHref: string | null;
}

const { cases } = YAML.parse(readFileSync(resolve(process.cwd(), FIXTURE), "utf8")) as { cases: PublisherCase[] };
assertNamesMatch(
  cases.map((c) => c.name),
  ["profile_owner", "a_handle_is_escaped_in_its_address", "anonymous_owner"],
  "discover row publishers",
);

const transcript = makeTranscriptFixture({
  id: "22222222-2222-4222-8222-222222222222",
  session_start: "2026-08-01T09:00:00Z",
  session_end: "2026-08-02T09:00:00Z",
  published_at: "2026-08-20T09:00:00Z",
});

describe("discoverRow", () => {
  for (const c of cases) {
    assertExactKeys(c, ["name", "owner", "publisher", "profileHref"], `discover row publishers ${c.name}`);
    it(c.name, () => {
      const row = discoverRow({ transcript, owner: c.owner, tags: [], shares: [], attestations: [] });
      expect(row.publisher).toBe(c.publisher);
      expect(row.profileHref).toBe(c.profileHref);
    });
  }

  // The list's newest order is by publication, so any other date would make it go back up.
  it("a row's date is the day the transcript was published", () => {
    const owner: PublicOwner = cases[0].owner;
    expect(discoverRow({ transcript, owner, tags: [], shares: [], attestations: [] }).publishedAt).toBe(transcript.published_at);
  });
});

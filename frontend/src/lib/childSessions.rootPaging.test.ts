import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { parse } from "yaml";
import { describe, expect, it } from "vitest";
import { groupChildSessions, type TranscriptCarryingRow } from "@/lib/childSessions";

/**
 * The client fold over the pages the server serves when it pages a collective
 * by root session. The cases are the backend's: the real-Postgres test seeds
 * the same file and checks the pages the server serves; this test builds those
 * pages' wire rows and checks that the fold keeps exactly the roots the server
 * paged by. The two rules live in two places (SQL and this fold), so one
 * fixture holds them to one answer.
 *
 * The frontend CI job checks out the whole repository and runs vitest from
 * `frontend/`, so the backend fixture resolves from here.
 */
// unstring-allow: data-path-literal — the one reader of the backend fixture outside the backend; it is shared on purpose so the SQL rule and the fold agree
const FIXTURE = resolve(process.cwd(), "../backend/internal/handler/testdata/collective-root-paging.yaml");

type Viewer = "member" | "public";
const VIEWERS: readonly Viewer[] = ["member", "public"];

interface Row {
  name: string;
  owner: string;
  localId: string;
  parent: string | null;
  visibility: string;
  contributedMinutesAgo: number;
  opensToPublic?: boolean;
}

interface Case {
  name: string;
  why: string;
  rows: Row[];
  expectedOrder: Record<Viewer, string[]>;
  expectedRoots: Record<Viewer, string[]>;
  expectedPageFold?: Partial<Record<Viewer, Record<string, string[][]>>>;
}

interface Fixture {
  requiredNames: string[];
  cost: unknown;
  cases: Case[];
}

const fixture = parse(readFileSync(FIXTURE, "utf8"), { strict: true }) as Fixture;

/** The wire rows a viewer is served, in served order. parent_transcript_id is
 *  what the server resolves: the listed row of the same owner whose session the
 *  row names, and null when that row is not listed for this viewer. */
function wireRows(testCase: Case, viewer: Viewer): TranscriptCarryingRow[] {
  const listed = new Set(testCase.expectedOrder[viewer]);
  const byName = new Map(testCase.rows.map((row) => [row.name, row]));
  return testCase.expectedOrder[viewer].map((name) => {
    const row = byName.get(name);
    if (row === undefined) throw new Error(`${testCase.name}: expectedOrder names ${name}, which is not a row`);
    const parent = testCase.rows.find(
      (candidate) => candidate.owner === row.owner && candidate.localId === row.parent && listed.has(candidate.name),
    );
    return {
      transcript: {
        id: row.name,
        parent_session_id: row.parent,
        parent_transcript_id: parent?.name ?? null,
        session_origin: "user",
      },
    } as TranscriptCarryingRow;
  });
}

/** The served pages for one page size: the order cut before every n-th root. */
function pages(rows: TranscriptCarryingRow[], roots: readonly string[], size: number): TranscriptCarryingRow[][] {
  const isRoot = new Set(roots);
  const out: TranscriptCarryingRow[][] = [];
  let seen = 0;
  for (const row of rows) {
    if (isRoot.has(row.transcript.id)) {
      if (seen % size === 0) out.push([]);
      seen += 1;
    }
    out[out.length - 1]!.push(row);
  }
  return out;
}

function sizes(roots: number): number[] {
  return roots > 2 ? [1, 2, roots] : [1, 2];
}

const foldRoots = (rows: TranscriptCarryingRow[]) => groupChildSessions(rows).rootItems.map((row) => row.transcript.id);

describe("the client fold over a collective paged by root session", () => {
  it("holds every case the backend fixture requires, and no other", () => {
    expect([...fixture.cases.map((c) => c.name)].sort()).toEqual([...fixture.requiredNames].sort());
  });

  for (const testCase of fixture.cases) {
    for (const viewer of VIEWERS) {
      it(`${testCase.name} (${viewer})`, () => {
        const rows = wireRows(testCase, viewer);
        const roots = testCase.expectedRoots[viewer];

        // Over every page at once, the fold keeps exactly the server's roots.
        expect(foldRoots(rows), testCase.why).toEqual(roots);

        for (const size of sizes(roots.length)) {
          const served = pages(rows, roots, size);
          const override = testCase.expectedPageFold?.[viewer]?.[String(size)];
          served.forEach((page, index) => {
            const want = override?.[index] ?? page.map((row) => row.transcript.id).filter((id) => roots.includes(id));
            expect(foldRoots(page), `${testCase.name} (${viewer}) page size ${size}, page ${index + 1}`).toEqual(want);
          });
        }
      });
    }
  }
});

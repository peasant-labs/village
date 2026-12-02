import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { parse } from "yaml";
import { testdataPath } from "@/test/testdataPath";
import { ApiError } from "../api";
import {
  classifyContributionReadError,
  ContributionDeploymentError,
  decodeContributionPage,
  decodeContributionProjects,
  decodeContributionSnapshot,
  ContributionRead,
  ContributionReadFailureKind,
} from "./contributionReads";
import { DECODE_ACCEPTED, expandContributionTokens, GROUP_ID, projectHashOf } from "../contribute/testTokens";

interface DecodeCase {
  name: string;
  read: ContributionRead["wire"];
  project?: string;
  body: unknown;
  expect: typeof DECODE_ACCEPTED | { kept: number; unreadable: number } | { deployment: string };
}

interface ClassifyCase {
  name: string;
  read: ContributionRead["wire"];
  status?: number;
  code?: string;
  /** The server's own error message, when the body carried one. */
  error?: string;
  network?: boolean;
  aborted?: boolean;
  kind: string;
}

const fixtures = parse(readFileSync(testdataPath("contribution-reads.yaml"), "utf8")) as {
  decode: DecodeCase[];
  classify: ClassifyCase[];
};

/** The rows a decoded body kept, in the unit its `unreadable` count uses. */
interface DecodedRows {
  kept: number;
  unreadable: number;
}

function decode(testCase: DecodeCase): DecodedRows {
  const body = expandContributionTokens(testCase.body);
  switch (readOf(testCase.read)) {
    case ContributionRead.Page: {
      const page = decodeContributionPage(body, GROUP_ID);
      return { kept: page.items.reduce((sum, item) => sum + 1 + item.helpers.length, 0), unreadable: page.unreadable };
    }
    case ContributionRead.Projects: {
      const page = decodeContributionProjects(body);
      return { kept: page.projects.length, unreadable: page.unreadable };
    }
    case ContributionRead.Snapshot: {
      const snapshot = decodeContributionSnapshot(body, GROUP_ID, projectHashOf(testCase.project ?? ""));
      return { kept: snapshot.records.length, unreadable: snapshot.unreadable };
    }
  }
  throw new Error(`the test does not decode read ${JSON.stringify(testCase.read)}`);
}

function readOf(wire: ContributionRead["wire"]): ContributionRead {
  const read = Object.values(ContributionRead).find((member) => member.wire === wire);
  if (!read) throw new Error(`the fixture names read ${JSON.stringify(wire)}, which is not one of the contribution reads`);
  return read;
}

describe("contribution read decoding", () => {
  it.each(fixtures.decode.map((c) => [c.name, c] as const))("%s", (_name, testCase) => {
    if (testCase.expect === DECODE_ACCEPTED) {
      expect(decode(testCase).unreadable).toBe(0);
      return;
    }
    if (!("deployment" in testCase.expect)) {
      expect(decode(testCase)).toEqual(testCase.expect);
      return;
    }
    const wanted = testCase.expect.deployment;
    let thrown: unknown;
    try {
      decode(testCase);
    } catch (err) {
      thrown = err;
    }
    expect(thrown).toBeInstanceOf(ContributionDeploymentError);
    expect((thrown as Error).message).toContain(wanted);
    expect(classifyContributionReadError(thrown, readOf(testCase.read)).kind).toBe(ContributionReadFailureKind.Deployment);
  });
});

describe("contribution read failure classification", () => {
  it.each(fixtures.classify.map((c) => [c.name, c] as const))("%s", (_name, testCase) => {
    let err: unknown;
    if (testCase.aborted) err = new DOMException("the read was cancelled", "AbortError");
    else if (testCase.network) err = new TypeError("failed to fetch");
    else err = new ApiError(testCase.status ?? 500, "refused", { code: testCase.code, error: testCase.error });
    expect(classifyContributionReadError(err, readOf(testCase.read)).kind).toBe(testCase.kind);
  });
});

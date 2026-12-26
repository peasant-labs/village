import { describe, expect, it } from "vitest";
import { AllPageSizes, PageSize } from "@peasant-labs/schema";
import {
  TRANSCRIPT_PAGE_SIZE,
  buildTranscriptListParams,
} from "@/lib/transcriptPageRequest";
import { loadTranscriptPageRequestFixtures } from "@/test/transcriptPageRequestFixtures";

const fixtures = loadTranscriptPageRequestFixtures();

describe("buildTranscriptListParams", () => {
  it("always requests a member of the schema page-size set", () => {
    expect(TRANSCRIPT_PAGE_SIZE).toBe(PageSize.P25);
    expect(AllPageSizes).toContain(TRANSCRIPT_PAGE_SIZE);
  });

  for (const fixture of fixtures.paramBuilds) {
    it(fixture.name, () => {
      expect(buildTranscriptListParams(fixture.filters)).toEqual(fixture.expectedParams);
    });
  }
});

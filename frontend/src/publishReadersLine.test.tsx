import { readFileSync } from "node:fs";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { parse } from "yaml";
import type { VillageCollectiveAcceptanceMode, VillageCollectiveDataAccess } from "@peasant-labs/schema";
import ConfirmContributeDialog from "@/components/transcript/ConfirmContributeDialog";
import { ConfirmContributeTestId } from "@/components/transcript/confirmContributeTestId";
import { assertNamesMatch } from "@/test/fixtureAssertions";
import { testdataPath } from "@/test/testdataPath";

type ReadersCase = {
  name: string;
  data_access: VillageCollectiveDataAccess;
  acceptance_mode: VillageCollectiveAcceptanceMode;
  transcripts: number;
  says: string;
};

const { cases } = parse(readFileSync(testdataPath("publish-readers-line.yaml"), "utf8")) as { cases: ReadersCase[] };
assertNamesMatch(
  cases.map((c) => c.name),
  [
    "members-read-one",
    "members-read-many",
    "a-verified-collective-accepts-at-once",
    "contributors-read-too",
    "anyone-reads-a-public-collective",
    "owners-review-one-before-members-read",
    "owners-review-many-before-members-read",
    "owners-review-before-contributors-read",
    "owners-review-before-anyone-reads",
  ],
  "publish-readers-line cases",
);

afterEach(cleanup);

// With nobody signed in yet the collective's people are not read, so this is
// what the two policies say. publishReadersPeople.test.tsx covers the people.
describe("who the publish confirm says can read", () => {
  for (const c of cases) {
    it(c.name, () => {
      render(
        <QueryClientProvider client={new QueryClient()}>
          <ConfirmContributeDialog
            open
            onClose={() => {}}
            onConfirm={() => {}}
            transcripts={Array.from({ length: c.transcripts }, (_, i) => ({ id: `t${i}`, title: `session ${i}`, privateNow: true }))}
            collective={{ id: "lab-1", name: "lab", dataAccess: c.data_access, acceptanceMode: c.acceptance_mode }}
          />
        </QueryClientProvider>,
      );
      expect(screen.getByTestId(ConfirmContributeTestId.Readers.wire)).toHaveTextContent(new RegExp(`^${c.says.replaceAll(".", "\\.")}$`));
    });
  }
});

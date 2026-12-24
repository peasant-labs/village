import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { buildContributeTree } from "@/lib/contribute/tree";
import {
  caseByName,
  loadGroupsContributeTreeFixtures,
  toContributableTranscript,
} from "@/test/groupsContributeTreeFixtures";
import ContributeTree from "./ContributeTree";
import { ContributeLabel } from "./contributeLabel";
import { ContributeRowTestId } from "./contributeTestId";

const cases = loadGroupsContributeTreeFixtures();
const ignore = () => {};

afterEach(cleanup);

describe("a session row of the contribute tree", () => {
  it("tells a private submission apart and links to it", () => {
    const c = caseByName(cases, "tree", "private_submission_is_told_apart");
    render(
      <ContributeTree
        tree={buildContributeTree(c.rows.map(toContributableTranscript))}
        selection={new Set()}
        onToggleNode={ignore}
        onToggleAll={ignore}
        onPreview={ignore}
        previewId={null}
        layout="sessions"
        filters={{ search: "", harness: null }}
        onFiltersChange={ignore}
        harnessCounts={new Map()}
      />,
    );
    const links = c.expect.privateLinks as Record<string, string>;
    for (const { id } of c.rows) {
      const row = screen.getByTestId(ContributeRowTestId.session(id));
      const mark = within(row).queryByText(ContributeLabel.AlreadyContributed.wire);
      expect(mark !== null, `${id} says already here`).toBe((c.expect.alreadyHere as string[]).includes(id));
      const link = within(row).queryByRole("link");
      expect(link?.textContent, `${id} says it is private`).toBe(links[id]);
      if (link) expect(link).toHaveAttribute("href", `/transcripts/${id}`);
    }
  });
});

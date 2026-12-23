import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { parse } from "yaml";
import TranscriptHeaderActions from "@/components/transcript/TranscriptHeaderActions";
import { TranscriptHeaderActionsLabel } from "@/components/transcript/transcriptHeaderActionsNames";
import { assertNamesMatch } from "@/test/fixtureAssertions";

const fixture = parse(readFileSync(resolve(process.cwd(), "src/testdata/transcript-copy-feedback.yaml"), "utf8")) as {
  url: string;
  cases: Array<{ name: string; reject: boolean; notifies: boolean }>;
};
assertNamesMatch(fixture.cases.map((c) => c.name), ["accepted-copy-calls-success", "rejected-copy-does-not-call-success"], "transcript-copy-feedback cases");

afterEach(() => { cleanup(); Reflect.deleteProperty(navigator, "clipboard"); });

describe("transcript copy success boundary", () => {
  for (const c of fixture.cases) {
    it(c.name, async () => {
      const writeText = vi.fn(async () => { if (c.reject) throw new Error("permission denied"); });
      Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
      const onCopied = vi.fn();
      const onCopyFailed = vi.fn();
      const noop = () => {};
      render(<TranscriptHeaderActions url={fixture.url} onCopied={onCopied} onCopyFailed={onCopyFailed} onDownloadMarkdown={noop} onDownloadJSON={noop} onDownloadJSONL={noop} />);
      fireEvent.click(screen.getByRole("button", { name: TranscriptHeaderActionsLabel.More.wire }));
      await act(async () => { fireEvent.click(screen.getByRole("menuitem", { name: TranscriptHeaderActionsLabel.CopyLink.wire })); });
      await waitFor(() => expect(writeText).toHaveBeenCalledWith(fixture.url));
      await waitFor(() => expect(onCopied).toHaveBeenCalledTimes(c.notifies ? 1 : 0));
      expect(onCopyFailed).toHaveBeenCalledTimes(c.notifies ? 0 : 1);
    });
  }
});

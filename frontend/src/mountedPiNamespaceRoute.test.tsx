import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { parseDocument } from "yaml";
import { fireEvent, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { NativeMetadataKind } from "@peasant-labs/schema";
import {
  installMountedRouteTeardown,
  installRESTFixture,
  renderProductionRoute,
  type MountedRouteTranscriptMetadata,
} from "@/test/mountedProductionRoute";

interface PiRouteFixture {
  name: string;
  content: string;
  capabilities: string[];
}

function loadPiRouteFixture(): PiRouteFixture {
  const path = resolve(process.cwd(), "../backend/internal/handler/testdata/observed_model_preservation/pi.yaml");
  const document = parseDocument(readFileSync(path, "utf8"), { uniqueKeys: true });
  if (document.errors.length > 0) throw document.errors[0];
  const cases = document.toJS()?.cases;
  if (!Array.isArray(cases)) throw new Error("Mounted Pi route fixture requires a cases array");
  const matches = cases.filter((entry) => entry?.name === "pi_all_metadata_and_usage_owners");
  if (matches.length !== 1 || typeof matches[0].content !== "string" || !Array.isArray(matches[0].capabilities)) {
    throw new Error("Mounted Pi route fixture requires exactly one complete named public-content case");
  }
  return matches[0] as PiRouteFixture;
}

installMountedRouteTeardown();

describe("mounted production transcript route with published Pi presentation", () => {
  it("renders separate namespace, name, error, usage, context and image evidence", async () => {
    const fixture = loadPiRouteFixture();
    const detail = JSON.parse(fixture.content).sessionDetail;
    const transcriptID = "pi-published-fairtrade";
    const metadata: MountedRouteTranscriptMetadata = {
      transcript: {
        id: transcriptID,
        local_id: detail.id,
        model_provider: "pi",
        visibility: "public",
        title: "Pi contract fixture",
        description: "Synthetic mounted production-route fixture.",
        project_name: "village",
      },
      owner: { id: "fixture-owner" },
      enriched_shares: [],
    };
    const fetchMock = installRESTFixture(transcriptID, metadata, detail, "mounted Pi namespace route");

    await renderProductionRoute(transcriptID);
    // The released design system hides non-boundary system entries by default
    // while keeping compaction boundaries visible, so the mounted trace counts
    // conversation turns plus compaction boundaries and keeps recorded system
    // context out of the reading pane until the reader enables the category.
    const compactionTurnIndices = new Set(
      (detail.nativeMetadata ?? [])
        .filter((entry: { kind?: string; attachment?: { turnIndex?: number } }) =>
          entry.kind === NativeMetadataKind.PiCompactionDetails && typeof entry.attachment?.turnIndex === "number")
        .map((entry: { attachment: { turnIndex: number } }) => entry.attachment.turnIndex),
    );
    const defaultVisibleTurns = detail.turns.filter(
      (turn: { role: string; index: number }) => turn.role !== "system" || compactionTurnIndices.has(turn.index),
    );
    await waitFor(() => expect(document.querySelectorAll(".txn-turnwrap")).toHaveLength(defaultVisibleTurns.length));
    expect(document.querySelectorAll("[data-compaction]")).toHaveLength(compactionTurnIndices.size);
    expect(document.body.textContent).not.toContain("visible context [image omitted]");

    // The ledger opens a turn's work from its summary line; the rows live inside.
    const workToggle = document.querySelector<HTMLElement>(".txn-work-toggle");
    if (workToggle) fireEvent.click(workToggle);
    await waitFor(() => expect(document.querySelector(".txn-tc-head")).not.toBeNull());

    const tool = document.querySelector<HTMLElement>(".txn-tc-head");
    expect(tool?.textContent).toContain("Extension.Tools");
    expect(tool?.textContent).toContain("inspect");
    expect(tool?.textContent).not.toContain("Extension.Tools.inspect");
    if (tool == null) throw new Error("Mounted Pi route did not render its canonical tool disclosure");
    fireEvent.click(tool);
    await waitFor(() => expect(document.body.textContent).toContain("error [image omitted]"));
    expect(document.body.textContent).toContain("error [image omitted]");
    expect(document.body.textContent).toContain("recorded harness estimate");
    expect(fixture.capabilities).toContain("tool_namespace_v1");
    const requested = fetchMock.mock.calls.map(([input]) => String(input));
    expect(requested.some((url) => url.endsWith(`/transcripts/${transcriptID}`))).toBe(true);
    expect(requested.some((url) => url.endsWith(`/transcripts/${transcriptID}/content`))).toBe(true);
  });
});

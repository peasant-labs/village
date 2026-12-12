// @vitest-environment node
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { createElement, type ReactElement } from "react";
import YAML from "yaml";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ShareCardData } from "@peasant-labs/fairtrade/share";

/* The guard for GHSA-wx4j-mvgx-mqwp. next bundles its own satori, so no
   dependency update reaches it; these cases prove the bundled copy carries the
   hardened serializer, and that crafted transcript text draws as the card. */

// The data cache exists only inside a running Next server.
vi.mock("next/cache", () => ({
  unstable_cache: <T,>(fn: () => Promise<T>) => fn,
}));

vi.mock("./loadShareCard", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./loadShareCard")>();
  return { ...actual, loadShareCard: vi.fn(actual.loadShareCard) };
});

interface SerializerGuard {
  name: string;
  styleProperty?: string;
  svgAttribute?: string;
  error: string;
}
type HostileCard = { name: string } & Partial<Pick<ShareCardData, "title" | "chip" | "firstPrompt" | "firstPromptIsTitle">>;

const SERIALIZER_CASES = new URL("../../../testdata/share-card/serializer-cases.yaml", import.meta.url);
const fixture = YAML.parse(readFileSync(SERIALIZER_CASES, "utf8")) as {
  serializerGuards: SerializerGuard[];
  hostileCards: HostileCard[];
};

const REQUIRED_GUARDS = ["internal-style-field", "attribute-name-breakout"];
const REQUIRED_CARDS = ["markup-in-the-first-prompt", "attribute-breakout-in-the-first-prompt", "entities-in-the-title", "markup-in-the-chip"];

const BASE: ShareCardData = {
  title: "rewrite billing retries",
  harness: "claude-code",
  brand: "claude",
  chip: "Claude Code (Opus 5.5)",
  firstPrompt: "rewrite billing retries with exponential backoff",
  firstPromptIsTitle: false,
  figures: { prompts: 6, tokens: 84000 },
};

/** The node a guard case draws: a crafted style property name or inline <svg> attribute name. */
function guardNode(c: SerializerGuard): ReactElement {
  if (c.styleProperty !== undefined) {
    return createElement("div", { style: { display: "flex", width: 10, height: 10, [c.styleProperty]: 1 } });
  }
  if (c.svgAttribute === undefined) throw new Error(`${c.name}: a guard names a styleProperty or an svgAttribute`);
  return createElement(
    "div",
    { style: { display: "flex" } },
    createElement("svg", { width: 10, height: 10, viewBox: "0 0 10 10", [c.svgAttribute]: "1" }, createElement("path", { d: "M0 0h10v10H0z" })),
  );
}

/** Requests that left for the network, not next/og's own data: URLs. */
const network: string[] = [];

describe("share image: GHSA-wx4j-mvgx-mqwp", () => {
  beforeEach(() => {
    network.length = 0;
    const realFetch = globalThis.fetch;
    vi.stubGlobal("fetch", vi.fn((url: RequestInfo | URL, init?: RequestInit) => {
      const href = url instanceof Request ? url.url : String(url);
      if (href.startsWith("data:")) return realFetch(url, init);
      network.push(href);
      return Promise.reject(new Error(`unexpected request to ${href}`));
    }));
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("has every required case", () => {
    expect(fixture.serializerGuards.map((c) => c.name)).toEqual(expect.arrayContaining(REQUIRED_GUARDS));
    expect(fixture.hostileCards.map((c) => c.name)).toEqual(expect.arrayContaining(REQUIRED_CARDS));
  });

  for (const c of fixture.serializerGuards) {
    it(`the bundled serializer refuses: ${c.name}`, async () => {
      vi.spyOn(console, "error").mockImplementation(() => {});
      const { ImageResponse } = await import("next/og");
      const response = new ImageResponse(guardNode(c), { width: 10, height: 10 });
      await expect(response.arrayBuffer()).rejects.toThrow(c.error);
    }, 20_000);
  }

  for (const c of fixture.hostileCards) {
    it(`draws the card: ${c.name}`, async () => {
      const failures = vi.spyOn(console, "error").mockImplementation(() => {});
      vi.resetModules();
      const loader = await import("./loadShareCard");
      const { name, ...fields } = c;
      vi.mocked(loader.loadShareCard).mockResolvedValue({ ...BASE, ...fields });
      const { shareCardImage } = await import("./shareCardImage");

      const response = await shareCardImage(Promise.resolve({ id: "7f1d2c3b" }), 630);
      const bytes = Buffer.from(await response.arrayBuffer());

      expect(response.headers.get("content-type")).toBe("image/png");
      expect(bytes.subarray(1, 4).toString("ascii")).toBe("PNG");
      expect({ width: bytes.readUInt32BE(16), height: bytes.readUInt32BE(20) }).toEqual({ width: 1200, height: 630 });
      // a render that failed would log and serve the fallback card
      expect(failures).not.toHaveBeenCalled();
      expect(network).toEqual([]);
      if (process.env.SHARE_CARD_CAPTURE_DIR) {
        mkdirSync(process.env.SHARE_CARD_CAPTURE_DIR, { recursive: true });
        writeFileSync(join(process.env.SHARE_CARD_CAPTURE_DIR, `${name}.png`), bytes);
      }
    }, 20_000);
  }
});

import { readdirSync, readFileSync } from "node:fs";
import { join, relative, resolve, sep } from "node:path";
import { describe, expect, it } from "vitest";
import { loadFairtradeDisabledButtonsFixtures } from "@/test/fairtradeDisabledButtonsFixtures";

/**
 * A disabled button takes fairtrade's disabled state (an --ink-4 label, no fade,
 * a neutral fill on the primary) only when it is fairtrade's `Button` or carries
 * its `.btn` classes. A Tailwind fade such as `disabled:opacity-50` on a
 * hand-rolled button keeps the variant's own colours at half strength instead,
 * so the guard refuses the fade anywhere in production source.
 */
const FADE = /(?<![\w-])(?:aria-|group-)?disabled:!?opacity-/;

const fixtures = loadFairtradeDisabledButtonsFixtures();
const SOURCE_ROOT = resolve(process.cwd(), "src");

/** Every production file under `src`: tests, test support and fixtures are
 *  left out, because they spell the refused class on purpose. */
function productionSourceFiles(dir: string, found: string[] = []): string[] {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = join(dir, entry.name);
    if (entry.isDirectory()) {
      if (entry.name === "test" || entry.name === "testdata") continue;
      productionSourceFiles(full, found);
      continue;
    }
    if (!/\.(tsx?|css)$/.test(entry.name)) continue;
    if (/\.(test|spec|stories|type-test)\.tsx?$/.test(entry.name)) continue;
    found.push(full);
  }
  return found;
}

function posix(path: string): string {
  return path.split(sep).join("/");
}

describe("no disabled button fades instead of taking fairtrade's disabled state", () => {
  it.each(fixtures.refused)("refuses $name", ({ classes }) => {
    expect(FADE.test(classes)).toBe(true);
  });

  it.each(fixtures.allowed)("accepts $name", ({ classes }) => {
    expect(FADE.test(classes)).toBe(false);
  });

  const files = productionSourceFiles(SOURCE_ROOT);

  it("walks the production source the fade was removed from", () => {
    const walked = new Set(files.map((file) => posix(relative(process.cwd(), file))));
    for (const path of fixtures.walked) expect(walked, `${path} must be in the walk`).toContain(path);
  });

  it("finds the fade in no production file", () => {
    const offenders = files.flatMap((file) =>
      readFileSync(file, "utf8")
        .split("\n")
        .flatMap((line, index) =>
          FADE.test(line) ? [`${posix(relative(process.cwd(), file))}:${index + 1}: ${line.trim()}`] : [],
        ),
    );
    expect(
      offenders,
      "use fairtrade's Button (or its .btn classes) so a disabled button takes fairtrade's disabled state; do not fade it",
    ).toEqual([]);
  });
});

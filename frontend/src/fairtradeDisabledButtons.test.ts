import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { loadFairtradeDisabledButtonsFixtures } from "@/test/fairtradeDisabledButtonsFixtures";
import { productionSourceFiles, sourcePath } from "@/test/productionSource";

/**
 * A disabled button takes fairtrade's disabled state (an --ink-disabled label, no fade,
 * a neutral fill on the primary) only when it is fairtrade's `Button` or carries
 * its `.btn` classes. A Tailwind fade such as `disabled:opacity-50` on a
 * hand-rolled button keeps the variant's own colours at half strength instead,
 * so this guard refuses a Tailwind opacity utility behind any disabled-state
 * variant, wherever the class text is written (JSX, `cn()` arguments, `@apply`).
 *
 * It reads class text, not CSS rules: a stylesheet rule such as
 * `.x:disabled { opacity: .5 }` is caught by the computed-style journey
 * assertion (`scripts/journey/lib/disabled-button.mjs`), on the pages whose
 * journeys call it. A comma inside an arbitrary variant ends a token, so
 * `[&:is(:disabled,…)]:opacity-50` is not read as one class.
 */

/** Splits class text into tokens: whitespace, quotes, commas and semicolons
 *  end a token, so `cn()` arguments and `@apply` lines read like markup. */
const TOKEN_BOUNDARY = /[\s"'`,;]+/;

/** A token's variant chain and its utility, split on the `:` outside brackets,
 *  so an arbitrary variant such as `[&:disabled]` stays one variant. */
function variantChain(token: string): { variants: string[]; utility: string } {
  const parts: string[] = [];
  let depth = 0;
  let current = "";
  for (const character of token) {
    if (character === "[") depth += 1;
    if (character === "]") depth -= 1;
    if (character === ":" && depth === 0) {
      parts.push(current);
      current = "";
      continue;
    }
    current += character;
  }
  return { variants: parts, utility: current };
}

/** A variant that applies while the element, the group it sits in, or an
 *  element it contains is disabled: `disabled`, `aria-disabled`,
 *  `group-disabled/row`, `in-disabled`, `[&:disabled]`, `data-[disabled]`,
 *  `not-enabled`. `peer-*` is left out: it styles the sibling of a disabled
 *  input, not a button. */
function isDisabledVariant(variant: string): boolean {
  if (variant.startsWith("peer-")) return false;
  return variant.includes("disabled") || variant === "not-enabled";
}

/** An opacity utility (`opacity-50`, `!opacity-50`, `opacity-50!`) or an
 *  arbitrary opacity property (`[opacity:.5]`). */
function isOpacityUtility(utility: string): boolean {
  const bare = utility.replace(/^!/, "");
  return bare.startsWith("opacity-") || bare.startsWith("[opacity:");
}

/** The tokens in `text` that fade an element while it is disabled. */
function disabledFades(text: string): string[] {
  return text.split(TOKEN_BOUNDARY).filter((token) => {
    const { variants, utility } = variantChain(token);
    return isOpacityUtility(utility) && variants.some(isDisabledVariant);
  });
}

const fixtures = loadFairtradeDisabledButtonsFixtures();

describe("no disabled button fades instead of taking fairtrade's disabled state", () => {
  it.each(fixtures.refused)("refuses $name", ({ classes }) => {
    expect(disabledFades(classes)).not.toEqual([]);
  });

  it.each(fixtures.allowed)("accepts $name", ({ classes }) => {
    expect(disabledFades(classes)).toEqual([]);
  });

  const files = productionSourceFiles(/\.(?:[cm]?[jt]sx?|css)$/);

  it("walks the production source the fade was removed from", () => {
    const walked = new Set(files.map(sourcePath));
    for (const path of fixtures.walked) expect(walked, `${path} must be in the walk`).toContain(path);
  });

  it("finds the fade in no production file", () => {
    const offenders = files.flatMap((file) =>
      readFileSync(file, "utf8")
        .split("\n")
        .flatMap((line, index) =>
          disabledFades(line).length > 0 ? [`${sourcePath(file)}:${index + 1}: ${line.trim()}`] : [],
        ),
    );
    expect(
      offenders,
      "use fairtrade's Button (or its .btn classes) so a disabled button takes fairtrade's disabled state; do not fade it",
    ).toEqual([]);
  });
});

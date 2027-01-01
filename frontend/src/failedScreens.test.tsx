import { readFileSync } from "node:fs";
import type { ComponentType } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { parse } from "yaml";
import RouteError from "@/app/error";
import GlobalError from "@/app/global-error";
import { assertExactKeys, assertNamesMatch } from "@/test/fixtureAssertions";
import { testdataPath } from "@/test/testdataPath";

// the build makes the fonts; here they only need a class name
vi.mock("next/font/local", () => ({ default: () => ({ variable: "font" }) }));

type FailedScreen = { name: string; reason: string };

const SCREENS: Record<string, ComponentType<{ error: Error; reset: () => void }>> = {
  "a page that failed": RouteError,
  "the whole app failed": GlobalError,
};
const TRY_AGAIN = "try again";

afterEach(() => { document.body.innerHTML = ""; });

function loadFailedScreens(): FailedScreen[] {
  const raw = parse(readFileSync(testdataPath("failed-screens.yaml"), "utf8"), { strict: true });
  assertExactKeys(raw, ["screens"], "failed screens");
  for (const row of raw.screens) assertExactKeys(row, ["name", "reason"], "failed screen");
  assertNamesMatch(raw.screens.map((row: FailedScreen) => row.name), Object.keys(SCREENS), "failed screens");
  return raw.screens;
}

for (const row of loadFailedScreens()) {
  it(`${row.name}: the second try is offered once`, () => {
    const Screen = SCREENS[row.name];
    // one of these screens is a whole document, so it is read from its markup
    const markup = renderToStaticMarkup(<Screen error={new Error("internal detail")} reset={() => {}} />);
    document.body.innerHTML = new DOMParser().parseFromString(markup, "text/html").body.innerHTML;
    expect(screen.getByText(row.reason)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: TRY_AGAIN })).toBeInTheDocument();
    expect(document.body.textContent?.split(TRY_AGAIN)).toHaveLength(2);
    expect(document.body.textContent).not.toContain("internal detail");
  });
}

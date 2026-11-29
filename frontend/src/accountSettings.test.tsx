import { readdirSync, readFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { userPromptSettingsKey } from "@/lib/queries/pulls";
import {
  installSettingsRouteREST,
  installSettingsRouteTeardown,
  renderHeader,
  renderSettingsRoute,
} from "@/test/mountedSettingsRoute";
import { SETTINGS_VIEWER, loadAccountSettingsFixtures, type SettingsCase } from "@/test/accountSettingsFixtures";

// Mounts the REAL `/settings` route. Every assertion is on what lands in the
// DOM and on the writes the page actually sends, so a regression cannot hide
// behind a hook that was never called.

const routePush = vi.hoisted(() => vi.fn());
vi.mock("next/navigation", () => ({
  useRouter: () => ({ push: routePush, replace: vi.fn() }),
  usePathname: () => "/settings",
  useSearchParams: () => new URLSearchParams(),
}));

const { cases } = loadAccountSettingsFixtures();

installSettingsRouteTeardown();

beforeEach(() => {
  // "last used" is an age, so the clock is frozen where the corpus says it is.
  // Only Date is faked: the page's requests still resolve on real timers.
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-09-30T12:00:00Z"));
});

function text(el: Element | null | undefined): string {
  return (el?.textContent ?? "").replace(/\s+/g, " ").trim();
}

function row(testId: string): HTMLElement {
  return screen.getByTestId(testId);
}

/** Every alert the page is announcing, in document order. */
function alerts(): string[] {
  return [...screen.getByTestId("settings-page").querySelectorAll('[role="alert"]')].map(text);
}

// act_ performs the case's action and reports whether it pressed the
// discoverable switch, so the caller checks the settings caches only then.
async function act_(c: SettingsCase): Promise<boolean> {
  switch (c.action) {
    case "none":
      return false;
    case "change-handle": {
      await act(async () => {
        fireEvent.click(screen.getByRole("button", { name: "edit handle" }));
      });
      const field = screen.getByRole("textbox", { name: "handle" });
      await act(async () => {
        fireEvent.change(field, { target: { value: c.handleTo } });
      });
      await act(async () => {
        fireEvent.click(within(row("settings-handle")).getByRole("button", { name: "save" }));
      });
      return false;
    }
    case "toggle-discoverable":
      await act(async () => {
        fireEvent.click(screen.getByRole("switch", { name: "discoverable profile" }));
      });
      return true;
    case "sign-out-everywhere":
    case "delete-account": {
      const scope = within(row(c.action === "delete-account" ? "settings-delete" : "settings-peasant"));
      const label = c.action === "delete-account" ? "delete account" : "sign out everywhere";
      // The first press only asks: nothing is sent until the person confirms.
      await act(async () => {
        fireEvent.click(scope.getByRole("button", { name: label }));
      });
      expect(scope.getByRole("group", { name: `${label}?` })).toBeInTheDocument();
      await act(async () => {
        fireEvent.click(scope.getByRole("button", { name: c.confirm ? "yes" : "cancel" }));
      });
      if (!c.confirm) {
        // Cancel puts the button back and asks nothing.
        expect(scope.getByRole("button", { name: label })).toBeInTheDocument();
      }
      return false;
    }
  }
}

describe("mounted settings route", () => {
  for (const c of cases) {
    it(c.name, async () => {
      const backend = installSettingsRouteREST(c);
      const client = await renderSettingsRoute();
      await screen.findByTestId("settings-page");
      // The connection row has read the keys before anything is pressed.
      await waitFor(() =>
        expect(text(row("settings-peasant"))).not.toContain("checking where peasant is signed in"),
      );
      const settingsKey = userPromptSettingsKey(SETTINGS_VIEWER);
      await waitFor(() => expect(client.getQueryData(settingsKey)).toBeDefined());
      client.setQueryData(["transcripts"], []);
      client.setQueryData(["group"], {});
      const meReadsBefore = backend.meReads;

      const pressedSwitch = await act_(c);

      // Every write the page sent, in order, and nothing more.
      await waitFor(() => expect(backend.writes).toEqual(c.expectWrites));

      if (pressedSwitch) {
        await waitFor(() => {
          expect(client.getQueryData(settingsKey)).toMatchObject({ is_discoverable: c.expectDiscoverable });
          expect(client.getQueryData(["me"])).toMatchObject({ is_discoverable: c.expectDiscoverable });
        });
        // The switch moved only when the write succeeded.
        if (c.expectDiscoverable !== c.discoverable) {
          await waitFor(() => expect(backend.meReads).toBeGreaterThan(meReadsBefore));
          expect(client.getQueryState(["transcripts"])?.isInvalidated).toBe(true);
          expect(client.getQueryState(["group"])?.isInvalidated).toBe(true);
        } else {
          expect(client.getQueryState(["transcripts"])?.isInvalidated).toBe(false);
          expect(client.getQueryState(["group"])?.isInvalidated).toBe(false);
        }
      }

      await waitFor(() =>
        expect(text(row("settings-handle").querySelector(".srow-text-value"))).toBe(c.expectHandle),
      );
      await waitFor(() =>
        expect(
          screen.getByRole("switch", { name: "discoverable profile" }).getAttribute("aria-checked"),
        ).toBe(String(c.expectDiscoverable)),
      );

      await waitFor(() =>
        expect(text(row("settings-peasant").querySelector(".srow-label"))).toBe(c.expectPeasant),
      );
      const help = text(row("settings-peasant").querySelector(".srow-help"));
      // The row states where peasant is signed in; it gives no terminal command.
      expect(row("settings-peasant").textContent).not.toContain("peasant village login");
      if (c.expectLastUsed === null) {
        expect(help).not.toContain("last used");
      } else {
        expect(help).toContain(`last used ${c.expectLastUsed}`);
      }
      // A button that signs peasant out is offered exactly when it is signed in
      // somewhere.
      expect(
        within(row("settings-peasant")).queryByRole("button", { name: "sign out everywhere" }) !== null,
      ).toBe(c.expectPeasant !== "peasant is not signed in on any computer");

      await waitFor(() => expect(alerts()).toEqual(c.expectAlert === null ? [] : [c.expectAlert]));
    });
  }

  it("names the account peasant signs in with and signs it out", async () => {
    const backend = installSettingsRouteREST(cases[0]);
    await renderSettingsRoute();
    const account = await screen.findByTestId("settings-sign-in-account");
    expect(text(account.querySelector(".srow-label"))).toBe("signed in with github as alice-dev");
    await act(async () => {
      fireEvent.click(within(account).getByRole("button", { name: "sign out" }));
    });
    await waitFor(() => expect(backend.writes).toEqual(["POST /auth/logout"]));
  });
});

describe("the settings page's frame", () => {
  it("asks a signed-out visitor to sign in and come back to settings", async () => {
    const backend = installSettingsRouteREST(cases[0], undefined, { signedOut: true });
    await renderSettingsRoute();
    const signIn = await screen.findByTestId("settings-sign-in");
    expect(text(signIn)).toBe("sign in");
    // Signing in returns to this page, never to the root.
    expect(signIn.getAttribute("href")).toBe(`/login?next=${encodeURIComponent("/settings")}`);
    expect(screen.queryByTestId("settings-page")).toBeNull();
    expect(backend.writes).toEqual([]);
  });

  it("lists every section in fairtrade's section bar, each leading to its own anchor", async () => {
    installSettingsRouteREST(cases[0]);
    await renderSettingsRoute();
    const nav = await screen.findByRole("navigation", { name: "settings sections" });
    // The page and its section headings stand alone, with no explaining line.
    expect(document.querySelector(".on-lede, .on-acct-desc")).toBeNull();
    const links = within(nav).getAllByRole("link");
    expect(links.map((link) => text(link))).toEqual([
      "profile",
      "organizations",
      "pull requests",
      "email",
      "connections",
      "danger zone",
    ]);
    // Each anchor names a section on the page: one of fairtrade's setting
    // group cards, open, its summary in the same words.
    for (const link of links) {
      const id = link.getAttribute("href")!.replace(/^#/, "");
      const section = document.getElementById(id);
      expect(section, `${id} is a section on the page`).not.toBeNull();
      expect(section!.matches("details.srow-group[open]"), `${id} is an open setting group`).toBe(true);
      expect(text(section!.querySelector(".srow-summary-label"))).toBe(text(link));
    }
    // The first section is the one marked until the reader moves: a place on
    // this page, so its anchor is the current location.
    expect(links[0].getAttribute("aria-current")).toBe("location");
  });
});

describe("the account menu", () => {
  it("leads to the settings route", async () => {
    installSettingsRouteREST(cases[0]);
    await renderHeader();
    // fairtrade's account row is the menu's trigger, named by the handle.
    const trigger = await screen.findByRole("button", { name: `@${SETTINGS_VIEWER}` });
    await act(async () => {
      fireEvent.click(trigger);
    });
    fireEvent.click(screen.getByRole("menuitem", { name: "settings" }));
    expect(routePush).toHaveBeenCalledWith("/settings");
  });
});

function walkSourceFiles(dir: string): string[] {
  const files: string[] = [];
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = join(dir, entry.name);
    if (entry.isDirectory()) {
      files.push(...walkSourceFiles(full));
    } else if (/\.(ts|tsx|js|jsx|mjs)$/.test(entry.name)) {
      files.push(full);
    }
  }
  return files;
}

describe("deprecated auth settings route guard", () => {
  it("has no frontend source or script call site for the deprecated auth settings path", () => {
    const deprecatedPath = ["", "auth", "me", "settings"].join("/");
    const roots = [resolve(process.cwd(), "src"), resolve(process.cwd(), "scripts")];
    const offenders = roots
      .flatMap(walkSourceFiles)
      .filter((file) => readFileSync(file, "utf8").includes(deprecatedPath));
    expect(offenders).toEqual([]);
  });
});

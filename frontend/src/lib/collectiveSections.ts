/**
 * Which part of a collective a page shows: the tab on `/collectives/{id}`
 * (`?tab=`) and the section on `/collectives/{id}/settings` (`?section=`).
 *
 * Both are read from the address so a link (the sidebar, a notification, the
 * GitHub App install return) can open the right one, and an unknown or
 * unavailable value falls back to the first, never to an empty page.
 */
import { closed } from "@peasant-labs/fairtrade/closed-value";

// ── the collective page's tabs ───────────────────────────────────────────────

export type CollectiveTabId = "transcripts" | "members" | "stats";

/** The query parameter that names the open tab. */
export const TAB_PARAM = "tab";

export interface CollectiveTabDef {
  id: CollectiveTabId;
  label: string;
}

/** Every tab, in the order the page draws them. */
export const COLLECTIVE_TABS: readonly CollectiveTabDef[] = [
  { id: "transcripts", label: "transcripts" },
  { id: "members", label: "members" },
  { id: "stats", label: "stats" },
];

/**
 * The tabs a viewer is offered. The stats are for the people who can read the
 * collective's transcripts (`can_read`).
 */
export function collectiveTabsFor(viewer: { canRead: boolean }): CollectiveTabDef[] {
  return COLLECTIVE_TABS.filter((tab) => tab.id !== "stats" || viewer.canRead);
}

/**
 * Tab names an older link can still carry. What they opened now lives behind
 * the review page and the "repositories" menu entry, and the page takes such a
 * link there.
 */
export const FormerCollectiveTab = {
  Waiting: closed("waiting", "the transcripts waiting for the owner's approval"),
  Repositories: closed("repositories", "the collective's linked repositories"),
} as const;

export type FormerCollectiveTabType = (typeof FormerCollectiveTab)[keyof typeof FormerCollectiveTab];

/** The former tab the address asks for, or null. */
export function formerCollectiveTabFrom(param: string | null): FormerCollectiveTabType | null {
  return Object.values(FormerCollectiveTab).find((tab) => tab.wire === param) ?? null;
}

/** The tab the address asks for, when it is one this viewer is offered; else the first. */
export function collectiveTabFrom(param: string | null, offered: readonly CollectiveTabDef[]): CollectiveTabId {
  const found = offered.find((tab) => tab.id === param);
  return found ? found.id : offered[0]?.id ?? "transcripts";
}

// ── the settings page's sections ─────────────────────────────────────────────

export type SettingsSectionId = "general" | "access" | "members" | "github" | "pull-requests" | "danger";

/** The query parameter that names the open section. */
export const SECTION_PARAM = "section";

/** The query the GitHub App install handshake returns to the settings page with. */
export const INSTALLED_PARAM = "github_installed";

export interface SettingsSectionDef {
  id: SettingsSectionId;
  /** The section's name in the section list and its page title. */
  label: string;
}

export const SETTINGS_SECTIONS: readonly SettingsSectionDef[] = [
  { id: "general", label: "general" },
  { id: "access", label: "access" },
  { id: "members", label: "members" },
  { id: "github", label: "github" },
  { id: "pull-requests", label: "pull requests" },
  { id: "danger", label: "danger zone" },
];

/**
 * The section the address asks for. The install handshake's return lands on
 * `github`, where the repositories it made available are picked; anything
 * else unknown lands on `general`.
 */
export function settingsSectionFrom(params: { get(name: string): string | null }): SettingsSectionDef {
  if (params.get(INSTALLED_PARAM) === "1") return SETTINGS_SECTIONS.find((s) => s.id === "github")!;
  const asked = params.get(SECTION_PARAM);
  return SETTINGS_SECTIONS.find((s) => s.id === asked) ?? SETTINGS_SECTIONS[0];
}

/** The settings page's address for one section. */
export function settingsSectionHref(collectiveId: string, section: SettingsSectionId): string {
  const base = `/collectives/${collectiveId}/settings`;
  return section === "general" ? base : `${base}?${SECTION_PARAM}=${section}`;
}

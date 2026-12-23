import { closed } from "@peasant-labs/fairtrade/closed-value";

/**
 * What the repositories tab says to a viewer for whom the page does not read
 * the linked repositories (anyone who is not a member). The page made no read,
 * so it never says that nothing is linked.
 */
export const CollectiveRepositoriesLabel = {
  MembersOnly: closed("linked repositories are visible to members", "the repositories tab for a viewer who does not read the links"),
} as const;

/** The repositories tab's test ids. */
export const CollectiveRepositoriesTestId = {
  OrgLine: closed("collective-org-line", "the repositories tab's github org line"),
  MembersOnly: closed("collective-repositories-members-only", "the repositories tab's note for a viewer who does not read the links"),
} as const;

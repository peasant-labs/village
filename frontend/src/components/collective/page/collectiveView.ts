import { closed } from "@peasant-labs/fairtrade/closed-value";

/** Whose transcripts the collective's list shows, apart from one named person. */
export const PublishedBy = {
  Everyone: closed("everyone", "everyone"),
  You: closed("you", "you"),
} as const;

/** One contributor the reader picked, by their public profile. */
export interface PublishedByPerson {
  readonly profileID: string;
  readonly label: string;
}

export type PublishedByChoice = (typeof PublishedBy)[keyof typeof PublishedBy] | PublishedByPerson;

/** The picked person, or null for everyone and for the reader's own list. */
export function pickedPerson(choice: PublishedByChoice): PublishedByPerson | null {
  return "profileID" in choice ? choice : null;
}

/** How the collective's list is grouped. */
export const CollectiveGroupBy = {
  Nothing: closed("nothing", "nothing"),
  Repository: closed("repository", "repository"),
} as const;

export type CollectiveGroupByType = (typeof CollectiveGroupBy)[keyof typeof CollectiveGroupBy];

/** Every way to group, as the menu lists them. */
export const ALL_COLLECTIVE_GROUP_BYS: readonly CollectiveGroupByType[] = Object.freeze([CollectiveGroupBy.Nothing, CollectiveGroupBy.Repository]);

/** The grouping a menu value names; one it does not know groups by nothing. */
export function parseCollectiveGroupBy(wire: string): CollectiveGroupByType {
  return ALL_COLLECTIVE_GROUP_BYS.find((by) => by.wire === wire) ?? CollectiveGroupBy.Nothing;
}

/** What the list shows now. It lives for the visit and is never sent anywhere. */
export interface CollectiveView {
  by: PublishedByChoice;
  groupBy: CollectiveGroupByType;
}

export const DEFAULT_COLLECTIVE_VIEW: CollectiveView = Object.freeze({
  by: PublishedBy.Everyone,
  groupBy: CollectiveGroupBy.Nothing,
});

/** The words on the view button for the current choice. */
export function collectiveViewLabel(view: CollectiveView): string {
  const person = pickedPerson(view.by);
  if (person) return `@${person.label}`;
  if (view.by === PublishedBy.You) return "yours";
  return view.groupBy === CollectiveGroupBy.Repository ? "by repository" : "all";
}

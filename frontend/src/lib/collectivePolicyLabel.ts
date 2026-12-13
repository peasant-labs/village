import { closed } from "@peasant-labs/fairtrade/closed-value";

/**
 * The names of a collective's two policy questions and of its read choices,
 * as the settings page, the new-collective dialog and the policy chips render
 * them. The components render a member's `wire`; the tests query by it.
 *
 * This module imports nothing from the app, so the journey scripts import it
 * directly under Node.
 */
export const CollectivePolicyLabel = {
  WhoCanPublish: closed("who can publish", "the question of who publishes to the collective"),
  WhoCanRead: closed("who can read", "the question of who reads the collective's transcripts"),
  Chips: closed("how this collective works", "the list of the collective's policy chips"),
} as const;

/** The read choices' names, one per `data_access` value, least permissive first. */
export const ReadChoiceLabel = {
  MembersOnly: closed("members", "only members read"),
  Contributors: closed("members and contributors", "members and everyone who publishes read"),
  Public: closed("public", "the public reads, signed in or not"),
} as const;

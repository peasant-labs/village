import { closed } from "@peasant-labs/fairtrade/closed-value";

/**
 * The names of what an owner does to the people of a collective, and what an
 * invited person answers. The components render a member's `wire`; the tests
 * query by it.
 *
 * This module imports nothing from the app, so the journey scripts import it
 * directly under Node.
 */
export const PeopleActionLabel = {
  FindUser: closed("find a github user to invite", "the button that opens the search"),
  InviteDialog: closed("invite someone", "the search dialog's title"),
  UserField: closed("github username", "the search field"),
  Invite: closed("invite", "the button that sends the invitation"),
  Members: closed("members", "the list of the collective's members"),
  Remove: closed("remove", "the word on the button that removes a member, and on its confirmation"),
  Join: closed("join", "the button that confirms accepting an invitation"),
} as const;

/** The search found nobody; the text it looked for follows. */
export const NO_USER_MATCHES = "no github user matches";
/** The search did not answer, so the owner is sent to the field that takes a typed name. */
export const SEARCH_DID_NOT_ANSWER =
  "github didn't answer the search. close this and type the full username instead.";

export const revokeInvitationLabel = (at: string): string => `revoke the invitation to ${at}`;
export const removeMemberLabel = (at: string): string => `remove ${at}`;
export const memberRoleLabel = (at: string): string => `role for ${at}`;
export const acceptInvitationLabel = (collective: string): string => `accept the invitation to ${collective}`;
export const declineInvitationLabel = (collective: string): string => `decline the invitation to ${collective}`;

/** The test ids of the invitation lists. */
export const InvitationTestId = {
  Received: closed("my-invitations", "a person's own invitations"),
  Notice: closed("invitations-notice", "what became of an answer"),
  Sent: closed("settings-invited", "the invitations a collective has sent"),
} as const;

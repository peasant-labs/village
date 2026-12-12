import { closed } from "@peasant-labs/fairtrade/closed-value";

/**
 * The names and test ids of the app frame's signed-out chrome. The components
 * render a member's `wire`; the tests query by it.
 *
 * This module imports nothing from the app, so the journey scripts import it
 * directly under Node.
 */
export const PublicTopBarLabel = {
  SignIn: closed("sign in", "the public bar's link to sign in"),
} as const;

export const AppFrameTestId = {
  LeavingForSignIn: closed("leaving-for-sign-in", "the note shown while a signed-out visitor is sent to log in"),
} as const;

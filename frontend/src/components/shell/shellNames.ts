import { closed } from "@peasant-labs/fairtrade/closed-value";

/**
 * The names and test ids of the app frame's signed-out chrome. The components
 * render a member's `wire`; the tests query by it.
 *
 * This module imports nothing from the app, so the journey scripts import it
 * directly under Node.
 */
export const PublicTopBarLabel = {
  SignIn: closed("log in", "the public bar's link to sign in"),
  Home: closed("village home", "the public bar's link to the product's home"),
  Privacy: closed("privacy", "the public bar's link to the privacy notice"),
} as const;

export const AppFrameTestId = {
  PublicTopBar: closed("public-top-bar", "the bar above a page read signed out"),
  LeavingForSignIn: closed("leaving-for-sign-in", "the note shown while a signed-out visitor is sent to log in"),
} as const;

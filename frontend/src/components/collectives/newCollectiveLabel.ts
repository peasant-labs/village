import { closed } from "@peasant-labs/fairtrade/closed-value";

/**
 * The names of the new-collective dialog and the button that opens it. The
 * components render a member's `wire`; the tests query by it.
 *
 * This module imports nothing from the app, so the journey scripts import it
 * directly under Node.
 */
export const NewCollectiveLabel = {
  Open: closed("new collective", "the button that opens the dialog, and the dialog's title"),
  Name: closed("name", "the collective's name field"),
  Next: closed("next", "the button that moves to the next step"),
  Create: closed("create collective", "the button that creates the collective on the last step"),
} as const;

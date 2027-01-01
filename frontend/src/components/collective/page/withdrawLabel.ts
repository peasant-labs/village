import { closed } from "@peasant-labs/fairtrade/closed-value";

/** The words of taking a transcript back: the action, what it asks, and the
 *  two answers fairtrade's `ConfirmInline` offers. */
export const WithdrawLabel = Object.freeze({
  Action: closed("withdraw", "take a transcript back"),
  Question: closed("withdraw?", "what the first click asks"),
  Yes: closed("yes", "send it"),
  Cancel: closed("cancel", "leave it as it is"),
  Pending: closed("withdraw…", "sent, not answered yet"),
} as const);

import { closed } from "@peasant-labs/fairtrade/closed-value";

/** The one control on a failed load, as the notice and the search box name it.
 *  This module imports nothing from the app, so journeys read it under Node. */
export const RequestFailureLabel = {
  Retry: closed("retry", "asks again for everything that failed"),
  Retrying: closed("retrying", "the same control while the answer is on its way"),
} as const;

import { closed } from "@peasant-labs/fairtrade/closed-value";
import { VillageCollectiveDataAccess } from "@peasant-labs/schema";

/**
 * What a contributor is told before they submit to a collective whose read
 * policy is public. The server opens a submission to every reader only when it
 * was made while the collective was public (migration 058), so the submission
 * is the contributor's consent, and every submit surface says so first. The
 * copy restates that server decision; it decides nothing.
 */
export const PublicReadNotice = {
  /** The line on the contribute page and in the confirmation dialog. */
  Line: closed("anyone can read what you share here, signed in or not.", "the notice before a contributor submits to a public collective"),
  /** The short note beside a public collective in the add-a-collective picker. */
  Note: closed("public: anyone can read what you share here", "the picker's note on a public collective"),
  /** The confirmation dialog's data-access row for a public collective. */
  Axis: closed("readable by anyone, signed in or not", "the confirmation's data-access value for a public collective"),
} as const;

/** The test ids of the notice where a surface has no test-id set of its own. */
export const PublicReadTestId = {
  ContributePicker: closed("contribute-picker-public-read", "the transcript page's contribute picker notice for a public collective"),
} as const;

/** Whether a collective's read policy opens what is submitted to it to every reader. */
export function readsPublicly(dataAccess: VillageCollectiveDataAccess): boolean {
  return dataAccess === VillageCollectiveDataAccess.Public;
}

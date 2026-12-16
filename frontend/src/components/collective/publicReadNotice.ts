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
  Note: closed("anyone can read what you share", "the picker's note on a public collective"),
  /** The confirmation dialog's data-access row for a public collective. */
  Axis: closed("readable by anyone, signed in or not", "the confirmation's data-access value for a public collective"),
} as const;

/**
 * What a reader who is not a member is told on a public collective's page
 * when the server sent them no row. The server opens a row to every reader
 * only when its contributor submitted it while the collective was public, so
 * an earlier contribution stays with the members. The copy restates that
 * rule in the words of the public read choice; it decides nothing: the page
 * shows it only when the server's answer holds no row.
 */
export const PublicReadEmpty = {
  Title: closed("nothing open to read yet", "the empty state's heading on a public collective a non-member reads"),
  Body: closed(
    "anyone can read what is contributed while this collective is public, signed in or not. what was contributed before it was public stays with its members.",
    "the empty state's body on a public collective a non-member reads",
  ),
} as const;

/** The test ids of the notice where a surface has no test-id set of its own. */
export const PublicReadTestId = {
  ContributePicker: closed("contribute-picker-public-read", "the transcript page's contribute picker notice for a public collective"),
  CollectiveEmpty: closed("collective-public-nothing-open", "the collective page's empty state for a non-member of a public collective"),
} as const;

/** Whether a collective's read policy opens what is submitted to it to every reader. */
export function readsPublicly(dataAccess: VillageCollectiveDataAccess): boolean {
  return dataAccess === VillageCollectiveDataAccess.Public;
}

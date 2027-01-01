import { closed } from "@peasant-labs/fairtrade/closed-value";

/**
 * The names on a person's profile: its numbers, and the end of its library. The
 * page renders a member's `wire`; the tests query by it. This module imports nothing from the app, so
 * the journey scripts import it directly under Node.
 */
export const ProfileLibraryLabel = {
  Numbers: closed("published library in numbers", "the name of the counts under the person"),
  Transcripts: closed("transcripts", "the count of everything published"),
  Transcript: closed("transcript", "the same count, of one"),
  Projects: closed("projects", "the count of projects, once the library is read whole"),
  Project: closed("project", "the same count, of one"),
  MainProjects: closed("projects in the main library", "the count of projects when automated sessions are listed apart from them"),
  Collectives: closed("collectives", "how many collectives the person is in, on their own profile"),
  Collective: closed("collective", "the same count, of one"),
  PullRequests: closed("pull requests linked", "how many pull requests their transcripts link, on their own profile"),
  PullRequest: closed("pull request linked", "the same count, of one"),
  Tokens: closed("tokens indexed", "how many tokens their transcripts hold, on their own profile"),
  Loading: closed("loading", "the button while the next transcripts are on their way"),
  Failed: closed("the next transcripts could not be loaded. the ones above are still here.", "a continuation that failed"),
  Retry: closed("retry", "the button that asks for the same transcripts again"),
} as const;

/** The test ids of the library's end. */
export const ProfileLibraryTestId = {
  End: closed("profile-library-end", "how much of the library is shown, and the way to the rest"),
} as const;

export const showMoreLabel = (count: number): string => `show ${count.toLocaleString("en-US")} more`;
export const shownOfLabel = (shown: number, total: number): string =>
  `${shown.toLocaleString("en-US")} of ${total.toLocaleString("en-US")} transcripts shown`;
export const allShownLabel = (total: number): string => `all ${total.toLocaleString("en-US")} transcripts shown`;

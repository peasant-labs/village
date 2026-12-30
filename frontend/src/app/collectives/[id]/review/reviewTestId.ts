import { closed } from "@peasant-labs/fairtrade/closed-value";

/**
 * The test ids the collective review page renders. A test or a visual script
 * finds the element through a member's `wire`; the label says what the element
 * is.
 *
 * This module imports nothing from the app, so the visual scripts under
 * `scripts/visual/` import it directly under Node.
 */
export const ReviewPageTestId = {
  NonOwnerNotice: closed("review-non-owner-notice", "the notice a person who is not an owner of the collective sees"),
  Loading: closed("review-loading", "the placeholder while the session, the collective and its review queue are read"),
  Panel: closed("review-panel", "the list of what waits for review, with the preview beside it"),
  EmptyQueue: closed("review-empty-queue", "the box saying nothing waits for review"),
  PreviewLost: closed("review-preview-lost", "the line saying the transcript being read is no longer available"),
  SelectionCount: closed("review-selection-count", "the count of contributions selected for a decision"),
} as const;

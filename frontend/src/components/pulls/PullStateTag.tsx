import type { VillagePullRequestAttachmentState } from "@peasant-labs/schema";

/**
 * The state a pull request's attachment is in, as a tag on its repository line.
 *
 * The words are the server's own state names. Only the state where the prompts
 * are attached has a colour, and never as the only signal: the word is always
 * there. Amber is left for the thing to do.
 */
const TONE: Record<VillagePullRequestAttachmentState, "ok" | undefined> = {
  requested: undefined,
  waiting: undefined,
  preview: undefined,
  attached: "ok",
  detached: undefined,
};

export default function PullStateTag({
  state,
  testId,
}: {
  state: VillagePullRequestAttachmentState;
  testId?: string;
}) {
  return (
    <span className="on-tag" data-tone={TONE[state]} data-testid={testId}>
      {state}
    </span>
  );
}

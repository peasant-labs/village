import Link from "next/link";
import { Tag } from "@/lib/ft-ui";
import { ContributeLabel } from "./contributeLabel";

interface SessionMarksProps {
  /** The short mark beside a session's title, or null for none. */
  mark: string | null;
  /** The collective holds the session and only its author can read it. */
  privateHere: boolean;
  transcriptId: string;
  title: string;
}

/**
 * What stands beside a session's title. A private contribution links to the
 * transcript's own page, where its author can share it again; the collective
 * gets it back then. The marks wrap as one group, so they stay side by side in
 * a narrow pane.
 */
export default function SessionMarks({ mark, privateHere, transcriptId, title }: SessionMarksProps) {
  if (mark == null) return null;
  return (
    <div className="flex max-w-full shrink-0 flex-wrap items-center gap-x-3 gap-y-1">
      <Tag className="contribute-session-mark shrink-0">{mark}</Tag>
      {privateHere && (
        <Link
          href={`/transcripts/${transcriptId}`}
          className="on-link inline-flex min-h-6 items-center font-mono text-[length:var(--fs-label)]"
        >
          {ContributeLabel.PrivateContribution.wire}
          <span className="sr-only">, open <span className="normal-case">{title}</span> to share it again</span>
        </Link>
      )}
    </div>
  );
}

import Link from "next/link";
import { ContributeLabel } from "./contributeLabel";

/**
 * Follows the "already here" tag on a session whose transcript is private: the
 * collective gets it back when the author shares it again, which they do on the
 * transcript's own page.
 */
export default function PrivateContributionLink({ transcriptId, title }: { transcriptId: string; title: string }) {
  return (
    <Link
      href={`/transcripts/${transcriptId}`}
      className="contribute-session-mark on-link shrink-0 font-mono text-[length:var(--fs-label)]"
    >
      {ContributeLabel.PrivateContribution.wire}
      <span className="sr-only">, open <span className="normal-case">{title}</span> to share it again</span>
    </Link>
  );
}

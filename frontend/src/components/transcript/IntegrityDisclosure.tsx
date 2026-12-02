import Link from "next/link";

const INTEGRITY_DISCLOSURE_REST =
  "for signs of editing. the check does not store any content; village only keeps metadata about the check result and timestamp (see the";

/** The one copy of the integrity disclosure, shown wherever a transcript becomes readable by others. */
export const INTEGRITY_DISCLOSURE = `once this transcript is shared, an automated check reads it ${INTEGRITY_DISCLOSURE_REST}`;
/** The same disclosure for a decision about more than one transcript. */
export const INTEGRITY_DISCLOSURE_MANY = `once these transcripts are shared, an automated check reads each one ${INTEGRITY_DISCLOSURE_REST}`;
export const INTEGRITY_DISCLOSURE_LINK_LABEL = "privacy notice";
export const INTEGRITY_DISCLOSURE_END = ").";
export const INTEGRITY_NOTICE_HREF = "/privacy#privacy-integrity";

interface IntegrityDisclosureProps {
  /** How many transcripts the decision covers. One unless the surface shares several at once. */
  count?: number;
}

export default function IntegrityDisclosure({ count = 1 }: IntegrityDisclosureProps) {
  return (
    <p className="pub-hint">
      {count > 1 ? INTEGRITY_DISCLOSURE_MANY : INTEGRITY_DISCLOSURE}{" "}
      <Link href={INTEGRITY_NOTICE_HREF} className="underline focus-mono">
        {INTEGRITY_DISCLOSURE_LINK_LABEL}
      </Link>
      {INTEGRITY_DISCLOSURE_END}
    </p>
  );
}

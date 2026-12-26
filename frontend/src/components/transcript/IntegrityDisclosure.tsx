import Link from "next/link";

const disclosure = (them: string) =>
  `peasant online checks ${them} for signs of editing after recording, and keeps only the result and when the check ran.`;

/** The one copy of the integrity disclosure, shown wherever a transcript becomes readable by others. */
export const INTEGRITY_DISCLOSURE = disclosure("it");
/** The same disclosure for a decision about more than one transcript. */
export const INTEGRITY_DISCLOSURE_MANY = disclosure("them");
export const INTEGRITY_DISCLOSURE_LINK_LABEL = "privacy";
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
    </p>
  );
}

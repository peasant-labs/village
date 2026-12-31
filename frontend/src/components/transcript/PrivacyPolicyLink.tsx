import Link from "next/link";

export const PRIVACY_POLICY_LINK_LABEL = "privacy policy";
export const INTEGRITY_NOTICE_HREF = "/privacy#privacy-integrity";

/** The link to the privacy policy, shown wherever a transcript becomes readable by others. */
export default function PrivacyPolicyLink() {
  return (
    <p className="pub-hint">
      <Link href={INTEGRITY_NOTICE_HREF} className="underline focus-mono">
        {PRIVACY_POLICY_LINK_LABEL}
      </Link>
    </p>
  );
}

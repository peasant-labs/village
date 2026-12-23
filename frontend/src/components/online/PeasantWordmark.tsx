import Link from "next/link";

/**
 * The product's name with its stalk mark. This app is "peasant online", beside
 * the "peasant" on a person's own computer. The mark is decoration; the words
 * are the name.
 */
export function PeasantStalk() {
  return (
    <svg
      viewBox="0 0 18 22"
      aria-hidden="true"
      focusable="false"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.6"
      strokeLinecap="square"
    >
      <path d="M9 21V3" />
      <path d="M9 7 5 4" />
      <path d="M9 7l4-3" />
      <path d="M9 11 5 8" />
      <path d="M9 11l4-3" />
      <path d="M9 15l-4-3" />
      <path d="M9 15l4-3" />
    </svg>
  );
}

export default function PeasantWordmark({
  href,
  label,
  external = false,
}: {
  href?: string;
  label?: string;
  /** The link leaves this app (the marketing site): a plain link, never prefetched. */
  external?: boolean;
}) {
  const body = (
    <>
      <PeasantStalk />
      peasant online
    </>
  );
  if (!href) {
    return <span className="on-brand">{body}</span>;
  }
  if (external) {
    return (
      <a href={href} className="on-brand" aria-label={label}>
        {body}
      </a>
    );
  }
  return (
    <Link href={href} className="on-brand" aria-label={label}>
      {body}
    </Link>
  );
}

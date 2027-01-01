import { TimeLeft, formatTimeLeft } from "@/lib/format";

/**
 * How long an invitation has left, for a column headed "expires". Where the
 * columns stack on a phone and the heading is gone, the word comes back.
 */
export default function InvitationExpiry({ at }: { at: string }) {
  const left = formatTimeLeft(at);
  return (
    <>
      {left !== "" && left !== TimeLeft.Expired.wire && <span className="on-stack-word">expires </span>}
      <time dateTime={at}>{left}</time>
    </>
  );
}

import Link from "next/link";
import RequestFailureState from "@/components/RequestFailureState";
import type { RequestFailure } from "@/lib/requestFailure";
import { CollectivePageTestId } from "./collectiveHeadLabel";

/** Who the waiting transcripts wait for. */
type Waiting =
  | { reviewHref: string; onShowYours?: undefined }
  /** They are the viewer's own, and the list shows them on request. */
  | { reviewHref?: undefined; onShowYours: () => void };

/** One line saying how many transcripts wait for approval, and the way to them. */
export default function CollectiveWaiting({ count, failure, reviewHref, onShowYours }: Waiting & { count: number; failure: RequestFailure | null }) {
  if (failure) return <RequestFailureState title="the transcripts waiting for approval could not be loaded" failure={failure} />;
  if (count === 0) return null;
  const many = count !== 1;
  return (
    <p className="on-waits" data-testid={CollectivePageTestId.Waiting.wire}>
      {reviewHref !== undefined ? (
        <>
          <span><span className="tabular-nums">{count.toLocaleString("en-US")}</span> {many ? "transcripts" : "transcript"} waiting for your approval</span>{" "}
          <Link href={reviewHref} className="on-link">review</Link>
        </>
      ) : (
        <>
          <span><span className="tabular-nums">{count.toLocaleString("en-US")}</span> of your transcripts {many ? "wait" : "waits"} for the owner&apos;s approval</span>{" "}
          <button type="button" className="on-link on-waits-show" onClick={onShowYours}>show</button>
        </>
      )}
    </p>
  );
}

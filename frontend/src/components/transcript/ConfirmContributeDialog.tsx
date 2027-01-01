"use client";

import { FileText, Lock, Upload } from "lucide-react";
import { ConsentDialog } from "@/lib/ft-ui";
import { countOf } from "@/components/contribute/contributeLabel";
import { listedTranscriptTitle } from "@/lib/untitledTranscript";
import { reopenedLine, type HeldCollective } from "@/lib/transcriptAudience";
import CollectiveReadersLine, { type CollectiveTarget } from "./CollectiveReadersLine";
import PrivacyPolicyLink from "./PrivacyPolicyLink";
import { ConfirmContributeLabel, confirmLabel, consentLabel } from "./confirmContributeLabel";
import { ConfirmContributeTestId } from "./confirmContributeTestId";

interface TranscriptTarget {
  id: string;
  title: string | null;
  /** Only its owner can read it until this is confirmed. */
  privateNow: boolean;
}

interface ConfirmContributeDialogProps {
  open: boolean;
  onClose: () => void;
  onConfirm: () => void | Promise<void>;
  /** Everything the confirmation publishes, the private ones first. */
  transcripts: TranscriptTarget[];
  collective: CollectiveTarget | null;
  /** The other collectives that hold the private transcript, which this opens
   *  again as well. */
  alsoReopens?: HeldCollective[];
  isSubmitting?: boolean;
}

const MAX_LISTED = 5;

/**
 * Asks before transcripts only their owner can read are opened to a collective:
 * where they go, who can read them then, and which ones are private now.
 */
export default function ConfirmContributeDialog({
  open,
  onClose,
  onConfirm,
  transcripts,
  collective,
  alsoReopens = [],
  isSubmitting = false,
}: ConfirmContributeDialogProps) {
  if (transcripts.length === 0 || !collective) return null;

  const count = transcripts.length;
  const listed = transcripts.slice(0, MAX_LISTED);
  const rest = transcripts.slice(MAX_LISTED);
  const reopened = reopenedLine(alsoReopens);
  const restPrivate = rest.filter((t) => t.privateNow).length;

  return (
    <ConsentDialog
      open={open}
      labelId="cns-contribute"
      title={
        <>
          publish {countOf(count, "transcript")} to <span className="cns-name">{collective.name}</span>?
        </>
      }
      intro={
        <>
          <CollectiveReadersLine collective={collective} count={count} />
          {reopened && <p data-testid={ConfirmContributeTestId.Reopened.wire}>{reopened}</p>}
        </>
      }
      consentLabel={consentLabel(count)}
      confirmLabel={confirmLabel(count)}
      cancelLabel={ConfirmContributeLabel.Cancel.wire}
      confirmIcon={Upload}
      busy={isSubmitting}
      onCancel={onClose}
      onConfirm={() => void onConfirm()}
    >
      <div className="cns-list">
        <ul aria-label="transcripts to publish">
          {listed.map((t) => (
            <li key={t.id} data-testid={ConfirmContributeTestId.Transcript.wire}>
              <span className="on-confirm-title">
                <FileText aria-hidden="true" />
                <span className="cns-list-name">{listedTranscriptTitle(t.title)}</span>
              </span>
              {t.privateNow && (
                <span className="cns-list-meta on-confirm-private">
                  <Lock aria-hidden="true" />
                  {ConfirmContributeLabel.PrivateNow.wire}
                </span>
              )}
            </li>
          ))}
          {rest.length > 0 && (
            <li>
              <span className="cns-list-more tabular-nums">
                and {rest.length} more{restPrivate > 0 && `, ${restPrivate} ${ConfirmContributeLabel.PrivateNow.wire}`}
              </span>
            </li>
          )}
        </ul>
      </div>
      <PrivacyPolicyLink />
    </ConsentDialog>
  );
}

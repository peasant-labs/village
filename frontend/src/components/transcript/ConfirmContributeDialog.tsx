"use client";

import { FileText, Lock, Upload } from "lucide-react";
import { VillageCollectiveAcceptanceMode, VillageCollectiveDataAccess } from "@peasant-labs/schema";
import { ConsentDialog } from "@/lib/ft-ui";
import { PublicReadNotice, readsPublicly } from "@/components/collective/publicReadNotice";
import { countOf } from "@/components/contribute/contributeLabel";
import { listedTranscriptTitle } from "@/lib/untitledTranscript";
import IntegrityDisclosure from "./IntegrityDisclosure";
import { ConfirmContributeLabel, confirmLabel, consentLabel } from "./confirmContributeLabel";
import { ConfirmContributeTestId } from "./confirmContributeTestId";

interface CollectiveTarget {
  name: string;
  /** Who the collective lets read what is published to it. */
  dataAccess: VillageCollectiveDataAccess;
  /** Whether a submission is accepted at once or waits for an owner. */
  acceptanceMode: VillageCollectiveAcceptanceMode;
}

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
  isSubmitting?: boolean;
}

const MAX_LISTED = 5;

/** Who can read the transcripts, and when. A curated collective holds every
 *  submission until an owner approves it, so its readers wait for that. It
 *  restates the collective's two policies and decides nothing. */
function readersLine({ dataAccess, acceptanceMode }: CollectiveTarget, count: number): string {
  const readers = whoReads(dataAccess, count);
  return acceptanceMode === VillageCollectiveAcceptanceMode.Curated ? `once an owner approves, ${readers}` : readers;
}

function whoReads(dataAccess: VillageCollectiveDataAccess, count: number): string {
  if (readsPublicly(dataAccess)) return PublicReadNotice.Line.wire;
  const them = count === 1 ? "it" : `all ${count}`;
  return dataAccess === VillageCollectiveDataAccess.Contributors
    ? `its members, and everyone who publishes to it, can read ${them}.`
    : `its members can read ${them}.`;
}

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
  isSubmitting = false,
}: ConfirmContributeDialogProps) {
  if (transcripts.length === 0 || !collective) return null;

  const count = transcripts.length;
  const listed = transcripts.slice(0, MAX_LISTED);
  const rest = transcripts.slice(MAX_LISTED);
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
      intro={<p data-testid={ConfirmContributeTestId.Readers.wire}>{readersLine(collective, count)}</p>}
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
      <IntegrityDisclosure count={count} />
    </ConsentDialog>
  );
}

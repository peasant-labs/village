"use client";

import type { ReactNode } from "react";
import { Share2, Globe, FileText } from "lucide-react";
import { ConsentDialog } from "@/lib/ft-ui";
import IntegrityDisclosure from "./IntegrityDisclosure";
import { countOf } from "@/components/contribute/contributeLabel";
import { ConfirmContributeLabel } from "./confirmContributeLabel";
import { ConfirmContributeTestId } from "./confirmContributeTestId";
import { listedTranscriptTitle } from "@/lib/untitledTranscript";
import { PublicReadNotice } from "@/components/collective/publicReadNotice";

interface CollectiveTarget {
  id: string;
  name: string;
  memberCount?: number;
  /** The collective's read policy is public: anyone can read what is
   *  contributed to it, signed in or not (`readsPublicly`). */
  readsPublicly?: boolean;
}

interface TranscriptTarget {
  id: string;
  title: string;
}

/** The selected transcripts that are already shared or public. They are
 *  contributed with the private ones, and their visibility stays as it is. */
export interface UnchangedVisibility {
  shared: number;
  public: number;
}

interface ConfirmContributeDialogProps {
  open: boolean;
  onClose: () => void;
  onConfirm: () => void | Promise<void>;
  transcripts: TranscriptTarget[];
  collectives: CollectiveTarget[];
  unchanged?: UnchangedVisibility;
  isSubmitting?: boolean;
}

const MAX_LISTED = 5;

export default function ConfirmContributeDialog({
  open,
  onClose,
  onConfirm,
  transcripts,
  collectives,
  unchanged,
  isSubmitting = false,
}: ConfirmContributeDialogProps) {
  if (transcripts.length === 0) return null;

  const count = transcripts.length;
  const plural = count !== 1;
  const listed = transcripts.slice(0, MAX_LISTED);
  const remaining = transcripts.length - listed.length;
  const collectiveNameNodes = formatCollectiveListNodes(collectives.map((c) => c.name));
  const unchangedLine = unchanged ? unchangedVisibilityLine(unchanged) : null;
  const toPublic = collectives.some((c) => c.readsPublicly === true);

  return (
    <ConsentDialog
      open={open}
      labelId="cns-contribute"
      title={
        <>
          contribute {count} private transcript{plural ? "s" : ""}?
        </>
      }
      intro={
        <>
          <p>
            {count} private transcript{plural ? "s" : ""} will become visible to members of{" "}
            {collectiveNameNodes}. their visibility changes from{" "}
            <span className="cns-mono">private</span> to{" "}
            <span className="cns-mono">shared</span>.
          </p>
          {unchangedLine && <p data-testid={ConfirmContributeTestId.Unchanged.wire}>{unchangedLine}</p>}
          {toPublic && <p data-testid={ConfirmContributeTestId.PublicRead.wire}>{PublicReadNotice.Line.wire}</p>}
        </>
      }
      axes={[
        {
          icon: Share2,
          tone: "reveal",
          key: "contribution",
          value: (
            <>
              flips <span className="cns-mono">private</span> →{" "}
              <span className="cns-mono">shared</span>
            </>
          ),
          scope: "members can read the full turn-by-turn record",
        },
        {
          icon: Globe,
          tone: "open",
          key: "data access",
          value: toPublic ? PublicReadNotice.Axis.wire : "visible to collective members",
          scope: "per this collective’s data-access policy",
        },
      ]}
      summaryCaption="what crosses the boundary"
      consentLabel={ConfirmContributeLabel.Consent.wire}
      confirmLabel={ConfirmContributeLabel.Confirm.wire}
      cancelLabel={ConfirmContributeLabel.Cancel.wire}
      confirmIcon={Share2}
      busy={isSubmitting}
      onCancel={onClose}
      onConfirm={() => void onConfirm()}
    >
      <div className="cns-list">
        <p className="cns-list-cap">
          transcript{plural ? "s" : ""} ({count})
        </p>
        <ul>
          {listed.map((t) => (
            <li key={t.id}>
              <span className="cns-list-name">{listedTranscriptTitle(t.title)}</span>
              <FileText
                size={14}
                aria-hidden
                style={{ flex: "none", color: "var(--ink-3)" }}
              />
            </li>
          ))}
          {remaining > 0 && (
            <li>
              <span className="cns-list-more">…and {remaining} more</span>
            </li>
          )}
        </ul>
      </div>
      <IntegrityDisclosure count={count} />
    </ConsentDialog>
  );
}

/** Names the shared and public transcripts that go with the private ones, or
 *  null when there are none. */
export function unchangedVisibilityLine({ shared, public: open }: UnchangedVisibility): string | null {
  const parts = [
    open > 0 ? countOf(open, "public transcript") : null,
    shared > 0 ? countOf(shared, "shared transcript") : null,
  ].filter((part): part is string => part !== null);
  if (parts.length === 0) return null;
  return `you are also contributing ${parts.join(" and ")}. ${open + shared === 1 ? "its" : "their"} visibility does not change.`;
}

function formatCollectiveListNodes(names: string[]): ReactNode {
  if (names.length === 0) return <span className="cns-name">the collective</span>;
  const mono = (name: string, key: string | number) => (
    <span key={key} className="cns-name">
      {name}
    </span>
  );
  if (names.length === 1) return mono(names[0], 0);
  if (names.length === 2)
    return (
      <>
        {mono(names[0], 0)} and {mono(names[1], 1)}
      </>
    );
  return (
    <>
      {names.slice(0, -1).map((n, i) => (
        <span key={i}>
          {mono(n, i)}
          {", "}
        </span>
      ))}
      and {mono(names[names.length - 1], names.length - 1)}
    </>
  );
}

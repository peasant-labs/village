"use client";

import { useState } from "react";
import { Lock } from "lucide-react";
import { VillageCollectiveViewerRole } from "@peasant-labs/schema";
import ConfirmContributeDialog from "./ConfirmContributeDialog";
import { PrivateAudienceLabel, TranscriptReadersTestId } from "./transcriptHeaderActionsNames";
import { CollectiveChip } from "./CollectiveChip";
import { Button } from "@/lib/ft-ui";
import { useGroups } from "@/lib/queries/groups";
import { useShareTranscript } from "@/lib/queries/transcripts";
import { heldConsentTarget, type HeldCollective } from "@/lib/transcriptAudience";

/** How many collectives show before `+N`. */
const COLLECTIVES_SHOWN = 2;

/**
 * The author's line on a private transcript: only they can read it, whichever
 * collectives hold it. `share again` asks for consent and shares it to a
 * collective the author still belongs to, which opens it to all of them. An
 * author who belongs to none of them picks another one in `manage access`.
 */
export default function PrivateAudience({
  transcriptId,
  transcriptTitle,
  held,
  onManageAccess,
}: {
  transcriptId: string;
  transcriptTitle: string | null;
  held: HeldCollective[];
  onManageAccess: () => void;
}) {
  const groups = useGroups({ enabled: held.length > 0 });
  const share = useShareTranscript();
  const [confirming, setConfirming] = useState(false);

  const membership = (id: string) =>
    groups.data?.find((g) => g.id === id && g.role && g.role !== VillageCollectiveViewerRole.Pending);
  const target = held.find((c) => membership(c.id));
  const targetGroup = target && membership(target.id);
  const more = held.length - COLLECTIVES_SHOWN;

  function shareAgain() {
    if (!target) return;
    share.mutate({ transcriptId, groupId: target.id }, { onSettled: () => setConfirming(false) });
  }

  return (
    <section
      className="on-chiprow on-chiprow-private"
      aria-label={PrivateAudienceLabel.Region.wire}
      data-testid={TranscriptReadersTestId.Private.wire}
    >
      <span className="on-chiprow-lead">
        <Lock aria-hidden="true" />
        {PrivateAudienceLabel.OnlyYou.wire}
      </span>
      {held.length > 0 && (
        <>
          <span className="on-chiprow-lead">{PrivateAudienceLabel.ClosedTo.wire}</span>
          <ul className="on-chips">
            {held.slice(0, COLLECTIVES_SHOWN).map((collective) => (
              <li key={collective.id}>
                <CollectiveChip collective={collective} note={collective.waiting ? PrivateAudienceLabel.Waiting.wire : undefined} />
              </li>
            ))}
            {more > 0 && (
              <li>
                <button
                  type="button"
                  className="chip tabular-nums"
                  aria-label={`${more} more ${more === 1 ? "collective" : "collectives"}, manage access`}
                  onClick={onManageAccess}
                >
                  +{more}
                </button>
              </li>
            )}
          </ul>
          <Button size="sm" variant="secondary" disabled={groups.isPending} onClick={target ? () => setConfirming(true) : onManageAccess}>
            {PrivateAudienceLabel.ShareAgain.wire}
          </Button>
        </>
      )}
      {share.isError && (
        <p role="alert" className="on-chiprow-note">
          it could not be shared again, and it is still private. try again.
        </p>
      )}
      <ConfirmContributeDialog
        open={confirming}
        onClose={() => setConfirming(false)}
        onConfirm={shareAgain}
        transcripts={[{ id: transcriptId, title: transcriptTitle, privateNow: true }]}
        collective={target && targetGroup ? heldConsentTarget(target, targetGroup.data_access) : null}
        alsoReopens={held.filter((c) => c.id !== target?.id)}
        isSubmitting={share.isPending}
      />
    </section>
  );
}

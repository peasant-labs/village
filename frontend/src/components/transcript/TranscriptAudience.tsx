"use client";

import { useId, useState, type ComponentProps } from "react";
import { useRouter } from "next/navigation";
import { Clock, Eye, Globe, Lock, Share2, Users } from "lucide-react";
import { VillageCollectiveViewerRole, VillageTranscriptVisibility } from "@peasant-labs/schema";
import RetryButton from "@/components/RetryButton";
import { RequestFailureLabel } from "@/components/requestFailureLabel";
import { Menu } from "@/lib/ft-ui";
import { useGroups } from "@/lib/queries/groups";
import { useShareTranscript } from "@/lib/queries/transcripts";
import type { RequestFailure } from "@/lib/requestFailure";
import { heldConsentTarget, type HeldCollective } from "@/lib/transcriptAudience";
import ConfirmContributeDialog from "./ConfirmContributeDialog";
import { AudienceLabel, AudienceSign, AudienceTestId, audienceState } from "./audienceState";
import { ManageAccessLabel } from "./transcriptHeaderActionsNames";

type MenuItems = NonNullable<ComponentProps<typeof Menu>["items"]>;

/** How many collectives the menu names before `N more`. */
export const COLLECTIVES_NAMED = 5;

const SIGN = {
  [AudienceSign.Everyone.wire]: Globe,
  [AudienceSign.Collectives.wire]: Users,
  [AudienceSign.Waiting.wire]: Clock,
  [AudienceSign.Owner.wire]: Lock,
} as const;

/** A dialog opened from the menu waits for the menu to close and give focus back. */
const afterMenuCloses = (open: () => void) => () => requestAnimationFrame(() => requestAnimationFrame(open));

interface TranscriptAudienceProps {
  transcriptId: string;
  transcriptTitle: string | null;
  /** The transcript's stored visibility, as the server last said it. */
  visibility: string | undefined;
  /** The collectives that hold it, from the same answer. */
  held: readonly HeldCollective[];
  /** That answer could not be read again, so what it said may no longer be true. */
  failure: RequestFailure | null;
  onManageAccess: () => void;
  onShareFailed: () => void;
}

/**
 * Who can read the transcript, for its owner, in the page's header: `public`, a collective's name,
 * how many collectives, or `only you`, and what waits for a decision unless it is private. Its menu
 * names the collectives and leads to `manage access`.
 *
 * `share again`, on a private transcript, asks for consent and shares it to a collective the author
 * still belongs to, which opens it to all that hold it. An author who belongs to none of them picks
 * another one in `manage access`.
 */
export default function TranscriptAudience({
  transcriptId,
  transcriptTitle,
  visibility,
  held,
  failure,
  onManageAccess,
  onShareFailed,
}: TranscriptAudienceProps) {
  const router = useRouter();
  const failedId = useId();
  const isPrivate = visibility === VillageTranscriptVisibility.Private;
  const groups = useGroups({ enabled: isPrivate && held.length > 0 });
  const share = useShareTranscript();
  const [confirming, setConfirming] = useState(false);

  const state = audienceState(visibility, held);
  if (failure || !state) {
    return (
      <span className="on-audience-failed" data-testid={AudienceTestId.Root.wire}>
        <span role="alert" id={failedId}>{AudienceLabel.NotLoaded.wire}</span>
        {failure && (
          <RetryButton
            label={(failure.retrying ? RequestFailureLabel.Retrying : RequestFailureLabel.Retry).wire}
            busy={failure.retrying}
            onRetry={failure.retry}
            describedBy={failedId}
          />
        )}
      </span>
    );
  }

  const membership = (id: string) =>
    groups.data?.find((g) => g.id === id && g.role && g.role !== VillageCollectiveViewerRole.Pending);
  const target = isPrivate ? held.find((c) => membership(c.id)) : undefined;
  const targetGroup = target && membership(target.id);

  function shareAgain() {
    if (!target) return;
    share.mutate({ transcriptId, groupId: target.id }, { onError: onShareFailed, onSettled: () => setConfirming(false) });
  }

  const Sign = SIGN[state.sign.wire];
  const words = state.waiting ? `${state.who}, ${state.waiting}` : state.who;
  const more = state.named.length - COLLECTIVES_NAMED;
  const items: MenuItems = [
    ...state.named.slice(0, COLLECTIVES_NAMED).map((c) => ({
      label: c.waiting ? `${c.name}, ${AudienceLabel.Waiting.wire}` : c.name,
      icon: c.waiting ? Clock : Users,
      onSelect: () => router.push(`/collectives/${encodeURIComponent(c.id)}`),
    })),
    ...(more > 0 ? [{ label: `${more} more`, icon: Users, onSelect: afterMenuCloses(onManageAccess) }] : []),
    ...(state.named.length > 0 ? [{ label: "", separator: true }] : []),
    ...(isPrivate && held.length > 0
      ? [{
          label: AudienceLabel.ShareAgain.wire,
          icon: Share2,
          disabled: groups.isPending,
          onSelect: afterMenuCloses(target ? () => setConfirming(true) : onManageAccess),
        }]
      : []),
    { label: ManageAccessLabel.Title.wire, icon: Eye, onSelect: afterMenuCloses(onManageAccess) },
  ];

  return (
    <span className="on-audience" title={state.who} data-testid={AudienceTestId.Root.wire}>
      <Menu
        size="sm"
        align="end"
        ariaLabel={`who can read it: ${words}`}
        caption={
          <>
            {state.says}
            {state.heading && <span className="on-audience-heading">{state.heading}</span>}
          </>
        }
        label={
          <>
            <Sign aria-hidden="true" />
            <span className="on-audience-words">
              <span className="on-audience-who">{state.who}</span>
              {state.waiting && <span className="on-audience-waiting">, {state.waiting}</span>}
            </span>
          </>
        }
        items={items}
      />
      <ConfirmContributeDialog
        open={confirming}
        onClose={() => setConfirming(false)}
        onConfirm={shareAgain}
        transcripts={[{ id: transcriptId, title: transcriptTitle, privateNow: true }]}
        collective={target && targetGroup ? heldConsentTarget(target, targetGroup.data_access) : null}
        alsoReopens={held.filter((c) => c.id !== target?.id)}
        isSubmitting={share.isPending}
      />
    </span>
  );
}

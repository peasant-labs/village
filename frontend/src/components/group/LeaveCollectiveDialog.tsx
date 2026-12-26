"use client";

import { useState } from "react";
import { LogOut } from "lucide-react";
import { ConsentDialog } from "@/lib/ft-ui";
import { LeaveLabel, PUBLIC_STAYS_PUBLIC, TAKES_THEM_OUT, ownTranscriptsHere, wayBack } from "@/lib/leavingCopy";

interface LeaveCollectiveDialogProps {
  open: boolean;
  onClose: () => void;
  onConfirm: (retract: boolean) => void | Promise<void>;
  collectiveName: string;
  policy: "user_choice" | "mandatory";
  acceptanceMode: string;
  linkedOrg: string | null;
  /** The viewer's own transcripts here; null while the count can't be read. */
  shareCount: number | null;
  isSubmitting?: boolean;
}

export default function LeaveCollectiveDialog({
  open,
  ...props
}: LeaveCollectiveDialogProps) {
  if (!open) return null;
  return <OpenLeaveCollectiveDialog key={props.policy} {...props} />;
}

function OpenLeaveCollectiveDialog({
  onClose,
  onConfirm,
  collectiveName,
  policy,
  acceptanceMode,
  linkedOrg,
  shareCount,
  isSubmitting = false,
}: Omit<LeaveCollectiveDialogProps, "open">) {
  const mandatory = policy === TAKES_THEM_OUT;
  const [retract, setRetract] = useState(mandatory);
  const name = <span className="cns-name">{collectiveName}</span>;

  return (
    <ConsentDialog
      open
      labelId="cns-leave"
      tone="danger"
      title={<>leave {name}?</>}
      intro={
        <>
          <p>
            you stop being a member of {name}. {wayBack(acceptanceMode, linkedOrg)}
          </p>
          {shareCount !== null && shareCount > 0 && <p>{ownTranscriptsHere(shareCount)}</p>}
          {shareCount !== 0 && mandatory && (
            <p>
              {/* "they" needs the sentence above, which isn't said without a count. */}
              {shareCount === null ? "your transcripts" : "they"} come out of {name} when you leave. you keep them. {PUBLIC_STAYS_PUBLIC}
            </p>
          )}
        </>
      }
      consentLabel={LeaveLabel.consent}
      confirmLabel={retract && shareCount !== 0 ? LeaveLabel.leaveAndTakeOut : LeaveLabel.leave}
      confirmIcon={LogOut}
      busy={isSubmitting}
      onCancel={onClose}
      onConfirm={() => void onConfirm(retract)}
    >
      {shareCount !== 0 && !mandatory && (
        <div className="cns-intro flex flex-col gap-[var(--sp-2)]">
          <label className="cns-consent">
            <input
              type="checkbox"
              className="cns-consent-box"
              checked={retract}
              disabled={isSubmitting}
              aria-describedby="cns-leave-stay"
              onChange={(e: React.ChangeEvent<HTMLInputElement>) => setRetract(e.target.checked)}
            />
            <span className="cns-consent-label">
              also take my transcripts out of {name}. you keep them.
            </span>
          </label>
          <p id="cns-leave-stay">
            if you leave them, they stay in {name}. you can take each one back later from its manage access.{" "}
            {PUBLIC_STAYS_PUBLIC}
          </p>
        </div>
      )}
    </ConsentDialog>
  );
}

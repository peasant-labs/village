"use client";

import { useState } from "react";
import { cn } from "@/lib/utils";
import { Button } from "@/lib/ft-ui";
import { useGroups } from "@/lib/queries/groups";
import { useBulkShareTranscripts } from "@/lib/queries/transcripts";
import type { HeldCollective } from "@/lib/transcriptAudience";
import ConfirmContributeDialog from "@/components/transcript/ConfirmContributeDialog";
import { PublicReadNotice, PublicReadTestId, readsPublicly } from "@/components/collective/publicReadNotice";

interface ContributePickerProps {
  open: boolean;
  onClose: () => void;
  transcriptId: string;
  transcriptTitle: string | null;
  transcriptVisibility: "private" | "public" | "shared";
  /** The collectives that hold it already. */
  held: HeldCollective[];
}

/**
 * Contribute-to-collective flow. Lifted out of the (now deleted) local
 * `ActionMenu` so it can be mounted from the `SessionDetailV2` adapter and
 * triggered by the shared viewer's `onContribute` callback. Picks a collective,
 * confirms the visibility change for private transcripts, then runs the bulk
 * share mutation. Pure village app glue — no viewer code lives here.
 */
export default function ContributePicker({
  open,
  onClose,
  transcriptId,
  transcriptTitle,
  transcriptVisibility,
  held,
}: ContributePickerProps) {
  // Asked for when the picker opens, which needs a session; the transcript page
  // has usually read the same list already.
  const { data: groups, isLoading } = useGroups({ enabled: open });
  const share = useBulkShareTranscripts();
  const [selected, setSelected] = useState<string | null>(null);
  const [confirmation, setConfirmation] = useState<string | null>(null);
  const [confirmOpen, setConfirmOpen] = useState(false);

  function runShare() {
    if (!selected) return;
    share.mutate(
      { transcriptIds: [transcriptId], groupId: selected },
      {
        onSuccess: () => {
          const name =
            groups?.find((g) => g.id === selected)?.name ?? "collective";
          setConfirmOpen(false);
          setConfirmation(`published to ${name}.`);
          setTimeout(() => {
            setConfirmation(null);
            setSelected(null);
            onClose();
          }, 1200);
        },
      },
    );
  }

  function submit() {
    if (!selected) return;
    if (transcriptVisibility === "private") {
      setConfirmOpen(true);
      return;
    }
    runShare();
  }

  const selectedGroup = groups?.find((g) => g.id === selected);
  // A public collective says so before `publish`, whatever the transcript's
  // visibility: the submission is the contributor's consent to be read by anyone.
  const selectedReadsPublicly = selectedGroup ? readsPublicly(selectedGroup.data_access) : false;

  if (!open) return null;

  return (
    <>
      <div
        className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-canvas/70 backdrop-blur-sm"
        role="dialog"
        aria-modal
        aria-label="publish to a collective"
        onClick={onClose}
      >
        <div
          onClick={(e) => e.stopPropagation()}
          className="w-[min(480px,100%)] bg-surface-elev border border-rule-strong shadow-2xl flex flex-col"
        >
          <header className="flex items-center justify-between gap-2 px-4 py-2.5 border-b border-rule">
            <h2 className="font-display text-[14px] font-semibold text-ink">
              publish to a collective
            </h2>
          </header>

          <div className="flex flex-col gap-2 p-4">
            {isLoading ? (
              <p className="text-[length:var(--fs-body)] text-ink-3">loading collectives…</p>
            ) : !groups || groups.length === 0 ? (
              <p className="text-[length:var(--fs-body)] text-ink-3">
                you haven&apos;t joined any collectives yet.
              </p>
            ) : (
              <div className="border border-rule divide-y divide-rule max-h-72 overflow-y-auto">
                {groups.map((g) => (
                  <button
                    key={g.id}
                    type="button"
                    onClick={() => setSelected(g.id)}
                    className={cn(
                      "flex w-full items-center justify-between gap-2 px-3 py-2 text-left",
                      "focus-mono transition-colors cursor-pointer",
                      selected === g.id
                        ? "bg-mark text-mark-fg"
                        : "bg-surface text-ink hover:bg-surface-hover",
                    )}
                    aria-pressed={selected === g.id}
                  >
                    <span className="min-w-0 flex-1 truncate text-[length:var(--fs-body)] font-medium">
                      {g.name}
                    </span>
                    <span
                      className={cn(
                        "font-mono text-[10.5px]",
                        selected === g.id ? "opacity-80" : "text-ink-3",
                      )}
                    >
                      {g.role}
                    </span>
                  </button>
                ))}
              </div>
            )}

            {selectedReadsPublicly && (
              <p className="text-[length:var(--fs-body)] text-ink-2" data-testid={PublicReadTestId.ContributePicker.wire}>
                {PublicReadNotice.Line.wire}
              </p>
            )}
            {share.isError && (
              <p className="text-[length:var(--fs-body)] text-danger">
                could not publish. try again.
              </p>
            )}
            {confirmation && (
              <p className="text-[length:var(--fs-body)] text-success">{confirmation}</p>
            )}
          </div>

          <footer className="flex items-center justify-end gap-2 px-4 py-2.5 border-t border-rule">
            <Button type="button" variant="ghost" onClick={onClose}>
              cancel
            </Button>
            <Button
              type="button"
              variant="primary"
              onClick={submit}
              disabled={!selected || share.isPending || !!confirmation}
            >
              {share.isPending ? "publishing…" : "publish"}
            </Button>
          </footer>
        </div>
      </div>
      <ConfirmContributeDialog
        open={confirmOpen}
        onClose={() => setConfirmOpen(false)}
        onConfirm={runShare}
        transcripts={[{ id: transcriptId, title: transcriptTitle, privateNow: true }]}
        collective={selectedGroup ? { name: selectedGroup.name, dataAccess: selectedGroup.data_access, acceptanceMode: selectedGroup.acceptance_mode } : null}
        alsoReopens={held.filter((c) => c.id !== selected)}
        isSubmitting={share.isPending}
      />
    </>
  );
}

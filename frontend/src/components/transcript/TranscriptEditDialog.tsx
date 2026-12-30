"use client";

import { useEffect, useId, useState } from "react";
import { Globe, Lock } from "lucide-react";
import { cn } from "@/lib/utils";
import { Button, Dialog } from "@/lib/ft-ui";
import { useUpdateTranscript } from "@/lib/queries/transcripts";
import { ApiError } from "@/lib/api";
import { PublicAudience } from "@/lib/publicAudience";
import IntegrityDisclosure from "./IntegrityDisclosure";
import { EditTranscriptLabel } from "./editTranscriptLabel";

type Visibility = "private" | "public" | "shared";

interface TranscriptEditDialogProps {
  open: boolean;
  onClose: () => void;
  transcriptId: string;
  initialTitle: string | null;
  initialVisibility: Visibility;
  initialDescription?: string | null;
}

export default function TranscriptEditDialog(props: TranscriptEditDialogProps) {
  // Mount the form only while the dialog is open, so its useState initializers
  // re-capture the initial values whenever the dialog reopens (for a
  // potentially different transcript) without needing an effect-driven reset.
  if (!props.open) return null;
  return <DialogBody {...props} />;
}

function DialogBody({
  onClose,
  transcriptId,
  initialTitle,
  initialVisibility,
}: TranscriptEditDialogProps) {
  const [openedTitle] = useState(initialTitle ?? "");
  const [title, setTitle] = useState(openedTitle);
  const [visibility, setVisibility] = useState<Visibility>(initialVisibility);
  const ids = useId();
  const update = useUpdateTranscript();

  // The dialog first puts the focus on its close button and notes where to give it
  // back. The field asks for it one render later, which React runs after that.
  const [field, setField] = useState<HTMLInputElement | null>(null);
  useEffect(() => {
    field?.focus();
    field?.select();
  }, [field]);

  function submit(e: React.FormEvent) {
    e.preventDefault();
    update.mutate(
      {
        id: transcriptId,
        // An untouched title is left out, so a save that changes only the
        // visibility can't write back a title the session has moved on from.
        ...(title === openedTitle ? {} : { title }),
        // 'shared' is a server-managed state — only forward 'public'/'private'.
        ...(visibility === "shared" ? {} : { visibility }),
      },
      { onSuccess: () => onClose() },
    );
  }

  return (
    <Dialog
      open
      onClose={onClose}
      title={EditTranscriptLabel.Dialog.wire}
      labelId={`${ids}-heading`}
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onClose}>
            {EditTranscriptLabel.Cancel.wire}
          </Button>
          <Button type="submit" form={`${ids}-form`} variant="primary" disabled={update.isPending}>
            {update.isPending ? "saving" : EditTranscriptLabel.Save.wire}
          </Button>
        </>
      }
    >
      <form id={`${ids}-form`} onSubmit={submit} className="flex flex-col gap-3">
        <div>
          <label htmlFor={`${ids}-title`} className="block v2-eyebrow mb-1.5">{EditTranscriptLabel.Title.wire}</label>
          <input
            id={`${ids}-title`}
            ref={setField}
            type="text"
            value={title}
            onChange={(e: React.ChangeEvent<HTMLInputElement>) => setTitle(e.target.value)}
            placeholder="untitled"
            className={cn(
              "w-full px-2 py-1.5 text-[length:var(--fs-body)]",
              "bg-canvas border border-rule text-ink focus-mono",
            )}
          />
        </div>

        <div>
          <span id={`${ids}-visibility`} className="block v2-eyebrow mb-1.5">{EditTranscriptLabel.Visibility.wire}</span>
          <div role="group" aria-labelledby={`${ids}-visibility`} className="flex items-stretch border border-rule">
            <VisibilityButton
              active={visibility === "private"}
              onClick={() => setVisibility("private")}
              icon={<Lock size={12} strokeWidth={1.75} />}
              label="private"
              desc="only you can view it"
            />
            <VisibilityButton
              active={visibility === "public"}
              onClick={() => setVisibility("public")}
              icon={<Globe size={12} strokeWidth={1.75} />}
              label="public"
              desc={PublicAudience.Can.wire}
            />
          </div>
          {visibility !== "private" && (
            <div className="mt-1.5 flex flex-col gap-1.5">
              <IntegrityDisclosure />
              {initialVisibility === "shared" && visibility === "shared" && (
                <p className="pub-hint">
                  shared with one or more collectives. choose private or public to
                  override.
                </p>
              )}
            </div>
          )}
        </div>

        {update.isError && (
          <p className="text-[length:var(--fs-body)] text-danger" role="alert">
            {update.error instanceof ApiError && update.error.status === 422 && update.error.message
              ? update.error.message
              : "Could not save changes. Try again."}
          </p>
        )}
      </form>
    </Dialog>
  );
}

function VisibilityButton({
  active,
  onClick,
  icon,
  label,
  desc,
}: {
  active: boolean;
  onClick: () => void;
  icon: React.ReactNode;
  label: string;
  desc: string;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-pressed={active}
      className={cn(
        "flex-1 flex flex-col items-start gap-0.5 p-2.5 text-left",
        "focus-mono transition-colors cursor-pointer",
        active
          ? "bg-mark text-mark-fg"
          : "bg-surface text-ink hover:bg-surface-hover",
      )}
    >
      <span className="inline-flex items-center gap-1.5 text-[12.5px] font-medium">
        {icon}
        {label}
      </span>
      <span className={cn("text-[length:var(--fs-body)]", active ? "opacity-80" : "text-ink-3")}>
        {desc}
      </span>
    </button>
  );
}

"use client";

import { useSyncExternalStore, type ComponentProps } from "react";
import { Download, Eye, Link2, MoreHorizontal, Pencil } from "lucide-react";
import { Menu } from "@/lib/ft-ui";
import { EditTranscriptLabel } from "./editTranscriptLabel";
import { TranscriptHeaderActionsLabel, TranscriptHeaderActionsTestId } from "./transcriptHeaderActionsNames";

export { TranscriptHeaderActionsLabel, TranscriptHeaderActionsTestId };

type MenuItems = NonNullable<ComponentProps<typeof Menu>["items"]>;

const noSubscription = () => () => {};
const hasClipboard = () => navigator.clipboard != null;

interface TranscriptHeaderActionsProps {
  /** The transcript's own link, which `copy link` copies. */
  url: string;
  /** Invoked only after the clipboard accepts the link. */
  onCopied?: () => void;
  /** Invoked when the clipboard refuses it. */
  onCopyFailed?: () => void;
  /** The owner's rows. Absent for everyone else. */
  owner?: {
    onManageAccess: () => void;
    onEditTitle: () => void;
  };
  onDownloadMarkdown: () => void;
  onDownloadJSON: () => void;
  onDownloadJSONL: () => void;
}

/** A dialog opened from the menu waits for the menu to close and give focus back. */
const afterMenuCloses = (open: () => void) => () => requestAnimationFrame(() => requestAnimationFrame(open));

/**
 * The transcript page's one header control, a `more` menu: `copy link` first,
 * `manage access` and `edit title` for the owner, then the downloads every
 * reader has. Without a clipboard (an insecure context) there is no `copy link`,
 * and the address bar is the way to copy it by hand.
 */
export default function TranscriptHeaderActions({
  url,
  onCopied,
  onCopyFailed,
  owner,
  onDownloadMarkdown,
  onDownloadJSON,
  onDownloadJSONL,
}: TranscriptHeaderActionsProps) {
  const canCopy = useSyncExternalStore(noSubscription, hasClipboard, () => false);
  const copy = () => void navigator.clipboard.writeText(url).then(() => onCopied?.(), () => onCopyFailed?.());

  const share: MenuItems = [
    ...(canCopy ? [{ label: TranscriptHeaderActionsLabel.CopyLink.wire, icon: Link2, onSelect: copy }] : []),
    ...(owner
      ? [
          { label: "manage access", icon: Eye, onSelect: afterMenuCloses(owner.onManageAccess) },
          { label: EditTranscriptLabel.Open.wire, icon: Pencil, onSelect: afterMenuCloses(owner.onEditTitle) },
        ]
      : []),
  ];
  const items: MenuItems = [
    ...share,
    ...(share.length > 0 ? [{ label: "", separator: true }] : []),
    { label: TranscriptHeaderActionsLabel.DownloadMarkdown.wire, icon: Download, onSelect: onDownloadMarkdown },
    { label: TranscriptHeaderActionsLabel.DownloadJSON.wire, icon: Download, onSelect: onDownloadJSON },
    { label: TranscriptHeaderActionsLabel.DownloadJSONL.wire, icon: Download, onSelect: onDownloadJSONL },
  ];

  return (
    <span className="cmg-transcript-actions" data-testid={TranscriptHeaderActionsTestId.Root.wire}>
      <Menu icon={MoreHorizontal} ariaLabel={TranscriptHeaderActionsLabel.More.wire} size="sm" align="end" items={items} />
    </span>
  );
}

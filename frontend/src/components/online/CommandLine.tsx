"use client";

import { useEffect, useRef, useState, useSyncExternalStore } from "react";

/** How long the button says "copied". */
const COPIED_MS = 1600;

const noSubscription = () => () => {};
const hasClipboard = () => typeof navigator !== "undefined" && navigator.clipboard != null;

/**
 * One command to run, where it is run, and a button that copies it. Without a
 * clipboard (an insecure context) there is no button, and the command is there
 * to copy by hand.
 */
export default function CommandLine({
  where,
  command,
  primary = false,
}: {
  where: string;
  command: string;
  /** The one command to lead with. */
  primary?: boolean;
}) {
  const canCopy = useSyncExternalStore(noSubscription, hasClipboard, () => false);
  const [copied, setCopied] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(command);
    } catch {
      return;
    }
    setCopied(true);
    clearTimeout(timer.current);
    timer.current = setTimeout(() => setCopied(false), COPIED_MS);
  };

  return (
    <div className="on-command">
      <span className="on-command-where">{where}</span>
      <code>{command}</code>
      {canCopy && (
        <button
          type="button"
          className={`btn ${primary ? "btn-primary" : "btn-secondary"}`}
          aria-label={`copy ${command}`}
          onClick={copy}
        >
          {copied ? "copied" : "copy"}
        </button>
      )}
      <span role="status" className="sr-only">
        {copied ? `copied ${command}` : ""}
      </span>
    </div>
  );
}

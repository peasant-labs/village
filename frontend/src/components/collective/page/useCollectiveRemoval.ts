"use client";

import { useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { getAuthHeaders } from "@/lib/api";
import { useRemoveGroupTranscript } from "@/lib/queries/groups";
import type { User } from "@/lib/types";

/** Who made the selection: a changed account must not act on it. */
interface Actor {
  id: string;
  authorization: string | undefined;
}

const NONE: ReadonlySet<string> = new Set();

/**
 * The owner's selection of transcripts to take out of the collective, and the
 * removal itself. The selection belongs to the account that made it: when the
 * signed-in account changes, the selection is dropped and nothing more is
 * removed. A transcript that could not be removed stays selected.
 */
export function useCollectiveRemoval(groupID: string) {
  const client = useQueryClient();
  const remove = useRemoveGroupTranscript();
  const active = useRef(false);
  const actor = useRef<Actor | null>(null);
  const [selected, setSelected] = useState<ReadonlySet<string>>(NONE);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const now = (): Actor => ({
    id: client.getQueryData<User>(["me"])?.id ?? "",
    authorization: getAuthHeaders().Authorization,
  });
  const isStill = (decision: Actor) => {
    const current = now();
    return !!decision.id && current.id === decision.id && current.authorization === decision.authorization;
  };

  function change(update: (current: Set<string>) => Set<string>) {
    if (active.current) return;
    const keep = actor.current !== null && isStill(actor.current);
    actor.current = now();
    setSelected((previous) => update(new Set(keep ? previous : NONE)));
  }

  function clear() {
    if (active.current) return;
    actor.current = null;
    setSelected(NONE);
    setError(null);
  }

  async function removeSelected(onAllRemoved: () => void) {
    const decision = actor.current;
    if (active.current) return;
    if (!decision || !isStill(decision)) {
      setSelected(NONE);
      return;
    }
    active.current = true;
    setBusy(true);
    setError(null);
    const failed = new Set<string>();
    try {
      for (const transcriptId of selected) {
        if (!isStill(decision)) return;
        try {
          await remove.mutateAsync({ groupId: groupID, transcriptId, decision });
        } catch (cause) {
          if (!isStill(decision)) return;
          failed.add(transcriptId);
          setError(cause instanceof Error ? cause.message : "the request failed");
        }
        if (!isStill(decision)) return;
      }
      setSelected(failed);
      if (failed.size === 0) onAllRemoved();
    } finally {
      active.current = false;
      setBusy(false);
      if (!isStill(decision) && actor.current === decision) {
        actor.current = null;
        setSelected(NONE);
      }
    }
  }

  return {
    selected,
    busy,
    error,
    clear,
    toggle: (id: string) => change((current) => {
      if (!current.delete(id)) current.add(id);
      return current;
    }),
    select: (ids: readonly string[], on: boolean) => change((current) => {
      for (const id of ids) {
        if (on) current.add(id);
        else current.delete(id);
      }
      return current;
    }),
    removeSelected,
  };
}

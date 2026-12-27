"use client";

import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Check, X, Clock } from "lucide-react";
import { Button } from "@/lib/ft-ui";
import { api } from "@/lib/api";
import { TranscriptApprovalTestId } from "./transcriptHeaderActionsNames";

export interface PendingReview {
  groupId: string;
  groupName: string;
}

export default function PendingApprovalBar({
  transcriptId,
  reviews,
}: {
  transcriptId: string;
  reviews: PendingReview[];
}) {
  const qc = useQueryClient();
  const [resolved, setResolved] = useState<Record<string, "approved" | "rejected">>({});

  const review = useMutation({
    mutationFn: ({ groupId, status }: { groupId: string; status: "approved" | "rejected" }) =>
      api(`/collectives/${groupId}/shares/${transcriptId}`, {
        method: "PATCH",
        body: JSON.stringify({ status }),
      }),
    onSuccess: (_data, vars) => {
      setResolved((prev) => ({ ...prev, [vars.groupId]: vars.status }));
      qc.invalidateQueries({ queryKey: ["transcript", transcriptId] });
      qc.invalidateQueries({ queryKey: ["group", vars.groupId] });
      qc.invalidateQueries({ queryKey: ["group-pending", vars.groupId] });
    },
  });

  const pending = reviews.filter((r) => !resolved[r.groupId]);
  if (pending.length === 0 && Object.keys(resolved).length === 0) return null;

  return (
    <div className="border-b border-warning/40 bg-warning-soft" data-testid={TranscriptApprovalTestId.Bar.wire}>
      <div className="max-w-[1600px] mx-auto px-6 py-2.5 flex flex-col gap-3">
        {pending.map((r) => (
          <div key={r.groupId} className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
            <div className="flex items-start gap-2 min-w-0">
              {/* Beside the first line, when the name takes several. */}
              <span className="flex h-[1lh] items-center shrink-0 text-[length:var(--fs-body)]">
                <Clock className="size-3.5 text-warning" />
              </span>
              <span className="min-w-0 text-[length:var(--fs-body)] text-ink [overflow-wrap:anywhere]">
                pending review in{" "}
                <span className="font-mono text-warning">{r.groupName}</span>
              </span>
            </div>
            <div className="flex items-center gap-2 shrink-0">
              <Button
                variant="primary"
                size="sm"
                icon={Check}
                onClick={() => review.mutate({ groupId: r.groupId, status: "approved" })}
                disabled={review.isPending}
              >
                approve
              </Button>
              <Button
                variant="ghost"
                size="sm"
                icon={X}
                onClick={() => review.mutate({ groupId: r.groupId, status: "rejected" })}
                disabled={review.isPending}
              >
                reject
              </Button>
            </div>
          </div>
        ))}
        {reviews
          .filter((r) => resolved[r.groupId])
          .map((r) => (
            <div key={r.groupId} className="flex items-center gap-2 text-[length:var(--fs-body)] text-ink-3">
              {resolved[r.groupId] === "approved" ? (
                <Check className="size-3.5 text-success" />
              ) : (
                <X className="size-3.5 text-danger" />
              )}
              <span className="truncate">
                <span className="font-mono">{r.groupName}</span> —{" "}
                {resolved[r.groupId] === "approved" ? "approved" : "rejected"}
              </span>
            </div>
          ))}
      </div>
    </div>
  );
}

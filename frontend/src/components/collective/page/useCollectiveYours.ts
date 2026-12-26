"use client";

import { VillageShareStatus } from "@peasant-labs/schema";
import { useGroupedMyShares } from "@/lib/queries/groupedCollectives";
import { useMyGroupShares } from "@/lib/queries/groups";
import { GROUPED_TOP_LEVEL_PAGE_SIZE } from "@/lib/queries/helperGroups";
import { joinFailures, useRequestFailure } from "@/lib/requestFailure";

/**
 * What the viewer published to one collective, the helper threads grouped under
 * it included. The page reads it once: it decides whether the viewer has a list
 * of their own to show, and that list draws the same read.
 */
export function useCollectiveYours(groupID: string, enabled: boolean) {
  const shares = useMyGroupShares(groupID, enabled);
  const grouped = useGroupedMyShares(groupID, { limit: GROUPED_TOP_LEVEL_PAGE_SIZE }, enabled);
  const failure = joinFailures(useRequestFailure(shares, groupID), useRequestFailure(grouped, groupID));
  const rows = shares.data;
  return {
    rows,
    loading: shares.isPending,
    grouped,
    failure,
    /** There is something to list. A failed read counts, so the list can say what went wrong. */
    any: (rows?.length ?? 0) > 0 || grouped.items.length > 0 || grouped.remainingItems > 0 || failure !== null,
    waiting: (rows ?? []).filter((share) => share.status === VillageShareStatus.Pending).length,
  };
}

export type CollectiveYoursRead = ReturnType<typeof useCollectiveYours>;

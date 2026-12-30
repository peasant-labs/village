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
  const sharesFailure = useRequestFailure(shares, groupID);
  const groupedFailure = useRequestFailure(grouped, groupID);
  const failure = joinFailures(sharesFailure, groupedFailure);
  const rows = shares.data;
  return {
    rows,
    loading: shares.isPending,
    grouped,
    failure,
    /** Both reads have answered or failed. Asking again after a failure doesn't undo it. */
    answered: (!shares.isPending || sharesFailure !== null) && (!grouped.isPending || groupedFailure !== null),
    /** There is something to list. A failed read counts, so the list can say what went wrong. */
    any: (rows?.length ?? 0) > 0 || grouped.items.length > 0 || grouped.remainingItems > 0 || failure !== null,
    waiting: (rows ?? []).filter((share) => share.status === VillageShareStatus.Pending).length,
  };
}

export type CollectiveYoursRead = ReturnType<typeof useCollectiveYours>;

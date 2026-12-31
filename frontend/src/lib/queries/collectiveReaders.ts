import { useQuery } from "@tanstack/react-query";
import { VillageCollectiveDataAccess } from "@peasant-labs/schema";
import { collectiveReaders, type CollectiveReaders } from "@/lib/collectiveReaders";
import type { Group, GroupMember } from "@/lib/types";
import { useCollectiveReadBinding } from "./groups";

/**
 * Who can read what the viewer publishes to a collective, or `null` while that
 * is not known: the reads are running, one failed, they disagree, or the
 * collective's policy is no longer the `dataAccess` the caller shows.
 *
 * The answer is read again each time a component asks, and never kept, because
 * it is shown to somebody who is about to publish. A public collective is not
 * read: everybody can read there.
 */
export function useCollectiveReaders(id: string, dataAccess: VillageCollectiveDataAccess): CollectiveReaders | null {
  const { viewer, version, isLoading, read } = useCollectiveReadBinding();
  const roster = useQuery({
    queryKey: ["collective-readers", id, viewer, version],
    queryFn: async ({ signal }) => {
      const [detail, yours] = await Promise.all([
        read<{ group: Group; members: GroupMember[] | null; your_role: string }>(`/collectives/${encodeURIComponent(id)}?limit=1`, signal),
        read<Group[] | null>("/collectives", signal),
      ]);
      return {
        group: detail.group,
        members: detail.members ?? [],
        yourRole: detail.your_role,
        memberCount: yours?.find((g) => g.id === id)?.member_count,
      };
    },
    enabled: !isLoading && dataAccess !== VillageCollectiveDataAccess.Public,
    staleTime: 0,
    gcTime: 0,
  });
  if (!roster.data || roster.isError || roster.data.group.data_access !== dataAccess) return null;
  return collectiveReaders(roster.data, viewer);
}

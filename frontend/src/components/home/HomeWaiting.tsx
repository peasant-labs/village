"use client";

import { VillageCollectiveViewerRole } from "@peasant-labs/schema";

import Link from "next/link";
import { useAuth } from "@/providers/AuthProvider";
import { useGroups } from "@/lib/queries/groups";
import { formatInteger } from "@/lib/ft-ui";
import type { ContributedCollective } from "@/lib/types";

function plural(n: number, one: string, many: string): string {
  return `${formatInteger(n)} ${n === 1 ? one : many}`;
}

/**
 * The collectives still reviewing something the viewer published to them.
 *
 * A curated collective's members read a transcript only once its owner
 * approves it, so the list row's readers cell does not name that collective
 * yet; this line says it is on its way. Nothing waiting draws nothing; the page
 * says so itself when this read fails.
 */
export default function HomeWaiting({ contributions }: { contributions: readonly ContributedCollective[] }) {
  const { user, isLoggedIn } = useAuth();
  // This is the membership read the sidebar and home totals already share.
  // A pending contribution alone never grants permission to decide it.
  const memberships = useGroups({ enabled: isLoggedIn });
  const owned = new Set(!memberships.isError
    ? (memberships.data ?? []).filter((c) => c.role === VillageCollectiveViewerRole.Owner).map((c) => c.id)
    : []);
  const waiting = contributions.filter((c) => c.pending_count > 0);

  if (waiting.length === 0) return null;

  return (
    <ul className="on-waiting" aria-label="waiting for approval" data-testid="home-waiting">
      {waiting.map((c) => {
        const canReview = owned.has(c.id);
        const profile = user?.github_username;
        const href = canReview
          ? `/collectives/${encodeURIComponent(c.id)}/review`
          : profile
            ? `/users/${encodeURIComponent(profile)}?collective=${encodeURIComponent(c.id)}#contributions`
            : `/collectives/${encodeURIComponent(c.id)}`;
        return (
          <li key={c.id} data-testid="home-waiting-collective">
            <span>
              <span className="tabular-nums">{plural(c.pending_count, "transcript", "transcripts")}</span> waiting for{" "}
              {canReview ? "your" : "the owner's"} approval in <span className="on-keep-case">{c.name}</span>
            </span>{" "}
            <Link href={href} className="on-link" aria-label={`${canReview ? "review" : "view"} submissions for ${c.name}`}>
              {canReview ? "review" : "view"}
            </Link>
          </li>
        );
      })}
    </ul>
  );
}

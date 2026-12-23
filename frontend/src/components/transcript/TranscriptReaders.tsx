"use client";

import { useId } from "react";
import { VillageTranscriptVisibility } from "@peasant-labs/schema";
import Link from "next/link";
import { Eye } from "lucide-react";
import { TranscriptReadersTestId } from "./transcriptHeaderActionsNames";
import { CollectiveSwatch } from "@/components/online/Page";

/** How many collectives show before `+N`. */
const COLLECTIVES_SHOWN = 2;

/**
 * Who can read the transcript now, for its owner, in the header's chip row: the
 * first collectives, each leading to its page, and a `+N` that opens `manage
 * access`, which lists them all. A public transcript is readable by anyone with
 * the link, whatever collectives also hold it. It draws nothing while the
 * collectives load, or when there are none: that nobody else can read it is not
 * something this list alone can promise.
 */
export default function TranscriptReaders({
  collectives,
  visibility,
  onManageAccess,
}: {
  collectives: { id: string; name: string }[] | undefined;
  visibility: "private" | "shared" | "public";
  onManageAccess: () => void;
}) {
  const titleId = useId();
  const open = visibility === VillageTranscriptVisibility.Public;
  if (!open && (collectives ?? []).length === 0) return null;
  const more = open ? 0 : collectives!.length - COLLECTIVES_SHOWN;

  return (
    <section className="on-chiprow" aria-labelledby={titleId} data-testid={TranscriptReadersTestId.Root.wire}>
      <span className="on-chiprow-lead" id={titleId}>
        <Eye aria-hidden="true" />
        readable by
      </span>
      <ul className="on-chips">
        {open ? (
          <li>
            <span className="chip">anyone with the link</span>
          </li>
        ) : (
          collectives!.slice(0, COLLECTIVES_SHOWN).map((collective) => (
            <li key={collective.id}>
              <Link className="chip" href={`/collectives/${encodeURIComponent(collective.id)}`}>
                <CollectiveSwatch id={collective.id} />
                {collective.name}
              </Link>
            </li>
          ))
        )}
        {more > 0 && (
          <li>
            <button
              type="button"
              className="chip tabular-nums"
              aria-label={`${more} more ${more === 1 ? "collective" : "collectives"}, manage access`}
              onClick={onManageAccess}
            >
              +{more}
            </button>
          </li>
        )}
      </ul>
    </section>
  );
}

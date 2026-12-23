import Link from "next/link";
import { CollectiveSwatch } from "@/components/online/Page";

/** A collective's name in the transcript header, leading to its page. */
export function CollectiveChip({ collective, note }: { collective: { id: string; name: string }; note?: string }) {
  return (
    <Link className="chip" href={`/collectives/${encodeURIComponent(collective.id)}`}>
      <CollectiveSwatch id={collective.id} />
      {collective.name}
      {note && <span className="on-chip-note">{note}</span>}
    </Link>
  );
}

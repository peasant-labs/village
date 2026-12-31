"use client";

import { Fragment, type ReactNode } from "react";
import { VillageCollectiveAcceptanceMode, VillageCollectiveDataAccess } from "@peasant-labs/schema";
import { PublicReadNotice, readsPublicly } from "@/components/collective/publicReadNotice";
import type { CollectiveReaders } from "@/lib/collectiveReaders";
import { TAB_PARAM } from "@/lib/collectiveSections";
import { useCollectiveReaders } from "@/lib/queries/collectiveReaders";
import { ConfirmContributeLabel } from "./confirmContributeLabel";
import { ConfirmContributeTestId } from "./confirmContributeTestId";

/** The collective a transcript is about to be published to. */
export interface CollectiveTarget {
  id: string;
  name: string;
  /** Who the collective lets read what is published to it. */
  dataAccess: VillageCollectiveDataAccess;
  /** How it takes submissions and people: a curated one is joined by invitation. */
  acceptanceMode: VillageCollectiveAcceptanceMode;
  /** Whether this submission waits for an owner, when that is known already.
   *  Otherwise it waits in a curated collective. */
  waits?: boolean;
}

/**
 * Who can read the transcripts, and when. A curated collective holds every
 * submission until an owner approves it, and its owners can read one while it
 * waits, so the line names them first. It restates the server's answers and
 * decides nothing: until the people are known it says what the collective's
 * two policies say, and publishing never waits for it.
 */
export default function CollectiveReadersLine({ collective, count }: { collective: CollectiveTarget; count: number }) {
  const { id, dataAccess, acceptanceMode, waits = acceptanceMode === VillageCollectiveAcceptanceMode.Curated } = collective;
  const readers = useCollectiveReaders(id, dataAccess);
  const all = count === 1 ? "it" : `all ${count}`;
  const them = count === 1 ? "it" : "them";
  const what = waits ? them : all;
  const review = waits && `its owners can read ${all} now, to review ${them}. `;

  let who: ReactNode;
  if (readers?.kind === "only_you") {
    const later = dataAccess === VillageCollectiveDataAccess.Contributors
      ? `${whoJoins(collective)}, or ${acceptanceMode === VillageCollectiveAcceptanceMode.Curated ? "publish" : "publishes"} to it,`
      : whoJoins(collective);
    who = <>only you are in this collective. {waits && `once an owner approves ${them}, `}{later} can also read {what}.</>;
  } else {
    who = <>{waits && "once one approves, "}{readers ? <People readers={readers} collective={collective} what={what} /> : whoReads(dataAccess, what)}</>;
  }
  return (
    <p data-testid={ConfirmContributeTestId.Readers.wire} aria-live="polite">
      {review}{who}
    </p>
  );
}

/** What the read policy alone says. */
function whoReads(dataAccess: VillageCollectiveDataAccess, what: string): string {
  if (readsPublicly(dataAccess)) return PublicReadNotice.Line.wire;
  return dataAccess === VillageCollectiveDataAccess.Contributors
    ? `its members, and everyone who publishes to it, can read ${what}.`
    : `its members can read ${what}.`;
}

/**
 * The people who join later and can read. People who join a collective by
 * themselves become contributors, who read only where people who publish can. A
 * curated collective is joined by invitation, which makes a member.
 */
function whoJoins({ dataAccess, acceptanceMode }: CollectiveTarget): string {
  return dataAccess === VillageCollectiveDataAccess.Contributors && acceptanceMode !== VillageCollectiveAcceptanceMode.Curated
    ? "anyone who joins later"
    : "members who join later";
}

function People({ readers, collective, what }: {
  readers: Exclude<CollectiveReaders, { kind: "only_you" }>;
  collective: CollectiveTarget;
  what: string;
}) {
  const later = collective.dataAccess === VillageCollectiveDataAccess.Contributors
    ? `everyone who publishes to it, and ${whoJoins(collective)}, can also read ${what}.`
    : `${whoJoins(collective)} can also read ${what}.`;
  if (readers.kind === "named") {
    // A name is the person's own text, so it keeps its case and its direction.
    const people: ReactNode[] = ["you", ...readers.names.map((name, i) => <bdi key={i}>{name}</bdi>)];
    if (readers.unnamed > 0) people.push(`${readers.unnamed} more`);
    return <>{people.map((person, i) => (
      <Fragment key={i}>{i === 0 ? "" : i === people.length - 1 ? " and " : ", "}{person}</Fragment>
    ))} can read {what}. {later}</>;
  }
  return (
    <>
      {readers.besideYou && "you and "}its <span className="tabular-nums">{readers.count}</span> {readers.count === 1 ? "member" : "members"} can read {what}. {later}
      {readers.listed && (
        <>
          {" "}
          {/* In its own tab, so what was chosen to publish is still here. */}
          <a href={`/collectives/${encodeURIComponent(collective.id)}?${TAB_PARAM}=members`} target="_blank" rel="noopener noreferrer" className="whitespace-nowrap underline focus-mono">
            {ConfirmContributeLabel.SeeMembers.wire}
          </a>
        </>
      )}
    </>
  );
}

"use client";

import { VillageCollectiveViewerRole } from "@peasant-labs/schema";

import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import { HomeTestId } from "@/app/homeTestId";
import { useAuth } from "@/providers/AuthProvider";
import { useGroups } from "@/lib/queries/groups";
import { formatInteger } from "@/lib/ft-ui";
import { isHiddenLeft, loadHiddenLeft, saveHiddenLeft, transcriptsLeft, type TranscriptsLeft } from "@/lib/transcriptsLeft";
import type { ContributedCollective, User } from "@/lib/types";
import { HomeWaitingLabel } from "./homeWaitingNames";

/** With more collectives than this, one line counts them. */
const LINES_FOR_LEFT = 2;

function plural(n: number, one: string, many: string): string {
  return `${formatInteger(n)} ${n === 1 ? one : many}`;
}

/** Where a person sees what they published to collectives, on their own profile. */
function contributionsHref(username: string, collectiveID?: string): string {
  const query = collectiveID ? `?collective=${encodeURIComponent(collectiveID)}` : "";
  return `/users/${encodeURIComponent(username)}${query}#contributions`;
}

/**
 * What home says about the viewer's own transcripts in collectives, one line each:
 *
 * - The collectives still reviewing something the viewer published to them. A
 *   curated collective's members read a transcript only once its owner approves
 *   it, so the list row's readers cell does not name that collective yet; the
 *   line says it is on its way.
 * - The collectives that hold transcripts of theirs while they are not a member.
 *   What waits there is counted in that line, and has no waiting line as well.
 *
 * Nothing to say draws nothing; the page says so itself when the read of the
 * contributions fails.
 */
export default function HomeWaiting({ contributions }: { contributions: readonly ContributedCollective[] }) {
  const { user } = useAuth();
  if (!user) return null;
  // What was hidden belongs to one account.
  return <HomeWaitingLines key={user.id} user={user} contributions={contributions} />;
}

function HomeWaitingLines({ user, contributions }: { user: User; contributions: readonly ContributedCollective[] }) {
  // This is the membership read the sidebar and home totals already share.
  // A pending contribution alone never grants permission to decide it.
  const memberships = useGroups();
  const [hidden, setHidden] = useState(() => loadHiddenLeft(user.id));
  const [saysHidden, setSaysHidden] = useState(false);
  const said = useRef<HTMLParagraphElement>(null);

  // The pressed button leaves with its line, so the keyboard goes where the line was.
  useEffect(() => {
    if (saysHidden) said.current?.focus();
  }, [saysHidden, hidden]);

  // Which line a collective gets depends on the memberships, so none is drawn before they answer.
  if (memberships.isPending) return null;

  // Without the memberships nothing here may say that somebody is or isn't a member.
  // After a failed refresh the last answer still stands.
  const groups = memberships.data;
  const owned = new Set((groups ?? []).filter((c) => c.role === VillageCollectiveViewerRole.Owner).map((c) => c.id));
  const allLeft = groups ? transcriptsLeft(contributions, groups) : [];
  const leftIn = new Set(allLeft.map((left) => left.collectiveID));
  const waiting = contributions.filter((c) => c.pending_count > 0 && !leftIn.has(c.id));
  const left = allLeft.filter((l) => !isHiddenLeft(l, hidden));

  const hide = (lines: readonly TranscriptsLeft[]) => {
    saveHiddenLeft(user.id, lines);
    setHidden((before) => ({ ...before, ...Object.fromEntries(lines.map((l) => [l.collectiveID, l.count])) }));
    setSaysHidden(true);
  };

  return (
    <>
      {saysHidden && (
        <p ref={said} tabIndex={-1} className="sr-only">
          {HomeWaitingLabel.Hidden.wire}
        </p>
      )}
      {(waiting.length > 0 || left.length > 0) && (
        <ul className="on-waiting" aria-label={HomeWaitingLabel.List.wire} data-testid={HomeTestId.CollectiveLines.wire}>
          {waiting.map((c) => {
            const canReview = owned.has(c.id);
            return (
              <li key={c.id} data-testid={HomeTestId.WaitingLine.wire}>
                <span>
                  <span className="tabular-nums">{plural(c.pending_count, "transcript", "transcripts")}</span> waiting for{" "}
                  {canReview ? "your" : "the owner's"} approval in <span className="on-keep-case">{c.name}</span>
                </span>{" "}
                <Link
                  href={canReview ? `/collectives/${encodeURIComponent(c.id)}/review` : contributionsHref(user.github_username, c.id)}
                  className="on-link"
                  aria-label={`${canReview ? "review" : "view"} submissions for ${c.name}`}
                >
                  {canReview ? "review" : "view"}
                </Link>
              </li>
            );
          })}
          {left.length > LINES_FOR_LEFT ? (
            <li data-testid={HomeTestId.LeftLine.wire}>
              <span>
                you are not a member of{" "}
                <Link href={contributionsHref(user.github_username)} className="on-link">
                  <span className="tabular-nums">{plural(left.length, "collective", "collectives")}</span>
                </Link>{" "}
                that still have transcripts of yours.
              </span>{" "}
              <HideButton about={plural(left.length, "collective", "collectives")} onHide={() => hide(left)} />
            </li>
          ) : (
            left.map((l) => (
              <li key={l.collectiveID} data-testid={HomeTestId.LeftLine.wire}>
                <span>
                  you are not a member of <span className="on-keep-case">{l.name}</span>.{" "}
                  <Link href={`/collectives/${encodeURIComponent(l.collectiveID)}`} className="on-link">
                    <span className="tabular-nums">{formatInteger(l.count)}</span> of your transcripts
                  </Link>{" "}
                  {l.count === 1 ? "is" : "are"} still there.
                </span>{" "}
                <HideButton about={l.name} onHide={() => hide([l])} />
              </li>
            ))
          )}
        </ul>
      )}
    </>
  );
}

/** Puts one line away on this device. Its name says which one, for whoever hears the buttons alone. */
function HideButton({ about, onHide }: { about: string; onHide: () => void }) {
  return (
    <button type="button" className="on-link" aria-label={`${HomeWaitingLabel.Hide.wire} the line about ${about}`} onClick={onHide}>
      {HomeWaitingLabel.Hide.wire}
    </button>
  );
}

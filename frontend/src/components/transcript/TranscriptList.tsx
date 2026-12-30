"use client";

import { closed } from "@peasant-labs/fairtrade/closed-value";
import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import { Pencil, Trash2 } from "lucide-react";
import { Avatar, Button, formatCount, ProviderName, Tag, VisibilityEye } from "@/lib/ft-ui";
import { isHarness } from "@/lib/harness";
import TranscriptEditDialog from "./TranscriptEditDialog";
import { EditTranscriptLabel } from "./editTranscriptLabel";
import ChildSessionDisclosure from "./ChildSessionDisclosure";
import { deleteQuestionLabel, openTranscriptLabel, TranscriptRowLabel, TranscriptRowTestId } from "./transcriptRowLabel";
import type { Transcript, TranscriptRow } from "@/lib/types";
import {
  formatModelName,
  resolveAttribution,
  transcriptTokens,
} from "@/lib/format";
import { isAgentSession } from "@/lib/sessionOrigin";
import { useDeleteTranscript } from "@/lib/queries/transcripts";
import { isOwnedBy } from "@/lib/publicOwner";
import { NO_READERS, readersOf } from "@/lib/homeView";
import { useAuth } from "@/providers/AuthProvider";
import { cn } from "@/lib/utils";
import { transcriptHref, type TranscriptContext } from "@/lib/transcriptContext";

/** The test ids this component renders. */
const TranscriptListTestIdValues = {
  Turns: closed("transcript-list-turns", "the turn count a list row states"),
} as const;

export type TranscriptListTestId = (typeof TranscriptListTestIdValues)[keyof typeof TranscriptListTestIdValues];
export const TranscriptListTestId = TranscriptListTestIdValues;

/**
 * One fact a row can state on the line under its title.
 *
 * A closed set rather than free-form nodes, so every list in this app states a
 * fact the SAME way: a collective's browse table and a repository's rows carry
 * different columns, and before this they each spelled a token count and a date
 * in their own words. A surface names the facts it wants; it does not describe
 * how one is drawn.
 *
 * A new member is added HERE, once, and is then available to every list.
 */
export type TranscriptRowFact =
  | "provider"
  | "model"
  | "date"
  | "turns"
  | "tokens"
  | "branch";

/**
 * What a row states when its list says nothing: what every transcript list
 * showed before a list could choose, so an existing caller is unchanged.
 */
export const DEFAULT_TRANSCRIPT_ROW_FACTS: readonly TranscriptRowFact[] = [
  "provider",
  "date",
  "turns",
];

/**
 * A list where the viewer picks rows out to act on together.
 *
 * The selected set and the action over it belong to the surface, not to the
 * list: a collective owner selects contributions in order to remove them from
 * the collective, which is that page's decision to make. The list only draws
 * the box and reports the click.
 *
 * A folded child row carries a box of its own, so a session started by another
 * session can be picked out exactly like any other row.
 */
export interface TranscriptRowSelection {
  /** Transcript ids currently picked out. */
  selectedIDs: ReadonlySet<string>;
  /** The viewer clicked one row's box. */
  onToggle: (transcriptID: string) => void;
}

interface TranscriptListProps {
  items: TranscriptRow[];
  /** When true, render Edit/Delete actions for rows the current viewer owns. */
  showOwnerActions?: boolean;
  /** Header text rendered above the list. Pass null/undefined to omit. */
  title?: string | null;
  /** Optional right-side counter / annotation in the header. */
  headerAside?: React.ReactNode;
  /** Empty-state body (rendered inside the panel when items is empty). */
  emptyState?: React.ReactNode;
  /** Drop the outer panel chrome — used when the list is embedded inside
   *  an existing bordered container (e.g. the user-profile library panel). */
  bare?: boolean;
  /** When true, hide the owner avatar + username pill (e.g. on /publish where
   *  everything is the viewer's own). The visibility eye still renders. */
  hideOwner?: boolean;
  /** When true, leave the visibility eye out. A collective's list says nothing
   *  with it: every row there is shared with that collective. */
  hideVisibility?: boolean;
  /** The sessions each row started, keyed by that row's `transcript.id`.
   *
   *  A row named here renders an expandable chip beneath it holding those
   *  sessions. Omitting this prop is what a list that has no answer to "whose
   *  children are these" passes: discovery folds started sessions away without
   *  offering them anywhere, so it passes nothing and no chip is drawn.
   *
   *  The caller owns the grouping because the caller owns the rows: a list that
   *  shows only its five most recent parents still hangs every child off them,
   *  which it can only do by grouping before it slices. */
  childSessions?: Map<string, TranscriptRow[]>;
  /** The facts each row states under its title, in the order given. Defaults to
   *  {@link DEFAULT_TRANSCRIPT_ROW_FACTS}. */
  facts?: readonly TranscriptRowFact[];
  /** Draw a selection box on every row and report clicks. Omit on a list the
   *  viewer does not select from. */
  selection?: TranscriptRowSelection;
  /** Link each handle to that person's profile. A collective's browse list is
   *  the app's way into a contributor's library, so the handle is the way
   *  there; a list of one person's own sessions has nowhere to go. */
  linkOwner?: boolean;
  /** Render the grouped helper disclosures an item carries, if any. Supplied by
   *  a surface reading the grouped list response; omitted on a flat list, where
   *  there is nothing to disclose and no request is made. */
  helperGroupSlot?: (item: TranscriptRow) => React.ReactNode;
  /** Where these rows are listed, carried by each row's link so the
   *  transcript page marks that place in the sidebar and its trail. */
  context?: TranscriptContext;
}

export default function TranscriptList({
  items,
  showOwnerActions = false,
  title,
  headerAside,
  emptyState,
  bare = false,
  hideOwner = false,
  hideVisibility = false,
  childSessions,
  facts = DEFAULT_TRANSCRIPT_ROW_FACTS,
  selection,
  linkOwner = false,
  helperGroupSlot,
  context,
}: TranscriptListProps) {
  const { user } = useAuth();
  const viewerId = user?.id;

  const rows =
    items.length > 0 ? (
      <div className="divide-y divide-rule">
        {items.map((item) => {
          const started = childSessions?.get(item.transcript.id);
          const carriesChip = started !== undefined && started.length > 0;
          const row = (
            <Row
              item={item}
              canManage={showOwnerActions && isOwnedBy(item.owner, viewerId)}
              viewerId={viewerId}
              hideOwner={hideOwner}
              hideVisibility={hideVisibility}
              bottomSpace={carriesChip ? "tight" : "default"}
              facts={facts}
              selection={selection}
              linkOwner={linkOwner}
              context={context}
            />
          );
          // A row and the chip of sessions it started are ONE unit of the
          // divided list, so the rule falls between a parent and the next
          // parent rather than between a parent and its own chip.
          return !carriesChip ? (
            <div key={item.transcript.id}>
              {row}
              {helperGroupSlot?.(item)}
            </div>
          ) : (
            <div key={item.transcript.id}>
              {row}
              {helperGroupSlot?.(item)}
              <ChildSessionDisclosure
                parentTranscriptID={item.transcript.id}
                childSessions={started}
                showOwnerActions={showOwnerActions}
                hideOwner={hideOwner}
                hideVisibility={hideVisibility}
                facts={facts}
                selection={selection}
                linkOwner={linkOwner}
                helperGroupSlot={helperGroupSlot}
                context={context}
              />
            </div>
          );
        })}
      </div>
    ) : (
      emptyState ?? null
    );

  if (bare) return <>{rows}</>;

  return (
    <section className="border border-rule bg-surface">
      {title != null && (
        <div className="flex items-center justify-between border-b border-rule px-5 py-3">
          <span className="text-sm font-medium text-ink">{title}</span>
          {headerAside}
        </div>
      )}
      {rows}
    </section>
  );
}

/**
 * How much room a row leaves under itself.
 *
 * `default` is an ordinary row. `tight` is a row whose own chip of started
 * sessions follows it: at the full gap the chip reads as a break between two
 * separate things, rather than as one row and what hangs off it.
 *
 * A closed set rather than a boolean, so a third rhythm has to be named and
 * described here instead of arriving as a second flag to combine at each row.
 */
type RowBottomSpace = "default" | "tight";

/**
 * One fact drawn, or null when this row cannot state it.
 *
 * Returning null rather than a dash is deliberate: the line under a title reads
 * as a sentence about the session, and "— · — · 3 turns" states nothing three
 * times. A column in a table needs a placeholder because the column exists
 * whether or not the row fills it; a fact on a line does not.
 */
function factNode(fact: TranscriptRowFact, t: Transcript): React.ReactNode {
  switch (fact) {
    case "provider":
      return isHarness(t.model_provider) ? (
        <ProviderName harness={t.model_provider} />
      ) : (
        <Tag>{t.model_provider}</Tag>
      );
    // A session that names no model is named by its harness, as other lists name it.
    case "model":
      return t.model_name ? (
        <span className="font-mono">{formatModelName(t.model_name, t.model_provider)}</span>
      ) : t.model_provider ? factNode("provider", t) : null;
    case "date":
      return (
        <span className="font-mono tabular-nums">
          {new Date(t.published_at).toLocaleDateString("en-US", {
            month: "short",
            day: "numeric",
            year: "numeric",
          })}
        </span>
      );
    case "turns":
      return t.displayed_turn_count == null ? null : (
        <span className="font-mono tabular-nums" data-testid={TranscriptListTestId.Turns.wire}>
          {t.displayed_turn_count} turns
        </span>
      );
    case "tokens": {
      // A transcript with no counted tokens at all states nothing rather than
      // claiming zero, which would read as a session that spent nothing.
      if (t.token_count == null && t.tokens_in == null && t.tokens_out == null) return null;
      return (
        <span className="font-mono tabular-nums">
          {formatCount(transcriptTokens(t))} tok
        </span>
      );
    }
    case "branch":
      return t.git_branch == null || t.git_branch.trim() === "" ? null : (
        <span className="font-mono truncate" title={t.git_branch}>
          {t.git_branch}
        </span>
      );
    default:
      return assertFactExhaustive(fact);
  }
}

/** Compile-time proof that every {@link TranscriptRowFact} is drawn. Adding a
 *  member without a `case` above fails the BUILD rather than silently drawing
 *  nothing on every list that asks for it. */
function assertFactExhaustive(fact: never): never {
  throw new Error(`unhandled transcript row fact: ${String(fact)}`);
}

/** Who can read a row, in words: a phone has no hover to explain an icon. Null
 *  when the server names nobody to a reader who isn't the owner. */
function readersWords(item: TranscriptRow, isOwn: boolean): string | null {
  const [first, ...others] = readersOf(item);
  if (first === undefined) return isOwn ? NO_READERS : null;
  return others.length === 0 ? first : `${first} +${others.length}`;
}

function Row({
  item,
  canManage,
  viewerId,
  hideOwner,
  hideVisibility = false,
  bottomSpace = "default",
  facts = DEFAULT_TRANSCRIPT_ROW_FACTS,
  selection,
  linkOwner = false,
  context,
}: {
  item: TranscriptRow;
  canManage: boolean;
  viewerId: string | undefined;
  hideOwner: boolean;
  hideVisibility?: boolean;
  bottomSpace?: RowBottomSpace;
  facts?: readonly TranscriptRowFact[];
  selection?: TranscriptRowSelection;
  linkOwner?: boolean;
  context?: TranscriptContext;
}) {
  const { transcript: t, owner, shares } = item;
  const attribution = resolveAttribution(owner);
  const profile = attribution.profile;
  const [editOpen, setEditOpen] = useState(false);
  const [confirmingDelete, setConfirmingDelete] = useState(false);
  const del = useDeleteTranscript();
  // The question replaces the buttons that asked for it, so the keyboard goes to
  // the question, and back to `delete` when it is called off.
  const questionRef = useRef<HTMLDivElement>(null);
  const deleteRef = useRef<HTMLButtonElement>(null);
  const wasAsking = useRef(false);
  useEffect(() => {
    if (confirmingDelete) questionRef.current?.focus();
    else if (wasAsking.current) deleteRef.current?.focus();
    wasAsking.current = confirmingDelete;
  }, [confirmingDelete]);

  const displayTitle = t.title || "untitled";
  // Only the facts this row can actually state, paired with the fact that
  // produced each, so the separators fall between the ones that survive rather
  // than before each one.
  //
  // `facts` is an ordinary array and nothing forbids a caller repeating a
  // member, so the key below pairs the fact with its POSITION. Keying on the
  // fact alone would collide on a repeat.
  const statedFacts = facts
    .map((fact) => ({ fact, node: factNode(fact, t) }))
    .filter((stated) => stated.node !== null);
  const selectable = selection !== undefined;
  // One person's own list: on a phone its rows say who can read them, in words.
  const saysReaders = hideOwner && !hideVisibility;
  const readers = saysReaders ? readersWords(item, isOwnedBy(owner, viewerId)) : null;
  const selected = selection?.selectedIDs.has(t.id) ?? false;

  const ownerFace = (
    <span aria-hidden="true">
      <Avatar name={attribution.label} initials={attribution.anonymous ? "?" : undefined} src={profile?.avatar_url ?? undefined} />
    </span>
  );
  const ownerLabel = <span className="on-transcript-owner-label" title={attribution.label}>{attribution.label}</span>;
  // Anonymous attribution stays unlinked: even an href would name its author.
  const ownerPill = linkOwner && profile ? (
    <Link href={`/users/${encodeURIComponent(profile.username)}`} className="on-transcript-owner focus-mono hover:underline">
      {ownerFace}{ownerLabel}
    </Link>
  ) : <span className="on-transcript-owner">{ownerFace}{ownerLabel}</span>;

  function handleDelete(e: React.MouseEvent) {
    e.preventDefault();
    e.stopPropagation();
    del.mutate(t.id);
  }

  return (
    <div
      className={cn(
        "group on-transcript-list-row relative flex items-center gap-3 px-5 transition-colors hover:bg-surface-hover",
        selectable && "is-selectable",
        saysReaders && "says-readers",
        confirmingDelete && "is-asking",
        // One design-system spacing step closer when the row's own chip follows
        // it. The chip's control cannot close the gap from its own side: it
        // carries a 44px minimum for its hit target, which its content does not
        // fill, so its padding is not what decides where its label sits.
        //
        // The top is restated at its ORIGINAL value rather than left to the
        // shorthand, so only the bottom moves and the row still opens the same
        // distance below the row above it.
        //
        // These two are design-system tokens where the rest of this file uses
        // Tailwind's own scale. The two scales are NOT interchangeable: `py-3`
        // and `var(--sp-3)` are both 12px, which is why the top can be restated
        // in either, but `px-5` here is 20px while `var(--sp-5)` is 24px. Do not
        // convert the rest of this row to tokens on the strength of these two.
        bottomSpace === "tight"
          ? "pt-[var(--sp-3)] pb-[var(--sp-2)]"
          : "py-3",
      )}
    >
      {/* The whole row is a link to the detail page, except for the action
          area on the right. The link is absolutely positioned over the row
          and the action cluster sits in front with z-index. */}
      <Link
        href={transcriptHref(t.id, context)}
        className="absolute inset-0 focus-mono cursor-pointer"
        aria-label={openTranscriptLabel(displayTitle)}
      />

      {/* In front of the row-wide link, so picking a row out does not open it.
          A real checkbox input, so the box is reachable by keyboard and reports
          its own checked state, rather than a styled span that a screen reader
          reads as nothing. */}
      {selectable && (
        <label
          className="on-transcript-row-check relative z-10 flex shrink-0 items-center justify-center"
          onClick={(e) => e.stopPropagation()}
        >
          <input
            type="checkbox"
            checked={selected}
            onChange={() => selection?.onToggle(t.id)}
            aria-label={`select transcript ${displayTitle}`}
            className="size-3.5 cursor-pointer accent-[var(--mark)] focus-mono"
          />
        </label>
      )}

      <div className="on-transcript-row-content min-w-0 flex-1 flex flex-col gap-0.5">
        <span className="font-[family-name:var(--font-body)] text-[length:var(--fs-body)] text-ink font-medium truncate">
          {displayTitle}
        </span>
        {/* The facts wrap onto a second line on a narrow row rather than
            clipping mid-date beside the owner. */}
        <span className="font-[family-name:var(--font-mono)] text-[length:var(--fs-label)] text-ink-3 flex flex-wrap items-center gap-x-1.5 gap-y-0.5 min-w-0">
          {/* The separator falls BETWEEN facts, so a row that cannot state one
              of them does not open with a stray mark or end with one. It
              travels with the fact before it, so a wrapped line never starts
              with one. */}
          {readers && <span className="on-transcript-readers" data-testid={TranscriptRowTestId.Readers.wire}>{readers}</span>}
          {statedFacts.map(({ fact, node }, i) => (
            <span key={`${fact}-${i}`} data-fact={fact} className="inline-flex items-center gap-1.5 whitespace-nowrap">
              {node}
              {(i < statedFacts.length - 1 || isAgentSession(t.session_origin)) && (
                <span className="text-rule">&middot;</span>
              )}
            </span>
          ))}
          {/* The row says what it is wherever it appears, so a session that
              reached the page through a direct link or a collective list is
              labelled the same way it is inside the collapsed group. This is
              not a chosen fact: what a row IS cannot be turned off by the list
              it happens to sit in. */}
          {isAgentSession(t.session_origin) && (
            <span className="inline-flex items-center gap-1.5 whitespace-nowrap">
              <span
                data-testid="agent-session-badge"
                className="font-mono text-[length:var(--fs-label)] text-ink-3 border border-rule px-1"
              >
                agent session
              </span>
            </span>
          )}
        </span>
      </div>

      {/* The owner keeps to its width: a long handle ends in an ellipsis
          (named in full on hover) rather than pushing the title and its facts
          out of the row. */}
      {(!hideOwner || !hideVisibility) && <div className={cn("relative z-10 on-transcript-attribution", hideOwner && "is-owner-hidden", hideVisibility && "is-visibility-hidden")}>
        {!hideOwner && <>{ownerPill}</>}
        {!hideVisibility && (
          <VisibilityEye
            visibility={t.visibility}
            sharedWith={
              shares && shares.length > 0
                ? shares.map((s) => s.group_name).join(", ")
                : undefined
            }
          />
        )}
      </div>}

      {canManage && (
        <div
          className="on-transcript-row-actions relative z-10 flex items-center gap-1"
          onClick={(e) => e.stopPropagation()}
        >
          {confirmingDelete ? (
            <div ref={questionRef} tabIndex={-1} role="group" aria-label={deleteQuestionLabel(displayTitle)} className="on-transcript-ask focus-mono">
              <span className="font-mono text-[length:var(--fs-label)] text-ink-2">delete?</span>
              <Button type="button" variant="danger" size="sm" disabled={del.isPending} onClick={handleDelete}>
                {del.isPending ? "removing…" : "yes"}
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={(e) => {
                  e.preventDefault();
                  setConfirmingDelete(false);
                }}
              >
                {TranscriptRowLabel.Cancel.wire}
              </Button>
            </div>
          ) : (
            <>
              <button
                type="button"
                title="edit"
                aria-label={EditTranscriptLabel.Dialog.wire}
                onClick={(e) => {
                  e.preventDefault();
                  setEditOpen(true);
                }}
                className={cn(
                  "inline-flex items-center justify-center w-7 h-7",
                  "border border-rule bg-surface text-ink-3",
                  "hover:bg-surface-hover hover:text-ink focus-mono transition-colors cursor-pointer",
                )}
              >
                <Pencil size={12} strokeWidth={1.75} />
              </button>
              <button
                ref={deleteRef}
                type="button"
                title="delete"
                aria-label={TranscriptRowLabel.Delete.wire}
                onClick={(e) => {
                  e.preventDefault();
                  setConfirmingDelete(true);
                }}
                className={cn(
                  "inline-flex items-center justify-center w-7 h-7",
                  "border border-rule bg-surface text-ink-3",
                  "hover:bg-danger-soft hover:text-danger focus-mono transition-colors cursor-pointer",
                )}
              >
                <Trash2 size={12} strokeWidth={1.75} />
              </button>
            </>
          )}
          <TranscriptEditDialog
            open={editOpen}
            onClose={() => setEditOpen(false)}
            transcriptId={t.id}
            initialTitle={t.title}
            initialVisibility={t.visibility}
          />
        </div>
      )}
    </div>
  );
}

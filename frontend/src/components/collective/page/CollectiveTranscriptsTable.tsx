"use client";

import type { ReactNode } from "react";
import Link from "next/link";
import { Pagination, ProviderName, TranscriptRowTitle, formatInteger } from "@/lib/ft-ui";
import RequestFailureState from "@/components/RequestFailureState";
import { isHarness } from "@/lib/harness";
import { childStatesContributor, type CollectiveTableRow } from "@/lib/adapters/collective";
import { transcriptHref } from "@/lib/transcriptContext";
import type { TranscriptRow } from "@/lib/types";
import type { TranscriptRowSelection } from "@/components/transcript/TranscriptList";
import {
  ChildSessionDisclosureControl,
  useChildSessionDisclosure,
} from "@/components/transcript/ChildSessionDisclosure";
import RootChildCount from "./RootChildCount";
import { CollectivePageTestId } from "./collectiveHeadLabel";
import type { RequestFailure } from "@/lib/requestFailure";

/** The harness that recorded a session: its brand mark and name, or the raw value when it has no mark. */
export function HarnessCell({ provider }: { provider: string | null | undefined }) {
  if (isHarness(provider)) return <ProviderName harness={provider} />;
  return <span className="on-none">{provider || "unknown"}</span>;
}

/**
 * A collective's transcripts: the title (and the pull requests it is attached
 * to, each a link to its prompts page), who contributed it, the agent, turns,
 * and when it was contributed. There is no status column: the server lists
 * only approved transcripts, so every row would say the same thing; the ones
 * still waiting are the waiting tab's.
 *
 * The server pages by root session and sends each root with the sessions it
 * started. A root row carries a control; opened, the sessions it started are
 * rows of this same table, right under it, with the same five cells. Each
 * family is one `<tbody>`.
 */
export default function CollectiveTranscriptsTable({
  collectiveId,
  rows,
  childRows,
  childSessions,
  pullRequestHref,
  rootCount,
  childCount,
  loading = false,
  failure = null,
  selection,
  helperSlot,
}: {
  /** The collective listing them: each title opens its transcript from here. */
  collectiveId: string;
  /** The root rows of this page, in server order. */
  rows: CollectiveTableRow[];
  /** The rows each root started, in server order, keyed by the root's id. */
  childRows: Map<string, CollectiveTableRow[]>;
  /** The same started sessions as list rows, keyed by the root's id: the
   *  control's count and selection read these. */
  childSessions: Map<string, TranscriptRow[]>;
  /** Where a pull request label leads. */
  pullRequestHref: (label: string) => string | undefined;
  /** Root sessions in the whole collective. */
  rootCount: number;
  /** Sessions the roots started, in the whole collective. */
  childCount: number;
  /** Set while the owner picks transcripts out: every row gets a tick box, the
   *  started ones included. */
  selection?: TranscriptRowSelection;
  /** The saved helper threads that hang off one transcript. */
  helperSlot?: (transcriptID: string) => ReactNode;
  loading?: boolean;
  /** This page of rows failed to load. */
  failure?: RequestFailure | null;
}) {
  return (
      <div className="on-tbl" aria-busy={loading}>
        <table className="on-ctable">
          <caption>
            transcripts <RootChildCount roots={rootCount} childCount={childCount} />
          </caption>
          <thead>
            <tr>
              <th scope="col">transcript</th>
              <th scope="col" className="is-wide">
                contributor
              </th>
              <th scope="col" className="is-wide">
                harness
              </th>
              <th scope="col" className="is-n is-wide">
                turns
              </th>
              <th scope="col" className="is-n">
                when
              </th>
            </tr>
          </thead>
          {failure ? (
            <tbody>
              <tr>
                <td colSpan={5}>
                  <RequestFailureState title="these transcripts could not be loaded" failure={failure} />
                </td>
              </tr>
            </tbody>
          ) : loading ? (
            <tbody><tr><td colSpan={5}>loading transcripts</td></tr></tbody>
          ) : rows.length === 0 ? (
            <tbody><tr><td colSpan={5}>no transcripts on this page</td></tr></tbody>
          ) : (
            rows.map((row) => (
              <CollectiveFamily
                key={row.id}
                collectiveId={collectiveId}
                root={row}
                started={childRows.get(row.id) ?? []}
                childSessions={childSessions.get(row.id) ?? []}
                pullRequestHref={pullRequestHref}
                selection={selection}
                helperSlot={helperSlot}
              />
            ))
          )}
        </table>
      </div>
  );
}

/** Which transcripts of the whole list are on screen, and the way to the others. */
export function CollectivePager({ shown, person, rootCount, page, pageSize, onPageChange, loading, failed }: {
  /** Root transcripts on screen. */
  shown: number;
  /** The one contributor the page is narrowed to. The range would count rows that are not on screen. */
  person?: string;
  rootCount: number;
  page: number;
  pageSize: number;
  onPageChange: (page: number) => void;
  loading: boolean;
  failed: boolean;
}) {
  const first = shown ? (page - 1) * pageSize + 1 : 0;
  const last = shown ? first + shown - 1 : 0;
  return (
    <div className="on-pager">
      <span role="status" aria-live="polite">
        {failed ? `page ${formatInteger(page)} could not be loaded`
          : loading ? `loading page ${formatInteger(page)}`
            : person ? <>{formatInteger(shown)} by <span className="on-keep-case">@{person}</span> on this page</>
              : `showing ${formatInteger(first)} to ${formatInteger(last)} of ${formatInteger(rootCount)}`}
      </span>
      {rootCount > pageSize && (
        <Pagination
          label="transcript pages"
          page={page}
          totalItems={rootCount}
          pageSize={pageSize}
          siblingCount={0}
          onChange={onPageChange}
        />
      )}
    </div>
  );
}

/** One root row and, while its control is open, the rows it started. */
function CollectiveFamily({
  collectiveId,
  root,
  started,
  childSessions,
  pullRequestHref,
  selection,
  helperSlot,
}: {
  selection?: TranscriptRowSelection;
  helperSlot?: (transcriptID: string) => ReactNode;
  collectiveId: string;
  root: CollectiveTableRow;
  started: CollectiveTableRow[];
  childSessions: TranscriptRow[];
  pullRequestHref: (label: string) => string | undefined;
}) {
  // Called for every root, with or without children: a hook is never skipped.
  const disclosure = useChildSessionDisclosure(childSessions, selection);
  const control = started.length > 0 ? (
    <ChildSessionDisclosureControl parentTranscriptID={root.id} state={disclosure} />
  ) : null;
  return (
    <tbody data-collective-family={root.id}>
      <CollectiveTranscriptTableRow
        collectiveId={collectiveId}
        row={root}
        showContributor
        pullRequestHref={pullRequestHref}
        control={control}
        helpers={helperSlot?.(root.id)}
        selection={selection}
      />
      {disclosure.expanded && started.map((child, index) => (
        <CollectiveTranscriptTableRow
          key={child.id}
          // The control names the first child row; the others follow it.
          id={index === 0 ? disclosure.rowsID : `${disclosure.rowsID}-${index}`}
          childOf={root.id}
          collectiveId={collectiveId}
          row={child}
          showContributor={childStatesContributor(root, child)}
          pullRequestHref={pullRequestHref}
          helpers={helperSlot?.(child.id)}
          selection={selection}
        />
      ))}
    </tbody>
  );
}

/**
 * One row of the table with its five cells, for a root and for a child alike.
 * A child row is indented under its root and has no control. Its contributor
 * cell, and the contributor in the phone facts line, are blank when the child's
 * contributor is its root's (see childStatesContributor).
 */
export function CollectiveTranscriptTableRow({
  collectiveId,
  row,
  showContributor,
  pullRequestHref,
  control,
  helpers,
  selection,
  id,
  childOf,
}: {
  /** The saved helper threads under this row, when it has any. */
  helpers?: ReactNode;
  selection?: TranscriptRowSelection;
  collectiveId: string;
  row: CollectiveTableRow;
  showContributor: boolean;
  pullRequestHref: (label: string) => string | undefined;
  control?: ReactNode;
  id?: string;
  /** The root this row hangs under; set only on a child row. */
  childOf?: string;
}) {
  const contributor = showContributor ? row.author : "";
  return (
    <tr id={id} data-child-of={childOf} className={childOf ? "on-ctable-child" : undefined}>
      <td className="on-ctable-title">
        <div className={selection ? "on-ctable-pick" : undefined}>
          {selection && (
            <input
              type="checkbox"
              className="check-box"
              checked={selection.selectedIDs.has(row.id)}
              onChange={() => selection.onToggle(row.id)}
              aria-label={`select ${row.title}`}
            />
          )}
          <TranscriptRowTitle
            className="on-bare-title"
            title={<Link className="is-title" href={transcriptHref(row.id, { kind: "collective", id: collectiveId })}>{row.title}</Link>}
            titleText={row.title}
          />
        </div>
        {(row.pullRequests?.length ?? 0) > 0 && (
          <span className="is-sub on-prs">
            {row.pullRequests!.map((label) => {
              const href = pullRequestHref(label);
              return href ? (
                <Link key={label} href={href} className="on-pr-link">
                  {label}
                </Link>
              ) : (
                <span key={label}>{label}</span>
              );
            })}
            {row.repo && <span className="on-pr-repo">{row.repo}</span>}
          </span>
        )}
        {/* In a narrow column the row is its title and this one line. The pull requests,
            harness and turns are on the transcript's own page. */}
        <span className="is-sub on-ctable-facts" data-testid={CollectivePageTestId.RowFacts.wire}>
          {contributor && <span className="on-keep-case">{contributor}</span>}
          {row.when && <span>{row.when}</span>}
        </span>
        {control}
        {helpers}
      </td>
      <td className="on-handle-cell is-wide">{contributor}</td>
      <td className="is-wide">
        <span className="on-agent">
          <HarnessCell provider={row.harness} />
        </span>
      </td>
      <td className="is-n is-wide">{row.turns ?? ""}</td>
      <td className="is-n on-when">{row.when ?? ""}</td>
    </tr>
  );
}

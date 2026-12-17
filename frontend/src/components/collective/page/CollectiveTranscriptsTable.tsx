"use client";

import type { ReactNode } from "react";
import Link from "next/link";
import { Pagination, ProviderName, formatInteger } from "@/lib/ft-ui";
import RetryButton from "@/components/RetryButton";
import { isHarness } from "@/lib/harness";
import { childStatesContributor, type CollectiveTableRow } from "@/lib/adapters/collective";
import { transcriptHref } from "@/lib/transcriptContext";
import type { TranscriptRow } from "@/lib/types";
import {
  ChildSessionDisclosureControl,
  useChildSessionDisclosure,
} from "@/components/transcript/ChildSessionDisclosure";
import RootChildCount from "./RootChildCount";

/** The agent that recorded a session: its brand mark and name, or the raw value when it has no mark. */
export function AgentCell({ provider }: { provider: string | null | undefined }) {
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
  page,
  pageSize,
  onPageChange,
  loading = false,
  error,
  retrying = false,
  onRetry,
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
  /** Root sessions in the whole collective: the pager counts these. */
  rootCount: number;
  /** Sessions the roots started, in the whole collective. */
  childCount: number;
  /** The current page, starting at one. */
  page: number;
  pageSize: number;
  onPageChange: (page: number) => void;
  loading?: boolean;
  error?: string;
  retrying?: boolean;
  onRetry?: () => void;
}) {
  // The range counts root rows: a page is pageSize roots, each with its family.
  const first = rows.length ? (page - 1) * pageSize + 1 : 0;
  const last = rows.length ? first + rows.length - 1 : 0;
  return (
    <div className="on-section">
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
                agent
              </th>
              <th scope="col" className="is-n is-wide">
                turns
              </th>
              <th scope="col" className="is-n">
                when
              </th>
            </tr>
          </thead>
          {error ? (
            <tbody>
              <tr>
                <td colSpan={5}>
                  <div role="alert">could not load this page: {error}</div>
                  {onRetry && <RetryButton label={retrying ? "retrying" : "retry"} busy={retrying} onRetry={onRetry} />}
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
              />
            ))
          )}
        </table>
      </div>
      <div className="on-pager">
        <span role="status" aria-live="polite">
          {error ? `page ${formatInteger(page)} could not be loaded`
            : loading ? `loading page ${formatInteger(page)}`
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
}: {
  collectiveId: string;
  root: CollectiveTableRow;
  started: CollectiveTableRow[];
  childSessions: TranscriptRow[];
  pullRequestHref: (label: string) => string | undefined;
}) {
  // Called for every root, with or without children: a hook is never skipped.
  const disclosure = useChildSessionDisclosure(childSessions);
  const control = started.length > 0 ? (
    <ChildSessionDisclosureControl parentTranscriptID={root.id} state={disclosure} compact />
  ) : null;
  return (
    <tbody data-collective-family={root.id}>
      <CollectiveTranscriptTableRow
        collectiveId={collectiveId}
        row={root}
        showContributor
        pullRequestHref={pullRequestHref}
        control={control}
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
  id,
  childOf,
}: {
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
        <Link className="is-title" href={transcriptHref(row.id, { kind: "collective", id: collectiveId })}>
          {row.title}
        </Link>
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
        {/* On a phone the contributor, agent and turns columns give
            way, and the row states them under its title instead. */}
        <span className="is-sub on-ctable-facts" data-testid="collective-row-facts">
          {contributor && <span>{contributor}</span>}
          <span className="on-agent">
            <AgentCell provider={row.harness} />
          </span>
          {row.turns != null && (
            <span className="tabular-nums">
              {row.turns} {row.turns === 1 ? "turn" : "turns"}
            </span>
          )}
        </span>
        {control}
      </td>
      <td className="on-handle-cell is-wide">{contributor}</td>
      <td className="is-wide">
        <span className="on-agent">
          <AgentCell provider={row.harness} />
        </span>
      </td>
      <td className="is-n is-wide">{row.turns ?? ""}</td>
      <td className="is-n on-when">{row.when ?? ""}</td>
    </tr>
  );
}

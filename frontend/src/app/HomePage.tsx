"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { Search } from "lucide-react";
import { useTranscripts } from "@/lib/queries/transcripts";
import { useGroupedTranscriptsPaged } from "@/lib/queries/helperGroups";
import { useMyCollectiveContributions } from "@/lib/queries/collectives";
import {
  ScopedContextContainerList,
  ScopedOwnerHelperGroups,
  helperGroupsByTranscript,
} from "@/components/transcript/ScopedHelperGroups";
import { useAuth } from "@/providers/AuthProvider";
import AgentSessionGroup from "@/components/transcript/AgentSessionGroup";
import HomeFirstRun from "@/components/home/HomeFirstRun";
import HomeWaiting from "@/components/home/HomeWaiting";
import { OnHead, OnPage } from "@/components/online/Page";
import RequestFailureState from "@/components/RequestFailureState";
import MalformedProjectNotice from "@/components/MalformedProjectNotice";
import { formatRelativeTime, publishedAtDescending } from "@/lib/format";
import {
  ColumnAlign,
  OverflowList,
  TranscriptLibraryTable,
  TranscriptRowTitle,
  ViewMenu,
  ViewMenuMany,
  ViewMenuOne,
  groupKeysFor,
  type SavedView,
  type TranscriptLibraryColumn,
} from "@/lib/ft-ui";
import ChildSessionDisclosure from "@/components/transcript/ChildSessionDisclosure";
import type { TranscriptRowFact } from "@/components/transcript/TranscriptList";
import PullRequestCell from "@/components/home/PullRequestCell";
import {
  ALL_GROUP_BYS,
  ALL_VILLAGE_COLUMNS,
  ColumnId,
  GroupBy,
  NO_READERS,
  agentLabel,
  decodeLibraryView,
  groupKeysOf,
  groupLabelOf,
  loadHomeView,
  projectKey,
  projectLabel,
  projectOptions,
  readersOf,
  saveHomeView,
  writeLibraryViewToUrl,
  type ColumnId as ColumnIdType,
  type GroupBy as GroupByType,
  type HomeView,
  type LibraryUrlView,
} from "@/lib/homeView";
import { childSessionsByParentID, groupChildSessions } from "@/lib/childSessions";
import type { TranscriptListItem, TranscriptRow } from "@/lib/types";
import { transcriptHref } from "@/lib/transcriptContext";
import { HomeTestId, HomeViewPart } from "./homeTestId";
import { joinFailures, useRequestFailure } from "@/lib/requestFailure";
import { OPERATOR } from "@/app/privacy/notice";

/**
 * The signed-in landing surface: what is waiting for a collective's approval and
 * the caller's own transcripts, one line each. Their totals are on their profile.
 *
 * Every read is the caller's own and already served: the owner-scoped
 * transcript list (one numbered page at a time, with search) and
 * `GET /users/me/collectives/contributions` for what is still waiting. The
 * collectives themselves are listed in the sidebar.
 *
 * The table is controlled. The URL owns the page, the page size, and the
 * grouping; this device owns the visible columns and the closed groups. The
 * host composes one saved view from both halves and reports changes back. No
 * host re-derives grouping or paging: the table owns group layout, column
 * visibility, and pager chrome.
 */

/**
 * The facts a session another session started states when its chip is opened.
 * No provider: the home list names what a session was about and where, not
 * which tool recorded it.
 */
export const HOME_STARTED_SESSION_FACTS: readonly TranscriptRowFact[] = ["branch", "date", "turns"];

const GROUP_BY_OPTIONS = ALL_GROUP_BYS.map((by) => ({ value: by.wire, label: by.label }));

/** How many readers a row names before the rest fold behind `+N`. */
const READERS_SHOWN = 1;

/** A phone row's facts need no word after them, except a count. */
const NO_UNIT = () => "";

/** How long typing has to pause before the list is asked again. */
const SEARCH_SETTLE_MS = 250;

/**
 * Whether the viewer's handle is known, still being chosen, or recorded as
 * chosen while blank. The page owes each a different answer, so they are a
 * closed set rather than a pair of booleans combined at each branch.
 */
type HandleState = "known" | "choosing" | "missing";

/**
 * The rows a list of parents is shown in, most recently ACTIVE first.
 *
 * A row's own `published_at` is not what "recent" means once a row can hold the
 * sessions it started. A person's newest session is often one their last run
 * spawned, and that row is inside its parent's chip; ranking the parents by
 * their own timestamps alone would push that whole group down the list, where
 * the newest thing the person did would sit inside a chip far below where it
 * belongs.
 *
 * So a group is as recent as the newest row in it: the parent, or any session
 * it started. A row that started nothing is unaffected, and ranks exactly as it
 * did before.
 *
 * The comparison goes through the shared `publishedAtDescending`, the one
 * recency rule this page uses, so a value that does not parse sorts last here
 * for the same reason it does everywhere else.
 */
export function mostRecentGroupFirst(
  rootItems: TranscriptListItem[],
  childSessions: Map<string, TranscriptListItem[]>,
): TranscriptListItem[] {
  const groupPublishedAt = (item: TranscriptListItem): string => {
    let newest = item.transcript.published_at;
    for (const started of childSessions.get(item.transcript.id) ?? []) {
      if (publishedAtDescending(started.transcript.published_at, newest) < 0) {
        newest = started.transcript.published_at;
      }
    }
    return newest;
  };
  return [...rootItems].sort((a, b) =>
    publishedAtDescending(groupPublishedAt(a), groupPublishedAt(b)),
  );
}

/** The last page `total` rows divide into at `perPage`, never below one. The one
 *  division both the clamp and the pager agree on. */
function lastPageIndex(total: number, perPage: number): number {
  return Math.max(1, Math.ceil(total / perPage));
}

export default function HomePage() {
  const { user } = useAuth();
  const username = user?.github_username ?? "";
  // A blank owner filter is DROPPED by the list handler, which would answer
  // with the whole commons under a heading that says "your", so nothing is
  // asked until the viewer's handle is known.
  const handleState: HandleState =
    username.trim() !== "" ? "known" : user?.username_chosen === true ? "missing" : "choosing";

  if (handleState === "choosing") {
    return (
      <OnPage>
        <div className="h-10 w-72 animate-shimmer" />
        <div className="h-48 animate-shimmer" />
        <div className="h-48 animate-shimmer" />
      </OnPage>
    );
  }

  // Nothing is coming to fix this one: the redirect that rescues an unchosen
  // handle does not fire for an account that records having chosen one.
  if (handleState === "missing") {
    return (
      <OnPage testId="home-page-no-handle">
        <OnHead title="your transcripts" />
        <div role="alert" className="on-notice" data-tone="danger">
          <p>
            <strong>your account has no handle.</strong> your transcripts are listed under your handle, so they can&apos;t
            be shown yet. nothing has been deleted. log out and log in again. if this page comes back, write to{" "}
            <a className="on-link normal-case" href={`mailto:${OPERATOR.contact}`}>{OPERATOR.contact}</a>.
          </p>
        </div>
      </OnPage>
    );
  }

  // One mount per person: a different handle is a different home, and nothing
  // one person typed, loaded or saw fail may carry over to the next.
  return <HomeBody key={username} username={username} />;
}

function HomeBody({ username }: { username: string }) {
  const [draft, setDraft] = useState("");
  const [query, setQuery] = useState("");

  // The URL half of the view. Read once on mount (the body only mounts in the
  // browser) and rewritten on every change, so a copied URL reproduces the data
  // view and the grouping. The device half is read from storage beside it.
  const [urlView, setUrlView] = useState<LibraryUrlView>(() =>
    decodeLibraryView(new URLSearchParams(window.location.search)),
  );
  const { page, perPage, groupBy } = urlView;

  const [view, setView] = useState<HomeView>(loadHomeView);

  const applyUrlView = (next: LibraryUrlView) => {
    setUrlView(next);
    writeLibraryViewToUrl(next);
  };

  // Every settled page's rows, keyed by its page number. A continuation row is
  // derived from the page immediately before the one on screen, so a return to
  // an earlier page cannot inherit the page it came back from.
  const [pageRows, setPageRows] = useState<ReadonlyMap<number, { page: number; rows: TranscriptListItem[] }>>(
    () => new Map(),
  );
  const [recordedData, setRecordedData] = useState<NonNullable<typeof list.data> | null>(null);
  const clearPageHistory = () => setPageRows(new Map());

  // Typing settles into the query the list is asked. A changed question resets
  // the traversal to page one and forgets the page history: groups keyed to a
  // different result set cannot continue this one.
  useEffect(() => {
    const settled = draft.trim();
    if (settled === query) return;
    const timer = setTimeout(() => {
      setQuery(settled);
      setUrlView((current) => {
        if (current.page === 1) return current;
        const next = { ...current, page: 1 };
        writeLibraryViewToUrl(next);
        return next;
      });
      clearPageHistory();
    }, SEARCH_SETTLE_MS);
    return () => clearTimeout(timer);
  }, [draft, query]);

  // The projects this visit hides. Not remembered: a project hidden last week
  // must never make a newly published session look missing.
  const [hiddenProjects, setHiddenProjects] = useState<ReadonlySet<string>>(() => new Set());

  const listParams: Record<string, string> = {
    owner: username,
    page: String(page),
    per_page: String(perPage),
    ...(query === "" ? {} : { q: query }),
  };
  const list = useTranscripts(listParams);

  // Two-step client clamp. The server echoes the requested page and answers an
  // out-of-range one with no rows; it never clamps. A cold URL therefore asks
  // for the URL page first, reads the echoed total, and asks for the last page
  // in a second request.
  //
  // The adjustment happens during render, guarded by the condition that will
  // stop being true once the request intent moves: React re-renders immediately
  // with the last page, and the next request carries it. An effect would render
  // the empty page once before correcting it, and a synchronous setState in an
  // effect is the cascading render the hook rules forbid.
  const observedLast = lastPageIndex(list.data?.paging.total ?? 0, perPage);
  if (list.data != null && list.data.paging.page > observedLast && page !== observedLast) {
    setUrlView({ page: observedLast, perPage, groupBy });
  }

  // Once a reachable page is in hand, the address names it. This is an external
  // system write (the browser's URL), not state: a copied address reproduces a
  // page the server served, including the one a clamp settled on. An
  // out-of-range response is skipped because the render above is already moving
  // the request intent to the last page.
  useEffect(() => {
    // Placeholder data is the PREVIOUS page's object, not this page's answer.
    // Writing it back after a page-size change (which resets to page one) would
    // put the old page number back in the address.
    if (list.data == null || list.isPlaceholderData) return;
    const last = lastPageIndex(list.data.paging.total, perPage);
    if (list.data.paging.page > last) return;
    writeLibraryViewToUrl({ page: list.data.paging.page, perPage, groupBy });
  }, [list.data, list.isPlaceholderData, perPage, groupBy]);

  // The grouped response is the server's own fold of saved helper threads onto
  // their owner rows. It is a second, independent read of the same route: the
  // paged list above still owns the rows and the paging, and the helper groups
  // ride on whichever of those rows the server placed them on. A grouped read
  // that fails contributes no helper groups; the rows render exactly as they
  // would without it. The named explicit continuation stays on the collective
  // and user pages; the Library has no continuation beyond its numbered pages.
  const grouped = useGroupedTranscriptsPaged({ owner: username });
  const groupedItems = grouped.items;
  const helperGroups = helperGroupsByTranscript(groupedItems);
  const refreshGrouped = grouped.refreshOrigin;

  const contributions = useMyCollectiveContributions(true);

  // Rows of the list's OWN answer. While a new search or page loads, the
  // previous response stays on screen as a placeholder; it describes a
  // different question, so no failure or count below may be read from it.
  const own = list.isPlaceholderData ? undefined : list.data;
  const listKey = `${username}\u0000${query}\u0000${page}`;

  // Every read on the page shares one notice and one `retry`. The list's
  // failure speaks for the others, which are the smaller loss.
  const listFailure = useRequestFailure(list, listKey);
  const waitingFailure = useRequestFailure(contributions);
  const failure = listFailure && joinFailures(listFailure, waitingFailure);
  const partFailure = failure ? null : waitingFailure;
  const retrying = failure?.retrying ?? false;

  const data = list.data;
  const loaded = data?.transcripts ?? [];
  const nextItems = data?.next_items ?? [];
  const total = data?.paging.total ?? 0;
  const agentTotal = data?.agent_total ?? 0;
  const lastPage = lastPageIndex(total, perPage);
  // The first response to an out-of-range cold URL has no rows to show; the
  // clamp effect is already asking for the last page. Render neither an empty
  // page nor a "no transcripts" answer while that second request is in flight.
  const awaitingClamp = data != null && data.paging.page > lastPage;
  const searching = list.isPlaceholderData;

  // Grouped BEFORE ranking, so a row is a session the viewer ran rather than a
  // session one of their runs started.
  const grouping = groupChildSessions(loaded);
  const childSessions = childSessionsByParentID(grouping);
  const rows = mostRecentGroupFirst(grouping.rootItems, childSessions);
  const malformed = loaded.filter((item) => !item.transcript.project_hash).length;

  const projects = projectOptions(rows);
  const visibleRows =
    hiddenProjects.size === 0 ? rows : rows.filter((item) => !hiddenProjects.has(projectKey(item)));

  // The following page's group keys: a group with rows there is marked at the
  // end of its block. `nextItems` is the server's own following page, so no host
  // derives a group the server did not serve.
  const nextGroupKeys =
    data?.paging.hasMore ? groupKeysFor(nextItems, (row) => groupKeysOf(row, groupBy)) : null;
  // A group that began on the page immediately before this one opens with one
  // compact continuation row. A cold URL, or a return to an earlier page, has
  // no adjacent predecessor held, so its groups keep full headers.
  const settledPage = data != null && !list.isPlaceholderData ? data.paging.page : null;
  const priorPage = settledPage == null ? undefined : pageRows.get(settledPage - 1);
  const continuedRows =
    priorPage !== undefined && settledPage !== null && priorPage.page === settledPage - 1
      ? priorPage.rows
      : null;
  const continuedGroupKeys =
    continuedRows !== null && continuedRows.length > 0
      ? groupKeysFor(continuedRows, (row) => groupKeysOf(row, groupBy))
      : null;

  // The label map resolves a project hash (or a harness id) to what the row
  // shows. It is built once for the page and its following page, so a group
  // header and the row's own cell never disagree.
  const groupLabels = new Map<string, string>();
  for (const row of [...visibleRows, ...nextItems]) {
    for (const key of groupKeysOf(row, groupBy)) {
      const label =
        groupBy === GroupBy.Project
          ? projectLabel(row)
          : groupBy === GroupBy.Agent
            ? agentLabel(row)
            : key;
      groupLabels.set(`${groupBy.wire}:${key}`, label);
    }
  }

  const [now] = useState(() => Date.now());

  // Record each settled page once its answer is in hand. Placeholder data is
  // the previous page's object, not an answer, so it is not recorded. The
  // guarded render update is React's "adjust state when a response changes"
  // pattern; an effect would have to set state synchronously, which the hook
  // rules forbid.
  if (data != null && !list.isPlaceholderData && data !== recordedData) {
    setRecordedData(data);
    setPageRows((current) => new Map(current).set(data.paging.page, { page: data.paging.page, rows: data.transcripts }));
  }

  // Mounted on every branch below, not inside one of them: a polite region has
  // to exist BEFORE its content changes for the change to be announced.
  const statusText = retrying
    ? "reloading your transcripts"
    : searching
      ? "searching your transcripts"
      : "";

  const libraryEmpty = own != null && total === 0 && agentTotal === 0 && query === "";

  const shownProjects = projects.filter((p) => !hiddenProjects.has(p.key));
  const showProjects = (shown: readonly string[]) =>
    setHiddenProjects(new Set(projects.filter((p) => !shown.includes(p.key)).map((p) => p.key)));

  const goToPage = (index: number) => {
    const target = Math.min(Math.max(1, Math.floor(index)), lastPage);
    if (target === page) return;
    applyUrlView({ page: target, perPage, groupBy });
  };

  const changePageSize = (size: LibraryUrlView["perPage"]) => {
    // Page numbers name different row sets at a different size, so no page the
    // client held is adjacent to anything on the new size.
    clearPageHistory();
    applyUrlView({ page: 1, perPage: size, groupBy });
  };

  const changeView = (next: SavedView<GroupByType, ColumnIdType>) => {
    const groupingChanged = next.groupBy !== groupBy;
    const nextPage = groupingChanged ? 1 : page;
    // A closed id belongs to the grouping that named it: the table reports the
    // set unchanged, and the host clears it when the grouping changes, so a
    // group closed under projects cannot close an unrelated agent group.
    const deviceView: HomeView = {
      columns:
        projectNamesGroup && view.columns.includes(ColumnId.Project)
          ? ALL_VILLAGE_COLUMNS.filter((id) => id === ColumnId.Project || next.visibleColumns.includes(id))
          : next.visibleColumns,
      collapsed: groupingChanged ? [] : [...next.collapsed],
    };
    setView(deviceView);
    saveHomeView(deviceView);
    if (groupingChanged || nextPage !== page) {
      // A new grouping or page is a different traversal; a column or collapse
      // change is not, and must keep the current page's continuation marker.
      clearPageHistory();
      applyUrlView({ page: nextPage, perPage, groupBy: next.groupBy });
    }
  };

  const projectHref = (hash: string) => `/users/${encodeURIComponent(username)}/projects/${hash}`;
  const projectNamesGroup = groupBy === GroupBy.Project;

  const columns: readonly TranscriptLibraryColumn<TranscriptListItem, ColumnIdType>[] = [
    {
      id: ColumnId.Transcript,
      label: "transcript",
      align: ColumnAlign.Start,
      render: (item) => {
        const t = item.transcript;
        const title = t.title || "untitled";
        return (
          <TranscriptRowTitle
            data-testid={HomeTestId.TranscriptRow.wire}
            data-transcript-id={t.id}
            harness={t.model_provider}
            title={<Link href={transcriptHref(t.id, { kind: "home" })}>{title}</Link>}
            titleText={title}
          />
        );
      },
    },
    {
      id: ColumnId.Project,
      label: ColumnId.Project.label,
      align: ColumnAlign.Start,
      unit: NO_UNIT,
      render: (item) => {
        const t = item.transcript;
        // A project is routed on its hash. A row that arrived without one is a
        // server contract violation: it is still listed, and its project is
        // named but not linked, never folded into a made-up project.
        return t.project_hash ? (
          <Link href={projectHref(t.project_hash)} className="on-cell-link on-cell-name">
            {t.project_display_name}
          </Link>
        ) : (
          <span className="on-cell-name">{t.project_display_name}</span>
        );
      },
    },
    {
      id: ColumnId.Readers,
      label: ColumnId.Readers.label,
      align: ColumnAlign.Start,
      unit: NO_UNIT,
      render: (item) => {
        const readers = readersOf(item);
        return readers.length > 0 ? (
          <OverflowList
            className="on-readers"
            items={readers.map((name) => <span key={name}>{name}</span>)}
            limit={READERS_SHOWN}
            label={ColumnId.Readers.label}
            noun={["reader", "readers"]}
          />
        ) : (
          <span className="on-readers on-none">{NO_READERS}</span>
        );
      },
    },
    {
      id: ColumnId.PullRequests,
      label: ColumnId.PullRequests.label,
      align: ColumnAlign.Start,
      unit: (item) => ((item.pull_requests?.count ?? 0) > 0 ? "" : null),
      render: (item) => (
        <PullRequestCell transcriptID={item.transcript.id} summary={item.pull_requests} />
      ),
    },
    {
      id: ColumnId.Turns,
      label: ColumnId.Turns.label,
      align: ColumnAlign.End,
      numeric: true,
      unit: ({ transcript: { displayed_turn_count: turns } }) => (turns == null ? null : turns === 1 ? "turn" : "turns"),
      render: (item) =>
        item.transcript.displayed_turn_count == null ? (
          <span className="on-none">not counted</span>
        ) : (
          item.transcript.displayed_turn_count.toLocaleString("en-US")
        ),
    },
    {
      id: ColumnId.When,
      label: ColumnId.When.label,
      align: ColumnAlign.End,
      numeric: true,
      unit: NO_UNIT,
      render: (item) => (
        <time dateTime={item.transcript.published_at}>
          {formatRelativeTime(item.transcript.published_at, now)}
        </time>
      ),
    },
  ];

  // Under a heading that names the project, its own column would say it again in
  // every row. The device keeps the column for the other groupings.
  const shownColumns = projectNamesGroup ? columns.filter((column) => column.id !== ColumnId.Project) : columns;
  const visibleColumns = projectNamesGroup ? view.columns.filter((id) => id !== ColumnId.Project) : view.columns;

  /** The way to a project's own page, beside the heading that names it. */
  const projectNote = (groupId: string): React.ReactNode => {
    if (!projectNamesGroup) return null;
    const row = [...visibleRows, ...nextItems].find((item) => `${groupBy.wire}:${projectKey(item)}` === groupId);
    return row?.transcript.project_hash ? (
      <Link href={projectHref(row.transcript.project_hash)} className="on-cell-link" aria-label={`open project ${projectLabel(row)}`}>
        open project
      </Link>
    ) : null;
  };

  function helperGroupSlot(item: TranscriptRow) {
    return (
      <ScopedOwnerHelperGroups
        groups={helperGroups.get(item.transcript.id)}
        onRefreshOrigin={refreshGrouped}
      />
    );
  }

  /** The sessions a row's session started, and its saved helper threads. */
  const startedFrom = (item: TranscriptListItem): React.ReactNode => {
    const started = childSessions.get(item.transcript.id) ?? [];
    if (started.length === 0 && !helperGroups.get(item.transcript.id)?.length) return null;
    return (
      <>
        {helperGroupSlot(item)}
        {started.length > 0 && (
          <ChildSessionDisclosure
            parentTranscriptID={item.transcript.id}
            childSessions={started}
            hideOwner
            facts={HOME_STARTED_SESSION_FACTS}
            helperGroupSlot={helperGroupSlot}
            context={{ kind: "home" }}
          />
        )}
      </>
    );
  };

  let listRegion: React.ReactNode;
  if (failure && own == null && !searching) {
    // A failed request is NOT an empty library. The teaching empty state here
    // would tell somebody with a shelf full of transcripts that they have
    // published nothing. The failure panel says what failed and offers the same
    // request again.
    listRegion = (
      <div data-testid="home-page-error">
        <RequestFailureState
          title="your transcripts could not be loaded"
          note="nothing has been deleted."
          failure={failure}
        />
      </div>
    );
  } else if (list.data == null || awaitingClamp) {
    listRegion = (
      <div className="flex flex-col gap-[var(--sp-2)]" data-testid="home-list-loading" aria-hidden="true">
        <div className="h-11 w-full max-w-[40rem] animate-shimmer" />
        <div className="h-14 animate-shimmer" />
        <div className="h-14 animate-shimmer" />
        <div className="h-14 animate-shimmer" />
      </div>
    );
  } else if (total === 0 && agentTotal > 0 && query === "") {
    listRegion = (
      <div className="on-notice on-agent-library-note" data-testid="home-agent-only">
        <p>your published agent sessions are grouped below.</p>
        <p>sessions with your own prompts appear in the main library.</p>
      </div>
    );
  } else if (rows.length === 0) {
    listRegion = (
      <div data-testid="home-no-match" className="on-nomatch">
        <b>no transcript you published matches &ldquo;{query}&rdquo;</b>
        <button type="button" className="btn btn-secondary" onClick={() => setDraft("")}>
          clear search
        </button>
      </div>
    );
  } else {
    listRegion = (
      <div className="on-section" data-testid={HomeTestId.Transcripts.wire} aria-busy={searching || undefined}>
        {failure && (
          // The rows below are the last ones the server confirmed. They are
          // kept deliberately: a failed refresh is not news that the library
          // shrank.
          <RequestFailureState title="this list may be out of date" failure={failure} testId="home-stale-notice" />
        )}
        <MalformedProjectNotice
          count={malformed}
          testId="home-malformed-notice"
          consequence="They are still listed below, without a link to a project page."
        />
        <div className={searching ? "opacity-60 transition-opacity" : undefined}>
          {visibleRows.length === 0 ? (
            <div className="on-nomatch" data-testid="home-no-project-match">
              <b>no transcripts match these projects</b>
              <button type="button" className="btn btn-secondary" onClick={() => setHiddenProjects(new Set())}>
                show all projects
              </button>
            </div>
          ) : (
            <TranscriptLibraryTable
              caption="your transcripts"
              oneLine
              tools={false}
              rowMore={startedFrom}
              rows={visibleRows}
              rowKey={(row) => row.transcript.id}
              columns={shownColumns}
              groupBy={groupBy}
              groupByOptions={ALL_GROUP_BYS}
              groupKeys={(row) => groupKeysOf(row, groupBy)}
              groupLabel={(id) => groupLabelOf(id, groupBy, groupLabels)}
              groupNote={projectNote}
              nextGroupKeys={nextGroupKeys}
              continuedGroupKeys={continuedGroupKeys}
              page={{ index: list.data!.paging.page, size: perPage, total: list.data!.paging.total }}
              viewState={{ groupBy, visibleColumns, collapsed: view.collapsed }}
              onViewStateChange={changeView}
              onPageChange={goToPage}
              onPageSizeChange={changePageSize}
            />
          )}
          <ScopedContextContainerList items={groupedItems} onRefreshOrigin={refreshGrouped} />
        </div>
      </div>
    );
  }

  const waiting = (
    <>
      {partFailure && (
        <RequestFailureState
          title="what is waiting for approval could not be loaded"
          failure={partFailure}
          testId="home-part-failure"
        />
      )}
      <HomeWaiting contributions={contributions.data ?? []} />
    </>
  );

  if (libraryEmpty) {
    return (
      <OnPage testId="home-page">
        <p role="status" aria-live="polite" className="sr-only" data-testid="home-status">
          {statusText}
        </p>
        <HomeFirstRun waiting={waiting} />
      </OnPage>
    );
  }

  const showTools = list.data != null && !(failure && own == null && !searching);

  return (
    <OnPage testId="home-page">
      <p role="status" aria-live="polite" className="sr-only" data-testid="home-status">
        {statusText}
      </p>

      <OnHead title="your transcripts" />

      {waiting}

      <div className="on-home-library">
      {showTools && (
        <div className="on-tools" role="toolbar" aria-label="view">
          <div className="on-search" role="search">
            <Search aria-hidden="true" />
            <input
              type="search"
              aria-label="search your transcripts"
              placeholder="search transcripts"
              value={draft}
              onChange={(event) => setDraft(event.target.value)}
            />
          </div>
          <ViewMenu
            value={shownProjects.length < projects.length ? `${shownProjects.length} of ${projects.length} projects` : undefined}
            alignEnd
            iconOnPhone
          >
            <ViewMenuOne
              label={HomeViewPart.GroupBy.wire}
              options={GROUP_BY_OPTIONS}
              value={groupBy.wire}
              onChange={(wire) =>
                changeView({ groupBy: ALL_GROUP_BYS.find((by) => by.wire === wire) ?? groupBy, visibleColumns, collapsed: view.collapsed })
              }
            />
            {projects.length > 1 && (
              <ViewMenuMany
                label={HomeViewPart.Projects.wire}
                bulk
                options={projects.map(({ key, label, count }) => ({ value: key, label, count, ownCase: true }))}
                value={shownProjects.map((p) => p.key)}
                onChange={showProjects}
              />
            )}
            <ViewMenuMany
              label={HomeViewPart.Columns.wire}
              options={shownColumns.filter(({ id }) => id !== ColumnId.Transcript).map(({ id, label }) => ({ value: id.wire, label }))}
              value={visibleColumns.map((id) => id.wire)}
              onChange={(wires) =>
                changeView({ groupBy, visibleColumns: ALL_VILLAGE_COLUMNS.filter((id) => wires.includes(id.wire)), collapsed: view.collapsed })
              }
            />
          </ViewMenu>
        </div>
      )}

      {listRegion}
      {list.data != null && (
        <AgentSessionGroup agentTotal={agentTotal} baseParams={listParams} showOwnerActions />
      )}
      </div>
    </OnPage>
  );
}

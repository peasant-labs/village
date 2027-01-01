"use client";

import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { useRouter } from "next/navigation";
import { Compass, FileText, GitPullRequest, Home, Plus, RefreshCw, Search, SearchX, Settings, SunMoon, Users, X } from "lucide-react";
import { NewCollectiveLabel } from "@/components/collectives/newCollectiveLabel";
import { SearchPaletteLabel } from "@/components/shell/searchPaletteNames";
import { useTheme } from "@/hooks/useTheme";
import { CollectiveSwatch } from "@/components/online/Page";
import { formatRelativeTime, ownerHandle } from "@/lib/format";
import { projectLabel } from "@/lib/homeView";
import { searchAllTranscripts } from "@/lib/exploreSearch";
import { useSearchCollectives } from "@/lib/queries/groups";
import { useMyPromptRequests } from "@/lib/queries/pulls";
import { useTranscripts } from "@/lib/queries/transcripts";
import { matchedRuns, matchesEvery, searchWords } from "@/lib/searchWords";
import { transcriptHref } from "@/lib/transcriptContext";
import { TRANSCRIPT_PAGE_SIZE } from "@/lib/transcriptPageRequest";
import type { TranscriptListItem } from "@/lib/types";
import { listedTranscriptTitle } from "@/lib/untitledTranscript";
import { joinFailures, nameList, requestAdvice, useRequestFailure } from "@/lib/requestFailure";
import { RequestFailureLabel } from "@/components/requestFailureLabel";

/** How long typing rests before the server is asked. */
const SETTLE_MS = 200;
const RECENT_SHOWN = 3;
const TRANSCRIPTS_SHOWN = 5;
const COLLECTIVES_SHOWN = 4;
const PULLS_SHOWN = 4;

/** The row that asks again for everything that failed. */
const RETRY_ROW = "ask-again";

type Row = {
  /** The palette stays open when this row is chosen. */
  staysOpen?: boolean;
  id: string;
  icon: ReactNode;
  label: string;
  /** User content keeps its case and is set in the reading face. */
  content?: boolean;
  meta?: string;
  choose: () => void;
};
type Group = { name: string; rows: Row[] };

const PAGES = [
  { label: "home", href: "/", icon: Home },
  { label: "discover", href: "/discover", icon: Compass },
  { label: "pull requests", href: "/pulls", icon: GitPullRequest },
  { label: "collectives", href: "/collectives", icon: Users },
  { label: "settings", href: "/settings", icon: Settings },
];

/**
 * The search the sidebar and ⌘K open: recent transcripts, the app's pages and
 * two actions, and, once something is typed, the transcripts, collectives and
 * waiting pull requests that match it.
 *
 * Every result is the server's own answer for this person, so nothing they
 * cannot read is listed. No read reuses an earlier opening's answer: a row is
 * drawn only after the server has answered this one, because what was found a
 * minute ago may have been withdrawn, or closed to this person, since.
 *
 * The frame is fairtrade's command palette (its `cmdk` and `cp-*` classes).
 */
export default function SearchPalette({
  username,
  onClose,
  onNewCollective,
}: {
  /** The signed-in person, or "" while the session read is in flight. */
  username: string;
  onClose: () => void;
  onNewCollective: () => void;
}) {
  const router = useRouter();
  const { toggle: switchTheme } = useTheme();
  const uid = useId();
  const listId = `${uid}-results`;
  const inputRef = useRef<HTMLInputElement>(null);
  const [text, setText] = useState("");
  const [query, setQuery] = useState("");
  // The row the arrows chose; none means the first, whichever that is by now.
  const [chosen, setChosen] = useState<string | null>(null);

  const typed = text.trim();
  useEffect(() => {
    const timer = setTimeout(() => setQuery(typed), typed ? SETTLE_MS : 0);
    return () => clearTimeout(timer);
  }, [typed]);
  const settled = typed === query;
  const searching = typed !== "";

  const page = { page: "1", per_page: String(TRANSCRIPT_PAGE_SIZE) };
  const recent = useTranscripts({ owner: username, ...page }, { enabled: username !== "" && !searching, staleTime: 0 });
  const found = useTranscripts({ q: query, ...page }, { enabled: query !== "", staleTime: 0 });
  const collectives = useSearchCollectives(query, { staleTime: 0 });
  const waiting = useMyPromptRequests(searching, username, { staleTime: 0 });

  const transcripts = searching ? found : recent;
  const answered = settled && transcripts.isFetchedAfterMount && !transcripts.isPlaceholderData;
  const failed = answered && transcripts.isError;
  const items = answered && !failed ? (transcripts.data?.transcripts ?? []) : [];
  const collectivesAnswered = settled && collectives.isFetchedAfterMount;
  const pullsAnswered = waiting.isFetchedAfterMount;
  const loading = searching
    ? !answered || !collectivesAnswered || (username !== "" && !pullsAnswered)
    : username !== "" && !answered;
  // One line names everything that failed, and one row asks for all of it.
  const key = `${searching}:${query}`;
  const transcriptsFailure = useRequestFailure(transcripts, key);
  const collectivesFailure = useRequestFailure(collectives, key);
  const pullsFailure = useRequestFailure(waiting);
  const failures = settled
    ? [
        { name: searching ? "transcripts" : "your transcripts", failure: transcriptsFailure },
        ...(searching
          ? [
              { name: "collectives", failure: collectivesFailure },
              { name: "pull requests", failure: pullsFailure },
            ]
          : []),
      ].filter((read) => read.failure !== null)
    : [];
  const failure = joinFailures(...failures.map((read) => read.failure));

  const words = useMemo(() => searchWords(typed), [typed]);

  const go = (href: string) => () => router.push(href);
  const transcriptRow = (item: TranscriptListItem): Row => {
    const mine = username !== "" && ownerHandle(item.owner) === `@${username}`;
    // Your own is placed by its project; somebody else's by where you may read it.
    const place = mine ? projectLabel(item) : (item.shares?.[0]?.group_name ?? ownerHandle(item.owner));
    const when = formatRelativeTime(item.transcript.published_at);
    return {
      id: `transcript-${item.transcript.id}`,
      icon: <FileText aria-hidden="true" />,
      label: listedTranscriptTitle(item.transcript.title),
      content: true,
      meta: searching ? `${place} · ${when}` : place,
      choose: go(transcriptHref(item.transcript.id, mine ? { kind: "home" } : null)),
    };
  };

  const groups: Group[] = [];
  const add = (name: string, rows: Row[]) => {
    if (rows.length > 0) groups.push({ name, rows });
  };

  if (searching) {
    add("transcripts", [
      ...items.slice(0, TRANSCRIPTS_SHOWN).map(transcriptRow),
      // Offered while the answer is on its way, and left out once it is "none".
      ...(!answered || failed || items.length > 0
        ? [
            {
              id: "search-all",
              icon: <Search aria-hidden="true" />,
              label: `search all transcripts for “${typed}”`,
              content: true,
              meta: "discover",
              choose: () => searchAllTranscripts(router.push, typed),
            },
          ]
        : []),
    ]);
    add(
      "collectives",
      (collectivesAnswered && !collectives.isError ? (collectives.data?.collectives ?? []) : []).slice(0, COLLECTIVES_SHOWN).map((c) => ({
        id: `collective-${c.id}`,
        icon: <CollectiveSwatch id={c.id} />,
        label: c.name,
        content: true,
        meta: `${c.member_count} ${c.member_count === 1 ? "member" : "members"}`,
        choose: go(`/collectives/${encodeURIComponent(c.id)}`),
      })),
    );
    add(
      "pull requests",
      (pullsAnswered && !waiting.isError ? (waiting.data ?? []) : [])
        .map((pr) => ({ pr, name: `${pr.owner}/${pr.name}#${pr.number}` }))
        .filter(({ name }) => matchesEvery(name, words))
        .slice(0, PULLS_SHOWN)
        .map(({ pr, name }) => ({
          id: `pull-${name}`,
          icon: <GitPullRequest aria-hidden="true" />,
          label: name,
          content: true,
          meta: "waiting",
          choose: go(`/pulls/${encodeURIComponent(pr.owner)}/${encodeURIComponent(pr.name)}/${pr.number}`),
        })),
    );
  } else {
    add("recent", items.slice(0, RECENT_SHOWN).map(transcriptRow));
  }
  add(
    "go to",
    PAGES.filter(({ label }) => matchesEvery(label, words)).map(({ label, href, icon: Icon }) => ({
      id: `page-${href}`,
      icon: <Icon aria-hidden="true" />,
      label,
      choose: go(href),
    })),
  );
  add(
    "actions",
    [
      ...(failure
        ? [{
            id: RETRY_ROW,
            icon: <RefreshCw aria-hidden="true" />,
            label: (failure.retrying ? RequestFailureLabel.Retrying : RequestFailureLabel.Retry).wire,
            staysOpen: true,
            choose: () => { if (!failure.retrying) failure.retry(); },
          }]
        : []),
      { id: "new-collective", icon: <Plus aria-hidden="true" />, label: NewCollectiveLabel.Open.wire, choose: onNewCollective },
      { id: "switch-theme", icon: <SunMoon aria-hidden="true" />, label: SearchPaletteLabel.SwitchTheme.wire, choose: switchTheme },
    ].filter(({ id, label }) => id === RETRY_ROW || matchesEvery(label, words)),
  );

  const rows = groups.flatMap((group) => group.rows);
  const current = rows.find((row) => row.id === chosen) ?? rows[0];
  const optionId = (row: Row) => `${uid}-${row.id}`;

  const choose = (row: Row) => {
    if (!row.staysOpen) onClose();
    row.choose();
  };

  // Everything behind holds still while the palette is open. The focus goes
  // back to whatever opened it, if that is still on screen, unless the chosen
  // row has already put it somewhere else.
  useEffect(() => {
    const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const root = document.documentElement;
    const overflow = root.style.overflow;
    root.style.overflow = "hidden";
    inputRef.current?.focus();
    return () => {
      root.style.overflow = overflow;
      const focused = document.activeElement;
      const moved = focused !== null && focused !== document.body && !focused.closest(".on-palette");
      if (opener?.isConnected && !moved) opener.focus({ preventScroll: true });
    };
  }, []);

  const currentId = current ? optionId(current) : undefined;
  useEffect(() => {
    if (currentId) document.getElementById(currentId)?.scrollIntoView?.({ block: "nearest" });
  }, [currentId]);

  const onKeyDown = (event: KeyboardEvent) => {
    if (event.nativeEvent.isComposing) return;
    const at = current ? rows.indexOf(current) : -1;
    if (event.key === "Escape") onClose();
    else if (event.key === "ArrowDown") setChosen(rows[Math.min(at + 1, rows.length - 1)]?.id ?? null);
    else if (event.key === "ArrowUp") setChosen(rows[Math.max(at - 1, 0)]?.id ?? null);
    else if (event.key === "Enter" && current) choose(current);
    // The box is the one stop inside, so Tab keeps the cursor in it.
    else if (event.key !== "Tab") return;
    event.preventDefault();
    event.stopPropagation();
  };

  const status = loading ? "searching" : `${rows.length} ${rows.length === 1 ? "result" : "results"}`;

  return createPortal(
    <div className="cmdk on-palette" onKeyDown={onKeyDown}>
      <div className="cp-scrim" onMouseDown={onClose} />
      <div className="cp-panel" role="dialog" aria-modal="true" aria-label={SearchPaletteLabel.Dialog.wire}>
        <div className="cp-search">
          <Search aria-hidden="true" />
          <input
            ref={inputRef}
            className="cp-input"
            type="text"
            role="combobox"
            aria-label="search transcripts, collectives, or pages"
            aria-expanded={rows.length > 0}
            aria-controls={listId}
            aria-autocomplete="list"
            aria-activedescendant={currentId}
            placeholder="search transcripts, collectives, or pages"
            autoComplete="off"
            spellCheck={false}
            enterKeyHint="go"
            value={text}
            onChange={(event) => {
              setText(event.target.value);
              setChosen(null);
            }}
          />
          <button type="button" className="kbd on-palette-close" tabIndex={-1} aria-label="close search" onClick={onClose}>
            <span aria-hidden="true">esc</span>
            <X aria-hidden="true" />
          </button>
        </div>
        <p role="status" className="sr-only">
          {searching ? status : ""}
        </p>
        <div className="cp-results">
          {failure && (
            <p role="alert" className="on-palette-note">
              {nameList(failures.map((read) => read.name))} could not be {searching ? "searched" : "loaded"}. {requestAdvice(failure.error)}
            </p>
          )}
          <div id={listId} role="listbox" aria-label="results">
            {groups.map((group, index) => (
              <div key={group.name} role="group" aria-labelledby={`${uid}-group-${index}`}>
                <div id={`${uid}-group-${index}`} className="cp-group">
                  {group.name}
                </div>
                {group.rows.map((row) => (
                  <div
                    key={row.id}
                    id={optionId(row)}
                    className="cp-row"
                    role="option"
                    aria-selected={row === current}
                    onMouseMove={() => {
                      if (row !== current) setChosen(row.id);
                    }}
                    onClick={() => choose(row)}
                  >
                    {row.icon}
                    <span className={row.content ? "cp-label is-content" : "cp-label"}>
                      {row.id === "search-all"
                        ? row.label
                        : matchedRuns(row.label, words).map((run, key) =>
                            run.matched ? <mark key={key}>{run.text}</mark> : run.text,
                          )}
                    </span>
                    {row.meta && <span className="cp-meta">{row.meta}</span>}
                  </div>
                ))}
              </div>
            ))}
          </div>
          {rows.length === 0 && !loading && !failure && (
            <div className="cp-empty">
              <SearchX aria-hidden="true" />
              <p className="cp-empty-t">nothing matches “{typed}”</p>
            </div>
          )}
        </div>
        <div className="cp-foot" aria-hidden="true">
          <span className="cp-keys">
            <span>
              <span className="kbd">↑</span>
              <span className="kbd">↓</span> move
            </span>
            <span>
              <span className="kbd">↵</span> open
            </span>
          </span>
          <span className="cp-keys">
            <span>
              <span className="kbd">⌘K</span> anywhere
            </span>
          </span>
        </div>
      </div>
    </div>,
    document.body,
  );
}

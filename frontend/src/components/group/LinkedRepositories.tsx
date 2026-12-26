"use client";

import { useState } from "react";
import {
  FolderGit2,
  GitCommitHorizontal,
  Github,
  Loader2,
  Lock,
  PlugZap,
  RefreshCw,
  Trash2,
} from "lucide-react";
import { Button, Select, Tag } from "@/lib/ft-ui";
import { API_URL_BASE } from "@/lib/api";
import {
  useRepositories,
  useAvailableRepositories,
  useLinkRepository,
  useUnlinkRepository,
  useRepositoryCommits,
  isNotConfigured,
} from "@/lib/queries/repositories";
import type { GroupTranscript, LinkedRepository } from "@/lib/types";
import CommitTimeline from "./CommitTimeline";
import RequestFailureState from "@/components/RequestFailureState";
import { useRequestFailure } from "@/lib/requestFailure";

interface LinkedRepositoriesProps {
  groupId: string;
  /** Whether the current viewer is a collective owner (`role === "owner"`). */
  isOwner: boolean;
  /**
   * The collective's transcripts the viewer can see (the same list the
   * repo-grouping + analytics consume). Threaded down to the commit-timeline
   * overlay, which joins each transcript's commit SHAs against a repo's cached
   * commits. Defaults to empty — the overlay degrades to a plain commit list.
   */
  transcripts?: GroupTranscript[];
}

/** Parse a free-text `owner/name` (or `owner / name`) field into parts. */
function parseRepoInput(raw: string): { owner: string; name: string } | null {
  const trimmed = raw.trim().replace(/^https?:\/\/github\.com\//i, "");
  const parts = trimmed
    .split("/")
    .map((p) => p.trim())
    .filter(Boolean);
  if (parts.length !== 2) return null;
  return { owner: parts[0], name: parts[1].replace(/\.git$/i, "") };
}

function formatDate(iso: string | null): string {
  if (!iso) return "—";
  return new Date(iso).toLocaleDateString("en-US", {
    month: "short",
    day: "numeric",
    year: "numeric",
  });
}

// ---------------------------------------------------------------------------
// Not-configured notice — the GitHub App is config-gated, and every endpoint
// returns 501 when it is absent. We render this inline, calm and informative,
// instead of an alarming error toast.
// ---------------------------------------------------------------------------

function NotConfiguredNotice() {
  return (
    <div className="flex items-start gap-3 border border-rule bg-surface-hover px-4 py-3">
      <PlugZap className="size-4 shrink-0 text-ink-3 mt-0.5" />
      <div className="flex flex-col gap-0.5">
        <p className="text-[length:var(--fs-body)] font-medium text-ink">
          github connection isn&apos;t set up
        </p>
        <p className="text-[length:var(--fs-body)] text-ink-3">
          an admin must register the github app on this server before
          repositories can be linked. nothing is broken — this feature is just
          turned off here.
        </p>
      </div>
    </div>
  );
}

// ---------------------------------------------------------------------------
// Per-repo cached commits — fetched lazily when a row is expanded.
// ---------------------------------------------------------------------------

function RepositoryCommits({
  groupId,
  repo,
  isOwner,
  transcripts,
}: {
  groupId: string;
  repo: LinkedRepository;
  isOwner: boolean;
  transcripts: GroupTranscript[];
}) {
  // `refresh` re-fetches from GitHub (owner-only on the backend). We flip it on
  // and let React Query treat the refreshed read as a distinct fetch.
  const [refresh, setRefresh] = useState(false);
  const commits = useRepositoryCommits(groupId, repo.owner, repo.name, {
    refresh,
    enabled: true,
  });
  const commitsFailure = useRequestFailure(commits, `${repo.owner}/${repo.name}`);

  if (commits.isLoading && !commitsFailure) {
    return (
      <div className="flex items-center gap-2 px-4 py-3 text-[length:var(--fs-body)] text-ink-3">
        <Loader2 className="size-3.5 animate-spin" />
        loading commits…
      </div>
    );
  }

  if (commitsFailure) {
    if (isNotConfigured(commitsFailure.error)) return <NotConfiguredNotice />;
    return (
      <div className="px-4 py-3">
        <RequestFailureState title="the commits could not be loaded" failure={commitsFailure} />
      </div>
    );
  }

  const rows = commits.data?.commits ?? [];

  return (
    <div className="flex flex-col gap-2 px-4 py-3 bg-canvas/40">
      <div className="flex items-center justify-between">
        <span className="v2-eyebrow">
          cached commits
          {commits.data ? ` (${commits.data.commit_count})` : ""}
        </span>
        {isOwner && (
          <Button
            size="sm"
            variant="secondary"
            icon={RefreshCw}
            loading={commits.isFetching}
            disabled={commits.isFetching}
            onClick={() => {
              // First click enables refresh; subsequent clicks refetch the
              // refresh query. Owners only — the backend gates refresh to owners.
              if (!refresh) setRefresh(true);
              else commits.refetch();
            }}
          >
            refresh
          </Button>
        )}
      </div>

      {rows.length === 0 ? (
        <p className="text-[length:var(--fs-body)] text-ink-3 py-2">
          no commits cached yet.
          {isOwner
            ? " use refresh to pull them from github."
            : " an owner can refresh to pull them from github."}
        </p>
      ) : (
        // The commit-timeline overlay renders the commit list itself and joins
        // the collective's transcripts onto it by SHA (see CommitTimeline). It
        // also handles the "no transcripts" / "no matches" sub-states inline.
        <CommitTimeline repoCommits={rows} transcripts={transcripts} />
      )}
    </div>
  );
}

// ---------------------------------------------------------------------------
// Owner-only link form. The repositories are those the App can offer this
// collective (the installation for its linked organization), so a repository is
// chosen from a picker rather than typed. An empty list points at Connect GitHub.
// ---------------------------------------------------------------------------

function LinkRepoForm({ groupId }: { groupId: string }) {
  const [selected, setSelected] = useState("");
  const [validationError, setValidationError] = useState<string | null>(null);
  const link = useLinkRepository();
  const available = useAvailableRepositories(groupId);
  const availableFailure = useRequestFailure(available, groupId);
  const repos = available.data?.repositories ?? [];

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setValidationError(null);

    const parsed = parseRepoInput(selected);
    if (!parsed) {
      setValidationError("select a repository to link.");
      return;
    }

    link.mutate(
      { groupId, owner: parsed.owner, name: parsed.name },
      {
        onSuccess: () => {
          setSelected("");
        },
      }
    );
  }

  return (
    <form
      onSubmit={handleSubmit}
      className="flex flex-col gap-2 border-b border-rule px-4 py-3"
    >
      <div className="flex items-center justify-between gap-2">
        <span className="v2-eyebrow">link a repository</span>
        <Button
          type="button"
          size="sm"
          variant="secondary"
          icon={Github}
          onClick={() => window.location.assign(installURL(groupId))}
        >
          connect github
        </Button>
      </div>
      {available.isLoading && !availableFailure ? (
        <div className="flex items-center gap-2 text-[length:var(--fs-body)] text-ink-3">
          <Loader2 className="size-4 animate-spin" />
          loading repositories…
        </div>
      ) : availableFailure ? (
        isNotConfigured(availableFailure.error) ? (
          <p className="text-[length:var(--fs-body)] text-ink-3">github isn&apos;t set up on this server.</p>
        ) : (
          <RequestFailureState title="the repositories you can link could not be loaded" failure={availableFailure} />
        )
      ) : repos.length === 0 ? (
        <p className="text-[length:var(--fs-body)] text-ink-3">
          no repositories available. connect the github app to this collective&apos;s
          organization above to choose one.
        </p>
      ) : (
        <div className="flex flex-col gap-2">
          <div className="[&_.is-field]:mb-0">
            <Select
              value={selected}
              onChange={(e: React.ChangeEvent<HTMLSelectElement>) => setSelected(e.target.value)}
              aria-label="repository"
            >
              <option value="">select a repository…</option>
              {repos.map((repo) => {
                const value = `${repo.owner}/${repo.name}`;
                return (
                  <option key={value} value={value}>
                    {value}
                    {repo.is_private ? " (private)" : ""}
                  </option>
                );
              })}
            </Select>
          </div>
          <Button
            type="submit"
            size="sm"
            variant="primary"
            icon={Github}
            loading={link.isPending}
            disabled={link.isPending || selected === ""}
          >
            link
          </Button>
        </div>
      )}
      {validationError && (
        <p className="text-[length:var(--fs-body)] text-danger">{validationError}</p>
      )}
      {link.isError && !validationError && (
        <p className="text-[length:var(--fs-body)] text-danger">
          {isNotConfigured(link.error)
            ? "github connection isn't set up on this server."
            : link.error.message}
        </p>
      )}
    </form>
  );
}

// ---------------------------------------------------------------------------
// Section: linked repositories. Visible to all members (read-only for
// non-owners); owners get the link form, unlink action, and commit refresh.
// Owner-only controls are gated on `isOwner` (role === "owner"), the same gate
// the rest of the collective UI and the backend use.
// ---------------------------------------------------------------------------

/** Full-page URL for the App install handshake; the backend redirects to GitHub. */
function installURL(groupId: string): string {
  return `${API_URL_BASE}/integrations/github/install?group_id=${encodeURIComponent(groupId)}`;
}

export default function LinkedRepositories({
  groupId,
  isOwner,
  transcripts = [],
}: LinkedRepositoriesProps) {
  const repos = useRepositories(groupId);
  const reposFailure = useRequestFailure(repos, groupId);
  const unlink = useUnlinkRepository();
  const [expanded, setExpanded] = useState<string | null>(null);
  const [confirmingUnlink, setConfirmingUnlink] = useState<string | null>(null);

  function repoKey(r: LinkedRepository): string {
    return `${r.owner}/${r.name}`;
  }

  // 501 from the list endpoint == the GitHub App is not configured. Show the
  // calm inline notice in place of the list (and hide the owner link form,
  // since linking can't work either).
  const notConfigured = reposFailure !== null && isNotConfigured(reposFailure.error);

  return (
    <div className="border border-rule bg-surface">
      <div className="flex items-center justify-between px-5 py-3 border-b border-rule">
        <div className="flex items-center gap-2">
          <FolderGit2 className="size-3.5 text-ink-3" />
          <span className="text-sm font-medium text-ink">
            linked repositories
          </span>
        </div>
        {repos.data && (
          <span className="text-[length:var(--fs-label)] font-mono text-ink-3 tabular-nums">
            {repos.data.repositories.length}
          </span>
        )}
      </div>

      <div>
        {notConfigured ? (
          <div className="px-4 py-4">
            <NotConfiguredNotice />
          </div>
        ) : (
          <>
            {isOwner && <LinkRepoForm groupId={groupId} />}

            {repos.isLoading && !reposFailure ? (
              <div className="flex items-center gap-2 px-5 py-6 text-[length:var(--fs-body)] text-ink-3">
                <Loader2 className="size-4 animate-spin" />
                loading repositories…
              </div>
            ) : reposFailure ? (
              <div className="px-4 py-3">
                <RequestFailureState title="the linked repositories could not be loaded" failure={reposFailure} />
              </div>
            ) : (repos.data?.repositories.length ?? 0) === 0 ? (
              <div className="px-5 py-8 text-center">
                <FolderGit2 className="size-6 text-ink-4 mx-auto mb-2" />
                <p className="text-[length:var(--fs-body)] text-ink-3">
                  no repositories linked yet.
                  {isOwner
                    ? " link one above to cache its commit history."
                    : " an owner can link repositories to this collective."}
                </p>
              </div>
            ) : (
              <div className="divide-y divide-rule">
                {repos.data!.repositories.map((repo) => {
                  const key = repoKey(repo);
                  const isExpanded = expanded === key;
                  const isConfirming = confirmingUnlink === key;
                  return (
                    <div key={repo.id || key}>
                      <div className="flex items-center gap-3 px-5 py-3">
                        <Github className="size-4 shrink-0 text-ink-3" />
                        <div className="min-w-0 flex-1 flex flex-col">
                          <span className="text-[length:var(--fs-body)] text-ink truncate">
                            {repo.owner}/{repo.name}
                          </span>
                          <span className="text-[length:var(--fs-label)] font-mono text-ink-4 tabular-nums">
                            synced {formatDate(repo.last_synced_at)}
                          </span>
                        </div>
                        {repo.is_private && (
                          <Tag icon={Lock} className="shrink-0">
                            private
                          </Tag>
                        )}
                        <Button
                          size="sm"
                          variant="secondary"
                          icon={GitCommitHorizontal}
                          className="shrink-0"
                          onClick={() =>
                            setExpanded(isExpanded ? null : key)
                          }
                        >
                          {isExpanded ? "hide" : "commits"}
                        </Button>

                        {isOwner &&
                          (isConfirming ? (
                            <div className="flex items-center gap-1.5 shrink-0">
                              <span className="text-[length:var(--fs-label)] font-mono text-ink-3">
                                unlink?
                              </span>
                              <Button
                                size="sm"
                                variant="danger"
                                loading={unlink.isPending}
                                disabled={unlink.isPending}
                                onClick={() =>
                                  unlink.mutate(
                                    {
                                      groupId,
                                      owner: repo.owner,
                                      name: repo.name,
                                    },
                                    {
                                      onSuccess: () =>
                                        setConfirmingUnlink(null),
                                    }
                                  )
                                }
                              >
                                yes
                              </Button>
                              <Button
                                size="sm"
                                variant="secondary"
                                onClick={() => setConfirmingUnlink(null)}
                              >
                                cancel
                              </Button>
                            </div>
                          ) : (
                            <Button
                              size="sm"
                              variant="secondary"
                              icon={Trash2}
                              aria-label={`unlink ${key}`}
                              title="unlink repository"
                              className="shrink-0"
                              onClick={() => setConfirmingUnlink(key)}
                            />
                          ))}
                      </div>

                      {isExpanded && (
                        <div className="border-t border-rule">
                          <RepositoryCommits
                            groupId={groupId}
                            repo={repo}
                            isOwner={isOwner}
                            transcripts={transcripts}
                          />
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            )}
          </>
        )}
      </div>
    </div>
  );
}

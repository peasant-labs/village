"use client";

import { use } from "react";
import Image from "next/image";
import { TRANSCRIPT_PAGES_SIZE, useTranscriptPages } from "@/lib/queries/transcripts";
import { useGroupedTranscriptsPaged } from "@/lib/queries/helperGroups";
import {
  ScopedContextContainerList,
  ScopedOwnerHelperGroups,
  helperGroupsByTranscript,
} from "@/components/transcript/ScopedHelperGroups";
import ScopedGroupedContinuation from "@/components/transcript/ScopedGroupedContinuation";
import { usePublicProfile } from "@/lib/queries/auth";
import { usePublicOrgs } from "@/lib/queries/orgs";
import { useMyStats } from "@/lib/queries/account";
import { useGroups } from "@/lib/queries/groups";
import { useAuth } from "@/providers/AuthProvider";
import TranscriptList from "@/components/transcript/TranscriptList";
import AgentSessionGroup from "@/components/transcript/AgentSessionGroup";
import {
  DataState,
  TeachingEmptyState,
} from "@/lib/ft-ui";
import DocsLink from "@/components/online/DocsLink";
import { DOCS_PUBLISH_URL } from "@/lib/appLinks";
import ProfileCollectives, { OWN_TOTALS } from "@/components/collective/ProfileCollectives";
import ProfileLibraryEnd from "@/components/profile/ProfileLibraryEnd";
import ProfileNumbers from "@/components/profile/ProfileNumbers";
import MalformedProjectNotice from "@/components/MalformedProjectNotice";
import { groupByProject } from "@/lib/format";
import { childSessionsByParentID, groupChildSessions } from "@/lib/childSessions";
import {
  EyeOff,
  FolderOpen,
  Library,
} from "lucide-react";
import Link from "next/link";
import { OnCrumb, OnEmpty, OnPage } from "@/components/online/Page";
import RequestFailureState from "@/components/RequestFailureState";
import { isApiErrorStatus } from "@/lib/api";
import { HOME_SECTION } from "@/lib/nav/sections";
import { joinFailures, useRequestFailure } from "@/lib/requestFailure";
import { useMyCollectiveContributions } from "@/lib/queries/collectives";

/**
 * The trail above a profile. A signed-in reader starts it at their own home;
 * a signed-out visitor has no home here, so the profile stands on its own.
 * Nothing on this page leads to the discovery list, which is hidden.
 */
function ProfileCrumb({ username, signedIn }: { username: string; signedIn: boolean }) {
  if (!signedIn) return null;
  return (
    <OnCrumb items={[{ label: HOME_SECTION.label, href: HOME_SECTION.href }, { label: `@${username}` }]} />
  );
}

export default function UserProfilePage({
  params,
}: {
  params: Promise<{ username: string }>;
}) {
  const { username } = use(params);
  const { user, isLoggedIn } = useAuth();
  const profileRead = usePublicProfile(username);
  const { data: profile, isError: isProfileError } = profileRead;
  const profileFailure = useRequestFailure(profileRead, username);
  // The organizations this person has linked. The server sends only the
  // visible ones, and answers the same way for an owner and a visitor.
  const { data: linkedOrgs } = usePublicOrgs(username);
  const publicOrgs = linkedOrgs ?? [];
  const libraryRead = useTranscriptPages({ owner: username });
  const libraryFailure = useRequestFailure(libraryRead, username);
  const { data, isLoading, items: libraryItems, total: libraryTotal, agentTotal } = libraryRead;
  // While transcripts are still to come, a project's rows are the ones shown so
  // far, so nothing counts them as the whole.
  const libraryIsWhole = !libraryRead.hasNextPage;
  // The server's own helper-group fold for this person's library. Independent
  // of the flat list above: the rows, the ordinary child chip and the project
  // bucketing are unchanged, and a grouped read that fails contributes nothing.
  // The grouped read pages, so an owner or helper-only context container past
  // the first grouped page still reaches its grouped exit.
  const grouped = useGroupedTranscriptsPaged({ owner: username });
  const groupedItems = grouped.items;
  const helperGroups = helperGroupsByTranscript(groupedItems);
  const refreshGrouped = grouped.refreshOrigin;

  const isOwnProfile =
    !!user && user.github_username.toLowerCase() === username.toLowerCase();
  // The attachment preference is served by /users/me/settings, not /auth/me, so
  // it is read only for the caller's own profile and never for a visitor.
  // The person's own totals count private transcripts too, so nobody else's view
  // of the profile asks for them or shows them.
  const stats = useMyStats(username, isOwnProfile);
  const memberships = useGroups({ enabled: isOwnProfile });
  const totalsFailure = joinFailures(useRequestFailure(stats), useRequestFailure(memberships));
  const contributionsFailure = useRequestFailure(useMyCollectiveContributions(isOwnProfile));
  const { groups, malformed: malformedProjectItems } = groupByProject(libraryItems);

  // Fall back to the session user for one's own profile so the owner is never
  // locked out of their settings even if the public profile fetch fails.
  const effectiveProfile = profile ?? (isOwnProfile ? user : undefined);
  const displayName = effectiveProfile?.display_name ?? username;
  const avatarUrl = effectiveProfile?.avatar_url ?? undefined;

  if (!isOwnProfile && profileFailure && !isApiErrorStatus(profileFailure.error, 404)) {
    return (
      <OnPage tight={isLoggedIn}>
        <ProfileCrumb username={username} signedIn={isLoggedIn} />
        <RequestFailureState
          headingLevel={1}
          title="this profile could not be loaded"
          failure={joinFailures(profileFailure, libraryFailure) ?? profileFailure}
        />
      </OnPage>
    );
  }

  if (isProfileError && !isOwnProfile) {
    return (
      <OnPage tight={isLoggedIn}>
        <ProfileCrumb username={username} signedIn={isLoggedIn} />
        <OnEmpty
          headingLevel={1}
          icon={<EyeOff aria-hidden="true" />}
          title="user not found"
          body="there is no profile here that you can open."
          testId="profile-not-found"
          actions={
            isLoggedIn ? (
              <Link href={HOME_SECTION.href} className="btn btn-secondary">
                back to home
              </Link>
            ) : undefined
          }
        />
      </OnPage>
    );
  }

  // ── Library empty state ──────────────────────────────────────────────────────
  // TeachingEmptyState embedded inside the bordered library card. The component's
  // own cx-teach border + background are cleared so the card's hairline frames
  // the content uniformly across loading / empty / populated states.
  const libraryEmptyState = isOwnProfile ? (
    <div>
      <TeachingEmptyState
        icon={FolderOpen}
        title="your library is empty"
        body="the sessions you publish from peasant show up here."
        privacy={null}
        style={{ border: "none", background: "transparent" }}
      />
      <div className="px-6 pb-6">
        <DocsLink href={DOCS_PUBLISH_URL}>how to publish</DocsLink>
      </div>
    </div>
  ) : (
    <TeachingEmptyState
      icon={FolderOpen}
      title="nothing published yet"
      body={`@${username} has published nothing here that you can open.`}
      privacy={null}
      style={{ border: "none", background: "transparent" }}
    />
  );

  // ── Library panel (main canvas) ──────────────────────────────────────────────
  // Header always visible. Loading: existing shimmer (keeps the card structure
  // consistent). Loaded: DataState discriminates empty vs content.
  const libraryPanel = !data && libraryFailure ? (
    <RequestFailureState
      title="the published transcripts could not be loaded"
      failure={joinFailures(libraryFailure, contributionsFailure, totalsFailure) ?? libraryFailure}
    />
  ) : (
    <div className="border border-rule bg-surface">
      <div className="flex items-center justify-between px-5 py-3 border-b border-rule">
        <span className="inline-flex items-center gap-2 font-mono text-[length:var(--fs-sm)] font-semibold text-[color:var(--ink-strong)]">
          <Library size={16} className="text-ink-3" aria-hidden="true" />
          published library
        </span>
      </div>

      {isLoading ? (
        <div className="divide-y divide-rule">
          {Array.from({ length: 3 }).map((_, i) => (
            <div key={i} className="px-5 py-4">
              <div className="h-4 w-32 animate-shimmer" />
              <div className="mt-3 space-y-2">
                <div className="h-9 animate-shimmer" />
                <div className="h-9 animate-shimmer" />
              </div>
            </div>
          ))}
        </div>
      ) : (
        <>
          {/* Shared with the home page, which reports the same violation; the
              component's own doc carries the reasoning. */}
          <MalformedProjectNotice
            count={malformedProjectItems.length}
            testId="profile-malformed-notice"
            className="mb-3"
          />
          <DataState
            // A library made only of agent-driven sessions is not empty: the
            // collapsed group below is its whole content, so the teaching empty
            // state would be wrong and would hide it.
            empty={groups.length === 0 && agentTotal === 0}
            emptyState={libraryEmptyState}
          >
          <div className="divide-y divide-rule">
            {groups.map((group, gi) => {
              // A person's library is where they ask what a session did, so a
              // session another session started is listed under the one that
              // started it rather than beside it. Grouped WITHIN the project,
              // which is the only place a starter and what it started can both
              // be: `local_id` names a session of this owner's, and the rows
              // are already bucketed by project here.
              //
              // The project's own count still counts every transcript in it,
              // including the ones inside a chip. It answers how much the
              // project holds, which is not changed by where a row is drawn;
              // until the whole library is read it says "shown" instead.
              const grouping = groupChildSessions(group.items);
              const childSessions = childSessionsByParentID(grouping);
              return (
              <div
                key={group.project_hash}
                className={`animate-fade-up stagger-${Math.min(gi + 1, 6)}`}
              >
                <div className="flex items-center gap-3 px-5 py-3 bg-surface-hover">
                  {/* The project name is the way into the project's own page,
                      where its transcripts, its collectives and (for the owner)
                      its name live. Routed on project_hash: the project's
                      identity, never a name that could be re-derived.
                      `normal-case` is load-bearing: the design system lowercases
                      h1/h2/h3 as UI chrome, and a project's display name is
                      USER CONTENT, which is never lowercased. */}
                  <Link
                    href={`/users/${encodeURIComponent(username)}/projects/${group.project_hash}`}
                    className="min-w-0 focus-mono cursor-pointer"
                  >
                    <h2 className="font-[family-name:var(--font-display)] text-sm font-semibold text-ink truncate normal-case hover:text-ink-2 transition-colors">
                      {group.project}
                    </h2>
                  </Link>
                  <span className="font-mono text-[length:var(--fs-label)] text-ink-3 tabular-nums shrink-0">
                    {group.items.length}{" "}
                    {!libraryIsWhole ? "shown" : group.items.length === 1 ? "transcript" : "transcripts"}
                  </span>
                  <div className="flex-1" />
                </div>
                {/* Every row is this person's, so no row names them again. */}
                <TranscriptList
                  items={grouping.rootItems}
                  childSessions={childSessions}
                  showOwnerActions={isOwnProfile}
                  hideOwner
                  bare
                  helperGroupSlot={(item) => (
                    <ScopedOwnerHelperGroups
                      groups={helperGroups.get(item.transcript.id)}
                      onRefreshOrigin={refreshGrouped}
                    />
                  )}
                />
              </div>
              );
            })}
            <ProfileLibraryEnd
              shown={libraryItems.length}
              total={libraryTotal}
              pageSize={TRANSCRIPT_PAGES_SIZE}
              pagesRead={data?.pages.length ?? 0}
              hasMore={libraryRead.hasNextPage}
              busy={libraryRead.isFetchingNextPage}
              failed={libraryRead.isFetchNextPageError}
              onMore={() => void libraryRead.fetchNextPage()}
            />
            {/* Helper-only containers carry no owner row, so they sit after
                every project group rather than inside one. */}
            <ScopedContextContainerList
              items={groupedItems}
              onRefreshOrigin={refreshGrouped}
            />
            {/* A grouped page holds at most one server page of top-level units;
                the continuation reads the next one so a later owner or
                helper-only container still gets its grouped exit. */}
            <ScopedGroupedContinuation
              remaining={grouped.remainingItems}
              busy={grouped.isFetchingNextPage}
              onLoadMore={() => void grouped.fetchNextPage()}
            />
            {/* Agent-driven sessions are never mixed into the project groups:
                they are not the work this person wrote, and grouping them by
                project would bury the sessions that are. They sit after every
                project as one collapsed, labelled group. */}
            <AgentSessionGroup
              agentTotal={agentTotal}
              baseParams={{ owner: username }}
              showOwnerActions={isOwnProfile}
              bare
            />
          </div>
          </DataState>
        </>
      )}
    </div>
  );

  return (
    <OnPage tight={isLoggedIn} testId="profile-page">
      <ProfileCrumb username={username} signedIn={isLoggedIn} />

      {/* Profile hero: square avatar, display name, @handle */}
      <header className="on-head">
        <div className="on-title-row">
          {avatarUrl ? (
            // unoptimized: a provider-supplied avatar host (see the images note
            // in next.config.ts).
            <Image
              src={avatarUrl}
              alt=""
              width={64}
              height={64}
              unoptimized
              className="h-16 w-16 shrink-0 border border-rule object-cover"
            />
          ) : (
            <div
              aria-hidden="true"
              className="h-16 w-16 shrink-0 border border-rule bg-surface flex items-center justify-center font-[family-name:var(--font-display)] text-2xl font-semibold text-ink-3"
            >
              {username[0].toUpperCase()}
            </div>
          )}
          <div className="min-w-0 flex flex-col gap-1.5">
            {/* A person's display name is USER CONTENT. `normal-case` overrides the
                design system's h1/h2/h3 lowercasing, which is a chrome rule. */}
            <h1 className="on-title normal-case">{displayName}</h1>
            <p className="on-chrome m-0">@{username}</p>
          </div>
        </div>
        {isOwnProfile && <div className="on-actions"><Link href="/settings" className="btn btn-secondary">settings</Link></div>}
      </header>

      {/*
       * Linked GitHub organizations. Only the organizations a person has linked
       * appear here; the server never sends an unlinked one. The whole section
       * is omitted when there is nothing to show, so an unlinked profile gains
       * no empty box where a different profile lists its organizations.
       */}
      {publicOrgs.length > 0 && (
        <section className="flex flex-col gap-2" data-testid="profile-orgs">
          <h2 className="on-label">organizations</h2>
          <ul className="flex flex-wrap items-center gap-2">
            {publicOrgs.map((org) => (
              <li
                key={org.org_login}
                data-testid="profile-org"
                className="inline-flex items-center gap-2 border border-rule bg-surface px-2.5 h-8"
              >
                {org.avatar_url ? (
                  // unoptimized: a provider-supplied avatar host (see the
                  // images note in next.config.ts).
                  <Image
                    src={org.avatar_url}
                    alt=""
                    width={24}
                    height={24}
                    unoptimized
                    data-testid="profile-org-avatar"
                    className="size-6 border border-rule object-cover shrink-0"
                  />
                ) : null}
                {/* An organization login is USER CONTENT, never lowercased. */}
                <span className="font-mono text-[length:var(--fs-label)] text-ink normal-case">
                  {org.org_login}
                </span>
              </li>
            ))}
          </ul>
        </section>
      )}

      {data && !isLoading && (
        <ProfileNumbers
          transcripts={libraryTotal + agentTotal}
          projects={libraryIsWhole ? groups.length : null}
          hasAgentSessions={agentTotal > 0}
          own={isOwnProfile ? { stats: stats.data, collectives: memberships.data?.length } : null}
        />
      )}
      {data && totalsFailure && !contributionsFailure && (
        <RequestFailureState title={`${OWN_TOTALS} could not be loaded`} failure={totalsFailure} />
      )}

      {/* Contributed collectives — own profile only. The section itself owns
       * that gate (and disables its own request with it), so there is one
       * place it can be got wrong rather than two. */}
      <ProfileCollectives isOwnProfile={isOwnProfile} hideFailure={!data && libraryFailure != null} totalsFailure={totalsFailure} />

      {libraryPanel}
    </OnPage>
  );
}

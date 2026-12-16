"use client";

import { VillageCollectiveAcceptanceMode, VillageCollectiveDataAccess } from "@peasant-labs/schema";

import { use, useState } from "react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import Link from "next/link";
import { ClipboardCheck, FileStack, Github, Lock, LogIn, LogOut, MoreHorizontal, Settings, UserPlus } from "lucide-react";
import { Menu, RepoPicker, Toast } from "@/lib/ft-ui";
import { ON_HEAD_STACKED, OnCrumb, OnEmpty, OnHead, OnPage } from "@/components/online/Page";
import { useMediaQuery } from "@/hooks/useMediaQuery";
import { CollectiveHeadLabel, CollectivePageTestId } from "@/components/collective/page/collectiveHeadLabel";
import { useGroup, useGroupTranscripts, useJoinGroup, useMyGroupShares, useRemoveGroupMember } from "@/lib/queries/groups";
import { usePendingShares } from "@/lib/queries/groupReview";
import { githubInstallURL } from "@/lib/githubInstall";
import { isApiErrorStatus } from "@/lib/api";
import { isCollectiveId, loginHref } from "@/lib/signIn";
import { useAuth } from "@/providers/AuthProvider";
import { PublicReadEmpty, PublicReadTestId, readsPublicly } from "@/components/collective/publicReadNotice";
import { useDeclareSignedOutReadable } from "@/components/shell/signedOutDeclaration";
import {
  collectiveMembers,
  collectiveStats,
  collectiveTranscriptRow,
  isMemberRole,
  pullRequestCells,
  type PolicyInput,
} from "@/lib/adapters/collective";
import {
  TAB_PARAM,
  collectiveTabFrom,
  collectiveTabsFor,
  settingsSectionHref,
  type CollectiveTabId,
} from "@/lib/collectiveSections";
import { collectiveTranscriptRow as collectiveTranscriptRowFromWire } from "@/lib/format";
import { childSessionsByParentID, groupChildSessions } from "@/lib/childSessions";
import LeaveCollectiveDialog from "@/components/group/LeaveCollectiveDialog";
import CollectiveTranscriptLibrary from "@/components/group/CollectiveTranscriptLibrary";
import JoinConsentDialog from "@/components/group/JoinConsentDialog";
import CollectiveTabs, { type CollectiveTab } from "@/components/collective/page/CollectiveTabs";
import CollectiveTranscriptsTable from "@/components/collective/page/CollectiveTranscriptsTable";
import CollectiveWaiting from "@/components/collective/page/CollectiveWaiting";
import CollectiveMembers from "@/components/collective/page/CollectiveMembers";
import CollectiveRepositories from "@/components/collective/page/CollectiveRepositories";
import CollectiveStats from "@/components/collective/page/CollectiveStats";
import PolicyChips from "@/components/collective/page/PolicyChips";
import {
  CollectiveNotFound,
  CollectiveReadError,
  CollectiveSkeleton,
  useKnownCollectiveName,
} from "@/components/collective/page/CollectiveStates";
import { useCollectiveGithub } from "@/components/collective/page/useCollectiveGithub";
import "@/app/online-collective.css";

/** How many transcripts the table reads per page. */
const PAGE_SIZE = 20;

/** One line the page tells the viewer after an action: saved, or what went wrong. */
interface Notice {
  ok: boolean;
  title: string;
  detail: string;
}

const CRUMB_ROOT = { label: "collectives", href: "/collectives" };

export default function GroupDetailPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = use(params);
  const router = useRouter();
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const { user, isLoading: authLoading } = useAuth();
  // An id that is not a collective id is never put into an API path (an
  // encoded slash would read another route): it is not found, with no request.
  const validId = isCollectiveId(id);
  const collective = useGroup(id, { enabled: validId });
  const { data } = collective;

  const role = data?.your_role ?? "";
  const isOwner = role === "owner";
  const isMember = isMemberRole(role);
  const canRead = !!data?.can_read;
  const linkedOrg = data?.group.linked_github_org ?? null;
  const acceptanceMode = data?.group.acceptance_mode ?? "open";
  const reviews = isOwner && acceptanceMode === VillageCollectiveAcceptanceMode.Curated;

  // The collective response already holds page one. Later pages read bounded
  // offsets, and a new account or collective always starts at page one.
  const pageScope = `${id}:${user?.id ?? "anonymous"}`;
  const [pagination, setPagination] = useState({ scope: pageScope, page: 0 });
  const requestedPage = pagination.scope === pageScope ? pagination.page : 0;
  const pageCount = Math.max(1, Math.ceil((data?.stats?.total_transcripts ?? 0) / PAGE_SIZE));
  const page = Math.min(requestedPage, pageCount - 1);
  const transcriptPage = useGroupTranscripts(id, page, PAGE_SIZE, canRead && page > 0);

  // Linked repositories are readable by members; what the App offers is the owner's alone.
  const github = useCollectiveGithub(id, { isOwner, canReadLinks: isMember, linkedOrg });
  const [pickerOpen, setPickerOpen] = useState(false);
  const headStacked = useMediaQuery(ON_HEAD_STACKED);

  // The owner of a curated collective reads the queue the review page decides.
  const pending = usePendingShares(id, reviews);

  const joinGroup = useJoinGroup();
  const removeMember = useRemoveGroupMember();
  const canLeave = !!role && role !== "owner";
  const { data: myShares } = useMyGroupShares(id, !!user && canLeave);
  const [confirmingLeave, setConfirmingLeave] = useState(false);
  const [showJoinConsent, setShowJoinConsent] = useState(false);
  const [notice, setNotice] = useState<Notice | null>(null);

  // The open tab lives in the address, so a link can open one and a reload keeps it.
  const offeredTabs = collectiveTabsFor({ role, acceptanceMode });
  const askedTab = searchParams.get(TAB_PARAM);
  const [chosenTab, setChosenTab] = useState<string | null>(askedTab);
  // A link that changes the tab while the page is open (the sidebar, say) wins.
  const [lastAsked, setLastAsked] = useState(askedTab);
  if (lastAsked !== askedTab) {
    setLastAsked(askedTab);
    setChosenTab(askedTab);
  }
  const tab = collectiveTabFrom(chosenTab, offeredTabs);
  const selectTab = (next: CollectiveTabId) => {
    setChosenTab(next);
    const query = new URLSearchParams(window.location.search);
    if (next === offeredTabs[0]?.id) query.delete(TAB_PARAM);
    else query.set(TAB_PARAM, next);
    const search = query.toString();
    window.history.replaceState(null, "", `${pathname}${search ? `?${search}` : ""}`);
  };

  // The page's title, the collective's name, when the app already holds it, so
  // the heading reads the same before and after the read lands.
  const knownName = useKnownCollectiveName(id);

  // Signed out, this page decides whether the visitor may stay: the API's
  // `can_read` answer to an anonymous read is the decision (a public
  // collective). A missing collective or a failed read sends them to sign
  // in; nothing is said while the session or the read is still pending.
  const signedOutAnswer =
    authLoading || user
      ? null
      : !validId
        ? false
        : collective.isPending
          ? null
          : collective.isSuccess
            ? data?.can_read === true
            : false;
  useDeclareSignedOutReadable(signedOutAnswer);

  if (!validId) return <CollectiveNotFound />;

  // Pending covers the wait for the session too: the read is not sent until the
  // viewer is known, and "not found" must never show before it has answered.
  if (collective.isPending) return <CollectiveSkeleton crumb={[CRUMB_ROOT]} title={knownName} />;

  // A 404 is the friendly not-found state below; other failures say what broke.
  if (collective.isError && !isApiErrorStatus(collective.error, 404)) {
    return (
      <CollectiveReadError
        crumb={[CRUMB_ROOT]}
        title={knownName}
        message={collective.error.message}
        retrying={collective.isFetching}
        onRetry={() => void collective.refetch()}
      />
    );
  }

  if (!data) return <CollectiveNotFound />;

  const { group, stats } = data;
  const now = new Date();
  const members = collectiveMembers(data.members ?? []);
  const membersVisible = group.display_members || isOwner;

  // A placeholder belongs to the previous page. Never label those rows as the
  // newly selected page, including while its request is delayed or fails.
  const pageLoading = page > 0 && (transcriptPage.isPending || transcriptPage.isPlaceholderData);
  const pageError = page > 0 && transcriptPage.isError ? transcriptPage.error.message : undefined;
  const readable = page === 0
    ? (data.transcripts ?? [])
    : !transcriptPage.isPlaceholderData && !pageError ? (transcriptPage.data ?? []) : [];
  const cells = pullRequestCells(readable);
  // A session another session started folds under the row that started it,
  // exactly as the transcript library and home fold it. A row folds only when
  // its starter is in this same response; otherwise it keeps its own row.
  // Roots keep the server's order (newest submission first).
  const folded = groupChildSessions(readable.map(collectiveTranscriptRowFromWire));
  const childSessions = childSessionsByParentID(folded);
  const rootIDs = new Set(folded.rootItems.map((item) => item.transcript.id));
  const rows = readable.filter((t) => rootIDs.has(t.id)).map((t) => collectiveTranscriptRow(t, cells, now));
  const total = stats?.total_transcripts ?? readable.length;

  const policy: PolicyInput = {
    name: group.name,
    acceptanceMode: group.acceptance_mode,
    dataAccess: group.data_access,
    linkedOrg,
    role,
    canRead,
    signedIn: !!user,
  };

  const joinable = group.acceptance_mode !== VillageCollectiveAcceptanceMode.Curated;
  const canJoin = !!user && role === "" && joinable;
  // Somebody reading without an account is asked to sign in where joining
  // would need one, and comes back here afterwards, to the same tab: the
  // query goes with the path, and `loginHref` keeps it only when it is a path
  // of this app.
  const query = searchParams.toString();
  const signInHere = loginHref(query ? `${pathname}?${query}` : pathname);
  const offerSignIn = !authLoading && !user;

  const handleJoin = () => {
    if (user && !user.is_discoverable) {
      setShowJoinConsent(true);
      return;
    }
    joinGroup.mutate(id, {
      onError: (error) => setNotice({ ok: false, title: "could not join", detail: error.message }),
    });
  };

  const handleLinkRepos = async (diff: { add: string[]; remove: string[] }) => {
    setNotice(await github.saveLinks(diff));
  };

  const moreItems = [
    ...(isMember
      ? [{ label: "contribute transcripts", icon: FileStack, onSelect: () => router.push(`/collectives/${id}/contribute`) }]
      : []),
    ...(reviews
      ? [{ label: "review transcripts", icon: ClipboardCheck, onSelect: () => router.push(`/collectives/${id}/review`) }]
      : []),
  ];

  const actions = [
    moreItems.length > 0 ? <Menu key="more" icon={MoreHorizontal} ariaLabel={CollectiveHeadLabel.More.wire} align={headStacked ? "start" : "end"} items={moreItems} /> : null,
    github.needsInstall ? (
      <button
        key="connect"
        type="button"
        className="btn btn-secondary"
        onClick={() => window.location.assign(githubInstallURL(id))}
      >
        <Github size={16} aria-hidden="true" /> connect github
      </button>
    ) : null,
    canLeave ? (
      <button key="leave" type="button" className="btn btn-secondary" onClick={() => setConfirmingLeave(true)}>
        <LogOut size={16} aria-hidden="true" /> leave
      </button>
    ) : null,
    isOwner ? (
      <Link key="settings" href={`/collectives/${id}/settings`} className="btn btn-secondary">
        <Settings size={16} aria-hidden="true" /> settings
      </Link>
    ) : null,
    isOwner ? (
      <Link key="invite" href={settingsSectionHref(id, "members")} className="btn btn-primary">
        <UserPlus size={16} aria-hidden="true" /> invite people
      </Link>
    ) : null,
    canJoin ? (
      <button
        key="join"
        type="button"
        className="btn btn-primary"
        disabled={joinGroup.isPending}
        aria-busy={joinGroup.isPending || undefined}
        onClick={handleJoin}
      >
        <UserPlus size={16} aria-hidden="true" /> {joinGroup.isPending ? "joining" : "join"}
      </button>
    ) : null,
    offerSignIn && joinable ? (
      <Link key="sign-in" href={signInHere} className="btn btn-primary">
        <LogIn size={16} aria-hidden="true" /> {CollectiveHeadLabel.SignInToJoin.wire}
      </Link>
    ) : null,
    // A curated collective takes people only by an owner's invitation, which
    // arrives on the invitee's collectives page; there is nothing to press here.
    !authLoading && role === "" && !joinable ? (
      <span key="by-invitation" className="on-chrome" data-testid="collective-joins-by-invitation">
        joins by invitation
      </span>
    ) : null,
  ].filter(Boolean);

  const restricted = (
    <OnEmpty
      icon={<Lock />}
      title="data access restricted"
      body={
        group.data_access === VillageCollectiveDataAccess.MembersOnly
          ? "only members can read this collective's transcripts."
          : "only members and contributors can read this collective's transcripts."
      }
      headingLevel={3}
      testId="collective-restricted"
      actions={
        // Where the head already offers a sign-in to join, one way in is enough.
        offerSignIn && !joinable ? (
          <Link href={signInHere} className="btn btn-secondary">
            <LogIn size={16} aria-hidden="true" /> sign in
          </Link>
        ) : undefined
      }
    />
  );

  const transcriptsPanel = (
    <div className="on-section on-cpanel">
      {!canRead ? (
        restricted
      ) : total === 0 && !isMember && readsPublicly(group.data_access) ? (
        // The server sent no row. The words restate its rule as conditions;
        // whether a row is open is the server's answer, not the page's.
        <OnEmpty
          icon={<FileStack />}
          title={PublicReadEmpty.Title.wire}
          body={PublicReadEmpty.Body.wire}
          headingLevel={3}
          testId={PublicReadTestId.CollectiveEmpty.wire}
        />
      ) : total === 0 ? (
        <OnEmpty
          icon={<FileStack />}
          title="no transcripts yet"
          body="sessions published to this collective show up here."
          headingLevel={3}
          testId="collective-no-transcripts"
        />
      ) : (
        <CollectiveTranscriptsTable
          collectiveId={id}
          rows={rows}
          childSessions={childSessions}
          pageRowCount={readable.length}
          pullRequestHref={(label) => cells.hrefs.get(label)}
          total={total}
          page={page + 1}
          pageSize={PAGE_SIZE}
          onPageChange={(next) => setPagination({ scope: pageScope, page: next - 1 })}
          loading={pageLoading}
          error={pageError}
          retrying={transcriptPage.isFetching}
          onRetry={() => void transcriptPage.refetch()}
        />
      )}
      <CollectiveTranscriptLibrary
        key={user?.id ?? "anonymous"}
        groupID={id}
        transcripts={data.transcripts ?? []}
        canRead={canRead}
        isOwner={isOwner}
      />
    </div>
  );

  const tabs: CollectiveTab<CollectiveTabId>[] = offeredTabs.map((def) => {
    switch (def.id) {
      case "transcripts":
        return { id: def.id, label: def.label, count: canRead ? total : undefined, panel: transcriptsPanel };
      case "waiting":
        return {
          id: def.id,
          label: def.label,
          count: pending.data?.length,
          panel: <CollectiveWaiting collectiveId={id} pending={pending} canReview={isOwner} />,
        };
      case "members":
        return {
          id: def.id,
          label: def.label,
          count: membersVisible ? members.length : undefined,
          panel: (
            <CollectiveMembers
              members={members}
              visible={membersVisible}
              manageHref={isOwner ? settingsSectionHref(id, "members") : undefined}
            />
          ),
        };
      case "repositories":
        return { id: def.id, label: def.label, panel: <CollectiveRepositories github={github} canReadLinks={isMember} onResult={setNotice} /> };
      case "stats":
        return {
          id: def.id,
          label: def.label,
          panel: (
            <CollectiveStats
              name={group.name}
              stats={collectiveStats(stats, members.length)}
              github={github}
              onManage={github.canManage ? () => setPickerOpen(true) : undefined}
            />
          ),
        };
    }
  });

  return (
    <>
    <OnPage tight testId={CollectivePageTestId.Page.wire}>
      <OnCrumb items={[CRUMB_ROOT, { label: group.name }]} />
      <OnHead
        title={<span className="on-keep-case">{group.name}</span>}
        lede={group.description || undefined}
        actions={
          actions.length > 0 ? (
            <div className="on-cactions" data-testid="collective-header-actions">
              {actions}
            </div>
          ) : undefined
        }
      />
      {notice && (
        <div data-testid="collective-notice">
          <Toast variant={notice.ok ? "ok" : "err"} title={notice.title} onClose={() => setNotice(null)}>
            {notice.detail}
          </Toast>
        </div>
      )}
      <PolicyChips policy={policy} />
      <CollectiveTabs tabs={tabs} selected={tab} onSelect={selectTab} label="collective sections" />

    </OnPage>

      {github.canManage && (
        <RepoPicker
          open={pickerOpen}
          onClose={() => setPickerOpen(false)}
          owners={github.owners}
          initialSelected={github.linkedIds}
          title={`link repositories from ${linkedOrg ?? "github"}`}
          description={`pull requests in linked repos show the transcripts published to ${group.name}.`}
          onSave={(diff) => {
            setPickerOpen(false);
            void handleLinkRepos(diff);
          }}
        />
      )}

      {user && canLeave && (
        <LeaveCollectiveDialog
          open={confirmingLeave}
          onClose={() => setConfirmingLeave(false)}
          onConfirm={(retract) =>
            removeMember.mutate(
              { groupId: id, userId: user.id, retract },
              {
                onSuccess: () => setConfirmingLeave(false),
                onError: (error) => {
                  setConfirmingLeave(false);
                  setNotice({ ok: false, title: "could not leave", detail: error.message });
                },
              },
            )
          }
          collectiveName={group.name}
          policy={group.transcript_deletion_policy ?? "user_choice"}
          shareCount={myShares?.length ?? 0}
          isSubmitting={removeMember.isPending}
        />
      )}

      <JoinConsentDialog
        open={showJoinConsent}
        onClose={() => setShowJoinConsent(false)}
        onConfirm={() =>
          joinGroup.mutate(id, {
            onSuccess: () => setShowJoinConsent(false),
            onError: (error) => {
              setShowJoinConsent(false);
              setNotice({ ok: false, title: "could not join", detail: error.message });
            },
          })
        }
        collectiveName={group.name}
        isSubmitting={joinGroup.isPending}
      />
    </>
  );
}

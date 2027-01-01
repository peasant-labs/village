"use client";

import { VillageCollectiveAcceptanceMode, VillageCollectiveDataAccess } from "@peasant-labs/schema";

import { use, useEffect, useState } from "react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import Link from "next/link";
import { ClipboardCheck, FolderGit2, Github, Lock, LogIn, LogOut, MoreHorizontal, Settings, Trash2, UserPlus } from "lucide-react";
import { Dialog, Menu, RepoPicker, Toast } from "@/lib/ft-ui";
import { OnCrumb, OnEmpty, OnHead, OnPage } from "@/components/online/Page";
import { useNarrowColumn } from "@/hooks/useNarrowColumn";
import { CollectiveHeadLabel, CollectivePageTestId } from "@/components/collective/page/collectiveHeadLabel";
import { useGroup, useJoinGroup, useRemoveGroupMember } from "@/lib/queries/groups";
import { usePendingShares } from "@/lib/queries/groupReview";
import { githubInstallURL } from "@/lib/githubInstall";
import { isApiErrorStatus } from "@/lib/api";
import { loginHref } from "@/lib/signIn";
import { saveHiddenLeft } from "@/lib/transcriptsLeft";
import { useAuth } from "@/providers/AuthProvider";
import {
  collectiveMembers,
  isMemberRole,
  rootChildCounts,
  type PolicyInput,
} from "@/lib/adapters/collective";
import {
  FormerCollectiveTab,
  TAB_PARAM,
  collectiveTabFrom,
  collectiveTabsFor,
  formerCollectiveTabFrom,
  settingsSectionHref,
  type CollectiveTabId,
} from "@/lib/collectiveSections";
import LeaveCollectiveDialog from "@/components/group/LeaveCollectiveDialog";
import JoinConsentDialog from "@/components/group/JoinConsentDialog";
import CollectiveTabs, { type CollectiveTab } from "@/components/collective/page/CollectiveTabs";
import CollectiveTranscripts from "@/components/collective/page/CollectiveTranscripts";
import CollectiveYours from "@/components/collective/page/CollectiveYours";
import { useCollectiveYours } from "@/components/collective/page/useCollectiveYours";
import { CollectiveGroupBy, DEFAULT_COLLECTIVE_VIEW, PublishedBy, type CollectiveView } from "@/components/collective/page/collectiveView";
import CollectiveWaiting from "@/components/collective/page/CollectiveWaiting";
import CollectiveMembers from "@/components/collective/page/CollectiveMembers";
import CollectiveRepositories from "@/components/collective/page/CollectiveRepositories";
import CollectiveStats from "@/components/collective/page/CollectiveStats";
import CollectiveAccess from "@/components/collective/page/CollectiveAccess";
import {
  CollectiveNotFound,
  CollectiveReadError,
  CollectiveSkeleton,
  useKnownCollectiveName,
} from "@/components/collective/page/CollectiveStates";
import { useCollectiveGithub } from "@/components/collective/page/useCollectiveGithub";
import "@/app/online-collective.css";
import { useRequestFailure } from "@/lib/requestFailure";

/** One line the page tells the viewer after an action: saved, or what went wrong. */
interface Notice {
  ok: boolean;
  title: string;
  detail: string;
}

/** The narrowest page column, in rem, that holds the transcripts table with all
 *  its columns. Under it the page takes its phone layout (`.is-narrow` in
 *  online-collective.css): beside an open sidebar a tablet is as narrow as a phone. */
const TABLE_FITS_FROM_REM = 44;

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
  const collective = useGroup(id);
  const collectiveFailure = useRequestFailure(collective, id);
  const { data } = collective;

  const role = data?.your_role ?? "";
  const isOwner = role === "owner";
  const isMember = isMemberRole(role);
  const canRead = !!data?.can_read;
  const linkedOrg = data?.group.linked_github_org ?? null;
  const acceptanceMode = data?.group.acceptance_mode ?? "open";
  const reviews = isOwner && acceptanceMode === VillageCollectiveAcceptanceMode.Curated;

  // Linked repositories are readable by members; what the App offers is the owner's alone.
  const github = useCollectiveGithub(id, { isOwner, canReadLinks: isMember, linkedOrg });
  const [column, narrow] = useNarrowColumn(TABLE_FITS_FROM_REM);

  // The owner of a curated collective reads the queue the review page decides.
  const pending = usePendingShares(id, reviews);
  const pendingFailure = useRequestFailure(pending, id);

  const joinGroup = useJoinGroup();
  const removeMember = useRemoveGroupMember();
  const canLeave = !!role && role !== "owner";
  // The viewer's own transcripts here, the helper threads they started included.
  const yours = useCollectiveYours(id, !!user);
  const [confirmingLeave, setConfirmingLeave] = useState(false);
  const [showJoinConsent, setShowJoinConsent] = useState(false);
  const [notice, setNotice] = useState<Notice | null>(null);

  // What the list shows belongs to one account reading one collective, so a
  // changed account or collective starts from the whole list again.
  const listScope = `${id}:${user?.id ?? "anonymous"}`;
  const [list, setList] = useState({ scope: listScope, view: DEFAULT_COLLECTIVE_VIEW, removing: false });
  const { view, removing } = list.scope === listScope ? list : { view: DEFAULT_COLLECTIVE_VIEW, removing: false };
  const showList = (next: { view?: CollectiveView; removing?: boolean }) => setList({ scope: listScope, view, removing, ...next });

  // The open tab lives in the address, so a link can open one and a reload keeps it.
  const offeredTabs = collectiveTabsFor({ canRead });
  const askedTab = searchParams.get(TAB_PARAM);
  const formerTab = formerCollectiveTabFrom(askedTab);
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

  // An older link can name a tab that is now somewhere else: the review page,
  // or the repositories the menu opens.
  const [reposOpen, setReposOpen] = useState(false);
  const showRepos = isMember && !github.loading && (reposOpen || formerTab === FormerCollectiveTab.Repositories);
  const closeRepos = () => {
    setReposOpen(false);
    if (formerTab) selectTab("transcripts");
  };
  const toReview = reviews && formerTab === FormerCollectiveTab.Waiting;
  useEffect(() => {
    if (toReview) router.replace(`/collectives/${id}/review`);
  }, [toReview, router, id]);

  // The page's title, the collective's name, when the app already holds it, so
  // the heading reads the same before and after the read lands.
  const knownName = useKnownCollectiveName(id);

  // Pending covers the wait for the session too: the read is not sent until the
  // viewer is known, and "not found" must never show before it has answered.
  if (collective.isPending && !collectiveFailure) return <CollectiveSkeleton crumb={[CRUMB_ROOT]} title={knownName} />;

  // A 404 is the friendly not-found state below; other failures say what broke.
  if (collectiveFailure && !isApiErrorStatus(collectiveFailure.error, 404)) {
    return (
      <CollectiveReadError
        crumb={[CRUMB_ROOT]}
        title={knownName}
        failure={collectiveFailure}
      />
    );
  }

  if (!data) return <CollectiveNotFound />;

  const { group, stats } = data;
  const now = new Date();
  const members = collectiveMembers(data.members ?? []);
  const membersVisible = group.display_members || isOwner;

  // The counts come from the collective's stats, never from a page's rows, so
  // the tab, the caption and the pager agree. A response without stats is
  // described by the page it holds, so rows are never hidden behind an empty
  // state.
  const firstPage = data.transcripts ?? [];
  const counts = stats ? rootChildCounts(stats) : { roots: firstPage.length, children: 0 };
  const empty = stats ? counts.roots === 0 : firstPage.length === 0;
  const listed = canRead && !empty;

  const policy: PolicyInput = {
    name: group.name,
    acceptanceMode: group.acceptance_mode,
    dataAccess: group.data_access,
    linkedOrg,
    role,
    canRead,
  };

  const joinable = group.acceptance_mode !== VillageCollectiveAcceptanceMode.Curated;
  const canJoin = !!user && role === "" && joinable;
  // Somebody reading without an account is asked to sign in where joining
  // would need one, and comes back here afterwards.
  const signInHere = loginHref(pathname);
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

  // In a narrow column the head keeps the title and this menu; the rest moves into it.
  const connectGithub = () => window.location.assign(githubInstallURL(id));
  const moreItems = [
    ...(isOwner && narrow
      ? [{ label: "invite people", icon: UserPlus, onSelect: () => router.push(settingsSectionHref(id, "members")) }]
      : []),
    ...(github.needsInstall && narrow ? [{ label: CollectiveHeadLabel.ConnectGithub.wire, icon: Github, onSelect: connectGithub }] : []),
    ...(isMember ? [{ label: "repositories", icon: FolderGit2, onSelect: () => setReposOpen(true) }] : []),
    ...(isOwner ? [{ label: "settings", icon: Settings, onSelect: () => router.push(`/collectives/${id}/settings`) }] : []),
    ...(reviews
      ? [{ label: "review transcripts", icon: ClipboardCheck, onSelect: () => router.push(`/collectives/${id}/review`) }]
      : []),
    ...(isOwner && listed
      ? [{
          label: "remove transcripts",
          icon: Trash2,
          onSelect: () => {
            selectTab("transcripts");
            showList({ removing: true });
          },
        }]
      : []),
    ...(canLeave ? [{ label: "leave", icon: LogOut, onSelect: () => setConfirmingLeave(true) }] : []),
  ];

  const publish = (primary: boolean) => (
    <Link key="publish" href={`/collectives/${id}/contribute`} className={primary ? "btn btn-primary" : "btn btn-secondary"}>
      publish
    </Link>
  );
  /** In a narrow column "publish" stands with the list, not in the head. */
  const listAction = isMember && narrow ? publish(true) : undefined;

  const actions = [
    github.needsInstall && !narrow ? (
      <button key="connect" type="button" className="btn btn-secondary" onClick={connectGithub}>
        <Github size={16} aria-hidden="true" /> {CollectiveHeadLabel.ConnectGithub.wire}
      </button>
    ) : null,
    isMember && !narrow ? publish(!isOwner) : null,
    isOwner && !narrow ? (
      <Link key="invite" href={settingsSectionHref(id, "members")} className="btn btn-primary">
        <UserPlus size={16} aria-hidden="true" /> invite people
      </Link>
    ) : null,
    moreItems.length > 0 ? <Menu key="more" icon={MoreHorizontal} ariaLabel={CollectiveHeadLabel.More.wire} align="end" items={moreItems} /> : null,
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
      testId={CollectivePageTestId.Restricted.wire}
      actions={
        // Where the head already offers a sign-in to join, one way in is enough.
        offerSignIn && !joinable ? (
          <Link href={signInHere} className="btn btn-secondary">
            <LogIn size={16} aria-hidden="true" /> log in
          </Link>
        ) : listAction
      }
    />
  );

  const ownTranscripts = !listed && yours.any && (
    <section className="on-section" aria-labelledby="collective-own-title">
      <h3 className="on-label" id="collective-own-title">your transcripts here</h3>
      <CollectiveYours groupID={id} yours={yours} />
    </section>
  );

  // Somebody who can't read the list may still have transcripts here, and those
  // come before what they can't read. Nothing is drawn until it is known whether
  // there are any, so the box never moves down under them.
  const ownKnown = !user || yours.answered;

  const transcriptsPanel = !canRead ? (
    <div className="on-section on-cpanel" aria-busy={!ownKnown || undefined}>
      {ownKnown && (
        <>
          {ownTranscripts}
          {restricted}
        </>
      )}
    </div>
  ) : (
    <div className="on-section on-cpanel">
      <CollectiveTranscripts
        key={listScope}
        groupID={id}
        viewerID={user?.id}
        firstPage={firstPage}
        stats={stats}
        empty={empty}
        view={view}
        onView={(next) => showList({ view: next })}
        yours={yours}
        removing={removing && isOwner}
        onRemovingDone={() => showList({ removing: false })}
        action={listAction}
        narrow={narrow}
      />
      {ownTranscripts}
    </div>
  );

  const tabs: CollectiveTab<CollectiveTabId>[] = offeredTabs.map((def) => {
    switch (def.id) {
      case "transcripts":
        return {
          id: def.id,
          label: def.label,
          count: canRead ? counts.roots : undefined,
          panel: transcriptsPanel,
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
      case "stats":
        return {
          id: def.id,
          label: def.label,
          panel: stats && (
            <CollectiveStats
              name={group.name}
              stats={stats}
              models={data.models}
              contributors={data.contributors}
              now={now}
            />
          ),
        };
    }
  });

  return (
    <>
    <OnPage
      tight
      testId={CollectivePageTestId.Page.wire}
      className={narrow ? "on-collective is-narrow" : "on-collective"}
    >
      <OnCrumb items={[CRUMB_ROOT, { label: group.name }]} />
      <OnHead
        title={<span className="on-keep-case">{group.name}</span>}
        lede={group.description || undefined}
        actions={
          actions.length > 0 ? (
            <div className={isMember ? "on-cactions is-beside-title" : "on-cactions"} data-testid={CollectivePageTestId.HeadActions.wire}>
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
      {/* spans the page's column, so its width is the column's */}
      <div className="on-about" ref={column}>
        <CollectiveAccess policy={policy} />
        {reviews ? (
          <CollectiveWaiting count={pending.data?.length ?? 0} failure={pendingFailure} reviewHref={`/collectives/${id}/review`} />
        ) : listed && !isOwner && (
          <CollectiveWaiting
            count={yours.waiting}
            failure={null}
            onShowYours={() => {
              selectTab("transcripts");
              showList({ view: { by: PublishedBy.You, groupBy: CollectiveGroupBy.Nothing }, removing: false });
            }}
          />
        )}
      </div>
      <CollectiveTabs tabs={tabs} selected={tab} onSelect={selectTab} label="collective sections" />

    </OnPage>

      {github.canManage ? (
        <RepoPicker
          // The picker takes the linked list when it mounts. A list that changed while it is
          // open mounts it again, or saving would unlink what somebody else just linked.
          key={github.linkedIds.join("\n")}
          open={showRepos}
          onClose={closeRepos}
          owners={github.owners}
          initialSelected={github.linkedIds}
          title={`link repositories from ${linkedOrg ?? "github"}`}
          description={`pull requests in linked repos show the transcripts published to ${group.name}.`}
          onSave={(diff) => {
            closeRepos();
            void handleLinkRepos(diff);
          }}
        />
      ) : (
        <Dialog
          open={showRepos}
          onClose={closeRepos}
          title="repositories"
          labelId="collective-repositories-title"
          className="pub-dialog"
          footer={<button type="button" className="btn btn-primary btn-sm" onClick={closeRepos}>done</button>}
        >
          <CollectiveRepositories github={github} />
        </Dialog>
      )}

      {user && canLeave && (
        <LeaveCollectiveDialog
          open={confirmingLeave}
          onClose={() => setConfirmingLeave(false)}
          onConfirm={(retract) =>
            removeMember.mutate(
              { groupId: id, userId: user.id, retract },
              {
                onSuccess: () => {
                  // Whoever chose to let them stay needs no line on home about it.
                  if (!retract && yours.rows?.length) saveHiddenLeft(user.id, [{ collectiveID: id, count: yours.rows.length }]);
                  setConfirmingLeave(false);
                },
                onError: (error) => {
                  setConfirmingLeave(false);
                  setNotice({ ok: false, title: "could not leave", detail: error.message });
                },
              },
            )
          }
          collectiveName={group.name}
          policy={group.transcript_deletion_policy ?? "user_choice"}
          acceptanceMode={group.acceptance_mode}
          linkedOrg={group.linked_github_org ?? null}
          shareCount={yours.rows ? yours.rows.length : null}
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

"use client";

import { Suspense, useMemo, useState } from "react";
import Link from "next/link";
import { Users } from "lucide-react";
import { useVisibleGroups } from "@/lib/queries/groups";
import { useMyCollectiveContributions } from "@/lib/queries/collectives";
import { useAuth } from "@/providers/AuthProvider";
import { collectiveStanding, contributedCollectiveIds } from "@/lib/collectiveBadges";
import { whoCanPublishShort } from "@/lib/collectivePolicyCopy";
import { loginHref } from "@/lib/signIn";
import { CollectiveSwatch, OnEmpty, OnHead, OnPage } from "@/components/online/Page";
import { MembershipsLabel } from "@/components/collectives/membershipsLabel";
import NewCollectiveDialog from "@/components/collectives/NewCollectiveDialog";
import InvitationsBlock from "@/components/collectives/InvitationsBlock";
import "../online-collectives.css";
import { NewCollectiveLabel } from "@/components/collectives/newCollectiveLabel";
import { joinFailures, useRequestFailure } from "@/lib/requestFailure";
import RequestFailureState from "@/components/RequestFailureState";
import { useMyInvitations } from "@/lib/queries/invitations";


/** Who can publish. An unknown policy says nothing, so its name stays out too. */
function PublishCell({ policy }: { policy: string }) {
  if (policy === "") return null;
  return (
    <>
      <span className="on-stack-word">{MembershipsLabel.Publish.wire}: </span>
      {policy}
    </>
  );
}

/**
 * The collectives the signed-in person belongs to.
 *
 * It reads the visible-collectives route and keeps the rows that carry a role:
 * those are exactly the memberships (the server answers the same set on
 * `GET /collectives`). The rows without a role, collectives the person may see
 * but has not joined, are listed on `/discover`, which reads the same answer,
 * so the two pages split one list and nothing a person could reach before is
 * lost between them. The person's open invitations sit above the list.
 */
export default function CollectivesPage() {
  const { isLoading: authLoading, isLoggedIn, user } = useAuth();
  const visible = useVisibleGroups();
  const { data: contributions } = useMyCollectiveContributions(isLoggedIn);
  const visibleFailure = useRequestFailure(visible);
  const invitationsFailure = useRequestFailure(useMyInvitations(isLoggedIn));
  // With the list gone too, one notice speaks for both and asks for both.
  const failure = visibleFailure && joinFailures(visibleFailure, invitationsFailure);
  const [creating, setCreating] = useState(false);

  const rows = useMemo(() => {
    const contributed = contributedCollectiveIds(contributions);
    return (visible.data ?? [])
      .map((group) => ({ group, standing: collectiveStanding(group, contributed) }))
      .filter(({ standing }) => standing.memberRole !== null);
  }, [visible.data, contributions]);

  if (!authLoading && !isLoggedIn) {
    return (
      <OnPage testId="collectives-page">
        <OnHead title="collectives" />
        <OnEmpty
          testId="collectives-signed-out"
          icon={<Users />}
          title="log in to see your collectives"
          body="a collective is a group that reads the transcripts its members publish to it."
          actions={
            <Link className="btn btn-primary" href={loginHref("/collectives")}>
              log in
            </Link>
          }
        />
      </OnPage>
    );
  }

  const loading = authLoading || visible.isLoading;
  const empty = !loading && !failure && rows.length === 0;

  const newCollective = (
    <button type="button" className="btn btn-primary" onClick={() => setCreating(true)}>
      {NewCollectiveLabel.Open.wire}
    </button>
  );

  return (
    <>
    <OnPage testId="collectives-page">
      <OnHead
        title="collectives"
        actions={
          !loading && !empty ? (
            <>
              <Link className="btn btn-secondary" href="/discover">
                discover
              </Link>
              {newCollective}
            </>
          ) : undefined
        }
      />

      {user ? (
        <Suspense fallback={null}>
          <InvitationsBlock discoverable={user.is_discoverable} hideFailure={failure != null} />
        </Suspense>
      ) : null}

      {failure ? (
        <RequestFailureState title="your collectives could not be loaded" failure={failure} />
      ) : loading ? (
        <ul className="on-skel-list" aria-busy="true" aria-label="loading your collectives">
          <li className="on-skel" />
          <li className="on-skel is-row" />
          <li className="on-skel is-row" />
          <li className="on-skel is-row" />
        </ul>
      ) : empty ? (
        <OnEmpty
          testId="collectives-empty"
          icon={<Users />}
          title="no collectives yet"
          actions={
            <>
              {newCollective}
              <Link className="btn btn-secondary" href="/discover">
                discover collectives
              </Link>
            </>
          }
        />
      ) : (
        <div className="on-tbl on-stack on-memberships" role="region" aria-label={MembershipsLabel.Table.wire}>
          <table role="table">
            <caption className="sr-only">{MembershipsLabel.Table.wire}</caption>
            <thead role="rowgroup">
              <tr role="row">
                <th role="columnheader" scope="col">collective</th>
                <th role="columnheader" scope="col">your role</th>
                <th role="columnheader" scope="col">{MembershipsLabel.Publish.wire}</th>
                <th role="columnheader" scope="col" className="is-n">
                  members
                </th>
                <th role="columnheader" scope="col" className="is-n">
                  transcripts
                </th>
              </tr>
            </thead>
            <tbody role="rowgroup">
              {rows.map(({ group, standing }) => (
                <tr role="row" key={group.id} data-collective-id={group.id}>
                  <td role="cell">
                    <span className="on-name">
                      <CollectiveSwatch id={group.id} />
                      <Link className="is-title" href={`/collectives/${group.id}`}>
                        {group.name}
                      </Link>
                    </span>
                  </td>
                  <td role="cell" data-cell="standing">
                    <span className="on-standing">
                      <span>{standing.memberRole}</span>
                    </span>
                  </td>
                  <td role="cell" className="is-policy">
                    <PublishCell policy={whoCanPublishShort(group.acceptance_mode, group.linked_github_org, standing.memberRole === "owner")} />
                  </td>
                  <td role="cell" className="is-n">
                    {group.member_count.toLocaleString("en-US")}
                    <span className="on-stack-word"> {group.member_count === 1 ? "member" : "members"}</span>
                  </td>
                  <td role="cell" className="is-n">
                    {group.transcript_count.toLocaleString("en-US")}
                    <span className="on-stack-word"> {group.transcript_count === 1 ? "transcript" : "transcripts"}</span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

    </OnPage>

      {creating && user ? <NewCollectiveDialog onClose={() => setCreating(false)} /> : null}
    </>
  );
}

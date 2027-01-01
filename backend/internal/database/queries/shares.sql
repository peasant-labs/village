-- name: UnshareTranscript :exec
-- The owner withdraws their contribution.
--
-- Two shapes, because an accepted contribution and a submission awaiting review
-- are different things. A submission still awaiting review is closed in place:
-- nothing was decided, and leaving it open would block the owner from ever
-- offering that transcript again. An ACCEPTED contribution is history - it was
-- accepted, by someone, on a date - so withdrawing it appends a further
-- attempt rather than overwriting the acceptance.
--
-- Either way the latest attempt ends up 'retracted' and the derivation removes
-- the current-state row.
WITH live AS (
    SELECT event_num, status
    FROM transcript_share_attempts
    WHERE transcript_id = $1 AND group_id = $2
      AND status IN ('pending', 'approved')
    ORDER BY event_num DESC
    LIMIT 1
), closed_open_submission AS (
    UPDATE transcript_share_attempts t
    SET status = 'retracted', decided_at = now()
    FROM live
    WHERE t.transcript_id = $1 AND t.group_id = $2
      AND t.event_num = live.event_num
      AND live.status = 'pending'
    RETURNING t.event_num
)
INSERT INTO transcript_share_attempts (transcript_id, group_id, event_num, status, decided_at)
SELECT $1, $2, live.event_num + 1, 'retracted', now()
FROM live
WHERE live.status = 'approved';

-- name: ListTranscriptShares :many
SELECT ts.group_id, g.name as group_name, ts.shared_at
FROM transcript_shares ts
JOIN groups g ON ts.group_id = g.id
WHERE ts.transcript_id = $1;

-- The pull-share queries live in the sibling source file
-- queries/shares_pull.sql, mirroring the annotations_push convention so sqlc
-- round-trips them into shares_pull.sql.go without colliding with this file's
-- generated shares.sql.go.

-- name: ListGroupTranscripts :many
-- A collective's list and its aggregates (GetGroupTranscriptStats,
-- ListGroupModelBreakdown, ListGroupContributors) count only public and shared
-- transcripts, for every viewer: a private transcript with an approved share
-- cannot be read through the collective, so it is neither listed nor counted.
-- The list asks the read_transcript row for the viewer, with the viewer's own
-- membership record (none for a signed-out viewer): it lists the viewer's own
-- transcripts and exactly the transcripts that the row allows that viewer to
-- read. A call with no viewer lists only the transcripts that the alternatives
-- with collective_is_public allow. The aggregates take
-- only_through_collective_is_public instead, because a viewer who cannot read
-- the page still gets the collective's totals: it is set for a viewer whom the
-- page allows only through the fact collective_is_public, and then they count
-- the viewer's own transcripts and the transcripts that the row allows a
-- reader with no role to read.
--
-- The page counts root sessions, not rows (limit and offset are roots). A
-- row's direct parent is the listed row of the same owner whose local_id is
-- its parent_session_id. A seed is a listed row with no listed direct parent;
-- its family is the seed and every listed row reached downward through direct
-- parents. A root is a seed, or a listed row no family reaches: a row in a
-- parent cycle or below one, which the client fold also keeps as a root. Each
-- page root is followed by its family, so a family is never split across
-- pages. The listed set and the root rule are repeated in
-- GetGroupTranscriptStats; keep the two in step.
-- family uses UNION as a spare guard only: a row has one parent, so the walk
-- down from a seed can never enter a cycle.
WITH RECURSIVE listed AS (
    SELECT t.id, t.owner_id, t.local_id, t.parent_session_id, ts.shared_at
    FROM transcripts t
    JOIN transcript_shares ts ON t.id = ts.transcript_id
    JOIN groups g ON g.id = ts.group_id
    LEFT JOIN group_members gm ON gm.group_id = g.id AND gm.user_id = sqlc.narg(viewer_id)::uuid
    WHERE ts.group_id = sqlc.arg(group_id) AND ts.status = 'approved'
      AND t.visibility IN ('public', 'shared')
      AND (t.owner_id = sqlc.narg(viewer_id)::uuid
           OR collective_allows_read_transcript(g.data_access, gm.role, t.visibility, t.id, g.id))
), seeds AS (
    SELECT l.id, l.shared_at FROM listed l
    WHERE NOT EXISTS (SELECT 1 FROM listed p
                      WHERE p.owner_id = l.owner_id AND p.local_id = l.parent_session_id)
), family(root_id, id) AS (
    SELECT s.id, s.id FROM seeds s
    UNION
    SELECT f.root_id, c.id
    FROM family f
    JOIN listed p ON p.id = f.id
    JOIN listed c ON c.owner_id = p.owner_id AND c.parent_session_id = p.local_id
), roots AS (
    SELECT id, shared_at FROM seeds
    UNION
    SELECT l.id, l.shared_at FROM listed l WHERE NOT EXISTS (SELECT 1 FROM family f WHERE f.id = l.id)
), page_roots AS (
    SELECT ranked.id, ranked.ord
    FROM (SELECT r.id, row_number() OVER (ORDER BY r.shared_at DESC NULLS LAST, r.id DESC) AS ord
          FROM roots r) ranked
    ORDER BY ranked.ord
    LIMIT sqlc.arg('limit') OFFSET sqlc.arg('offset')
), members AS (
    SELECT pr.ord, pr.id AS member_id, true AS is_root FROM page_roots pr
    UNION ALL
    SELECT pr.ord, f.id AS member_id, false AS is_root
    FROM page_roots pr
    JOIN family f ON f.root_id = pr.id AND f.id <> pr.id
)
SELECT t.id, t.owner_id, t.local_id, t.title, t.description, t.visibility,
       t.model_provider, t.model_name, t.harness_version, t.session_start, t.session_end,
       t.turn_count, t.token_count, t.blob_key, t.blob_size_bytes, t.schema_version,
       t.published_at, t.updated_at, t.parent_session_id, t.ingested_at,
       t.source_file_path, t.source_format, t.git_branch, t.git_remote, t.git_worktree,
       t.project_hash, t.project_path, t.project_name, t.tool_call_count, t.subagent_count,
       t.duration_ms, t.subagents, t.diagnostics_warnings, t.diagnostics_partial,
       t.tokens_in, t.tokens_out, t.title_generated, t.outcome, t.files_touched,
       t.lines_changed, t.retry_loops, t.retry_tokens_wasted, t.within_session_reverts,
       t.signal_density, t.spec_quality_score, t.exploration_ratio, t.scope_breadth,
       t.discovery_turns, t.m2_token_outcome_ratio, t.m3_unique_tool_count,
       t.m4_error_recovery_count, t.m4_consecutive_error_max, t.m5_context_utilization_pct,
       t.m5_peak_context_tokens, t.m5_avg_message_tokens, t.m6_output_survival_pct,
       t.m6_lines_survived, t.m6_lines_total, t.m7_spec_word_count,
       t.m7_spec_has_examples, t.m7_spec_has_constraints, t.computed_at,
       t.compute_version, t.content_hash, t.license_id, t.wrapped_data_key,
       t.encryption_algorithm, t.key_version, t.session_origin,
       t.input_submission_count, t.root_session_id, t.session_purpose, t.session_relationships,
    t.publish_metadata_key, t.publish_metadata_hash, t.publish_metadata_size,
    t.conversation_turn_count, t.displayed_turn_count,
    t.content_revision, t.segmented_identity_hash, t.segmented_identity_size, t.content_state, t.annotation_identity_revision,
    ts.shared_at
FROM members m
JOIN transcripts t ON t.id = m.member_id
JOIN transcript_shares ts ON ts.transcript_id = t.id AND ts.group_id = sqlc.arg(group_id)
ORDER BY m.ord, m.is_root DESC, ts.shared_at DESC NULLS LAST, t.id DESC;

-- name: RemoveGroupTranscript :exec
-- The collective removes a contribution. 'revoked' is kept distinct from
-- 'retracted' because the actor differs: the collective removed it rather than
-- the owner withdrawing it, and conflating the two makes the history unreadable
-- for the person whose transcript it is.
--
-- Same two shapes as a withdrawal: a submission awaiting review is closed in
-- place, an accepted contribution gets a further attempt so its acceptance
-- stays on record. A submission awaiting review is closed too - before the
-- attempt model this route removed the share whatever its state, and leaving it
-- open would keep it in the review queue and block re-submission forever.
WITH live AS (
    SELECT event_num, status
    FROM transcript_share_attempts
    WHERE group_id = $1 AND transcript_id = $2
      AND status IN ('pending', 'approved')
    ORDER BY event_num DESC
    LIMIT 1
), closed_open_submission AS (
    UPDATE transcript_share_attempts t
    SET status = 'revoked', decided_at = now()
    FROM live
    WHERE t.group_id = $1 AND t.transcript_id = $2
      AND t.event_num = live.event_num
      AND live.status = 'pending'
    RETURNING t.event_num
)
INSERT INTO transcript_share_attempts (transcript_id, group_id, event_num, status, decided_at)
SELECT $2, $1, live.event_num + 1, 'revoked', now()
FROM live
WHERE live.status = 'approved';

-- name: ListSharesByTranscriptIDs :many
SELECT ts.transcript_id, ts.group_id, g.name as group_name,
       g.acceptance_mode, ts.status, ts.shared_at
FROM transcript_shares ts
JOIN groups g ON ts.group_id = g.id
WHERE ts.transcript_id = ANY($1::uuid[]) AND ts.status = 'approved';

-- name: ListPendingGroupShares :many
-- The review queue's rows. Alongside each submission's identity, the row
-- carries the project and branch it was recorded in so a reviewer reads the
-- queue grouped the same way a contributor reads the contribute tree:
-- project > branch > session. project_name is the publisher's own label for
-- the project and may be absent, so a reader falls back to project_hash.
-- The submitter is owner_id only: the handler shows them as the reviewer may
-- see them (ListPublicOwnersForViewer), never from columns read here.
-- A private transcript is left out, because the reviewer may not read it. Its
-- submission stays pending and returns when the author shares it again.
SELECT ts.transcript_id, t.title, t.model_provider,
       t.owner_id, t.local_id, t.parent_session_id,
       t.project_hash, t.project_name, t.git_branch as branch,
       ts.shared_at
FROM transcript_shares ts
JOIN transcripts t ON ts.transcript_id = t.id
WHERE ts.group_id = $1 AND ts.status = 'pending' AND t.visibility <> 'private'
ORDER BY ts.shared_at;

-- name: UpdateShareStatus :execrows
-- A moderator decides the open attempt. Only a still-open attempt can be
-- decided; a decided attempt is history, and changing a decision means a new
-- submission and a new attempt. A private transcript is not decided either:
-- the moderator may not read it. The row count says whether it was decided.
UPDATE transcript_share_attempts
SET status = $3, decided_at = now(), decided_by = $4
WHERE transcript_id = $1
  AND group_id = $2
  AND status = 'pending'
  AND EXISTS (SELECT 1 FROM transcripts t WHERE t.id = $1 AND t.visibility <> 'private');

-- name: BatchUpdateShareStatus :many
-- A moderator decides MANY open attempts in one statement. The status =
-- 'pending' guard is what makes the batch safe to send optimistically: an
-- attempt another moderator already decided is history and is simply not
-- matched, so it is neither re-decided nor an error for the whole batch. The
-- caller reads the returned ids as the decisions that happened, and treats
-- every requested id missing from them as already decided. group_id scopes
-- the statement to ONE collective, so an id belonging to another collective
-- can never be decided from here. A private transcript is not matched either,
-- as in UpdateShareStatus.
UPDATE transcript_share_attempts a
SET status = sqlc.arg(status), decided_at = now(), decided_by = sqlc.arg(decided_by)
WHERE a.transcript_id = ANY(sqlc.arg(transcript_ids)::uuid[])
  AND a.group_id = sqlc.arg(group_id)
  AND a.status = 'pending'
  AND EXISTS (SELECT 1 FROM transcripts t WHERE t.id = a.transcript_id AND t.visibility <> 'private')
RETURNING transcript_id;

-- name: ShareTranscriptWithStatus :exec
-- The owner submits the transcript to a collective, opening the next attempt.
-- A rejected, retracted or revoked history does not block a new submission -
-- that is the point of counting attempts - so there is deliberately no
-- ON CONFLICT DO NOTHING here: a duplicate submission while one is already
-- live is refused by uq_share_attempt_open rather than silently discarded.
INSERT INTO transcript_share_attempts (transcript_id, group_id, event_num, status)
SELECT $1, $2, COALESCE(MAX(event_num), 0) + 1, $3
FROM transcript_share_attempts
WHERE transcript_id = $1 AND group_id = $2;

-- name: GetLatestShareAttempt :one
-- The most recent attempt for a (transcript, collective) pair, or no row when
-- the transcript was never submitted there. This is what the share path reads
-- to tell a genuine re-submission from a duplicate one.
SELECT id, transcript_id, group_id, event_num, status,
       recorded_at, decided_at, decided_by, submitted_while_public
FROM transcript_share_attempts
WHERE transcript_id = $1 AND group_id = $2
ORDER BY event_num DESC
LIMIT 1;

-- name: ListShareAttempts :many
-- The full submission history for a (transcript, collective) pair, oldest
-- first. Every rejection and every withdrawal is its own row.
SELECT id, transcript_id, group_id, event_num, status,
       recorded_at, decided_at, decided_by, submitted_while_public
FROM transcript_share_attempts
WHERE transcript_id = $1 AND group_id = $2
ORDER BY event_num;

-- name: ListOwnerCollectiveSubmissions :many
-- EVERY (transcript, collective) pair the caller has ever offered to ONE
-- collective, with the latest recorded event of each pair.
--
-- The source is the ATTEMPT LEDGER, never the derived current-state row, and
-- that is the whole point of the statement. The derived row is a fold that
-- keeps only live states: a pair whose last event was a retraction or a
-- revocation has no derived row at all. A listing built on the derived row
-- therefore reported nothing for a contribution that was submitted, refused and
-- then withdrawn - the person was told they had refusals and then shown an
-- empty list. Reading the ledger keeps the fully-withdrawn pair listed, so its
-- history stays reachable.
--
-- Owner-only: $2 is the authenticated caller, and there is deliberately no
-- username parameter and no username route, so no request can name a subject
-- other than the caller. A caller with no pair here gets an empty result, which
-- the handler answers as 404 - the same answer as a collective that does not
-- exist, so asking cannot be used to discover one.
-- $1 = group_id, $2 = owner_id.
SELECT latest.transcript_id, latest.group_id, latest.title, latest.event_num,
       latest.status, latest.recorded_at
FROM (
  SELECT DISTINCT ON (a.transcript_id)
         a.transcript_id, a.group_id, t.title, a.event_num, a.status, a.recorded_at
  FROM transcript_share_attempts a
  JOIN transcripts t ON t.id = a.transcript_id
  WHERE a.group_id = $1 AND t.owner_id = $2
  ORDER BY a.transcript_id, a.event_num DESC
) latest
ORDER BY latest.recorded_at DESC, latest.transcript_id;

-- name: GetGroupTranscriptStats :one
-- Turns are the displayed count (the conversation count when measured, else
-- the stored turn_count), as GetOwnerTranscriptTotals sums them. The column is
-- never negative, so a negative stored turn_count counts as zero.
-- total_root_transcripts counts the roots ListGroupTranscripts pages by, with
-- the same root rule; keep the two in step. The listed set takes
-- only_through_collective_is_public, as the aggregates below do.
-- week_starts and week_transcripts are one list in two columns: how many
-- transcripts were contributed in each week, oldest first, weeks starting on
-- Monday in UTC and an empty week left out. They are counted in this statement,
-- over the same listed rows, so they always sum to total_transcripts.
WITH RECURSIVE listed AS (
    SELECT t.id, t.owner_id, t.local_id, t.parent_session_id, ts.shared_at
    FROM transcripts t
    JOIN transcript_shares ts ON t.id = ts.transcript_id
    JOIN groups g ON g.id = ts.group_id
    WHERE ts.group_id = @group_id AND ts.status = 'approved'
      AND t.visibility IN ('public', 'shared')
      AND (NOT @only_through_collective_is_public::boolean
           OR t.owner_id = sqlc.narg(viewer_id)::uuid
           OR collective_allows_read_transcript(g.data_access, NULL, t.visibility, t.id, g.id))
), seeds AS (
    SELECT l.id FROM listed l
    WHERE NOT EXISTS (SELECT 1 FROM listed p
                      WHERE p.owner_id = l.owner_id AND p.local_id = l.parent_session_id)
), family(root_id, id) AS (
    SELECT s.id, s.id FROM seeds s
    UNION
    SELECT f.root_id, c.id
    FROM family f
    JOIN listed p ON p.id = f.id
    JOIN listed c ON c.owner_id = p.owner_id AND c.parent_session_id = p.local_id
), roots AS (
    SELECT id FROM seeds
    UNION
    SELECT l.id FROM listed l WHERE NOT EXISTS (SELECT 1 FROM family f WHERE f.id = l.id)
), weeks AS (
    SELECT date_trunc('week', l.shared_at AT TIME ZONE 'UTC')::date AS week_start,
           COUNT(*)::int AS transcripts
    FROM listed l
    GROUP BY 1
)
SELECT
  COUNT(*)::int AS total_transcripts,
  (SELECT COUNT(*) FROM roots)::int AS total_root_transcripts,
  COUNT(DISTINCT t.owner_id)::int AS contributor_count,
  COALESCE(SUM(t.displayed_turn_count), 0)::bigint AS total_turns,
  COALESCE(SUM(t.duration_ms), 0)::bigint AS total_duration_ms,
  COALESCE(SUM(COALESCE(t.tokens_in, 0) + COALESCE(t.tokens_out, 0)), 0)::bigint AS total_tokens,
  ARRAY(SELECT w.week_start FROM weeks w ORDER BY w.week_start)::date[] AS week_starts,
  ARRAY(SELECT w.transcripts FROM weeks w ORDER BY w.week_start)::int[] AS week_transcripts
FROM transcripts t
JOIN transcript_shares ts ON t.id = ts.transcript_id
JOIN groups g ON g.id = ts.group_id
WHERE ts.group_id = @group_id AND ts.status = 'approved'
  AND t.visibility IN ('public', 'shared')
  AND (NOT @only_through_collective_is_public::boolean
       OR t.owner_id = sqlc.narg(viewer_id)::uuid
       OR collective_allows_read_transcript(g.data_access, NULL, t.visibility, t.id, g.id));

-- name: ListGroupModelBreakdown :many
SELECT t.model_provider, COUNT(*)::int AS transcript_count
FROM transcripts t
JOIN transcript_shares ts ON t.id = ts.transcript_id
JOIN groups g ON g.id = ts.group_id
WHERE ts.group_id = @group_id AND ts.status = 'approved'
  AND t.visibility IN ('public', 'shared')
  AND (NOT @only_through_collective_is_public::boolean
       OR t.owner_id = sqlc.narg(viewer_id)::uuid
       OR collective_allows_read_transcript(g.data_access, NULL, t.visibility, t.id, g.id))
GROUP BY t.model_provider
ORDER BY transcript_count DESC;

-- name: ListGroupContributors :many
SELECT u.id, u.github_username, u.avatar_url, COUNT(*)::int AS transcript_count
FROM transcripts t
JOIN transcript_shares ts ON t.id = ts.transcript_id
JOIN groups g ON g.id = ts.group_id
JOIN users u ON t.owner_id = u.id
WHERE ts.group_id = $1 AND ts.status = 'approved'
  AND t.visibility IN ('public', 'shared')
  AND (NOT @only_through_collective_is_public::boolean
       OR t.owner_id = sqlc.narg(viewer_id)::uuid
       OR collective_allows_read_transcript(g.data_access, NULL, t.visibility, t.id, g.id))
  -- Listed to the collective's owners and to the person themselves when not
  -- discoverable; a person always sees their own row.
  AND (u.is_discoverable = TRUE OR @viewer_is_owner::boolean OR u.id = sqlc.narg(viewer_id)::uuid)
GROUP BY u.id, u.github_username, u.avatar_url
ORDER BY transcript_count DESC;

-- name: ListUserSharesInGroup :many
-- Returns the caller's own transcripts shared with a given collective
-- (both approved and pending). Used to power the "Your contributions" card
-- on the collective page.
SELECT t.id, t.title, t.model_provider, t.model_name, t.visibility,
       t.published_at, t.turn_count, t.conversation_turn_count, t.displayed_turn_count,
       t.tokens_in, t.tokens_out,
       t.owner_id, t.local_id, t.parent_session_id,
       ts.status, ts.shared_at
FROM transcript_shares ts
JOIN transcripts t ON ts.transcript_id = t.id
WHERE ts.group_id = $1 AND t.owner_id = $2
ORDER BY ts.shared_at DESC;

-- name: RetractUserSharesInGroup :exec
-- Closes every live attempt in the given collective whose transcript is owned
-- by the given user. Used when a member leaves and chooses to retract, or when
-- the collective's deletion policy is 'mandatory', so nothing of theirs is left
-- open in a collective they have left.
--
-- Per transcript this is the same two shapes as a single withdrawal: a
-- submission awaiting review is closed in place, an accepted contribution gets
-- a further attempt so its acceptance stays on record.
WITH live AS (
    SELECT DISTINCT ON (a.transcript_id)
           a.transcript_id, a.event_num, a.status
    FROM transcript_share_attempts a
    JOIN transcripts t ON t.id = a.transcript_id
    WHERE a.group_id = $1
      AND t.owner_id = $2
      AND a.status IN ('pending', 'approved')
    ORDER BY a.transcript_id, a.event_num DESC
), closed_open_submissions AS (
    UPDATE transcript_share_attempts a
    SET status = 'retracted', decided_at = now()
    FROM live
    WHERE a.group_id = $1
      AND a.transcript_id = live.transcript_id
      AND a.event_num = live.event_num
      AND live.status = 'pending'
    RETURNING a.event_num
)
INSERT INTO transcript_share_attempts (transcript_id, group_id, event_num, status, decided_at)
SELECT live.transcript_id, $1, live.event_num + 1, 'retracted', now()
FROM live
WHERE live.status = 'approved';

-- name: ListGroupOwnersForTranscript :many
-- The review preview: the owner user_ids of every collective where a
-- submission of the transcript waits for a decision, while the transcript is not
-- private. The decision ends it, and so does the author making the transcript
-- private. An approved share is read through the read row of the policy
-- table, by the collective's owner as by every other member.
SELECT DISTINCT gm.user_id
FROM transcript_shares ts
JOIN transcripts t ON t.id = ts.transcript_id
JOIN group_members gm ON gm.group_id = ts.group_id
WHERE ts.transcript_id = $1 AND ts.status = 'pending' AND t.visibility <> 'private' AND gm.role = 'owner';

-- name: ListSubmittedCollectiveOwnersForTranscript :many
-- Returns the owner user_ids of every collective the transcript is submitted
-- to and not decided against: a share row whose status is pending or approved.
-- Unlike ListGroupOwnersForTranscript, an approved share counts too. It
-- decides who may read the transcript's stored publish metadata, and names
-- nobody while the transcript is private.
SELECT DISTINCT gm.user_id
FROM transcript_shares ts
JOIN transcripts t ON t.id = ts.transcript_id
JOIN group_members gm ON gm.group_id = ts.group_id
WHERE ts.transcript_id = $1
  AND t.visibility <> 'private'
  AND ts.status IN ('pending', 'approved')
  AND gm.role = 'owner';

-- name: ListLiveShareAttemptsForGroup :many
-- Which of the named transcripts are ALREADY live in one collective. Live means
-- the latest event of the (transcript, collective) pair is pending or approved,
-- which is exactly what makes a further submission a duplicate rather than the
-- next attempt.
--
-- This statement reads the attempt LEDGER (transcript_share_attempts) and
-- nothing else. It deliberately never mentions the derived transcript_shares
-- row: a pair that was submitted, refused and then withdrawn has no derived row,
-- and a batch that consulted the projection would report an open submission as
-- absent and then be refused by the database instead of answering the person.
SELECT latest.transcript_id, latest.status
FROM (
    SELECT DISTINCT ON (a.transcript_id)
           a.transcript_id, a.status
    FROM transcript_share_attempts a
    WHERE a.group_id = @group_id
      AND a.transcript_id = ANY(@transcript_ids::uuid[])
    ORDER BY a.transcript_id, a.event_num DESC
) latest
WHERE latest.status IN ('pending', 'approved');

-- name: TranscriptHasLiveShareAttempt :one
-- Whether ANY collective still holds a live submission of one transcript: the
-- latest event of at least one (transcript, collective) pair is pending or
-- approved. An owner's unshare reads it, inside its own transaction, to decide
-- whether the transcript still has an audience that 'shared' describes.
--
-- Live has the same meaning as in ListLiveShareAttemptsForGroup, and for the
-- same reason this reads the attempt LEDGER and never the derived row: a
-- pending submission is live even though it grants nothing yet, because it
-- grants access the moment it is accepted.
SELECT EXISTS (
    SELECT 1
    FROM (
        SELECT DISTINCT ON (a.group_id) a.status
        FROM transcript_share_attempts a
        WHERE a.transcript_id = $1
        ORDER BY a.group_id, a.event_num DESC
    ) latest
    WHERE latest.status IN ('pending', 'approved')
) AS live;

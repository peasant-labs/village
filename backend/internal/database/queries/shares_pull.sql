-- Pull-share queries live in this dedicated source file so sqlc emits them into
-- shares_pull.sql.go without colliding with shares.sql.go. This mirrors the
-- annotations_push.sql source and generated-file layout.

-- name: ListApprovedTranscriptShareGroups :many
-- Returns the group IDs for a transcript's approved shares.
-- Direct reads and pulls check member grants only against APPROVED shares.
-- Pending/rejected submissions grant no member access; the web read separately
-- permits collective owners to preview submissions awaiting their review.
-- Web reads also admit any reader, signed in or not, through an approved share
-- that share_opens_to_every_reader opens (TranscriptOpenToEveryReader); pulls
-- do not.
SELECT ts.group_id
FROM transcript_shares ts
WHERE ts.transcript_id = $1 AND ts.status = 'approved';

-- name: ShareOpensToEveryReader :one
-- Whether one approved share opens its transcript to every reader. In a public
-- collective a contributor reads and pulls exactly these through it.
SELECT share_opens_to_every_reader(@transcript_id::uuid, @group_id::uuid)::boolean AS open;

-- name: TranscriptOpenToEveryReader :one
-- Whether any approved share of the transcript opens it to every reader, signed
-- in or not: submitted while its collective was public, which it still is
-- (share_opens_to_every_reader, migration 058). The caller checks that the
-- transcript is shared. Web reads only; the pull policy excludes this grant.
SELECT EXISTS (
    SELECT 1 FROM transcript_shares ts
    WHERE ts.transcript_id = $1 AND ts.status = 'approved'
      AND share_opens_to_every_reader(ts.transcript_id, ts.group_id)
)::boolean AS open;

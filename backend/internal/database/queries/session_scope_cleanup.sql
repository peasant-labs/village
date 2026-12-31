-- The queries of server -delete-session-scope-annotations. No request uses them.

-- name: CountAllAnnotations :one
-- How many annotations of any type the database holds, so a run on an empty or
-- wrong database does not read as "nothing to delete".
SELECT count(*) FROM annotations;

-- name: CountSessionScopeAnnotations :one
-- What is stored now. newest_write moves forward while a server that still
-- stores the type is running.
SELECT count(*) AS annotations,
       count(DISTINCT owner_id) AS accounts,
       COALESCE(to_char(max(updated_at) AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), '')::text AS newest_write
FROM annotations
WHERE type_id = 'metadata.session_scope';

-- name: PickSessionScopeAnnotations :many
-- Locks the next batch in id order and skips a row that something else holds.
SELECT a.id
FROM annotations a
WHERE a.type_id = 'metadata.session_scope' AND a.id > @after_id
ORDER BY a.id
LIMIT @batch_size
FOR UPDATE SKIP LOCKED;

-- name: DeleteFreeSessionScopeAnnotations :execrows
-- Deletes the picked rows, except one whose transcript something else holds: the
-- delete advances that transcript's revision and would have to wait for it. The
-- transcripts it does change are locked here first, the way that update locks
-- them.
WITH target AS (
    SELECT a.id AS annotation_id, t.transcript_id
    FROM annotations a
    CROSS JOIN LATERAL annotation_target_transcript_ids(a.owner_id, a.session_id, a.entry_session_id, a.target_transcript_id, a.target_association_id) AS t(transcript_id)
    WHERE a.id = ANY(@ids::uuid[])
), free AS MATERIALIZED (
    SELECT t.id
    FROM transcripts t
    WHERE t.id IN (SELECT transcript_id FROM target)
    FOR NO KEY UPDATE SKIP LOCKED
)
DELETE FROM annotations a
WHERE a.id = ANY(@ids::uuid[])
  AND NOT EXISTS (
      SELECT 1
      FROM target
      WHERE target.annotation_id = a.id
        AND target.transcript_id NOT IN (SELECT id FROM free)
  );

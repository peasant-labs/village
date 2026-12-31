-- The queries of server -delete-session-scope-annotations. No request uses them.

-- name: CountSessionScopeAnnotations :one
-- What is stored now. newest_write moves forward while a server that still
-- stores the type is running.
SELECT count(*) AS annotations,
       count(DISTINCT owner_id) AS accounts,
       COALESCE(to_char(max(updated_at) AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), '')::text AS newest_write
FROM annotations
WHERE type_id = 'metadata.session_scope';

-- name: DeleteSessionScopeAnnotationBatch :execrows
-- Deletes at most batch_size rows and skips a row that something else holds, so
-- two runs at once share the work. ARRAY() makes PostgreSQL pick the rows once;
-- a join could pick again and delete more than one batch.
DELETE FROM annotations
WHERE id = ANY(ARRAY(
    SELECT a.id
    FROM annotations a
    WHERE a.type_id = 'metadata.session_scope'
    LIMIT @batch_size
    FOR UPDATE SKIP LOCKED
));

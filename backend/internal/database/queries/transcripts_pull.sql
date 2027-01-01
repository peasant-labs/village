-- Pull and content-hash queries live in this dedicated source file so sqlc emits
-- them into transcripts_pull.sql.go without colliding with transcripts.sql.go.
-- This mirrors the annotations_push.sql source and generated-file layout.

-- name: SetTranscriptContentHash :exec
-- Records the server-computed hash of the served blob bytes.
-- Called at publish (after the S3 upload), at migrate-on-read rewrite, and by the
-- content-hash backfill job.
UPDATE transcripts SET content_hash = $2 WHERE id = $1;

-- name: ListTranscriptsMissingContentHash :many
-- Returns the complete immutable descriptor and nullable prior plaintext size
-- needed by a descriptor-conditional identity backfill.
SELECT id, owner_id, local_id, blob_key, wrapped_data_key, encryption_algorithm,
       key_version, blob_size_bytes, content_hash, content_revision,
       segmented_identity_hash, segmented_identity_size
FROM transcripts
WHERE content_hash IS NULL
ORDER BY published_at ASC, id;

-- name: ListPullableTranscripts :many
-- The rows the requester may pull, newest first, one page at a time. The access
-- predicate is handler.canPullTranscript: the owner, or an APPROVED share to a
-- collective whose pull_transcript row allows the requester
-- (collective_allows_pull_transcript: a join request is refused; an accepted
-- member who holds no read grant pulls only where the read setting lets each
-- accepted member read, or, in a public collective, a share that opens to
-- every reader; under a read setting outside its set only an owner and a
-- holder of the read grant pull). Public visibility and collective-owner
-- preview are DELIBERATELY excluded: the pull policy is narrower than
-- canViewTranscript.
--
-- The five pull statements test t.visibility = 'shared' themselves, outside the
-- sub-select, and pass the constant 'shared' to the row: every alternative of
-- the pull_transcript row needs the transcript to be shared, and the sub-select
-- stays uncorrelated, which the speed of the list needs.
--
-- A transcript whose stored content is unavailable is not listed: every pull
-- read of it answers 404, so listing it would offer a row that cannot be
-- fetched. The count and the collective queries below apply the same filter.
--
-- The caller's own transcripts and the ones shared with them are read apart. One
-- OR over both is fast only while the list of shares fits in work_mem: past that,
-- PostgreSQL searches the whole list again for every transcript.
--
-- The page is cut before anything is counted, so the cost does not grow with
-- the page's depth or with how many collectives hold a transcript. The counts
-- for the whole page then come from one join per way an annotation can target a
-- transcript, the same four CountTranscriptAnnotations tests; UNION counts an
-- annotation that matches in two ways once. No index covers entry_session_id,
-- so owned_entries is MATERIALIZED: it reads the entry annotations of the page's
-- owners once. Without that the planner may read an owner's annotations again
-- for every row. No arm counts a metadata.session_scope row, because no read
-- serves one.
--
-- The owner is owner_id only; the handler resolves every owner on the page in
-- one ListPublicOwnersForViewer read.
WITH readable AS (
    SELECT t.id, t.owner_id, t.local_id, t.published_at
    FROM transcripts t
    WHERE t.owner_id = @user_id AND t.content_state <> 'unavailable'
    UNION ALL
    SELECT t.id, t.owner_id, t.local_id, t.published_at
    FROM transcripts t
    WHERE t.owner_id <> @user_id AND t.visibility = 'shared' AND t.content_state <> 'unavailable' AND t.id IN (
          SELECT ts.transcript_id
          FROM group_members gm
          JOIN groups g ON g.id = gm.group_id
          JOIN transcript_shares ts ON ts.group_id = gm.group_id AND ts.status = 'approved'
          WHERE gm.user_id = @user_id
            AND collective_allows_pull_transcript(g.data_access, gm.role, 'shared', ts.transcript_id, ts.group_id)
      )
), page AS MATERIALIZED (
    SELECT r.id, r.owner_id, r.local_id
    FROM readable r
    ORDER BY r.published_at DESC, r.id
    LIMIT sqlc.arg('limit') OFFSET sqlc.arg('offset')
), owned_entries AS MATERIALIZED (
    SELECT a.id, a.owner_id, a.entry_session_id
    FROM annotations a
    WHERE a.entry_session_id IS NOT NULL
      AND a.type_id <> 'metadata.session_scope'
      AND a.owner_id = ANY(ARRAY(SELECT DISTINCT p.owner_id FROM page p))
), targeted AS (
    SELECT p.id AS transcript_id, a.id AS annotation_id
    FROM page p
    JOIN annotations a ON a.target_transcript_id = p.id AND a.type_id <> 'metadata.session_scope'
    UNION
    SELECT p.id, a.id
    FROM page p
    JOIN annotations a ON a.owner_id = p.owner_id AND a.session_id = p.local_id AND a.type_id <> 'metadata.session_scope'
    UNION
    SELECT p.id, a.id
    FROM page p
    JOIN owned_entries a ON a.owner_id = p.owner_id AND a.entry_session_id = p.local_id
    UNION
    SELECT p.id, a.id
    FROM page p
    JOIN transcript_associations ta ON ta.transcript_id = p.id
    JOIN annotations a ON a.owner_id = ta.owner_id AND a.target_association_id = ta.association_id AND a.type_id <> 'metadata.session_scope'
), counted AS (
    SELECT transcript_id, COUNT(*) AS annotation_count FROM targeted GROUP BY transcript_id
)
SELECT t.id, t.local_id, t.owner_id,
       t.title, t.model_provider, t.project_name, t.visibility, t.schema_version,
       t.published_at, t.updated_at, t.content_hash, t.license_id,
       t.annotation_identity_revision,
       COALESCE(c.annotation_count, 0)::bigint AS annotation_count
FROM page p
JOIN transcripts t ON t.id = p.id
LEFT JOIN counted c ON c.transcript_id = p.id
ORDER BY t.published_at DESC, t.id;

-- name: CountPullableTranscripts :one
-- Returns PullListResponse.Total, mirroring
-- ListPullableTranscripts's predicate exactly.
SELECT COUNT(*)
FROM (
    SELECT t.id
    FROM transcripts t
    WHERE t.owner_id = @user_id AND t.content_state <> 'unavailable'
    UNION ALL
    SELECT t.id
    FROM transcripts t
    WHERE t.owner_id <> @user_id AND t.visibility = 'shared' AND t.content_state <> 'unavailable' AND t.id IN (
          SELECT ts.transcript_id
          FROM group_members gm
          JOIN groups g ON g.id = gm.group_id
          JOIN transcript_shares ts ON ts.group_id = gm.group_id AND ts.status = 'approved'
          WHERE gm.user_id = @user_id
            AND collective_allows_pull_transcript(g.data_access, gm.role, 'shared', ts.transcript_id, ts.group_id)
      )
) readable;

-- name: ListPullableTranscriptsInCollective :many
-- Returns the rows the requester may pull FROM ONE OR MORE COLLECTIVES: a
-- transcript with an approved share into any listed collective that lets the
-- requester's role read. Narrower than ListPullableTranscripts: the owner clause
-- is deliberately absent, so a transcript the requester owns but never shared
-- with a listed collective is NOT returned. Public visibility and
-- collective-owner preview stay excluded, matching the pull policy. The
-- group_members join enforces that, so a collective the requester does not
-- read in contributes no rows and no error (no membership or existence oracle).
-- Projects the same columns as ListPullableTranscripts and counts annotations
-- for the page the same way.
WITH page AS MATERIALIZED (
    SELECT t.id, t.owner_id, t.local_id
    FROM transcripts t
    WHERE t.visibility = 'shared' AND t.id IN (
          SELECT ts.transcript_id
          FROM group_members gm
          JOIN groups g ON g.id = gm.group_id
          JOIN transcript_shares ts ON ts.group_id = gm.group_id AND ts.status = 'approved'
          WHERE gm.user_id = @user_id
            AND gm.group_id = ANY(@collectives::uuid[])
            AND collective_allows_pull_transcript(g.data_access, gm.role, 'shared', ts.transcript_id, ts.group_id)
      )
      AND t.content_state <> 'unavailable'
    ORDER BY t.published_at DESC, t.id
    LIMIT @page_limit OFFSET @page_offset
), owned_entries AS MATERIALIZED (
    SELECT a.id, a.owner_id, a.entry_session_id
    FROM annotations a
    WHERE a.entry_session_id IS NOT NULL
      AND a.type_id <> 'metadata.session_scope'
      AND a.owner_id = ANY(ARRAY(SELECT DISTINCT p.owner_id FROM page p))
), targeted AS (
    SELECT p.id AS transcript_id, a.id AS annotation_id
    FROM page p
    JOIN annotations a ON a.target_transcript_id = p.id AND a.type_id <> 'metadata.session_scope'
    UNION
    SELECT p.id, a.id
    FROM page p
    JOIN annotations a ON a.owner_id = p.owner_id AND a.session_id = p.local_id AND a.type_id <> 'metadata.session_scope'
    UNION
    SELECT p.id, a.id
    FROM page p
    JOIN owned_entries a ON a.owner_id = p.owner_id AND a.entry_session_id = p.local_id
    UNION
    SELECT p.id, a.id
    FROM page p
    JOIN transcript_associations ta ON ta.transcript_id = p.id
    JOIN annotations a ON a.owner_id = ta.owner_id AND a.target_association_id = ta.association_id AND a.type_id <> 'metadata.session_scope'
), counted AS (
    SELECT transcript_id, COUNT(*) AS annotation_count FROM targeted GROUP BY transcript_id
)
SELECT t.id, t.local_id, t.owner_id,
       t.title, t.model_provider, t.project_name, t.visibility, t.schema_version,
       t.published_at, t.updated_at, t.content_hash, t.license_id,
       t.annotation_identity_revision,
       COALESCE(c.annotation_count, 0)::bigint AS annotation_count
FROM page p
JOIN transcripts t ON t.id = p.id
LEFT JOIN counted c ON c.transcript_id = p.id
ORDER BY t.published_at DESC, t.id;

-- name: CountPullableTranscriptsInCollective :one
-- Returns PullListResponse.Total for the collectives filter, mirroring
-- ListPullableTranscriptsInCollective's predicate exactly.
SELECT COUNT(*)
FROM transcripts t
WHERE t.visibility = 'shared' AND t.id IN (
          SELECT ts.transcript_id
          FROM group_members gm
          JOIN groups g ON g.id = gm.group_id
          JOIN transcript_shares ts ON ts.group_id = gm.group_id AND ts.status = 'approved'
          WHERE gm.user_id = @user_id
            AND gm.group_id = ANY(@collectives::uuid[])
            AND collective_allows_pull_transcript(g.data_access, gm.role, 'shared', ts.transcript_id, ts.group_id)
      )
  AND t.content_state <> 'unavailable';

-- name: ListApprovedShareReadFactsForViewer :many
-- The facts canPullTranscript asks the collective read policy about, in one
-- round trip: for each approved share of one transcript into a collective
-- where the viewer has a membership row, the collective's stored read setting,
-- the viewer's stored role, and the fact share_has_public_reading_consent, the
-- answer of share_opens_to_every_reader (migration 058). The Go policy asks
-- the pull_transcript row (collectiveaccess.PullTranscript) with these three
-- facts. A collective where the viewer has no row contributes no row; the
-- handler then refuses as for a missing id.
SELECT g.data_access, gm.role,
    share_opens_to_every_reader(ts.transcript_id, ts.group_id)::boolean AS share_has_public_reading_consent
FROM transcript_shares ts
JOIN groups g ON g.id = ts.group_id
JOIN group_members gm ON gm.group_id = ts.group_id AND gm.user_id = @user_id
WHERE ts.transcript_id = @transcript_id
  AND ts.status = 'approved';

-- name: CountTranscriptAnnotations :one
-- Counts annotations for a single transcript's PullTranscriptInfo
-- (the single-id meta route). ListPullableTranscripts counts a whole page with
-- the same four ways to target a transcript. Annotations target a transcript by its
-- transcript UUID. Village-created manual targets use the exact UUID; pushed
-- session and entry targets use the transcript's owner-scoped local id;
-- association targets use the owner-scoped ledger, mirroring
-- ListAnnotationsByTranscriptID's predicate.
SELECT COUNT(*) FROM annotations a
JOIN transcripts t ON t.id = @transcript_id
WHERE a.type_id <> 'metadata.session_scope'
  AND (a.target_transcript_id = t.id
   OR (a.owner_id = t.owner_id AND (
       a.session_id = t.local_id
       OR a.entry_session_id = t.local_id
   ))
   OR EXISTS (
       SELECT 1
       FROM transcript_associations ta
       WHERE ta.owner_id = a.owner_id
         AND ta.association_id = a.target_association_id
         AND ta.transcript_id = t.id
   ));

-- name: ListPullableTranscriptsByIDs :many
-- Pull skip-gate: of the client's requested transcript ids, the ones the caller
-- may PULL, reusing the ListPullableTranscripts pull predicate (owner OR an
-- approved share to a collective whose pull_transcript row allows) narrowed to
-- id = ANY($2). A requested id the caller may
-- NOT pull is simply ABSENT from the result, so the handler withholds its
-- currency by omission rather than emitting a per-id denial oracle. Projects the
-- id, the served-blob content_hash (nullable), and the local_id used to link
-- annotations. Keyed on the transcript id (PK), never on content_hash. Ordered by
-- id, so the same request always gets the same response.
--
-- asked is MATERIALIZED: it reads the shares of the requested ids and no others.
-- Without that the planner may read every share the caller's collectives hold.
WITH asked AS MATERIALIZED (
    SELECT ts.transcript_id, ts.group_id
    FROM transcript_shares ts
    WHERE ts.transcript_id = ANY(@transcript_ids::uuid[]) AND ts.status = 'approved'
)
SELECT t.id, t.content_hash, t.local_id
FROM transcripts t
WHERE t.id = ANY(@transcript_ids::uuid[])
  AND (t.owner_id = @user_id OR (t.visibility = 'shared' AND t.id IN (
          SELECT ts.transcript_id
          FROM asked ts
          JOIN groups g ON g.id = ts.group_id
          JOIN group_members gm ON gm.group_id = ts.group_id
          WHERE gm.user_id = @user_id
            AND collective_allows_pull_transcript(g.data_access, gm.role, 'shared', ts.transcript_id, ts.group_id)
      )))
ORDER BY t.id;

-- name: CompareAndSwapContentIdentity :execrows
UPDATE transcripts
SET content_hash = @content_hash,
    blob_size_bytes = @plaintext_size,
    segmented_identity_hash = NULL,
    segmented_identity_size = NULL
WHERE id = @id
  AND blob_key = @expected_blob_key
  AND wrapped_data_key = @expected_wrapped_data_key
  AND encryption_algorithm = @expected_encryption_algorithm
  AND key_version = @expected_key_version
  AND content_hash IS NOT DISTINCT FROM sqlc.narg(expected_prior_content_hash)::text
  AND blob_size_bytes IS NOT DISTINCT FROM sqlc.narg(expected_prior_blob_size_bytes)::bigint
  AND segmented_identity_hash IS NOT DISTINCT FROM sqlc.narg(expected_segmented_identity_hash)::text
  AND segmented_identity_size IS NOT DISTINCT FROM sqlc.narg(expected_segmented_identity_size)::bigint
  AND content_revision = @expected_content_revision;

-- name: CompareAndSwapTranscriptBlob :one
UPDATE transcripts
SET blob_key = @blob_key,
    wrapped_data_key = @wrapped_data_key,
    encryption_algorithm = @encryption_algorithm,
    key_version = @key_version,
    content_hash = @content_hash,
    blob_size_bytes = @plaintext_size,
    content_revision = @content_revision,
    segmented_identity_hash = NULL,
    segmented_identity_size = NULL,
    updated_at = now()
WHERE id = @id
  AND blob_key = @expected_blob_key
  AND wrapped_data_key = @expected_wrapped_data_key
  AND encryption_algorithm = @expected_encryption_algorithm
  AND key_version = @expected_key_version
  AND content_revision = @expected_content_revision
  AND content_hash IS NOT DISTINCT FROM sqlc.narg(expected_content_hash)::text
  AND blob_size_bytes IS NOT DISTINCT FROM sqlc.narg(expected_blob_size_bytes)::bigint
  AND segmented_identity_hash IS NOT DISTINCT FROM sqlc.narg(expected_segmented_identity_hash)::text
  AND segmented_identity_size IS NOT DISTINCT FROM sqlc.narg(expected_segmented_identity_size)::bigint
RETURNING id, owner_id, local_id, title, description, visibility, model_provider,
    model_name, harness_version, session_start, session_end, turn_count, token_count,
    blob_key, blob_size_bytes, schema_version, published_at, updated_at, parent_session_id,
    ingested_at, source_file_path, source_format, git_branch, git_remote, git_worktree,
    project_hash, project_path, project_name, tool_call_count, subagent_count, duration_ms,
    subagents, diagnostics_warnings, diagnostics_partial, tokens_in, tokens_out,
    title_generated, outcome, files_touched, lines_changed, retry_loops, retry_tokens_wasted,
    within_session_reverts, signal_density, spec_quality_score, exploration_ratio,
    scope_breadth, discovery_turns, m2_token_outcome_ratio, m3_unique_tool_count,
    m4_error_recovery_count, m4_consecutive_error_max, m5_context_utilization_pct,
    m5_peak_context_tokens, m5_avg_message_tokens, m6_output_survival_pct,
    m6_lines_survived, m6_lines_total, m7_spec_word_count, m7_spec_has_examples,
    m7_spec_has_constraints, computed_at, compute_version, content_hash, license_id,
    wrapped_data_key, encryption_algorithm, key_version, accepted_request_operation_fingerprint, session_origin,
    input_submission_count, root_session_id, session_purpose, session_relationships,
    publish_metadata_key, publish_metadata_hash, publish_metadata_size,
    conversation_turn_count, displayed_turn_count,
    content_revision, segmented_identity_hash, segmented_identity_size, content_state, annotation_identity_revision;

-- name: ListTranscriptDescriptorsForRewrap :many
SELECT id, owner_id, local_id, blob_key, wrapped_data_key, encryption_algorithm, key_version
FROM transcripts
WHERE key_version < @active_key_version
  AND (key_version > @after_key_version
       OR (key_version = @after_key_version AND id > @after_id))
ORDER BY key_version, id
LIMIT @batch_size;

-- name: CompareAndSwapWrappedDataKey :execrows
UPDATE transcripts
SET wrapped_data_key = @wrapped_data_key,
    key_version = @key_version,
    updated_at = now()
WHERE id = @id
  AND blob_key = @expected_blob_key
  AND wrapped_data_key = @expected_wrapped_data_key
  AND encryption_algorithm = @expected_encryption_algorithm
  AND key_version = @expected_key_version;

-- name: DeleteTranscriptReturningDescriptor :one
DELETE FROM transcripts
WHERE id = @id
RETURNING blob_key, wrapped_data_key, encryption_algorithm, key_version,
    publish_metadata_key, publish_metadata_hash, publish_metadata_size,
    conversation_turn_count, displayed_turn_count;

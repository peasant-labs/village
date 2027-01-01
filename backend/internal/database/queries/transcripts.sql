-- name: CreateTranscript :one
INSERT INTO transcripts (
    id, owner_id, local_id, title, description, visibility,
    model_provider, model_name, harness_version,
    session_start, session_end, turn_count, token_count,
    blob_key, blob_size_bytes, schema_version,
    parent_session_id, ingested_at, source_file_path, source_format,
    git_branch, git_remote, git_worktree,
    project_hash, project_path, project_name,
    tool_call_count, subagent_count, duration_ms,
    subagents, diagnostics_warnings, diagnostics_partial,
    tokens_in, tokens_out, title_generated, outcome,
    files_touched, lines_changed, retry_loops, retry_tokens_wasted,
    within_session_reverts, signal_density, spec_quality_score, exploration_ratio,
    scope_breadth, discovery_turns, m2_token_outcome_ratio,
    m3_unique_tool_count, m4_error_recovery_count, m4_consecutive_error_max,
    m5_context_utilization_pct, m5_peak_context_tokens, m5_avg_message_tokens,
    m6_output_survival_pct, m6_lines_survived, m6_lines_total,
    m7_spec_word_count, m7_spec_has_examples, m7_spec_has_constraints,
    computed_at, compute_version, license_id,
    content_hash, wrapped_data_key, encryption_algorithm, key_version,
    session_origin, input_submission_count, root_session_id, session_purpose, session_relationships,
    conversation_turn_count
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15,
    $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26, $27, $28, $29, $30, $31,
    $32, $33, $34, $35, $36, $37, $38, $39, $40, $41, $42, $43, $44, $45, $46,
    $47, $48, $49, $50, $51, $52, $53, $54, $55, $56, $57, $58, $59, $60, $61,
    $62, $63, $64, $65, $66, $67, $68, $69, $70, COALESCE(sqlc.narg(session_relationships)::jsonb, '[]'::jsonb),
    sqlc.narg(conversation_turn_count)
) RETURNING id, owner_id, local_id, title, description, visibility, model_provider,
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

-- name: UpdateTranscriptByOwnerAndLocalID :one
UPDATE transcripts SET
    title = $3,
    description = $4,
    visibility = $5,
    model_provider = $6,
    model_name = $7,
    harness_version = $8,
    session_start = $9,
    session_end = $10,
    turn_count = $11,
    token_count = $12,
    blob_key = $13,
    blob_size_bytes = $14,
    schema_version = $15,
    parent_session_id = $16,
    ingested_at = $17,
    source_file_path = $18,
    source_format = $19,
    git_branch = $20,
    git_remote = $21,
    git_worktree = $22,
    project_hash = $23,
    project_path = $24,
    project_name = $25,
    tool_call_count = $26,
    subagent_count = $27,
    duration_ms = $28,
    subagents = $29,
    diagnostics_warnings = $30,
    diagnostics_partial = $31,
    tokens_in = $32,
    tokens_out = $33,
    title_generated = $34,
    outcome = $35,
    files_touched = $36,
    lines_changed = $37,
    retry_loops = $38,
    retry_tokens_wasted = $39,
    within_session_reverts = $40,
    signal_density = $41,
    spec_quality_score = $42,
    exploration_ratio = $43,
    scope_breadth = $44,
    discovery_turns = $45,
    m2_token_outcome_ratio = $46,
    m3_unique_tool_count = $47,
    m4_error_recovery_count = $48,
    m4_consecutive_error_max = $49,
    m5_context_utilization_pct = $50,
    m5_peak_context_tokens = $51,
    m5_avg_message_tokens = $52,
    m6_output_survival_pct = $53,
    m6_lines_survived = $54,
    m6_lines_total = $55,
    m7_spec_word_count = $56,
    m7_spec_has_examples = $57,
    m7_spec_has_constraints = $58,
    computed_at = $59,
    compute_version = $60,
    license_id = $61,
    content_hash = $62,
    wrapped_data_key = $63,
    encryption_algorithm = $64,
    key_version = $65,
    session_origin = $66,
    -- Absent graph evidence (SQL NULL) preserves the stored projection here;
    -- only a present value, including a measured zero, overwrites it. The create
    -- query separately coalesces a nil relationships narg to the NOT NULL default
    -- '[]', so a first publish still inserts the historical absent/empty shape.
    input_submission_count = COALESCE($67, input_submission_count),
    root_session_id = COALESCE($68, root_session_id),
    session_purpose = COALESCE($69, session_purpose),
    session_relationships = COALESCE(sqlc.narg(session_relationships)::jsonb, session_relationships),
    -- Not coalesced, unlike the graph columns above: this counts the content
    -- this statement replaces, so a republish that does not carry it clears the
    -- stored value instead of keeping a count of content that is gone.
    conversation_turn_count = sqlc.narg(conversation_turn_count),
    content_revision = @content_revision,
    segmented_identity_hash = NULL,
    segmented_identity_size = NULL,
    updated_at = now()
WHERE owner_id = $1 AND local_id = $2 AND id = @expected_id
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

-- name: GetTranscriptIDByOwnerAndLocalID :one
-- Publish-path existence probe (create vs re-publish). ID-only ON PURPOSE: the
-- governance pre-image comes from the LOCKED narrow read inside the txn
-- (GetTranscriptGovernanceForUpdate); a wide unlocked read here would be dead
-- weight superseded under the lock.
-- Metadata relationship reads also use this exact owner-local identity probe,
-- then load GetTranscriptByID and apply current canViewTranscript permission.
-- This query alone is not an access grant or a cross-owner local-ID search.
SELECT id FROM transcripts WHERE owner_id = $1 AND local_id = $2;

-- name: GetTranscriptByID :one
SELECT id, owner_id, local_id, title, description, visibility, model_provider,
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
    content_revision, segmented_identity_hash, segmented_identity_size, content_state, annotation_identity_revision
FROM transcripts WHERE id = $1;

-- name: GetTranscriptByIDForUpdate :one
-- The content descriptor, identity, metadata object and governance axes are
-- read under the same row lock immediately before an immutable replacement.
SELECT * FROM transcripts WHERE id = $1 FOR UPDATE;

-- name: SetAcceptedRequestOperationFingerprint :exec
UPDATE transcripts
SET accepted_request_operation_fingerprint = $2
WHERE id = $1;

-- name: LockPublishOwner :exec
-- Holds the publisher's account for the rest of the transaction. An account
-- deletion locks the account first and its transcripts and uploads after, so a
-- publish takes this lock before any of those. An account that is gone locks
-- nothing, and the statements that follow find its rows gone.
SELECT id FROM users WHERE id = @owner_id FOR KEY SHARE;

-- name: LockOwnerPublishes :exec
-- Waits for the owner's publish transactions that are running, and keeps new
-- ones out until this transaction ends: each of them takes LockPublishOwner
-- first. A deletion takes it before it looks for subagents, so none can be
-- published, or gain its parent, between that read and the commit.
SELECT id FROM users WHERE id = @owner_id FOR UPDATE;

-- name: GetTranscriptGovernanceForUpdate :one
-- Locks the row (FOR UPDATE) so a mutation can resolve a partial patch / pin
-- republish state against the pre-image under one lock, serialising concurrent
-- edits to the same transcript. NARROW on purpose: the row lock is column-list-
-- independent, and only these five fields are ever resolved — the old SELECT *
-- hauled ~60 columns (incl. JSONB) per edit for nothing. The audit events
-- themselves are written by the migration-026 triggers, not by callers of this.
SELECT id, title, description, visibility, license_id
FROM transcripts WHERE id = $1 FOR UPDATE;

-- name: UpdateTranscriptMetadata :one
UPDATE transcripts SET
    title = $2,
    description = $3,
    visibility = $4,
    license_id = $5,
    updated_at = now()
WHERE id = $1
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

-- name: DeleteTranscript :exec
DELETE FROM transcripts WHERE id = $1;

-- name: ListOwnedSubagentTranscripts :many
-- The transcripts of every session that this transcript's session started, at
-- every depth, within one owner. A parent is named by session id, which is
-- unique only per owner, so each step stays inside the owner. A session whose
-- parent is not published is under nothing here. When the sessions name each
-- other in a circle, neither is the other's subagent: a step never returns to a
-- session above the first one.
WITH RECURSIVE above(local_id, parent_session_id) AS (
    SELECT p.local_id, p.parent_session_id
    FROM transcripts t
    JOIN transcripts p ON p.owner_id = @owner_id AND p.local_id = t.parent_session_id
    WHERE t.id = @transcript_id AND t.owner_id = @owner_id
    UNION
    SELECT p.local_id, p.parent_session_id
    FROM above a
    JOIN transcripts p ON p.owner_id = @owner_id AND p.local_id = a.parent_session_id
), below(id, local_id) AS (
    SELECT t.id, t.local_id
    FROM transcripts t
    WHERE t.id = @transcript_id AND t.owner_id = @owner_id
    UNION
    SELECT c.id, c.local_id
    FROM below b
    JOIN transcripts c ON c.owner_id = @owner_id AND c.parent_session_id = b.local_id
    WHERE NOT EXISTS (SELECT 1 FROM above a WHERE a.local_id = c.local_id)
)
SELECT t.id, t.local_id
FROM transcripts t
JOIN below b ON b.id = t.id
WHERE t.id <> @transcript_id
ORDER BY t.id;

-- name: ListOwnerProjectIdentities :many
-- One row per (owner_id, project_hash) pair carrying every piece of evidence the
-- display-name resolver needs, aggregated in ONE statement so a page of transcripts
-- spanning many owners and many projects never issues a query per row.
--
-- The candidate project names are returned as an ORDERED ARRAY rather than as a
-- pre-classified "consented name" and "privacy label" pair on purpose: telling those
-- two apart is the job of projectname.IsPrivacyLabel, and expressing that rule a
-- second time as a SQL regex would create two definitions of the same thing that
-- must stay identical forever. The ordering (published_at DESC, then id) is the
-- deterministic pick the resolver's contract requires, so the caller only has to
-- walk the array and take the first name of each class.
--
-- project_path is picked by the SAME deterministic idiom as git_remote — the
-- first non-empty value under (published_at DESC, then id) — so the two pieces of
-- evidence a project falls back to cannot disagree about which transcript they
-- came from. It is the path the publishing client recorded, ALREADY redacted when
-- it reached storage; this read neither re-derives nor masks it.
--
-- The override join is narrowed to the single writable pair, ('project',
-- 'display_name'); the table reserves other pairs for later fields, and this read
-- must not start returning one the application does not implement.
SELECT
    t.owner_id,
    t.project_hash,
    COALESCE(o.value, '')::text AS override_name,
    COALESCE(
        array_agg(t.project_name ORDER BY t.published_at DESC, t.id)
            FILTER (WHERE t.project_name IS NOT NULL AND t.project_name <> ''),
        ARRAY[]::text[]
    )::text[] AS project_names,
    COALESCE(
        (array_agg(t.git_remote ORDER BY t.published_at DESC, t.id)
            FILTER (WHERE t.git_remote IS NOT NULL AND t.git_remote <> ''))[1],
        ''
    )::text AS git_remote,
    COALESCE(
        (array_agg(t.project_path ORDER BY t.published_at DESC, t.id)
            FILTER (WHERE t.project_path IS NOT NULL AND t.project_path <> ''))[1],
        ''
    )::text AS project_path,
    count(*)::bigint AS transcript_count
FROM transcripts t
LEFT JOIN owner_overrides o
       ON o.owner_id = t.owner_id
      AND o.target_kind = 'project'
      AND o.field = 'display_name'
      AND o.target_key = t.project_hash
WHERE t.owner_id = ANY(@owner_ids::uuid[])
  AND t.project_hash = ANY(@project_hashes::text[])
GROUP BY t.owner_id, t.project_hash, o.value
ORDER BY t.owner_id, t.project_hash;

-- name: CountOwnerTranscriptsInProject :one
-- Ownership probe for the project-correction endpoints: an owner may only name a
-- project they have actually published into. It counts rather than returning a row
-- because the caller needs the yes/no answer, not the transcripts.
SELECT count(*)::bigint
FROM transcripts
WHERE owner_id = @owner_id AND project_hash = @project_hash;

-- name: ListProjectTranscriptsForViewer :many
-- The transcripts of one owner's project that one viewer may see. The predicate
-- is that of the global lists, the same disjunction the flat list and its
-- grouped view apply: public; or the viewer's own; or shared with an approved
-- share to a collective whose list_transcript_globally row
-- (collective_allows_list_transcript_globally) allows the viewer; or shared,
-- with a submission that waits for a decision in a collective the viewer owns. A join request lists nothing, and
-- the fact collective_is_public is not part of a global list. This
-- route introduces no visibility rule of its own. An anonymous viewer passes a
-- NULL id, which makes the owner and membership arms unsatisfiable and leaves
-- only the public arm.
--
-- The membership arms are EXISTS rather than joins so a transcript shared into
-- several of the viewer's collectives is still returned exactly once, with no
-- DISTINCT over the whole wide row. The owner preview is a separate arm on
-- purpose: the row (collective_allows_list_transcript_globally) is asked for an
-- APPROVED share only, while an owner of the collective also sees a submission
-- that waits for their decision, so the owner can review it. A global list writes the
-- preview for a shared transcript only. The same arms are written at every
-- global list: ListTranscripts builds them as Go-built SQL in
-- handler/transcripts.go, and ListGroupedTranscriptCandidates,
-- ListProjectTranscriptsForViewer and ListOwnersMatchingRepositoryFilter write
-- them here. The fixtures public-collective-reads.yaml and reader-surfaces.yaml
-- read each one.
SELECT t.id, t.owner_id, t.local_id, t.title, t.description, t.visibility, t.model_provider,
    t.model_name, t.harness_version, t.session_start, t.session_end, t.turn_count, t.token_count,
    t.blob_key, t.blob_size_bytes, t.schema_version, t.published_at, t.updated_at, t.parent_session_id,
    t.ingested_at, t.source_file_path, t.source_format, t.git_branch, t.git_remote, t.git_worktree,
    t.project_hash, t.project_path, t.project_name, t.tool_call_count, t.subagent_count, t.duration_ms,
    t.subagents, t.diagnostics_warnings, t.diagnostics_partial, t.tokens_in, t.tokens_out,
    t.title_generated, t.outcome, t.files_touched, t.lines_changed, t.retry_loops, t.retry_tokens_wasted,
    t.within_session_reverts, t.signal_density, t.spec_quality_score, t.exploration_ratio,
    t.scope_breadth, t.discovery_turns, t.m2_token_outcome_ratio, t.m3_unique_tool_count,
    t.m4_error_recovery_count, t.m4_consecutive_error_max, t.m5_context_utilization_pct,
    t.m5_peak_context_tokens, t.m5_avg_message_tokens, t.m6_output_survival_pct,
    t.m6_lines_survived, t.m6_lines_total, t.m7_spec_word_count, t.m7_spec_has_examples,
    t.m7_spec_has_constraints, t.computed_at, t.compute_version, t.content_hash, t.license_id,
    t.wrapped_data_key, t.encryption_algorithm, t.key_version,
    t.accepted_request_operation_fingerprint, t.session_origin,
    t.input_submission_count, t.root_session_id, t.session_purpose, t.session_relationships,
    t.publish_metadata_key, t.publish_metadata_hash, t.publish_metadata_size,
    t.conversation_turn_count, t.displayed_turn_count,
    t.content_revision, t.segmented_identity_hash, t.segmented_identity_size, t.content_state, t.annotation_identity_revision
FROM transcripts t
WHERE t.owner_id = @owner_id
  AND t.project_hash = @project_hash
  AND (
        t.visibility = 'public'
        OR t.owner_id = @viewer_id
        OR (t.visibility = 'shared' AND EXISTS (
            SELECT 1 FROM transcript_shares ts
            JOIN groups g ON g.id = ts.group_id
            JOIN group_members gm ON gm.group_id = ts.group_id
            WHERE ts.transcript_id = t.id AND ts.status = 'approved'
              AND gm.user_id = @viewer_id
              AND collective_allows_list_transcript_globally(g.data_access, gm.role, t.visibility, ts.transcript_id, ts.group_id)
        ))
        OR (t.visibility = 'shared' AND EXISTS (
            SELECT 1 FROM transcript_shares ts
            JOIN group_members gm ON gm.group_id = ts.group_id
            WHERE ts.transcript_id = t.id AND ts.status = 'pending'
              AND gm.user_id = @viewer_id
              AND gm.role = 'owner'
        ))
      )
ORDER BY t.published_at DESC, t.id DESC;

-- Content-hash and pull-list queries live in the sibling source file
-- queries/transcripts_pull.sql, mirroring the
-- annotations_push convention so sqlc round-trips them into transcripts_pull.sql.go
-- without colliding with this file's generated transcripts.sql.go.

-- name: ListOwnerProjectShareCandidates :many
-- Every transcript of ONE owner in ONE project: the closed set a batch
-- contribution to a collective may name. The batch route resolves the request's
-- ids against this set BEFORE it opens a transaction, so a transcript belonging
-- to another project or another person is refused with nothing written.
--
-- Ownership and project identity are both in the WHERE clause rather than being
-- checked afterwards in Go, so a row that reaches the caller is by construction
-- one the caller may contribute. The ordering is the deterministic pick the rest
-- of the identity surfaces already use (published_at DESC, then id), so the
-- receipt lists the transcripts in the same order the person sees them.
SELECT t.id, t.local_id, t.visibility
FROM transcripts t
WHERE t.owner_id = @owner_id
  AND t.project_hash = @project_hash
ORDER BY t.published_at DESC, t.id ASC;

-- name: ListOwnerContributableTranscripts :many
-- Every transcript the caller owns, each carrying whether it is ALREADY live in
-- ONE collective. The contribute surface needs both halves at once: the corpus
-- it groups into projects and branches, and the per-row answer that decides
-- which rows it may still offer.
--
-- already_shared is computed here, from the attempt LEDGER, and never from the
-- derived current-state row: a pair whose last event was a withdrawal has no
-- derived row at all, and a caller that read the projection would present a
-- withdrawn contribution as contributable while it is not, or the reverse.
-- Live means the LATEST event of the pair is pending or approved, which is the
-- same definition the single share path applies before it opens an attempt.
SELECT t.id, t.local_id, t.title, t.visibility, t.project_hash, t.git_branch,
       t.parent_session_id, t.session_origin, t.model_provider, t.published_at,
       EXISTS (
           SELECT 1
           FROM transcript_share_attempts a
           WHERE a.transcript_id = t.id
             AND a.group_id = @group_id
             AND a.status IN ('pending', 'approved')
             AND a.event_num = (
                 SELECT max(b.event_num)
                 FROM transcript_share_attempts b
                 WHERE b.transcript_id = t.id AND b.group_id = @group_id
             )
       )::boolean AS already_shared
FROM transcripts t
WHERE t.owner_id = @owner_id
ORDER BY t.published_at DESC, t.id ASC;

-- name: ListOwnerTranscriptsForMatching :many
-- Every transcript one author owns that carries a stored remote: the candidate
-- pool for pull-request matching. Ordered by session start so the accepted set
-- is already in attachment order.
--
-- Repository normalization stays in Go (reponame.Normalize) instead of being
-- restated as SQL. The rule that reads a repository name out of a remote is
-- shared with the publish path, and a second copy here would let the two
-- answers drift; this query returns the raw field and the matcher applies the
-- one rule.
SELECT t.id, t.git_remote, t.git_branch, t.session_start
FROM transcripts t
WHERE t.owner_id = @owner_id
  AND t.git_remote IS NOT NULL
  AND t.git_remote <> ''
ORDER BY t.session_start ASC NULLS LAST, t.id ASC;

-- name: GetOwnerTranscriptTotals :one
-- The totals GET /users/me/stats reports over every transcript one person
-- published: every visibility and every origin, because they are that person's
-- own. Tokens are input plus output, as the collective's totals count them.
-- A negative stored value (the publish contract sets no minimum on these
-- metrics) counts as zero, so one malformed transcript cannot make a total
-- negative and the whole response unservable.
SELECT COUNT(*)::int AS total_transcripts,
       COALESCE(SUM(displayed_turn_count), 0)::bigint AS total_turns,
       COALESCE(SUM(GREATEST(duration_ms, 0)), 0)::bigint AS total_duration_ms,
       COALESCE(SUM(GREATEST(COALESCE(tokens_in, 0), 0) + GREATEST(COALESCE(tokens_out, 0), 0)), 0)::bigint AS total_tokens
FROM transcripts
WHERE owner_id = $1;

-- name: ListTranscriptsByOwnerLocalIDs :many
-- The transcripts published from named sessions, each within its own owner:
-- a session id is unique only per owner (UNIQUE (owner_id, local_id)). Read
-- lists use it to resolve a child session's parent transcript at read time,
-- and keep a parent only when the viewer may read it. Both columns are
-- matched as sets, so the caller keeps only the exact (owner, session) pairs it
-- asked for; the (owner_id, local_id) unique index serves the lookup.
SELECT t.id, t.owner_id, t.local_id, t.visibility
FROM transcripts t
WHERE t.owner_id = ANY(@owner_ids::uuid[])
  AND t.local_id = ANY(@local_ids::text[]);

-- name: ListOwnersMatchingRepositoryFilter :many
-- The owners with at least one transcript matching the transcript lists'
-- repository filters (project name, repository, project hash), counting only
-- transcripts the global lists may show this viewer: public; the viewer's own;
-- shared with an approved share to a collective whose list_transcript_globally
-- row (collective_allows_list_transcript_globally) allows the viewer; or shared,
-- with a submission that waits for a decision in a collective the viewer owns.
-- The fact collective_is_public
-- is not part of the list_transcript_globally row.
-- The arm that asks the list_transcript_globally row and the owner-preview arm
-- are written at every global list; the
-- full reason for the separate preview arm is on
-- ListProjectTranscriptsForViewer. This site has no difference.
-- The handler keeps only the owners the viewer may see as a profile before
-- filtering, so a repository filter never matches a transcript whose repository
-- is withheld from this viewer. An empty filter matches every value.
SELECT DISTINCT t.owner_id
FROM transcripts t
WHERE (@project_pattern::text = '' OR t.project_name ILIKE @project_pattern::text)
  AND (@repository_pattern::text = '' OR t.git_remote ILIKE @repository_pattern::text)
  AND (@project_hash::text = '' OR t.project_hash = @project_hash::text)
  AND (
        t.visibility = 'public'
        OR t.owner_id = sqlc.narg(viewer_id)::uuid
        OR (t.visibility = 'shared' AND EXISTS (
            SELECT 1 FROM transcript_shares ts
            JOIN groups g ON g.id = ts.group_id
            JOIN group_members gm ON gm.group_id = ts.group_id
            WHERE ts.transcript_id = t.id AND ts.status = 'approved'
              AND gm.user_id = sqlc.narg(viewer_id)::uuid
              AND collective_allows_list_transcript_globally(g.data_access, gm.role, t.visibility, ts.transcript_id, ts.group_id)
        ))
        OR (t.visibility = 'shared' AND EXISTS (
            SELECT 1 FROM transcript_shares ts
            JOIN group_members gm ON gm.group_id = ts.group_id
            WHERE ts.transcript_id = t.id AND ts.status = 'pending'
              AND gm.user_id = sqlc.narg(viewer_id)::uuid
              AND gm.role = 'owner'
        ))
      );

-- name: ListReadableTranscriptIDs :many
-- Which of the named transcripts a viewer may read, for a whole page at once.
-- It is the transcript read policy (handler.transcriptViewAccess) in one
-- statement: public; or the viewer owns it; or it is shared with an approved
-- share whose read_transcript row (collective_allows_read_transcript, migration
-- 062) allows this viewer, with the collective's stored read setting and the
-- viewer's own row in it (absent for a NULL viewer or a viewer with no row); or
-- it is shared and the viewer owns a collective where a submission of it
-- waits for a decision (the review preview). The row is asked in one EXISTS with
-- a LEFT JOIN to the viewer's row, so a reader with no row is still asked: the
-- alternatives with collective_is_public need no membership. A test holds the
-- two equal per viewer and transcript.
SELECT t.id
FROM transcripts t
WHERE t.id = ANY(@transcript_ids::uuid[])
  AND (
        t.visibility = 'public'
        OR t.owner_id = sqlc.narg(viewer_id)::uuid
        OR (t.visibility = 'shared' AND EXISTS (
            SELECT 1 FROM transcript_shares ts
            JOIN groups g ON g.id = ts.group_id
            LEFT JOIN group_members gm
              ON gm.group_id = ts.group_id AND gm.user_id = sqlc.narg(viewer_id)::uuid
            WHERE ts.transcript_id = t.id AND ts.status = 'approved'
              AND collective_allows_read_transcript(g.data_access, gm.role, t.visibility, ts.transcript_id, ts.group_id)
        ))
        OR (t.visibility = 'shared' AND EXISTS (
            SELECT 1 FROM transcript_shares ts
            JOIN group_members gm ON gm.group_id = ts.group_id
            WHERE ts.transcript_id = t.id AND ts.status = 'pending'
              AND gm.user_id = sqlc.narg(viewer_id)::uuid
              AND gm.role = 'owner'
        ))
      );

-- name: ListCollectiveReadSettings :many
-- The stored read setting of each named collective, in one round trip. The
-- retracted notice asks the see_retracted_notice row of each audience
-- collective with it.
SELECT g.id, g.data_access
FROM groups g
WHERE g.id = ANY(@group_ids::uuid[]);

-- name: ListViewerCollectiveRoles :many
-- The viewer's own stored role in each named collective that holds a row for
-- them, in one round trip. The one-transcript read reads it only when the
-- share facts alone refused. It is a second query on purpose, not a join into
-- ListTranscriptShareReadFacts: a read through the alternatives with
-- collective_is_public must not
-- depend on the membership read, so a failed membership read cannot refuse
-- it. Do not merge the two.
SELECT gm.group_id, gm.role
FROM group_members gm
WHERE gm.group_id = ANY(@group_ids::uuid[])
  AND gm.user_id = @viewer_id;

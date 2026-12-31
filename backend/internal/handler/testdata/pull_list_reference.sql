-- The pull statements as they were before the page was cut ahead of the counts:
-- one statement each, deduplicated with DISTINCT, with the annotation count as a
-- correlated subquery. They are slow on a large library and simple to read, so
-- TestPullListsMatchTheReferenceStatements runs them beside the served ones on
-- the same rows. Nothing serves them. Change one only when what the pull lists
-- are meant to return changes.

-- name: ListPullableTranscripts
SELECT DISTINCT t.id, t.local_id, t.owner_id,
       t.title, t.model_provider, t.project_name, t.visibility, t.schema_version,
       t.published_at, t.updated_at, t.content_hash, t.license_id,
       t.annotation_identity_revision,
        (SELECT COUNT(*) FROM annotations a
            WHERE a.type_id <> 'metadata.session_scope' AND (a.target_transcript_id = t.id
               OR (a.owner_id = t.owner_id AND (
                   a.session_id = t.local_id
                   OR a.entry_session_id = t.local_id
                 ))
              OR EXISTS (
                  SELECT 1 FROM transcript_associations ta
                  WHERE ta.owner_id = a.owner_id
                    AND ta.association_id = a.target_association_id
                    AND ta.transcript_id = t.id
              ))) AS annotation_count
FROM transcripts t
LEFT JOIN transcript_shares ts
    ON ts.transcript_id = t.id AND t.visibility = 'shared' AND ts.status = 'approved'
LEFT JOIN groups g ON g.id = ts.group_id
LEFT JOIN group_members gm ON gm.group_id = ts.group_id AND gm.user_id = @user_id
    AND (gm.role IN ('owner', 'member') OR (gm.role = 'contributor' AND (g.data_access = 'contributors' OR (g.data_access = 'public' AND share_opens_to_every_reader(ts.transcript_id, ts.group_id)))))
WHERE (t.owner_id = @user_id OR gm.user_id = @user_id)
  AND t.content_state <> 'unavailable'
ORDER BY t.published_at DESC, t.id
LIMIT @page_limit OFFSET @page_offset;

-- name: CountPullableTranscripts
SELECT COUNT(DISTINCT t.id)
FROM transcripts t
LEFT JOIN transcript_shares ts
    ON ts.transcript_id = t.id AND t.visibility = 'shared' AND ts.status = 'approved'
LEFT JOIN groups g ON g.id = ts.group_id
LEFT JOIN group_members gm ON gm.group_id = ts.group_id AND gm.user_id = @user_id
    AND (gm.role IN ('owner', 'member') OR (gm.role = 'contributor' AND (g.data_access = 'contributors' OR (g.data_access = 'public' AND share_opens_to_every_reader(ts.transcript_id, ts.group_id)))))
WHERE (t.owner_id = @user_id OR gm.user_id = @user_id)
  AND t.content_state <> 'unavailable';

-- name: ListPullableTranscriptsInCollective
SELECT DISTINCT t.id, t.local_id, t.owner_id,
       t.title, t.model_provider, t.project_name, t.visibility, t.schema_version,
       t.published_at, t.updated_at, t.content_hash, t.license_id,
       t.annotation_identity_revision,
        (SELECT COUNT(*) FROM annotations a
            WHERE a.type_id <> 'metadata.session_scope' AND (a.target_transcript_id = t.id
               OR (a.owner_id = t.owner_id AND (
                   a.session_id = t.local_id
                   OR a.entry_session_id = t.local_id
                 ))
               OR EXISTS (
                   SELECT 1 FROM transcript_associations ta
                   WHERE ta.owner_id = a.owner_id
                     AND ta.association_id = a.target_association_id
                     AND ta.transcript_id = t.id
               ))) AS annotation_count
FROM transcripts t
JOIN transcript_shares ts
    ON ts.transcript_id = t.id AND t.visibility = 'shared' AND ts.status = 'approved'
JOIN groups g ON g.id = ts.group_id
JOIN group_members gm ON gm.group_id = ts.group_id AND gm.user_id = @user_id
    AND (gm.role IN ('owner', 'member') OR (gm.role = 'contributor' AND (g.data_access = 'contributors' OR (g.data_access = 'public' AND share_opens_to_every_reader(ts.transcript_id, ts.group_id)))))
WHERE ts.group_id = ANY(@collectives::uuid[])
  AND t.content_state <> 'unavailable'
ORDER BY t.published_at DESC, t.id
LIMIT @page_limit OFFSET @page_offset;

-- name: CountPullableTranscriptsInCollective
SELECT COUNT(DISTINCT t.id)
FROM transcripts t
JOIN transcript_shares ts
    ON ts.transcript_id = t.id AND t.visibility = 'shared' AND ts.status = 'approved'
JOIN groups g ON g.id = ts.group_id
JOIN group_members gm ON gm.group_id = ts.group_id AND gm.user_id = @user_id
    AND (gm.role IN ('owner', 'member') OR (gm.role = 'contributor' AND (g.data_access = 'contributors' OR (g.data_access = 'public' AND share_opens_to_every_reader(ts.transcript_id, ts.group_id)))))
WHERE ts.group_id = ANY(@collectives::uuid[])
  AND t.content_state <> 'unavailable';

-- name: ListPullableTranscriptsByIDs
SELECT DISTINCT t.id, t.content_hash, t.local_id
FROM transcripts t
LEFT JOIN transcript_shares ts
    ON ts.transcript_id = t.id AND t.visibility = 'shared' AND ts.status = 'approved'
LEFT JOIN groups g ON g.id = ts.group_id
LEFT JOIN group_members gm ON gm.group_id = ts.group_id AND gm.user_id = @user_id
    AND (gm.role IN ('owner', 'member') OR (gm.role = 'contributor' AND (g.data_access = 'contributors' OR (g.data_access = 'public' AND share_opens_to_every_reader(ts.transcript_id, ts.group_id)))))
WHERE (t.owner_id = @user_id OR gm.user_id = @user_id) AND t.id = ANY(@transcript_ids::uuid[]);

-- Pull-share queries live in this dedicated source file so sqlc emits them into
-- shares_pull.sql.go without colliding with shares.sql.go. This mirrors the
-- annotations_push.sql source and generated-file layout.

-- name: ListTranscriptShareReadFacts :many
-- The attributes of each approved share of one transcript that the
-- read_transcript row reads and that hold for every viewer: the collective, its
-- stored read setting, and the fact share_has_public_reading_consent, the
-- answer of share_opens_to_every_reader (migration 058: the latest attempt is
-- approved, it was submitted while the collective was public, and the
-- collective is public now). It reads no membership, so a read through the
-- alternative collective_is_public never depends on a membership read. The
-- handler asks the Go policy (collectiveaccess.ReadTranscript) with these
-- facts. The statements that name share_opens_to_every_reader are this one,
-- ListApprovedShareReadFactsForViewer, and the three row functions for a
-- query of migration 062 (collective_allows_read_transcript,
-- collective_allows_pull_transcript and
-- collective_allows_list_transcript_globally).
SELECT ts.group_id, g.data_access,
    share_opens_to_every_reader(ts.transcript_id, ts.group_id)::boolean AS share_has_public_reading_consent
FROM transcript_shares ts
JOIN groups g ON g.id = ts.group_id
WHERE ts.transcript_id = $1 AND ts.status = 'approved';

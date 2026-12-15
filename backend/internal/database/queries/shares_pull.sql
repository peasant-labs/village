-- Pull-share queries live in this dedicated source file so sqlc emits them into
-- shares_pull.sql.go without colliding with shares.sql.go. This mirrors the
-- annotations_push.sql source and generated-file layout.

-- name: ListTranscriptShareReadFacts :many
-- The facts of each approved share of one transcript that the read rule of one
-- approved share needs and that hold for every viewer: the collective, its
-- stored read setting, and whether the share opens to every reader
-- (share_opens_to_every_reader, migration 058: the latest attempt is approved,
-- it was submitted while the collective was public, and the collective is
-- public now). It reads no membership, so a read through the public grant
-- never depends on a membership read. The handler asks the Go policy
-- (collectiveaccess, ActionReadShare) with these facts. This is the one
-- statement besides collective_share_reads that names
-- share_opens_to_every_reader.
SELECT ts.group_id, g.data_access,
    share_opens_to_every_reader(ts.transcript_id, ts.group_id)::boolean AS opens_to_every_reader
FROM transcript_shares ts
JOIN groups g ON g.id = ts.group_id
WHERE ts.transcript_id = $1 AND ts.status = 'approved';

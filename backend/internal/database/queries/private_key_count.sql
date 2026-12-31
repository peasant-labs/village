-- name: ListTranscriptsForPrivateKeyCount :many
-- Every stored transcript, subagents included, with what the count needs to
-- group it and to see that its content was replaced since.
SELECT id, owner_id, visibility, content_state, blob_key
FROM transcripts
ORDER BY id;

-- name: GetTranscriptDescriptorForPrivateKeyCount :one
SELECT blob_key, wrapped_data_key, encryption_algorithm, key_version, blob_size_bytes
FROM transcripts
WHERE id = $1;

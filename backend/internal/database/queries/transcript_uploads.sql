-- An upload is open while it has an owner and is younger than its lifetime.
-- Every statement a request runs names the owner and the lifetime, so an upload
-- of another account and one that is over read the same: no row.

-- name: LockUploadOwner :one
-- Serializes the starts of one account, so two at once cannot both pass the
-- limits. NO KEY UPDATE does not block rows that reference the user.
SELECT id FROM users WHERE id = @owner_id FOR NO KEY UPDATE;

-- name: SumOpenTranscriptUploads :one
SELECT count(*)::bigint AS uploads,
       COALESCE(sum(metadata_bytes + transcript_bytes), 0)::bigint AS bytes
FROM transcript_uploads
WHERE owner_id = @owner_id AND created_at > now() - @lifetime::interval;

-- name: CreateTranscriptUpload :one
INSERT INTO transcript_uploads (owner_id, metadata_bytes, transcript_bytes, part_bytes)
VALUES (@owner_id, @metadata_bytes, @transcript_bytes, @part_bytes)
RETURNING id;

-- name: GetOpenTranscriptUpload :one
SELECT * FROM transcript_uploads
WHERE id = @id AND owner_id = @owner_id AND created_at > now() - @lifetime::interval;

-- name: LockOpenTranscriptUpload :one
-- Serializes the parts of one upload with each other and with its end.
SELECT id FROM transcript_uploads
WHERE id = @id AND owner_id = @owner_id AND created_at > now() - @lifetime::interval
FOR NO KEY UPDATE;

-- name: EndTranscriptUpload :execrows
-- Ends an open upload. The row stays, with no owner, until its parts are gone.
UPDATE transcript_uploads SET owner_id = NULL
WHERE id = @id AND owner_id = @owner_id AND created_at > now() - @lifetime::interval;

-- name: CreateTranscriptUploadPart :execrows
INSERT INTO transcript_upload_parts (object_key, upload_id, number, wrapped_data_key, encryption_algorithm, key_version, content_hash)
SELECT @object_key, u.id, @number, @wrapped_data_key, @encryption_algorithm, @key_version, @content_hash
FROM transcript_uploads u
WHERE u.id = @upload_id AND u.owner_id = @owner_id::uuid AND u.created_at > now() - @lifetime::interval;

-- name: ReplaceStoredTranscriptUploadPart :many
-- The stored copy of a part that is sent again stops counting.
UPDATE transcript_upload_parts SET stored = false
WHERE upload_id = @upload_id AND number = @number AND stored
RETURNING *;

-- name: MarkTranscriptUploadPartStored :execrows
UPDATE transcript_upload_parts SET stored = true
WHERE object_key = @object_key;

-- name: ListStoredTranscriptUploadParts :many
SELECT * FROM transcript_upload_parts
WHERE upload_id = @upload_id AND stored
ORDER BY number;

-- name: DeleteTranscriptUploadPart :exec
DELETE FROM transcript_upload_parts WHERE object_key = @object_key;

-- name: ListEndedTranscriptUploads :many
-- Uploads whose parts must go: over, or past their lifetime. Pages by id.
SELECT id FROM transcript_uploads
WHERE (owner_id IS NULL OR created_at <= now() - @lifetime::interval) AND id > @after_id
ORDER BY id
LIMIT @page_size;

-- name: ListRemovableTranscriptUploadParts :many
-- A part that is not stored may still be on its way to storage. The request that
-- sends it removes it; after @write_hold that request is gone, and so may be
-- the process that ran it.
SELECT * FROM transcript_upload_parts
WHERE upload_id = @upload_id AND (stored OR created_at <= now() - @write_hold::interval);

-- name: ListUnstoredTranscriptUploadParts :many
-- Copies of a part that never counted, of any upload: a write that failed, a
-- crash, or a copy a newer one replaced. Pages by key.
SELECT * FROM transcript_upload_parts
WHERE NOT stored AND created_at <= now() - @write_hold::interval AND object_key > @after_key
ORDER BY object_key
LIMIT @page_size;

-- name: DeleteEmptyTranscriptUpload :exec
DELETE FROM transcript_uploads u
WHERE u.id = @id AND NOT EXISTS (SELECT 1 FROM transcript_upload_parts p WHERE p.upload_id = u.id);

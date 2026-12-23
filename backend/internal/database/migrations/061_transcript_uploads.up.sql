-- A publish sent in parts.
--
-- A dropped connection used to cost the whole publish: one request carries up
-- to 256 MiB and a client can only start again. These two tables hold the parts
-- of a publish that has not happened yet. They are transport only. Nothing here
-- is a transcript, no read that serves transcripts looks at them, and the
-- transcripts row is written by the publish itself once every part is in.
--
-- The facts cannot be derived from rows that already exist: no other row
-- records an unfinished publish. The number of parts, an upload's expiry and a
-- part's size are not stored, because the two document sizes, part_bytes and
-- created_at give them.
CREATE TABLE transcript_uploads (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- NULL means the upload is over: it was published, it was cancelled, or its
    -- account was deleted. Its parts are waiting for removal and no request can
    -- reach it. ON DELETE SET NULL, not CASCADE: a cascade would drop the only
    -- record of the object keys, and the encrypted objects would stay in storage
    -- after the account is gone.
    owner_id UUID REFERENCES users(id) ON DELETE SET NULL,
    metadata_bytes BIGINT NOT NULL,
    transcript_bytes BIGINT NOT NULL,
    part_bytes BIGINT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT transcript_uploads_sizes_positive CHECK (metadata_bytes > 0 AND transcript_bytes > 0 AND part_bytes > 0)
);

-- The limits on one account's open uploads, and the sweep for uploads with no
-- owner.
CREATE INDEX idx_transcript_uploads_owner ON transcript_uploads (owner_id);
-- The sweep for uploads past their lifetime.
CREATE INDEX idx_transcript_uploads_created_at ON transcript_uploads (created_at);

-- One row per encrypted object. The row is written before its object, so a
-- crash leaves a row that names an object to delete and never an object that no
-- row names.
CREATE TABLE transcript_upload_parts (
    object_key TEXT PRIMARY KEY,
    -- RESTRICT keeps the upload until its parts are gone, so removing it can
    -- never forget an object.
    upload_id UUID NOT NULL REFERENCES transcript_uploads(id) ON DELETE RESTRICT,
    number INTEGER NOT NULL,
    wrapped_data_key BYTEA NOT NULL,
    encryption_algorithm TEXT NOT NULL,
    key_version INTEGER NOT NULL,
    content_hash TEXT NOT NULL,
    -- False while the object is being written, and again once a newer copy of the
    -- same part replaced it. Only a stored part counts.
    stored BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT transcript_upload_parts_number_positive CHECK (number > 0),
    CONSTRAINT transcript_upload_parts_wrapped_data_key_nonempty CHECK (octet_length(wrapped_data_key) > 0),
    CONSTRAINT transcript_upload_parts_encryption_algorithm_valid CHECK (encryption_algorithm = 'aes-256-gcm-random-nonce-v1'),
    CONSTRAINT transcript_upload_parts_key_version_positive CHECK (key_version > 0),
    CONSTRAINT transcript_upload_parts_hash_shape CHECK (content_hash ~ '^[0-9a-f]{64}$')
);

CREATE INDEX idx_transcript_upload_parts_upload ON transcript_upload_parts (upload_id);
-- An upload has at most one stored copy of a part.
CREATE UNIQUE INDEX idx_transcript_upload_parts_stored ON transcript_upload_parts (upload_id, number) WHERE stored;
-- The sweep for copies that never counted. Few parts are in this state at once.
CREATE INDEX idx_transcript_upload_parts_unstored ON transcript_upload_parts (object_key) WHERE NOT stored;

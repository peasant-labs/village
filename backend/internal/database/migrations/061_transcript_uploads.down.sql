-- Reverses migration 061. The binary that serves uploads must be rolled back
-- first. Dropping the tables forgets the object keys of every part still held,
-- so the drop refuses while a part exists: let the sweep remove them (24 hours
-- after the last upload started at the latest), then run this again.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM transcript_upload_parts LIMIT 1) THEN
        RAISE EXCEPTION USING
            ERRCODE = 'object_not_in_prerequisite_state',
            MESSAGE = 'transcript upload tables cannot be dropped while they name stored objects',
            DETAIL = 'transcript_upload_parts holds the only record of the object keys of uploads that were not published.',
            HINT = 'Let the running Village remove the parts (an upload expires 24 hours after it starts), then retry.';
    END IF;
END
$$;

DROP TABLE IF EXISTS transcript_upload_parts;
DROP TABLE IF EXISTS transcript_uploads;

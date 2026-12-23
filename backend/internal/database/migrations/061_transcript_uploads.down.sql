-- Reverses migration 061. Run it in one transaction, before the binary that
-- serves uploads is rolled back: only that binary removes parts, and dropping the
-- tables forgets the object keys of every part still held. The drop therefore
-- refuses while a part exists. Refuse new uploads in front of Village, let the
-- sweep remove what is left (an upload is over 24 hours after it starts, and a
-- part that never counted goes within two hours more), then run this and roll the
-- binary back. The lock keeps a part from arriving between the check and the
-- drop.
LOCK TABLE transcript_uploads, transcript_upload_parts IN ACCESS EXCLUSIVE MODE;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM transcript_upload_parts LIMIT 1) THEN
        RAISE EXCEPTION USING
            ERRCODE = 'object_not_in_prerequisite_state',
            MESSAGE = 'transcript upload tables cannot be dropped while they name stored objects',
            DETAIL = 'transcript_upload_parts holds the only record of the object keys of uploads that were not published.',
            HINT = 'Keep the Village that serves uploads running until it removed the parts (an upload expires 24 hours after it starts), then retry and roll it back afterwards.';
    END IF;
END
$$;

DROP TABLE IF EXISTS transcript_upload_parts;
DROP TABLE IF EXISTS transcript_uploads;

-- Reverses migration 058: the grant function, the trigger and its function,
-- then the column. Dropping the column forgets every recorded consent, so a
-- later up migration starts every existing attempt at false again: nothing a
-- contributor submitted before then is readable by everyone until it is
-- submitted again. The binary that reads the column must be rolled back first.
DROP FUNCTION IF EXISTS share_opens_to_every_reader(UUID, UUID);
DROP TRIGGER IF EXISTS trg_share_attempt_public_policy ON transcript_share_attempts;
DROP FUNCTION IF EXISTS record_share_attempt_public_policy();
ALTER TABLE transcript_share_attempts DROP COLUMN IF EXISTS submitted_while_public;

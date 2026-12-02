-- A plain DROP INDEX takes an ACCESS EXCLUSIVE lock on transcripts, which
-- blocks reads as well as writes. Give up after five seconds rather than queue
-- every transcript read behind the drop; the rollback can then be retried.
SET LOCAL lock_timeout = '5s';
DROP INDEX IF EXISTS idx_transcripts_owner_parent_session;

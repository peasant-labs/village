-- A contributor's consent to be read by anyone, recorded on the submission.
--
-- A collective whose data_access is public opens an approved transcript to
-- every reader, signed in or not, but only when the contributor submitted it
-- while the collective was already public. The submit UI tells a contributor
-- that anyone can read what they share to a public collective, so the
-- submission is the consent. A submission made under any other policy never
-- becomes readable by everyone, even if the collective switches to public
-- later, and every attempt that exists when this migration runs records false:
-- collectives that are already public keep their earlier approvals readable by
-- members only.
--
-- The fact cannot be derived from rows that already exist. The governance
-- audit records transcript events, not collective policy changes, and an
-- approval made before this migration was never shown the notice, whatever the
-- policy was then. So it is stored, once, on the immutable ledger row of the
-- submission.
ALTER TABLE transcript_share_attempts
    ADD COLUMN submitted_while_public BOOLEAN NOT NULL DEFAULT false;

COMMENT ON COLUMN transcript_share_attempts.submitted_while_public IS
    'Whether the collective''s data_access was public when this attempt was submitted: the '
    'contributor''s consent to be read by anyone through that collective. Set by '
    'trg_share_attempt_public_policy from groups.data_access at INSERT and never changed. '
    'Always false for a withdrawal or removal event, which submits nothing.';

-- The trigger, not the application, decides the value: every submission path
-- (one transcript, a batch, a project, an automatic binding) inserts an
-- attempt, so no writer can forget it or claim it. The share paths hold the
-- collective row lock (GetGroupByIDForShare) for their transaction, so a
-- concurrent policy change cannot land between the authorization and this read.
CREATE OR REPLACE FUNCTION record_share_attempt_public_policy() RETURNS TRIGGER
LANGUAGE plpgsql SET search_path = pg_catalog, public AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        NEW.submitted_while_public := NEW.status IN ('pending', 'approved') AND EXISTS (
            SELECT 1 FROM groups g WHERE g.id = NEW.group_id AND g.data_access = 'public');
        RETURN NEW;
    END IF;

    IF NEW.submitted_while_public IS DISTINCT FROM OLD.submitted_while_public THEN
        RAISE EXCEPTION 'transcript_share_attempts row % records whether its collective was public '
            'when it was submitted, and that cannot be changed. A decision keeps the submission''s '
            'record; a new consent is a new submission (docs/database-invariants.md, migration 058).',
            OLD.id;
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER trg_share_attempt_public_policy
BEFORE INSERT OR UPDATE
ON transcript_share_attempts
FOR EACH ROW EXECUTE FUNCTION record_share_attempt_public_policy();

-- The one statement of the grant, called by every read and list that applies
-- it: the pair's latest attempt is approved and was submitted while the
-- collective was public, and the collective is public now. The caller checks
-- that the transcript is shared. A latest-attempt lookup is one backward scan
-- of the (transcript_id, group_id, event_num) unique index.
CREATE OR REPLACE FUNCTION share_opens_to_every_reader(arg_transcript_id UUID, arg_group_id UUID)
RETURNS BOOLEAN
LANGUAGE sql STABLE SET search_path = pg_catalog, public AS $$
    SELECT COALESCE((
        SELECT a.status = 'approved' AND a.submitted_while_public
        FROM transcript_share_attempts a
        WHERE a.transcript_id = arg_transcript_id AND a.group_id = arg_group_id
        ORDER BY a.event_num DESC
        LIMIT 1
    ), false)
    AND EXISTS (SELECT 1 FROM groups g WHERE g.id = arg_group_id AND g.data_access = 'public')
$$;

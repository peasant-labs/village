-- Per-transcript revision of the annotation identity a viewer sees: who
-- authored the annotations that target the transcript, and which transcripts
-- they target. The pull envelope serves this value so a client can tell
-- whether its stored view of the authors beside a transcript is still the
-- one the server would render, without re-reading the annotations.
--
-- The counter starts at zero (a transcript with no annotation history) and
-- is advanced only by the triggers below. Application code never writes it:
-- a forgotten bump in application code is exactly the failure these
-- triggers remove, because every application write path that can change the
-- served identity crosses one of these tables. The coverage scope is
-- application writers (see the events list): no application query mutates
-- a transcript's owner_id or local_id, and the per-viewer reveal clauses of
-- ListPublicOwnersForViewer (a collective owner seeing a member's profile)
-- are not tracked - this counter tracks the global identity (handle,
-- display name, avatar, discoverability) a viewer resolves, so gaining or
-- losing profile visibility through a collective relationship alone (a
-- membership or submission that starts or ends, an owner role granted or
-- removed) does not advance it. A client that trusts the revision keeps
-- the author view it last read until a tracked event advances the counter.
--
-- Targeting is the same three predicates the pull counts use
-- (CountTranscriptAnnotations and ListAnnotationsByTranscriptID in
-- transcripts_pull.sql and annotations_push.sql):
--   (i)   the annotation names the transcript by UUID
--         (target_transcript_id = transcripts.id);
--   (ii)  the annotation's author owns the transcript and names its local
--         session (annotations.owner_id = transcripts.owner_id AND
--         (session_id = local_id OR entry_session_id = local_id));
--   (iii) an association ledger row binds the annotation's association to
--         the transcript (transcript_associations.owner_id =
--         annotations.owner_id AND association_id =
--         target_association_id AND transcript_id = transcripts.id).
-- annotation_target_transcript_ids() is the one statement of that rule; the
-- trigger functions below call it, so the revision tracks what the counts
-- count. It returns the targeted transcript ids rather than testing one
-- transcript at a time, so each arm is an index lookup (transcripts primary
-- key, transcripts (owner_id, local_id), transcript_associations primary
-- key) and a bump never scans the transcript table. ROWS 2 states the
-- realistic fan-out (an annotation targets one transcript, rarely a few) so
-- the planner joins the bump UPDATE through the transcripts primary key
-- instead of hashing against a sequential scan. Its parameters carry an
-- arg_ prefix so none of them can be read as a column name inside its
-- queries, and every column reference is table-qualified.
--
-- Events that advance the counter, once per affected transcript:
--   * annotations INSERT, DELETE, and UPDATEs that change the author or
--     the targeting (owner_id, target_transcript_id, session_id,
--     entry_session_id, target_association_id), or the stored author
--     display (annotator_name, annotator_kind: an agent annotation's served
--     author name is the stored annotator_name, so changing it changes the
--     identity a viewer sees). An UPDATE advances both the transcripts the
--     old row targeted and the ones the new row targets, once each.
--     Explicit non-events: annotation value/content edits, updated_at-only
--     changes (including idempotent upsert replays that touch nothing
--     else), and transcript metadata writes.
--   * users UPDATEs that change a column ListPublicOwnersForViewer serves
--     beside a person: github_username, display_name, avatar_url, or the
--     discoverability flag is_discoverable (the profile-withdrawal column:
--     clearing it makes that person anonymous to viewers who have no other
--     reveal basis - the person themself and collective owners with a
--     consented basis still see the profile - and setting it again restores
--     discoverability). Every transcript targeted by at least one
--     annotation of that author advances. Users columns the public-owner
--     read does not serve (provider_username, settings choices, updated_at)
--     are non-events.
--   * transcript_associations INSERT and DELETE. An association change can
--     make an existing annotation start or stop targeting a transcript
--     under predicate (iii), which the annotation row itself never shows.
--     Advancing is conservative: a bump that changes nothing costs the
--     client one pipeline run, while a missed bump leaves it rendering a
--     stale author view indefinitely.
--
-- The bump is a plain UPDATE of this one column. That update names no
-- governance axis (license_id, visibility), no writer-fence column, and no
-- content-revision column, so it fires none of the transcripts triggers
-- and cannot recurse. An annotation or association write inside a
-- transaction that later rolls back rolls its bump back with it. Triggers
-- are row-level: a multi-row statement advances an affected transcript
-- once per row, so the counter jumps by the row count. Clients compare
-- the value for equality only, never arithmetically.

ALTER TABLE transcripts
    ADD COLUMN annotation_identity_revision BIGINT NOT NULL DEFAULT 0,
    ADD CONSTRAINT transcripts_annotation_identity_revision_nonnegative
        CHECK (annotation_identity_revision >= 0);

CREATE OR REPLACE FUNCTION annotation_target_transcript_ids(
    arg_owner_id UUID,
    arg_session_id TEXT,
    arg_entry_session_id TEXT,
    arg_target_transcript_id UUID,
    arg_target_association_id TEXT)
RETURNS SETOF UUID
LANGUAGE sql
STABLE
ROWS 2
SET search_path = pg_catalog, public
AS $$
    SELECT t.id
    FROM transcripts t
    WHERE t.id = arg_target_transcript_id
    UNION
    SELECT t.id
    FROM transcripts t
    WHERE t.owner_id = arg_owner_id
      AND (t.local_id = arg_session_id OR t.local_id = arg_entry_session_id)
    UNION
    SELECT ta.transcript_id
    FROM transcript_associations ta
    WHERE ta.owner_id = arg_owner_id
      AND ta.association_id = arg_target_association_id
$$;

CREATE OR REPLACE FUNCTION bump_annotation_identity_revision()
RETURNS TRIGGER
LANGUAGE plpgsql
SET search_path = pg_catalog, public
AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        UPDATE transcripts t
        SET annotation_identity_revision = t.annotation_identity_revision + 1
        WHERE t.id IN (SELECT annotation_target_transcript_ids(
            NEW.owner_id, NEW.session_id, NEW.entry_session_id,
            NEW.target_transcript_id, NEW.target_association_id));
        RETURN NEW;
    ELSIF TG_OP = 'DELETE' THEN
        UPDATE transcripts t
        SET annotation_identity_revision = t.annotation_identity_revision + 1
        WHERE t.id IN (SELECT annotation_target_transcript_ids(
            OLD.owner_id, OLD.session_id, OLD.entry_session_id,
            OLD.target_transcript_id, OLD.target_association_id));
        RETURN OLD;
    ELSE
        IF OLD.owner_id IS NOT DISTINCT FROM NEW.owner_id
           AND OLD.target_transcript_id IS NOT DISTINCT FROM NEW.target_transcript_id
           AND OLD.session_id IS NOT DISTINCT FROM NEW.session_id
           AND OLD.entry_session_id IS NOT DISTINCT FROM NEW.entry_session_id
           AND OLD.target_association_id IS NOT DISTINCT FROM NEW.target_association_id
           AND OLD.annotator_name IS NOT DISTINCT FROM NEW.annotator_name
           AND OLD.annotator_kind IS NOT DISTINCT FROM NEW.annotator_kind THEN
            RETURN NEW;
        END IF;
        UPDATE transcripts t
        SET annotation_identity_revision = t.annotation_identity_revision + 1
        WHERE t.id IN (
            SELECT annotation_target_transcript_ids(
                OLD.owner_id, OLD.session_id, OLD.entry_session_id,
                OLD.target_transcript_id, OLD.target_association_id)
            UNION
            SELECT annotation_target_transcript_ids(
                NEW.owner_id, NEW.session_id, NEW.entry_session_id,
                NEW.target_transcript_id, NEW.target_association_id));
        RETURN NEW;
    END IF;
END
$$;

CREATE TRIGGER trg_annotations_annotation_identity_revision
AFTER INSERT OR DELETE OR UPDATE
ON annotations
FOR EACH ROW
EXECUTE FUNCTION bump_annotation_identity_revision();

CREATE OR REPLACE FUNCTION bump_annotation_identity_revision_for_author()
RETURNS TRIGGER
LANGUAGE plpgsql
SET search_path = pg_catalog, public
AS $$
BEGIN
    UPDATE transcripts t
    SET annotation_identity_revision = t.annotation_identity_revision + 1
    WHERE t.id IN (
        SELECT target.id
        FROM annotations a
        CROSS JOIN LATERAL annotation_target_transcript_ids(
            a.owner_id, a.session_id, a.entry_session_id,
            a.target_transcript_id, a.target_association_id) AS target(id)
        WHERE a.owner_id = NEW.id);
    RETURN NEW;
END
$$;

CREATE TRIGGER trg_users_annotation_identity_revision
AFTER UPDATE OF github_username, display_name, avatar_url, is_discoverable
ON users
FOR EACH ROW
WHEN (OLD.github_username IS DISTINCT FROM NEW.github_username
   OR OLD.display_name IS DISTINCT FROM NEW.display_name
   OR OLD.avatar_url IS DISTINCT FROM NEW.avatar_url
   OR OLD.is_discoverable IS DISTINCT FROM NEW.is_discoverable)
EXECUTE FUNCTION bump_annotation_identity_revision_for_author();

CREATE OR REPLACE FUNCTION bump_annotation_identity_revision_for_association()
RETURNS TRIGGER
LANGUAGE plpgsql
SET search_path = pg_catalog, public
AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        UPDATE transcripts t
        SET annotation_identity_revision = t.annotation_identity_revision + 1
        WHERE t.id = NEW.transcript_id;
        RETURN NEW;
    ELSE
        UPDATE transcripts t
        SET annotation_identity_revision = t.annotation_identity_revision + 1
        WHERE t.id = OLD.transcript_id;
        RETURN OLD;
    END IF;
END
$$;

CREATE TRIGGER trg_transcript_associations_annotation_identity_revision
AFTER INSERT OR DELETE
ON transcript_associations
FOR EACH ROW
EXECUTE FUNCTION bump_annotation_identity_revision_for_association();

-- Reverses migration 057: the three triggers, their functions and the
-- predicate helper, then the column. Order matters: triggers first (they
-- reference the functions), then the functions, then the column the
-- functions wrote. Dropping the column drops its nonnegative check with it.
DROP TRIGGER IF EXISTS trg_annotations_annotation_identity_revision ON annotations;
DROP TRIGGER IF EXISTS trg_users_annotation_identity_revision ON users;
DROP TRIGGER IF EXISTS trg_transcript_associations_annotation_identity_revision ON transcript_associations;
DROP FUNCTION IF EXISTS bump_annotation_identity_revision();
DROP FUNCTION IF EXISTS bump_annotation_identity_revision_for_author();
DROP FUNCTION IF EXISTS bump_annotation_identity_revision_for_association();
DROP FUNCTION IF EXISTS annotation_targets_transcript(UUID, TEXT, TEXT, UUID, TEXT, UUID, UUID, TEXT);
ALTER TABLE transcripts DROP COLUMN IF EXISTS annotation_identity_revision;

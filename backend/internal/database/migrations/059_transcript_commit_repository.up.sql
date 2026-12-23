-- The repository a recorded commit belongs to, from the publish payload's
-- gitContext.commits[].repository. NULL when the payload did not name one: the
-- commit then belongs to the transcript's own transcripts.git_remote, so a
-- copy here would be derivable state. A polyrepo host session records the
-- repository each commit changed, which the pull-request matcher reads to
-- decide whether a transcript is a candidate for that repository's pull
-- requests. Nullable with no backfill; existing rows stay NULL.
ALTER TABLE transcript_commits
    ADD COLUMN repository TEXT;

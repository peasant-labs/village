-- Forward-only in any shared environment: use this only on a development
-- database. It discards which repository each recorded commit belonged to.
ALTER TABLE transcript_commits
    DROP COLUMN repository;

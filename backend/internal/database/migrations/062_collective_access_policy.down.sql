-- Reverses migration 062: the three row functions for a query, the three row
-- functions with the suffix _from_facts, then the nine facts. Migration 058's
-- share_opens_to_every_reader, its trigger and its column stay. The binary
-- that calls these functions must be rolled back first.
DROP FUNCTION IF EXISTS collective_allows_read_transcript(pg_catalog.text, pg_catalog.text, pg_catalog.text, pg_catalog.uuid, pg_catalog.uuid);
DROP FUNCTION IF EXISTS collective_allows_pull_transcript(pg_catalog.text, pg_catalog.text, pg_catalog.text, pg_catalog.uuid, pg_catalog.uuid);
DROP FUNCTION IF EXISTS collective_allows_list_transcript_globally(pg_catalog.text, pg_catalog.text, pg_catalog.text, pg_catalog.uuid, pg_catalog.uuid);
DROP FUNCTION IF EXISTS collective_allows_read_transcript_from_facts(pg_catalog.text, pg_catalog.text, pg_catalog.text, pg_catalog.bool);
DROP FUNCTION IF EXISTS collective_allows_pull_transcript_from_facts(pg_catalog.text, pg_catalog.text, pg_catalog.text, pg_catalog.bool);
DROP FUNCTION IF EXISTS collective_allows_list_transcript_globally_from_facts(pg_catalog.text, pg_catalog.text, pg_catalog.text, pg_catalog.bool);
DROP FUNCTION IF EXISTS transcript_is_shared_or_public(pg_catalog.text);
DROP FUNCTION IF EXISTS transcript_is_public(pg_catalog.text);
DROP FUNCTION IF EXISTS transcript_is_shared(pg_catalog.text);
DROP FUNCTION IF EXISTS collective_is_public(pg_catalog.text);
DROP FUNCTION IF EXISTS collective_read_setting_is_contributors(pg_catalog.text);
DROP FUNCTION IF EXISTS collective_read_setting_is_known(pg_catalog.text);
DROP FUNCTION IF EXISTS principal_holds_read_grant(pg_catalog.text);
DROP FUNCTION IF EXISTS principal_is_member(pg_catalog.text);
DROP FUNCTION IF EXISTS principal_owns_collective(pg_catalog.text);

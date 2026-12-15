-- Reverses migration 059: the three functions of the read rule. Migration
-- 058's share_opens_to_every_reader, its trigger and its column stay. The
-- binary that calls these functions must be rolled back first.
DROP FUNCTION IF EXISTS collective_share_reads(pg_catalog.text, pg_catalog.text, pg_catalog.text, pg_catalog.uuid, pg_catalog.uuid);
DROP FUNCTION IF EXISTS collective_share_rule(pg_catalog.text, pg_catalog.text, pg_catalog.text, pg_catalog.bool);
DROP FUNCTION IF EXISTS collective_member_reads(pg_catalog.text, pg_catalog.text);

-- The read rule of a collective, stated once in SQL, in a form that
-- PostgreSQL inlines into each query that calls it. Three functions:
--
--   1. collective_member_reads: the member grant.
--   2. collective_share_rule: the rule of one approved share, as a truth
--      function of its four facts. It reads no table.
--   3. collective_share_reads: the same rule for a query. It takes the fourth
--      fact from the consent record of migration 058
--      (share_opens_to_every_reader). Each query that applies the public grant
--      calls THIS function and no other.
--
-- The Go policy (internal/collectiveaccess) answers the same questions. The
-- fixture internal/collectiveaccess/testdata/collective-read-matrix.yaml holds
-- Go and SQL equal cell by cell. This migration adds no table, column or
-- index: it only states a rule over facts that are already stored
-- (groups.data_access, group_members.role, transcripts.visibility, and the
-- consent record of migration 058). Migration 058 and its function do not
-- change; the rule calls share_opens_to_every_reader as it is.
--
-- Why no function here has a `SET search_path` clause, unlike the other
-- functions of this repository: PostgreSQL does not inline a SQL function that
-- has a SET clause, so the planner would see an opaque call per row and could
-- not use the tests of the read setting, the role and the visibility. Instead
-- every operator and type is written with its pg_catalog schema, and every
-- function with public., so a changed search_path cannot change the meaning.
-- An integration test fails when the plan of a query shows a call of one of
-- these three functions (it is no longer inlined).
--
-- The literal sets ('{member,contributor}', '{members_only,contributors,public}'
-- and '{public,shared}') must follow the contract's sets
-- (schema.AllVillageCollectiveRoles, AllVillageCollectiveDataAccessPolicies and
-- AllVillageTranscriptVisibilities). When the contract adds a value,
-- TestSQLRuleAgreesWithAllowsOverTheContractSets (internal/collectiveaccess)
-- fails until a new migration and the Go policy give the same answer for it.

-- 1. The member grant. read_setting is groups.data_access; member_role is the
--    viewer's own group_members.role, NULL when the viewer has no row or no
--    session.
--      - no row, or a join request ('pending'): false
--      - 'owner': true, whatever the read setting (an owner must reach the
--        settings to repair a value outside the set)
--      - a role outside the set: false
--      - 'member' or 'contributor': true when the read setting is in the set
--    The public grant is not part of this function.
CREATE FUNCTION collective_member_reads(read_setting pg_catalog.text, member_role pg_catalog.text)
RETURNS pg_catalog.bool
LANGUAGE sql IMMUTABLE PARALLEL SAFE
AS $$
  SELECT CASE
    WHEN member_role IS NULL
      OR member_role OPERATOR(pg_catalog.=) 'pending'::pg_catalog.text THEN false
    WHEN member_role OPERATOR(pg_catalog.=) 'owner'::pg_catalog.text THEN true
    WHEN NOT (member_role OPERATOR(pg_catalog.=) ANY ('{member,contributor}'::pg_catalog.text[])) THEN false
    WHEN read_setting OPERATOR(pg_catalog.=) ANY ('{members_only,contributors,public}'::pg_catalog.text[]) THEN true
    ELSE false
  END
$$;

-- 2. The read rule of one approved share, as a truth function of the four
--    facts. It reads no table. transcript_visibility is transcripts.visibility;
--    opens_to_every_reader is the answer of share_opens_to_every_reader for
--    the pair. A NULL fourth fact refuses the consent arm.
--
--    The third branch tests read_setting = 'public' AND opens_to_every_reader.
--    In production the first test is always true when the second is, because
--    the lookup of migration 058 tests the same setting. The test stays ON
--    PURPOSE. It is defence in depth, not a rule of the product: this function
--    is a truth function of its four inputs and does not trust where the
--    fourth one came from.
CREATE FUNCTION collective_share_rule(read_setting pg_catalog.text, member_role pg_catalog.text,
                                      transcript_visibility pg_catalog.text,
                                      opens_to_every_reader pg_catalog.bool)
RETURNS pg_catalog.bool
LANGUAGE sql IMMUTABLE PARALLEL SAFE
AS $$
  SELECT CASE
    WHEN transcript_visibility OPERATOR(pg_catalog.=) ANY ('{public,shared}'::pg_catalog.text[])
         AND public.collective_member_reads(read_setting, member_role) THEN true
    WHEN read_setting OPERATOR(pg_catalog.=) 'public'::pg_catalog.text
         AND transcript_visibility OPERATOR(pg_catalog.=) 'public'::pg_catalog.text THEN true
    WHEN read_setting OPERATOR(pg_catalog.=) 'public'::pg_catalog.text
         AND transcript_visibility OPERATOR(pg_catalog.=) 'shared'::pg_catalog.text
         AND opens_to_every_reader THEN true
    ELSE false
  END
$$;

-- 3. The rule for a query. It passes the consent record of migration 058 as
--    the fourth fact. A call site passes a column, a parameter or a constant
--    for the first three arguments; an expression with a sub-select there
--    stops the inlining at that call site. share_opens_to_every_reader reads
--    two tables, so it stays one call in the plan: the last operand of the
--    last branch, reached only for a shared transcript in a public collective
--    that the member grant refuses.
CREATE FUNCTION collective_share_reads(read_setting pg_catalog.text, member_role pg_catalog.text,
                                       transcript_visibility pg_catalog.text,
                                       arg_transcript_id pg_catalog.uuid, arg_group_id pg_catalog.uuid)
RETURNS pg_catalog.bool
LANGUAGE sql STABLE
AS $$
  SELECT public.collective_share_rule(read_setting, member_role, transcript_visibility,
           public.share_opens_to_every_reader(arg_transcript_id, arg_group_id))
$$;

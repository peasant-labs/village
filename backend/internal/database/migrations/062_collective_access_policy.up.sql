-- TEMPORARY: the fact functions of this file are replaced by village#516. Delete them with it.
-- The bodies of the six collective_allows_* row functions are rewritten by village#516.
-- The collective access policy, stated once in SQL, in a form that PostgreSQL
-- inlines into each query that calls it. The Go package
-- internal/collectiveaccess holds the same policy as one table: each action
-- has a row (its one entry in the table), a row has alternatives, and an
-- alternative is a conjunction of facts. A ROW FUNCTION is the SQL function
-- collective_allows_<action> that states one action's row. This migration
-- writes:
--
--   1. Nine FACTS, each named as its Go fact (collectiveaccess.Fact): a
--      named predicate over one stored attribute. A fact reads no table.
--   2. Three ROW functions as a truth function of their facts, one for each
--      action that a statement asks:
--        collective_allows_read_transcript_from_facts          (read_transcript)
--        collective_allows_pull_transcript_from_facts          (pull_transcript)
--        collective_allows_list_transcript_globally_from_facts (list_transcript_globally)
--      Each has one WHEN for each alternative of its row, in the order of the
--      Go table, and each alternative is a conjunction of fact functions. The
--      consent fact is their fourth argument.
--   3. Three ROW functions for a query: collective_allows_read_transcript,
--      collective_allows_pull_transcript and
--      collective_allows_list_transcript_globally. Each of the three rows
--      takes the consent fact from the record of migration 058
--      (share_opens_to_every_reader, whose name is shipped). Each statement
--      that asks one of the three rows calls its function for a query and no
--      other.
--
-- A statement names its ACTION: it calls one collective_allows_ function and
-- no fact function. The rows of view_collective_page, read_repositories,
-- see_retracted_notice and read_sharing_log have no SQL function: no statement
-- asks them.
--
-- The fixture internal/collectiveaccess/testdata/collective-read-matrix.yaml
-- holds Go and SQL equal cell by cell. This migration adds no table, column or
-- index: it only states a policy over facts that are already stored
-- (groups.data_access, group_members.role, transcripts.visibility, and the
-- consent record of migration 058). Migration 058 and its function do not
-- change; the three functions for a query call share_opens_to_every_reader as
-- it is.
--
-- Why no function here has a `SET search_path` clause, unlike the other
-- functions of this repository: PostgreSQL does not inline a SQL function that
-- has a SET clause, so the planner would see an opaque call per record and
-- could not use the tests of the read setting, the role and the visibility.
-- Instead every operator and type is written with its pg_catalog schema, and
-- every function with public., so a changed search_path cannot change the
-- meaning. Each function is LANGUAGE sql and not STRICT, for the same reason.
-- Integration tests fail when the plan of a query shows a call of one of these
-- functions (it is no longer inlined).
--
-- A fact is never NULL: `CASE WHEN <test> THEN true ELSE false END` gives false
-- for a NULL input (no membership row, no session, no share).
--
-- The literal sets of the facts must follow the contract's sets
-- (schema.AllVillageCollectiveRoles, AllVillageCollectiveDataAccessPolicies and
-- AllVillageTranscriptVisibilities). When the contract adds a value,
-- TestSQLPolicyAgreesWithAllowsOverTheContractSets (internal/collectiveaccess)
-- fails until a new migration and the Go policy give the same answer for it.

-- 1. Facts.

-- principal_owns_collective: the principal is a member with the owner role.
-- member_role is the viewer's own group_members.role, NULL when the viewer has
-- no row or no session.
CREATE FUNCTION principal_owns_collective(member_role pg_catalog.text)
RETURNS pg_catalog.bool
LANGUAGE sql IMMUTABLE PARALLEL SAFE
AS $$
  SELECT CASE WHEN member_role OPERATOR(pg_catalog.=) 'owner'::pg_catalog.text THEN true ELSE false END
$$;

-- principal_is_member: the principal is an accepted member (member, contributor
-- or owner). A join request ('pending') and a role outside the set are not.
-- It reads no setting.
CREATE FUNCTION principal_is_member(member_role pg_catalog.text)
RETURNS pg_catalog.bool
LANGUAGE sql IMMUTABLE PARALLEL SAFE
AS $$
  SELECT CASE WHEN member_role OPERATOR(pg_catalog.=) ANY ('{member,contributor,owner}'::pg_catalog.text[]) THEN true ELSE false END
$$;

-- principal_holds_read_grant: the principal's membership record grants the
-- read of every approved share of the collective, whatever its read setting.
-- Today the stored role 'member' holds the grant: an owner invited the person
-- or gave them the role. The stored role 'contributor' (a person who joined by
-- their own act) does not hold it.
CREATE FUNCTION principal_holds_read_grant(member_role pg_catalog.text)
RETURNS pg_catalog.bool
LANGUAGE sql IMMUTABLE PARALLEL SAFE
AS $$
  SELECT CASE WHEN member_role OPERATOR(pg_catalog.=) 'member'::pg_catalog.text THEN true ELSE false END
$$;

-- collective_read_setting_is_known: the stored read setting (groups.data_access)
-- is a value of the contract's menu. The column has no CHECK.
CREATE FUNCTION collective_read_setting_is_known(read_setting pg_catalog.text)
RETURNS pg_catalog.bool
LANGUAGE sql IMMUTABLE PARALLEL SAFE
AS $$
  SELECT CASE WHEN read_setting OPERATOR(pg_catalog.=) ANY ('{members_only,contributors,public}'::pg_catalog.text[]) THEN true ELSE false END
$$;

-- collective_read_setting_is_contributors: the stored read setting is
-- 'contributors'.
CREATE FUNCTION collective_read_setting_is_contributors(read_setting pg_catalog.text)
RETURNS pg_catalog.bool
LANGUAGE sql IMMUTABLE PARALLEL SAFE
AS $$
  SELECT CASE WHEN read_setting OPERATOR(pg_catalog.=) 'contributors'::pg_catalog.text THEN true ELSE false END
$$;

-- collective_is_public: the stored read setting is 'public'.
CREATE FUNCTION collective_is_public(read_setting pg_catalog.text)
RETURNS pg_catalog.bool
LANGUAGE sql IMMUTABLE PARALLEL SAFE
AS $$
  SELECT CASE WHEN read_setting OPERATOR(pg_catalog.=) 'public'::pg_catalog.text THEN true ELSE false END
$$;

-- transcript_is_shared: the stored visibility (transcripts.visibility) is
-- 'shared'.
CREATE FUNCTION transcript_is_shared(transcript_visibility pg_catalog.text)
RETURNS pg_catalog.bool
LANGUAGE sql IMMUTABLE PARALLEL SAFE
AS $$
  SELECT CASE WHEN transcript_visibility OPERATOR(pg_catalog.=) 'shared'::pg_catalog.text THEN true ELSE false END
$$;

-- transcript_is_public: the stored visibility is 'public'.
CREATE FUNCTION transcript_is_public(transcript_visibility pg_catalog.text)
RETURNS pg_catalog.bool
LANGUAGE sql IMMUTABLE PARALLEL SAFE
AS $$
  SELECT CASE WHEN transcript_visibility OPERATOR(pg_catalog.=) 'public'::pg_catalog.text THEN true ELSE false END
$$;

-- transcript_is_shared_or_public: the stored visibility is 'shared' or
-- 'public'. One fact, so that the read_transcript row does not need two
-- alternatives for each of the two visibilities.
CREATE FUNCTION transcript_is_shared_or_public(transcript_visibility pg_catalog.text)
RETURNS pg_catalog.bool
LANGUAGE sql IMMUTABLE PARALLEL SAFE
AS $$
  SELECT CASE WHEN transcript_visibility OPERATOR(pg_catalog.=) ANY ('{public,shared}'::pg_catalog.text[]) THEN true ELSE false END
$$;

-- 2. Rows.

-- The read_transcript row, as a truth function of its facts. It reads no
-- table. share_has_public_reading_consent is the answer of migration 058's
-- share_opens_to_every_reader for the pair, which already includes "the
-- collective is public now"; the alternative that reads it lists
-- collective_is_public too, and the matrix holds the two equal. A NULL consent
-- refuses that alternative. The argument is referenced one time, so the call
-- of 058 that a query passes for it stays one call.
-- TEMPORARY: the body of this row function is rewritten by village#516.
CREATE FUNCTION collective_allows_read_transcript_from_facts(read_setting pg_catalog.text, member_role pg_catalog.text,
                                                             transcript_visibility pg_catalog.text,
                                                             share_has_public_reading_consent pg_catalog.bool)
RETURNS pg_catalog.bool
LANGUAGE sql IMMUTABLE PARALLEL SAFE
AS $$
  SELECT CASE
    WHEN public.principal_owns_collective(member_role)
         AND public.transcript_is_shared_or_public(transcript_visibility) THEN true
    WHEN public.principal_holds_read_grant(member_role)
         AND public.transcript_is_shared_or_public(transcript_visibility) THEN true
    WHEN public.principal_is_member(member_role)
         AND public.collective_read_setting_is_contributors(read_setting)
         AND public.transcript_is_shared_or_public(transcript_visibility) THEN true
    WHEN public.collective_is_public(read_setting)
         AND public.transcript_is_public(transcript_visibility) THEN true
    WHEN public.collective_is_public(read_setting)
         AND public.transcript_is_shared(transcript_visibility)
         AND share_has_public_reading_consent THEN true
    ELSE false
  END
$$;

-- The pull_transcript row, as a truth function of its facts. The consent
-- argument is referenced one time, as the last operand of the last
-- alternative, so the call of 058 that a query passes for it stays one call,
-- and an owner, a holder of the read grant and a member where contributors
-- read never reach it.
-- TEMPORARY: the body of this row function is rewritten by village#516.
CREATE FUNCTION collective_allows_pull_transcript_from_facts(read_setting pg_catalog.text, member_role pg_catalog.text,
                                                             transcript_visibility pg_catalog.text,
                                                             share_has_public_reading_consent pg_catalog.bool)
RETURNS pg_catalog.bool
LANGUAGE sql IMMUTABLE PARALLEL SAFE
AS $$
  SELECT CASE
    WHEN public.principal_owns_collective(member_role)
         AND public.transcript_is_shared(transcript_visibility) THEN true
    WHEN public.principal_holds_read_grant(member_role)
         AND public.transcript_is_shared(transcript_visibility) THEN true
    WHEN public.principal_is_member(member_role)
         AND public.collective_read_setting_is_contributors(read_setting)
         AND public.transcript_is_shared(transcript_visibility) THEN true
    WHEN public.principal_is_member(member_role)
         AND public.collective_is_public(read_setting)
         AND public.transcript_is_shared(transcript_visibility)
         AND share_has_public_reading_consent THEN true
    ELSE false
  END
$$;

-- The list_transcript_globally row, as a truth function of its facts: whether
-- this collective puts a transcript in the principal's global lists. The same
-- alternatives as the pull_transcript row today.
-- TEMPORARY: the body of this row function is rewritten by village#516.
CREATE FUNCTION collective_allows_list_transcript_globally_from_facts(read_setting pg_catalog.text, member_role pg_catalog.text,
                                                                      transcript_visibility pg_catalog.text,
                                                                      share_has_public_reading_consent pg_catalog.bool)
RETURNS pg_catalog.bool
LANGUAGE sql IMMUTABLE PARALLEL SAFE
AS $$
  SELECT CASE
    WHEN public.principal_owns_collective(member_role)
         AND public.transcript_is_shared(transcript_visibility) THEN true
    WHEN public.principal_holds_read_grant(member_role)
         AND public.transcript_is_shared(transcript_visibility) THEN true
    WHEN public.principal_is_member(member_role)
         AND public.collective_read_setting_is_contributors(read_setting)
         AND public.transcript_is_shared(transcript_visibility) THEN true
    WHEN public.principal_is_member(member_role)
         AND public.collective_is_public(read_setting)
         AND public.transcript_is_shared(transcript_visibility)
         AND share_has_public_reading_consent THEN true
    ELSE false
  END
$$;

-- 3. The rows for a query. Each passes the consent record of migration 058
--    as the consent fact. A call site passes a column, a
--    parameter or a constant for the first three arguments; an expression with
--    a sub-select there stops the inlining at that call site.
--    share_opens_to_every_reader reads two tables, so it stays one call in the
--    plan: the last operand of the last alternative.
-- TEMPORARY: the body of this row function is rewritten by village#516.
CREATE FUNCTION collective_allows_read_transcript(read_setting pg_catalog.text, member_role pg_catalog.text,
                                                  transcript_visibility pg_catalog.text,
                                                  arg_transcript_id pg_catalog.uuid, arg_group_id pg_catalog.uuid)
RETURNS pg_catalog.bool
LANGUAGE sql STABLE
AS $$
  SELECT public.collective_allows_read_transcript_from_facts(read_setting, member_role, transcript_visibility,
           public.share_opens_to_every_reader(arg_transcript_id, arg_group_id))
$$;

-- TEMPORARY: the body of this row function is rewritten by village#516.
CREATE FUNCTION collective_allows_pull_transcript(read_setting pg_catalog.text, member_role pg_catalog.text,
                                                  transcript_visibility pg_catalog.text,
                                                  arg_transcript_id pg_catalog.uuid, arg_group_id pg_catalog.uuid)
RETURNS pg_catalog.bool
LANGUAGE sql STABLE
AS $$
  SELECT public.collective_allows_pull_transcript_from_facts(read_setting, member_role, transcript_visibility,
           public.share_opens_to_every_reader(arg_transcript_id, arg_group_id))
$$;

-- TEMPORARY: the body of this row function is rewritten by village#516.
CREATE FUNCTION collective_allows_list_transcript_globally(read_setting pg_catalog.text, member_role pg_catalog.text,
                                                           transcript_visibility pg_catalog.text,
                                                           arg_transcript_id pg_catalog.uuid, arg_group_id pg_catalog.uuid)
RETURNS pg_catalog.bool
LANGUAGE sql STABLE
AS $$
  SELECT public.collective_allows_list_transcript_globally_from_facts(read_setting, member_role, transcript_visibility,
           public.share_opens_to_every_reader(arg_transcript_id, arg_group_id))
$$;

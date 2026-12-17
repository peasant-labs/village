//go:build integration

package handler

// The plan test of the collective policy for the statements that Go builds.
// Each entry of policy_statements in testdata/typed-access-files.yaml is planned
// here on a migrated database: the census and its sample with the text of
// their package constants, and the flat list with each text that
// buildTranscriptListQuery returns for a signed-in viewer, with no filter and
// with each filter. No function of migration 059 (row or fact) may show as a
// call in a plan. A read_transcript statement keeps the call of
// share_opens_to_every_reader; a list_transcript_globally statement does not
// have it. The SQL statements of the query files have the same test
// in the generated package (TestPolicyStatementsInlineTheirRows).
//
// Each text is PREPAREd as the code builds it, so a call of a function that
// does not resolve with the real column types of the statement fails here.
//
// Exit: when the consent becomes a column and no statement calls the function
// of migration 058, delete this test, policy_statements and its check.

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/peasant-labs/village/backend/internal/collectiveaccess"
	"github.com/peasant-labs/village/backend/internal/database"
	"github.com/peasant-labs/village/backend/internal/database/queryplan"
	"github.com/peasant-labs/village/backend/internal/sessionorigin"
)

// goBuiltListFilters are the query parameters of GET /api/v1/transcripts that
// change the built text, one at a time, plus the two filters that are not
// query parameters (the owner filter and the origin scope).
var goBuiltListFilters = []string{"", "q", "provider", "project", "repo", "tags", "sort", "owner-filter", "origin-scope"}

// goBuiltPolicyTexts returns each text that the declaration of one entry of
// policy_statements gives. A new entry needs a case here.
func goBuiltPolicyTexts(t *testing.T, declaration string) map[string]string {
	t.Helper()
	switch declaration {
	case "pagedReadCensusQuery":
		return map[string]string{declaration: pagedReadCensusQuery}
	case "pagedReadSampleQuery":
		return map[string]string{declaration: pagedReadSampleQuery}
	case "buildTranscriptListQuery":
		texts := map[string]string{}
		viewer := &AuthUser{ID: uuid.MustParse("00000000-0000-0000-0000-000000000001"), Username: "plan-viewer"}
		for _, filter := range goBuiltListFilters {
			in := transcriptListQueryInput{Viewer: viewer, Query: url.Values{}, Paging: transcriptListPage{page: 1, perPage: 20}}
			switch filter {
			case "":
			case "owner-filter":
				in.OwnerFilter = ownerFilter{Active: true, OwnerIDs: []pgtype.UUID{viewer.PgID()}}
			case "origin-scope":
				in.OriginScoped, in.RequestedOrigin = true, sessionorigin.Agent
			case "tags":
				in.Query.Set("tags", "a,b")
			default:
				in.Query.Set(filter, "x")
			}
			built := buildTranscriptListQuery(in)
			label := declaration + "/" + filter
			if filter == "" {
				label = declaration + "/no-filter"
			}
			texts[label+"/count"] = built.countQuery
			texts[label+"/agent-count"] = built.agentCountQuery
			texts[label+"/page"] = built.selectQuery
		}
		return texts
	default:
		t.Fatalf("policy_statements lists %s, and the plan test has no text for it; add a case to goBuiltPolicyTexts", declaration)
		return nil
	}
}

func TestGoBuiltPolicyStatementsInlineTheirRows(t *testing.T) {
	fixture := loadTypedAccessFixture(t)
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("set TEST_DATABASE_URL to plan the Go-built statements of the collective access policy")
	}
	ctx := context.Background()
	poolConfig, err := database.PoolConfig(databaseURL)
	if err != nil {
		t.Fatalf("build the pool config: %v", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		t.Fatalf("reach the test database: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := database.RunMigrations(pool); err != nil {
		t.Fatalf("run migrations: %v", err)
	}
	start := time.Now()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // the transaction only plans
	if _, err := tx.Exec(ctx, `SET LOCAL plan_cache_mode = force_generic_plan`); err != nil {
		t.Fatal(err)
	}

	planned := 0
	for _, statement := range fixture.PolicyStatements {
		for label, text := range goBuiltPolicyTexts(t, statement.Declaration) {
			plan, err := queryplan.ExplainGeneric(ctx, tx, fmt.Sprintf("go_policy_%d", planned), text, nil)
			if err != nil {
				t.Fatalf("plan %s: %v", label, err)
			}
			planned++
			for _, fn := range policyFunctionNames {
				if strings.Contains(plan, fn+"(") {
					t.Errorf("the plan of %s calls %s instead of inlining it. Pass a column, a parameter or a constant for each argument (no sub-select), "+
						"and keep the functions of migration 059 free of a SET clause:\n%s", label, fn, plan)
				}
			}
			hasConsent := strings.Contains(plan, consentLookupName+"(")
			if want := statement.Action.Action == collectiveaccess.ActionReadTranscript; hasConsent != want {
				t.Errorf("the plan of %s (action %s) shows the call of %s = %v, want %v: only the read_transcript row reads the consent record:\n%s",
					label, statement.Action, consentLookupName, hasConsent, want, plan)
			}
		}
	}

	// Control: a function with a SET clause is never inlined, so its call must
	// show.
	if _, err := tx.Exec(ctx, `CREATE FUNCTION pinned_go_plan_probe(read_setting text, member_role text)
		RETURNS boolean LANGUAGE sql IMMUTABLE SET search_path = pg_catalog, public
		AS $$ SELECT collective_allows_list_transcript_globally(read_setting, member_role, 'shared') $$`); err != nil {
		t.Fatalf("create the pinned probe function: %v", err)
	}
	probe, err := queryplan.ExplainGeneric(ctx, tx, "go_policy_probe",
		`SELECT g.id FROM groups g LEFT JOIN group_members gm ON gm.group_id = g.id AND gm.user_id = $1::uuid WHERE pinned_go_plan_probe(g.data_access, gm.role)`, nil)
	if err != nil {
		t.Fatalf("plan the probe: %v", err)
	}
	if !strings.Contains(probe, "pinned_go_plan_probe(") {
		t.Fatalf("the plan inlined a function with a SET clause, so this test cannot see a call:\n%s", probe)
	}
	t.Logf("planned %d Go-built texts and the control in %s", planned, time.Since(start))
}

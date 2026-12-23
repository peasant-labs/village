// Package queryplan reads PostgreSQL query plans for the tests that hold the
// functions of the collective access policy (migration 059) inlined, and reads
// statement text for the tests that tie a statement's own visibility filter to
// its row (visibility_filter.go). It is test support that no production code
// imports (TestNoProductionFileImportsQueryPlan holds that): it lives outside
// a _test.go file only so that the tests of three packages (database, its
// generated package and handler) share one reader.
package queryplan

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Explain returns the verbose plan of one statement, with the arguments given.
func Explain(ctx context.Context, tx pgx.Tx, statement string, args ...any) (string, error) {
	rows, err := tx.Query(ctx, "EXPLAIN (VERBOSE, COSTS OFF) "+statement, args...)
	if err != nil {
		return "", fmt.Errorf("explain the statement: %w", err)
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return "", fmt.Errorf("read the plan: %w", err)
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("read the plan: %w", err)
	}
	return b.String(), nil
}

// ExplainGeneric prepares one statement under the name handle and returns its
// generic plan, with NULL for each parameter. The caller sets
// plan_cache_mode = force_generic_plan on the transaction first, so that a
// parameter stays a parameter and no branch is folded away. paramTypes gives
// the type of each parameter, in order, when PostgreSQL cannot infer one.
func ExplainGeneric(ctx context.Context, tx pgx.Tx, handle, statement string, paramTypes []string) (string, error) {
	header := handle
	if len(paramTypes) > 0 {
		header += "(" + strings.Join(paramTypes, ", ") + ")"
	}
	if _, err := tx.Exec(ctx, "PREPARE "+header+" AS "+statement); err != nil {
		return "", fmt.Errorf("prepare the statement: %w; when PostgreSQL cannot infer a parameter type, give the types", err)
	}
	var count int
	if err := tx.QueryRow(ctx, `SELECT coalesce(cardinality(parameter_types), 0) FROM pg_prepared_statements WHERE name = $1`, handle).Scan(&count); err != nil {
		return "", fmt.Errorf("read the parameters of the prepared statement: %w", err)
	}
	execute := "EXECUTE " + handle
	if count > 0 {
		execute += "(" + strings.TrimSuffix(strings.Repeat("NULL, ", count), ", ") + ")"
	}
	return Explain(ctx, tx, execute)
}

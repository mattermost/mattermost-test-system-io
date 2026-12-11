//go:build e2e
// +build e2e

package kpie2e

import (
	"slices"
	"strings"
	"testing"

	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

func TestMigration000039_UpDownAndNoConcurrentOrTestCasesIndex(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())
	ctx := t.Context()

	upSQL := testenv.ReadMigration(t, "000039_kpi_e2e_lanes.up.sql")
	downSQL := testenv.ReadMigration(t, "000039_kpi_e2e_lanes.down.sql")
	if strings.Contains(strings.ToUpper(upSQL), "CONCURRENTLY") ||
		strings.Contains(strings.ToUpper(downSQL), "CONCURRENTLY") {
		t.Fatal("000039 migration must not contain CREATE/DROP INDEX CONCURRENTLY")
	}

	snapshotTableIndexes := func() []string {
		t.Helper()
		rows, qErr := env.Pool.Query(ctx, `
			SELECT tablename || '|' || indexname || '|' || indexdef
			  FROM pg_indexes
			 WHERE schemaname = 'public'
			   AND tablename IN ('test_cases', 'suites')
			 ORDER BY tablename, indexname
		`)
		if qErr != nil {
			t.Fatalf("query pg_indexes: %v", qErr)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var entry string
			if scanErr := rows.Scan(&entry); scanErr != nil {
				t.Fatalf("scan pg_indexes: %v", scanErr)
			}
			out = append(out, entry)
		}
		if rErr := rows.Err(); rErr != nil {
			t.Fatalf("rows pg_indexes: %v", rErr)
		}
		return out
	}

	// Verify all 21 default E2E lanes are seeded.
	var seededCount int
	if err := env.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM kpi_e2e_lanes WHERE enabled = true`).Scan(&seededCount); err != nil {
		t.Fatalf("count kpi_e2e_lanes: %v", err)
	}
	if seededCount != 21 {
		t.Fatalf("seeded kpi_e2e_lanes count = %d, want 21", seededCount)
	}

	assertObjects := func(wantPresent bool) {
		t.Helper()
		for _, obj := range []string{
			"public.kpi_e2e_lanes",
			"public.kpi_e2e_lanes_repo_lower_idx",
			"public.kpi_group_rollups_rerun_idx",
			"public.kpi_group_rollups_pr_red_idx",
			"public.kpi_group_signature_rollups_sig_date_idx",
		} {
			var reg *string
			if err := env.Pool.QueryRow(ctx, `SELECT to_regclass($1)`, obj).Scan(&reg); err != nil {
				t.Fatalf("to_regclass(%s): %v", obj, err)
			}
			if wantPresent && reg == nil {
				t.Fatalf("expected %s to exist", obj)
			}
			if !wantPresent && reg != nil {
				t.Fatalf("expected %s to be dropped, got %s", obj, *reg)
			}
		}
	}

	assertObjects(true)

	env.MustExec(t, downSQL)
	assertObjects(false)
	indexesBefore := snapshotTableIndexes()

	env.MustExec(t, upSQL)
	assertObjects(true)
	indexesAfter := snapshotTableIndexes()
	if !slices.Equal(indexesBefore, indexesAfter) {
		t.Fatalf("000039 changed test_cases/suites indexes:\nbefore=%v\nafter=%v", indexesBefore, indexesAfter)
	}
}

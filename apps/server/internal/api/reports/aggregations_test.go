package reports

import (
	"strings"
	"testing"
)

func TestBuildGroupedRunsQueries_SelectsWholeRunsOnFilter(t *testing.T) {
	for _, status := range []string{runStatusPassed, runStatusFailed} {
		t.Run(status, func(t *testing.T) {
			countSQL, listSQL, countArgs, listArgs := buildGroupedRunsQueries(
				25, 0, RepositoryFilter("mattermost/mattermost"), BranchFilter(""), RunFilterParams{Status: status},
			)
			if len(countArgs) != 1 || len(listArgs) != 3 {
				t.Fatalf("unexpected arg counts: count=%v list=%v", countArgs, listArgs)
			}
			if !strings.Contains(countSQL, "matched_runs") || !strings.Contains(countSQL, "GROUP BY br.run_key") || !strings.Contains(countSQL, "HAVING") {
				t.Fatalf("expected run-level matched_runs GROUP BY/HAVING in countSQL:\n%s", countSQL)
			}
			if status == runStatusPassed && !strings.Contains(countSQL, "NOT BOOL_OR(") {
				t.Fatalf("expected NOT BOOL_OR in status=passed HAVING:\n%s", countSQL)
			}
			if status == runStatusFailed && !strings.Contains(countSQL, "BOOL_OR(") {
				t.Fatalf("expected BOOL_OR in status=failed HAVING:\n%s", countSQL)
			}
			if !strings.Contains(listSQL, "JOIN paged p ON p.run_key = br.run_key") {
				t.Fatalf("expected listSQL to reload all sibling base_runs groups for paged run_keys:\n%s", listSQL)
			}
			baseSection := strings.Split(listSQL, "matched_runs AS")[0]
			if strings.Contains(baseSection, "is_red") || strings.Contains(baseSection, "failed_cases") {
				t.Fatalf("status predicate must not filter base_runs before grouping:\n%s", baseSection)
			}
		})
	}
}

func TestBuildGroupedRunsQueries_UnfilteredUsesDirectQuery(t *testing.T) {
	countSQL, listSQL, countArgs, listArgs := buildGroupedRunsQueries(
		50, 10, RepositoryFilter("mattermost/mattermost"), BranchFilter(""), RunFilterParams{},
	)
	if len(countArgs) != 1 || len(listArgs) != 3 {
		t.Fatalf("unexpected arg counts: count=%v list=%v", countArgs, listArgs)
	}
	if strings.Contains(countSQL, "matched_runs") || strings.Contains(listSQL, "matched_runs") {
		t.Fatalf("unfiltered query should not build matched_runs CTE:\ncount:\n%s\nlist:\n%s", countSQL, listSQL)
	}
}

package reports

import (
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

const (
	maxRunLaneLen     = 256
	maxRunPlatformLen = 64
)

// RunFilterParams holds allowlisted run filters for /api/v1/reports/grouped and /reports.
type RunFilterParams struct {
	Event    string
	Status   string
	Cause    string
	Lane     string
	Platform string
	Window   string
	Settled  bool
	E2ELanes []string
}

// ParseRunFilterParams parses and validates event, status, cause, and lane against allowlists.
// Unknown values safely fall back to empty string (no errors/500s).
func ParseRunFilterParams(q url.Values) RunFilterParams {
	f, _ := ParseRunFilterParamsWithNotices(q)
	return f
}

// ParseRunFilterParamsWithNotices parses event, status, cause, and lane against allowlists,
// returning safe fallback values alongside descriptive notices for unrecognized inputs.
func ParseRunFilterParamsWithNotices(q url.Values) (RunFilterParams, []string) {
	if q == nil {
		return RunFilterParams{}, nil
	}
	var notices []string
	rawEvent := strings.TrimSpace(q.Get("event"))
	event := normalizeEventFilter(rawEvent)
	if rawEvent != "" && event == "" {
		kpi.AppendNoticeUnique(&notices, fmt.Sprintf("invalid event %q; cleared", rawEvent))
	}
	rawStatus := strings.TrimSpace(q.Get("status"))
	status := normalizeStatusFilter(rawStatus)
	if rawStatus != "" && status == "" {
		kpi.AppendNoticeUnique(&notices, fmt.Sprintf("invalid status %q; cleared", rawStatus))
	}
	rawCause := strings.TrimSpace(q.Get("cause"))
	cause := normalizeCauseFilter(rawCause)
	if rawCause != "" && cause == "" {
		kpi.AppendNoticeUnique(&notices, fmt.Sprintf("invalid cause %q; cleared", rawCause))
	}
	lane := normalizeLaneFilter(q.Get("lane"), &notices)
	platform := normalizePlatformFilter(q.Get("platform"), &notices)
	rawWindow := strings.TrimSpace(q.Get("window"))
	window := normalizeWindowFilter(rawWindow)
	if rawWindow != "" && window == "" {
		kpi.AppendNoticeUnique(&notices, fmt.Sprintf("invalid window %q; cleared", rawWindow))
	}
	rawSettled := strings.TrimSpace(q.Get("settled"))
	settled, settledOK := normalizeBoolFilter(rawSettled)
	if rawSettled != "" && !settledOK {
		kpi.AppendNoticeUnique(&notices, fmt.Sprintf("invalid settled %q; cleared", rawSettled))
	}
	return RunFilterParams{
		Event:    event,
		Status:   status,
		Cause:    cause,
		Lane:     lane,
		Platform: platform,
		Window:   window,
		Settled:  settled,
	}, notices
}

const (
	runStatusFailed     = "failed"
	runStatusPassed     = "passed"
	runStatusFlaky      = "flaky"
	runStatusInProgress = "in_progress"
)

func normalizeEventFilter(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "pr", "pull_request", "pull_request_target", "merge_group":
		return RunStagePR
	case RunStageMain, "master":
		return RunStageMain
	case "release", "nightly", "manual", "other":
		return v
	default:
		return ""
	}
}

func normalizeStatusFilter(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case runStatusFailed, runStatusPassed, runStatusFlaky, runStatusInProgress:
		return v
	default:
		return ""
	}
}

func normalizeCauseFilter(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case kpi.CauseFlakyRerun, kpi.ReasonWentGreenOnRerun:
		return kpi.CauseFlakyRerun
	case kpi.CauseSharedOrMain, kpi.ReasonFailingElsewhere:
		return kpi.CauseSharedOrMain
	case kpi.CausePRSpecific, kpi.ReasonOther:
		return kpi.CausePRSpecific
	default:
		return ""
	}
}

func normalizeLaneFilter(raw string, notices *[]string) string {
	val := strings.TrimSpace(raw)
	if val == "" {
		return ""
	}
	if !utf8.ValidString(val) || kpi.HasASCIIControlChar(val) {
		kpi.AppendNoticeUnique(notices, "invalid lane parameter; cleared")
		return ""
	}
	if utf8.RuneCountInString(val) > maxRunLaneLen {
		kpi.AppendNoticeUnique(notices, fmt.Sprintf("lane exceeds %d characters; cleared", maxRunLaneLen))
		return ""
	}
	return val
}

func normalizePlatformFilter(raw string, notices *[]string) string {
	val := strings.TrimSpace(raw)
	if val == "" {
		return ""
	}
	if !utf8.ValidString(val) || kpi.HasASCIIControlChar(val) {
		kpi.AppendNoticeUnique(notices, "invalid platform parameter; cleared")
		return ""
	}
	if utf8.RuneCountInString(val) > maxRunPlatformLen {
		kpi.AppendNoticeUnique(notices, fmt.Sprintf("platform exceeds %d characters; cleared", maxRunPlatformLen))
		return ""
	}
	low := strings.ToLower(val)
	if low == "all" {
		return ""
	}
	return low
}

func normalizeWindowFilter(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	if _, ok := kpi.WindowDays(v); ok {
		return v
	}
	return ""
}

func normalizeBoolFilter(raw string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return false, true
	case "1", "true", "yes":
		return true, true
	case "0", "false", "no":
		return false, true
	default:
		return false, false
	}
}

// Active reports whether any of event, status, cause, lane, platform, window, or settled filters are set.
func (f RunFilterParams) Active() bool {
	return f.Event != "" || f.Status != "" || f.Cause != "" || f.Lane != "" || strings.TrimSpace(f.Platform) != "" || f.Window != "" || f.Settled
}

func sqlColAccessor(alias string) func(string) string {
	return func(name string) string {
		if alias == "" {
			return name
		}
		return alias + "." + name
	}
}

func inProgressSQLExpr(col func(string) string) string {
	return fmt.Sprintf(`(
		COALESCE(%s->>'status' = 'in_progress', false)
		OR (%s IS NULL AND (
			%s = 'in_progress'
			OR EXISTS (
				SELECT 1 FROM orchestration_runs o
				 WHERE o.repository = %s AND o.commit_sha = %s
				   AND o.gh_run_id = %s AND o.name = %s
				   AND o.gh_run_attempt = %s AND o.status = 'in_progress'
			)
		))
	)`, col("orchestration_json"), col("orchestration_json"), col("status"),
		col("repository"), col("commit_sha"), col("gh_run_id"), col("name"), col("gh_run_attempt"))
}

func effectiveReportPlatformExpr(col func(string) string) string {
	return fmt.Sprintf("lower(COALESCE(NULLIF(r.platform, ''), NULLIF(%s, ''), ''))", col("platform"))
}

func platformMatchSQLExpr(col func(string) string, platPH string) string {
	return fmt.Sprintf(`(
		EXISTS (
			SELECT 1 FROM reports r
			 WHERE r.report_group_id = %s
			   AND %s = %s
		)
		OR (
			NOT EXISTS (SELECT 1 FROM reports r WHERE r.report_group_id = %s)
			AND lower(COALESCE(%s, '')) = %s
		)
	)`, col("id"), effectiveReportPlatformExpr(col), platPH, col("id"), col("platform"), platPH)
}

func failedSQLExpr(col func(string) string, platPH string) string {
	inProgressExpr := inProgressSQLExpr(col)
	rollupCurrent := fmt.Sprintf(`(%s IS NOT NULL AND %s >= %s)`,
		col("kpi_rollups_refreshed_at"), col("kpi_rollups_version"), col("kpi_summary_version"))
	if platPH != "" {
		effPlat := effectiveReportPlatformExpr(col)
		rollupCurrentPlat := fmt.Sprintf(`(%s AND EXISTS (
			SELECT 1 FROM kpi_group_rollups gr
			 WHERE gr.report_group_id = %s
			   AND gr.is_all_platforms = false
			   AND lower(gr.platform) = %s
		))`, rollupCurrent, col("id"), platPH)
		rollupMissingOrStale := fmt.Sprintf(`(%s IS NULL OR %s < %s OR NOT EXISTS (
			SELECT 1 FROM kpi_group_rollups gr
			 WHERE gr.report_group_id = %s
			   AND gr.is_all_platforms = false
			   AND lower(gr.platform) = %s
		))`, col("kpi_rollups_refreshed_at"), col("kpi_rollups_version"), col("kpi_summary_version"), col("id"), platPH)
		singlePlatformGroup := fmt.Sprintf(`NOT EXISTS (
			SELECT 1 FROM reports r
			 WHERE r.report_group_id = %s
			   AND %s <> %s
		)`, col("id"), effPlat, platPH)

		return fmt.Sprintf(`(
			%s
			AND NOT (%s)
			AND (
				(
					%s
					AND (
						EXISTS (
							SELECT 1 FROM kpi_group_rollups gr
							 WHERE gr.report_group_id = %s
							   AND gr.is_all_platforms = false
							   AND lower(gr.platform) = %s
							   AND gr.is_red = true
						)
						OR (%s AND %s = 'incomplete')
					)
				)
				OR (
					%s
					AND (
						(
							%s
							AND (
								%s = 'incomplete'
								OR COALESCE(%s->>'status' = 'timed_out', false)
								OR COALESCE((%s->'counts'->>'abandoned')::int, 0) > 0
								OR COALESCE((%s->'counts'->>'completed_fail')::int, 0) > 0
							)
						)
						OR (
							EXISTS (SELECT 1 FROM reports r WHERE r.report_group_id = %s)
							AND EXISTS (
								SELECT 1 FROM reports r
								 WHERE r.report_group_id = %s
								   AND %s = %s
								   AND r.failed_cases > 0
							)
						)
						OR (
							NOT EXISTS (SELECT 1 FROM reports r WHERE r.report_group_id = %s)
							AND COALESCE((%s->>'failed')::int, (%s->>'Failed')::int, 0) > 0
						)
					)
				)
			)
		)`, platformMatchSQLExpr(col, platPH), inProgressExpr,
			rollupCurrentPlat, col("id"), platPH, singlePlatformGroup, col("status"),
			rollupMissingOrStale,
			singlePlatformGroup, col("status"), col("orchestration_json"),
			col("orchestration_json"), col("orchestration_json"),
			col("id"), col("id"), effPlat, platPH,
			col("id"), col("test_stats_json"), col("test_stats_json"))
	}

	rollupMissingOrStale := fmt.Sprintf(`(%s IS NULL OR %s < %s OR NOT EXISTS (
		SELECT 1 FROM kpi_group_rollups gr
		 WHERE gr.report_group_id = %s
		   AND gr.is_all_platforms = true
	))`, col("kpi_rollups_refreshed_at"), col("kpi_rollups_version"), col("kpi_summary_version"), col("id"))

	return fmt.Sprintf(`(
		NOT (%s)
		AND (
			%s = 'incomplete'
			OR COALESCE(%s->>'status' = 'timed_out', false)
			OR COALESCE((%s->'counts'->>'abandoned')::int, 0) > 0
			OR COALESCE((%s->'counts'->>'completed_fail')::int, 0) > 0
			OR (
				%s
				AND EXISTS (
					SELECT 1 FROM kpi_group_rollups gr
					 WHERE gr.report_group_id = %s
					   AND gr.is_all_platforms = true
					   AND gr.is_red = true
				)
			)
			OR (
				%s
				AND (
					COALESCE((%s->>'failed')::int, (%s->>'Failed')::int, 0) > 0
					OR (%s IS NULL AND EXISTS (
						SELECT 1 FROM reports r WHERE r.report_group_id = %s AND r.failed_cases > 0
					))
				)
			)
		)
	)`, inProgressExpr, col("status"), col("orchestration_json"),
		col("orchestration_json"), col("orchestration_json"),
		rollupCurrent, col("id"),
		rollupMissingOrStale,
		col("test_stats_json"), col("test_stats_json"),
		col("test_stats_json"), col("id"))
}

func flakySQLExpr(col func(string) string, platPH string) string {
	if platPH != "" {
		effPlat := effectiveReportPlatformExpr(col)
		rollupCurrent := fmt.Sprintf(`(%s IS NOT NULL AND %s >= %s)`,
			col("kpi_rollups_refreshed_at"), col("kpi_rollups_version"), col("kpi_summary_version"))
		return fmt.Sprintf(`(
			%s
			AND (
				(
					%s
					AND EXISTS (
						SELECT 1 FROM kpi_group_rollups gr
						 WHERE gr.report_group_id = %s
						   AND gr.is_all_platforms = false
						   AND lower(gr.platform) = %s
					)
					AND EXISTS (
						SELECT 1 FROM kpi_group_rollups gr
						 WHERE gr.report_group_id = %s
						   AND gr.is_all_platforms = false
						   AND lower(gr.platform) = %s
						   AND gr.tests_flaky > 0
					)
				)
				OR (
					(
						%s IS NULL OR %s < %s OR NOT EXISTS (
							SELECT 1 FROM kpi_group_rollups gr
							 WHERE gr.report_group_id = %s
							   AND gr.is_all_platforms = false
							   AND lower(gr.platform) = %s
						)
					)
					AND (
						(
							EXISTS (SELECT 1 FROM reports r WHERE r.report_group_id = %s)
							AND EXISTS (
								SELECT 1 FROM reports r
								 WHERE r.report_group_id = %s
								   AND %s = %s
								   AND r.flaky_cases > 0
							)
						)
						OR (
							NOT EXISTS (SELECT 1 FROM reports r WHERE r.report_group_id = %s)
							AND (
								COALESCE((%s->>'flaky')::int, (%s->>'Flaky')::int, 0) > 0
								OR COALESCE((%s->'tests'->>'flaky')::int, 0) > 0
							)
						)
					)
				)
			)
		)`, platformMatchSQLExpr(col, platPH),
			rollupCurrent, col("id"), platPH, col("id"), platPH,
			col("kpi_rollups_refreshed_at"), col("kpi_rollups_version"), col("kpi_summary_version"), col("id"), platPH,
			col("id"), col("id"), effPlat, platPH,
			col("id"), col("test_stats_json"), col("test_stats_json"), col("orchestration_json"))
	}
	return fmt.Sprintf(`(
		COALESCE((%s->>'flaky')::int, (%s->>'Flaky')::int, 0) > 0
		OR COALESCE((%s->'tests'->>'flaky')::int, 0) > 0
		OR (%s IS NULL AND EXISTS (
			SELECT 1 FROM reports r WHERE r.report_group_id = %s AND r.flaky_cases > 0
		))
	)`, col("test_stats_json"), col("test_stats_json"), col("orchestration_json"), col("test_stats_json"), col("id"))
}

func (f RunFilterParams) causeSettledSQLExpr(args *[]any, col func(string) string, platPH string) string {
	var extra strings.Builder
	if f.Settled {
		cutoffPH := fmt.Sprintf("$%d", len(*args)+1)
		*args = append(*args, kpi.SettledFalseRedCutoff(time.Now().UTC()))
		fmt.Fprintf(&extra, " AND gr.group_created_at < %s", cutoffPH)
	}
	if f.Cause != "" {
		if pred := kpi.CauseSQLPredicate("gr", f.Cause); pred != "" {
			fmt.Fprintf(&extra, " AND %s", pred)
		}
	}
	extra.WriteString(kpi.AppendE2ELanesSQL(args, "gr", f.E2ELanes))
	platformScope := "gr.is_all_platforms = true"
	if platPH != "" {
		platformScope = "gr.is_all_platforms = false AND lower(gr.platform) = " + platPH
	}
	return fmt.Sprintf(`EXISTS (
		SELECT 1 FROM kpi_group_rollups gr
		 WHERE gr.report_group_id = %s
		   AND %s
		   AND gr.gh_pr_number IS NOT NULL
		   AND gr.gh_pr_number > 0
		   AND gr.is_red = true%s
	)`, col("id"), platformScope, extra.String())
}

// AppendSQL appends parameterized SQL predicates for event, status, cause, lane, and platform on report_groups.
func (f RunFilterParams) AppendSQL(b *strings.Builder, args *[]any, alias string) {
	col := sqlColAccessor(alias)

	if f.Event != "" {
		ph := fmt.Sprintf("$%d", len(*args)+1)
		*args = append(*args, f.Event)
		fmt.Fprintf(b, " AND %s = %s", col("stage"), ph)
	}

	if f.Lane != "" {
		ph := fmt.Sprintf("$%d", len(*args)+1)
		*args = append(*args, f.Lane)
		fmt.Fprintf(b, " AND %s = %s", col("name"), ph)
	}

	platPH := ""
	if plat := strings.ToLower(strings.TrimSpace(f.Platform)); plat != "" {
		platPH = fmt.Sprintf("$%d", len(*args)+1)
		*args = append(*args, plat)
		b.WriteString(" AND " + platformMatchSQLExpr(col, platPH))
	}

	inProgressExpr := inProgressSQLExpr(col)
	failedExpr := failedSQLExpr(col, platPH)

	switch f.Status {
	case runStatusInProgress:
		b.WriteString(" AND " + inProgressExpr)
	case runStatusFailed:
		b.WriteString(" AND " + failedExpr)
	case runStatusFlaky:
		fmt.Fprintf(b, " AND NOT %s AND NOT %s AND %s", inProgressExpr, failedExpr, flakySQLExpr(col, platPH))
	case runStatusPassed:
		fmt.Fprintf(b, " AND NOT %s AND NOT %s", inProgressExpr, failedExpr)
	}

	if f.Window != "" {
		if days, ok := kpi.WindowDays(f.Window); ok {
			curFrom, curTo, _, _ := kpi.WindowBounds(time.Now().UTC(), days)
			fromPH := fmt.Sprintf("$%d", len(*args)+1)
			toPH := fmt.Sprintf("$%d", len(*args)+2)
			*args = append(*args, curFrom, curTo)
			fmt.Fprintf(b, " AND (%s AT TIME ZONE 'UTC')::date >= %s AND (%s AT TIME ZONE 'UTC')::date <= %s",
				col("created_at"), fromPH, col("created_at"), toPH)
		}
	}

	if f.Settled || f.Cause != "" {
		b.WriteString(" AND " + f.causeSettledSQLExpr(args, col, platPH))
	}
}

// AppendHavingSQL appends run-level HAVING predicates over grouped report_groups rows
// so filters select whole runs without dropping sibling groups from merged run totals.
func (f RunFilterParams) AppendHavingSQL(b *strings.Builder, args *[]any, alias string) {
	col := sqlColAccessor(alias)
	var conds []string

	if f.Event != "" {
		ph := fmt.Sprintf("$%d", len(*args)+1)
		*args = append(*args, f.Event)
		conds = append(conds, fmt.Sprintf("BOOL_OR(%s = %s)", col("stage"), ph))
	}

	if f.Lane != "" {
		ph := fmt.Sprintf("$%d", len(*args)+1)
		*args = append(*args, f.Lane)
		conds = append(conds, fmt.Sprintf("BOOL_OR(%s = %s)", col("name"), ph))
	}

	platPH := ""
	if plat := strings.ToLower(strings.TrimSpace(f.Platform)); plat != "" {
		platPH = fmt.Sprintf("$%d", len(*args)+1)
		*args = append(*args, plat)
		conds = append(conds, fmt.Sprintf("BOOL_OR(%s)", platformMatchSQLExpr(col, platPH)))
	}

	inProgressExpr := inProgressSQLExpr(col)
	if platPH != "" {
		inProgressExpr = fmt.Sprintf("(%s AND %s)", platformMatchSQLExpr(col, platPH), inProgressExpr)
	}
	failedExpr := failedSQLExpr(col, platPH)

	switch f.Status {
	case runStatusInProgress:
		conds = append(conds, fmt.Sprintf("BOOL_OR(%s)", inProgressExpr))
	case runStatusFailed:
		conds = append(conds, fmt.Sprintf("BOOL_OR(%s)", failedExpr))
	case runStatusFlaky:
		conds = append(conds, fmt.Sprintf("(NOT BOOL_OR(%s) AND NOT BOOL_OR(%s) AND BOOL_OR(%s))",
			inProgressExpr, failedExpr, flakySQLExpr(col, platPH)))
	case runStatusPassed:
		conds = append(conds, fmt.Sprintf("(NOT BOOL_OR(%s) AND NOT BOOL_OR(%s))",
			inProgressExpr, failedExpr))
	}

	if f.Window != "" {
		if days, ok := kpi.WindowDays(f.Window); ok {
			curFrom, curTo, _, _ := kpi.WindowBounds(time.Now().UTC(), days)
			fromPH := fmt.Sprintf("$%d", len(*args)+1)
			toPH := fmt.Sprintf("$%d", len(*args)+2)
			*args = append(*args, curFrom, curTo)
			conds = append(conds, fmt.Sprintf("BOOL_OR((%s AT TIME ZONE 'UTC')::date >= %s AND (%s AT TIME ZONE 'UTC')::date <= %s)",
				col("created_at"), fromPH, col("created_at"), toPH))
		}
	}

	if f.Settled || f.Cause != "" {
		conds = append(conds, fmt.Sprintf("BOOL_OR(%s)", f.causeSettledSQLExpr(args, col, platPH)))
	}

	if len(conds) > 0 {
		b.WriteString("\n\t\t\t HAVING ")
		b.WriteString(strings.Join(conds, "\n\t\t\t    AND "))
	}
}

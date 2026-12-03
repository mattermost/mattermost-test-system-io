package reports

import (
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

const maxRunLaneLen = 256

// RunFilterParams holds allowlisted run filters for /api/v1/reports/grouped and /reports.
type RunFilterParams struct {
	Event    string
	Status   string
	Cause    string
	Lane     string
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
		Event:   event,
		Status:  status,
		Cause:   cause,
		Lane:    lane,
		Window:  window,
		Settled: settled,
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

// Active reports whether any of event, status, cause, lane, window, or settled filters are set.
func (f RunFilterParams) Active() bool {
	return f.Event != "" || f.Status != "" || f.Cause != "" || f.Lane != "" || f.Window != "" || f.Settled
}

// AppendSQL appends parameterized SQL predicates for event, status, cause, and lane on report_groups.
func (f RunFilterParams) AppendSQL(b *strings.Builder, args *[]any, alias string) {
	col := func(name string) string {
		if alias == "" {
			return name
		}
		return alias + "." + name
	}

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

	inProgressExpr := fmt.Sprintf(`(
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

	failedExpr := fmt.Sprintf(`(
		NOT (%s)
		AND (
			%s = 'incomplete'
			OR COALESCE(%s->>'status' = 'timed_out', false)
			OR COALESCE((%s->'counts'->>'abandoned')::int, 0) > 0
			OR COALESCE((%s->'counts'->>'completed_fail')::int, 0) > 0
			OR EXISTS (
				SELECT 1 FROM kpi_group_rollups gr
				 WHERE gr.report_group_id = %s
				   AND gr.is_all_platforms = true
				   AND gr.is_red = true
			)
			OR (
				NOT EXISTS (
					SELECT 1 FROM kpi_group_rollups gr
					 WHERE gr.report_group_id = %s
					   AND gr.is_all_platforms = true
				)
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
		col("id"), col("id"),
		col("test_stats_json"), col("test_stats_json"),
		col("test_stats_json"), col("id"))

	switch f.Status {
	case runStatusInProgress:
		b.WriteString(" AND " + inProgressExpr)
	case runStatusFailed:
		b.WriteString(" AND " + failedExpr)
	case runStatusFlaky:
		fmt.Fprintf(b, ` AND NOT %s AND NOT %s AND (
			COALESCE((%s->>'flaky')::int, (%s->>'Flaky')::int, 0) > 0
			OR COALESCE((%s->'tests'->>'flaky')::int, 0) > 0
			OR (%s IS NULL AND EXISTS (
				SELECT 1 FROM reports r WHERE r.report_group_id = %s AND r.flaky_cases > 0
			))
		)`, inProgressExpr, failedExpr,
			col("test_stats_json"), col("test_stats_json"), col("orchestration_json"), col("test_stats_json"), col("id"))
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
		fmt.Fprintf(b, ` AND EXISTS (
			SELECT 1 FROM kpi_group_rollups gr
			 WHERE gr.report_group_id = %s
			   AND gr.is_all_platforms = true
			   AND gr.gh_pr_number IS NOT NULL
			   AND gr.gh_pr_number > 0
			   AND gr.is_red = true%s
		)`, col("id"), extra.String())
	}
}

// Package teststatus defines the canonical test attempt classification,
// per-test verdict rollup, per-spec verdict rollup, and pass-rate rules
// shared across ingest, orchestration, reports, and SSR pages.
//
// It intentionally depends only on the Go standard library so any internal
// package can import it without introducing dependency cycles.
package teststatus

import "fmt"

// Rule selects which read-time test status and pass-rate semantics are applied
// across pass-rate denominators, orchestration attempt rollups, consolidated
// title rollups, and SSR/API views (write-time shard ingest stays on RuleShared).
type Rule string

const (
	// RuleLegacy preserves the pre-SEC-11512 read-time behavior.
	RuleLegacy Rule = "legacy"
	// RuleShared applies the unified SEC-11512 status and pass-rate rules.
	RuleShared Rule = "shared"
)

// ParseRule parses a TSIO_STATUS_RULE value, rejecting unknown values.
func ParseRule(raw string) (Rule, error) {
	switch Rule(raw) {
	case RuleLegacy, RuleShared:
		return Rule(raw), nil
	default:
		return "", fmt.Errorf("invalid status rule %q (want legacy|shared)", raw)
	}
}

// NormalizeRule resolves an unset or empty Rule to RuleLegacy.
func NormalizeRule(r Rule) Rule {
	if r == RuleShared {
		return RuleShared
	}
	return RuleLegacy
}

// Canonical attempt and verdict status strings.
const (
	Passed      = "passed"
	Failed      = "failed"
	Skipped     = "skipped"
	Flaky       = "flaky"
	TimedOut    = "timedOut"
	Interrupted = "interrupted"
	Pending     = "pending"
)

// AttemptClass is the coarse classification of a single attempt status.
type AttemptClass int

const (
	// ClassFail covers failed, timedOut, interrupted, unknown, and any unrecognized non-blank status.
	ClassFail AttemptClass = iota
	// ClassPass covers passed and flaky.
	ClassPass
	// ClassSkip covers skipped, pending, and a blank status.
	ClassSkip
)

// ClassifyAttempt maps a single attempt status string to ClassPass, ClassSkip,
// or ClassFail (fail-closed for unrecognized non-blank values; a blank status is skipped).
func ClassifyAttempt(status string) AttemptClass {
	switch status {
	case Passed, Flaky:
		return ClassPass
	case Skipped, Pending, "":
		return ClassSkip
	default:
		return ClassFail
	}
}

// IsPass reports whether status classifies as passing (passed or flaky).
func IsPass(status string) bool {
	return ClassifyAttempt(status) == ClassPass
}

// IsSkip reports whether status classifies as skipped (skipped, pending, or blank).
func IsSkip(status string) bool {
	return ClassifyAttempt(status) == ClassSkip
}

// IsFail reports whether status classifies as failing.
func IsFail(status string) bool {
	return ClassifyAttempt(status) == ClassFail
}

// TestVerdict computes the canonical verdict for one test's retry chain.
// Returns "" when attempts is empty (missing attempts are not counted).
func TestVerdict(attempts []string, frameworkFlaky bool) string {
	if len(attempts) == 0 {
		return ""
	}
	var anyPass, anyFail, anyFlaky bool
	for _, s := range attempts {
		if s == Flaky {
			anyFlaky = true
		}
		switch ClassifyAttempt(s) {
		case ClassPass:
			anyPass = true
		case ClassFail:
			anyFail = true
		case ClassSkip:
		}
	}
	if (anyPass && anyFail) || (frameworkFlaky && anyPass) || anyFlaky {
		return Flaky
	}
	if anyFail {
		return Failed
	}
	if anyPass {
		return Passed
	}
	return Skipped
}

// PassRate computes (passed + flaky) * 100 / (passed + flaky + failed),
// excluding skipped tests from the denominator. Returns (0, false) when
// there are no passing, flaky, or failing tests.
func PassRate(passed, failed, flaky int) (float64, bool) {
	pass := passed + flaky
	denom := pass + failed
	if denom <= 0 {
		return 0, false
	}
	return float64(pass*100) / float64(denom), true
}

// PassRatePercent returns the integer pass rate percentage (0..100) using
// (passed + flaky) * 100 / (passed + flaky + failed), or -1 when the
// denominator is zero or negative.
func PassRatePercent(passed, failed, flaky int) int {
	pass := passed + flaky
	denom := pass + failed
	if denom <= 0 {
		return -1
	}
	return (pass * 100) / denom
}

// CombineProjectVerdicts folds independent per-project verdicts for the same
// full_title without letting a pass in one project mask a failure in another.
func CombineProjectVerdicts(projects []string, verdictOf func(string) string) string {
	var anyPass, anyFail, anyFlaky, anySkip bool
	for _, p := range projects {
		switch verdictOf(p) {
		case Failed:
			anyFail = true
		case Flaky:
			anyFlaky = true
		case Passed:
			anyPass = true
		case Skipped:
			anySkip = true
		}
	}
	switch {
	case anyFail:
		return Failed
	case anyFlaky:
		return Flaky
	case anyPass:
		return Passed
	case anySkip:
		return Skipped
	default:
		return ""
	}
}

// OrchestrationTestCountsCTE returns the `<prefix>_per_test` and `<prefix>_agg`
// SQL CTE definitions for aggregating attempts (`a`) into per-test verdicts,
// grouped by `run_id`. Using one shared helper across orchestration/status,
// reports, and status-shadow keeps legacy and shared queries in lockstep.
func OrchestrationTestCountsCTE(prefix, fromClause, wherePredicate string, rule Rule) string {
	if NormalizeRule(rule) == RuleShared {
		return fmt.Sprintf(`
		%s_per_test AS (
			SELECT
				a.run_id,
				a.dispatch_unit_id,
				tc->>'full_title' AS full_title,
				tsio_test_verdict(ARRAY_AGG(tc->>'status')) AS verdict
			  %s
			 CROSS JOIN LATERAL jsonb_array_elements(a.test_cases) AS tc
			 WHERE %s
			   AND a.test_cases IS NOT NULL
			   AND jsonb_typeof(a.test_cases) = 'array'
			   AND BTRIM(COALESCE(tc->>'full_title', ''), E' \t\n\r\u000b\f\u0085\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000') <> ''
			 GROUP BY a.run_id, a.dispatch_unit_id, tc->>'full_title'
		),
		%s_agg AS (
			SELECT
				run_id,
				COUNT(*) FILTER (WHERE verdict = 'passed') AS passed,
				COUNT(*) FILTER (WHERE verdict = 'failed') AS failed,
				COUNT(*) FILTER (WHERE verdict = 'flaky') AS flaky,
				COUNT(*) FILTER (WHERE verdict = 'skipped') AS skipped,
				COUNT(*) FILTER (WHERE verdict IS NOT NULL) AS total
			  FROM %s_per_test
			 GROUP BY run_id
		)`, prefix, fromClause, wherePredicate, prefix, prefix)
	}
	return fmt.Sprintf(`
		%s_per_test AS (
			SELECT
				a.run_id,
				a.dispatch_unit_id,
				tc->>'full_title' AS full_title,
				COALESCE(BOOL_OR(tc->>'status' IN ('passed', 'flaky')), false) AS ever_passed,
				COALESCE(BOOL_OR(tc->>'status' IN ('failed', 'timedOut', 'interrupted')), false) AS ever_failed,
				COALESCE(BOOL_OR(tc->>'status' = 'skipped'), false) AS ever_skipped
			  %s
			 CROSS JOIN LATERAL jsonb_array_elements(a.test_cases) AS tc
			 WHERE %s
			   AND a.test_cases IS NOT NULL
			   AND jsonb_typeof(a.test_cases) = 'array'
			   AND COALESCE(tc->>'full_title', '') <> ''
			 GROUP BY a.run_id, a.dispatch_unit_id, tc->>'full_title'
		),
		%s_agg AS (
			SELECT
				run_id,
				COUNT(*) FILTER (WHERE ever_passed AND NOT ever_failed) AS passed,
				COUNT(*) FILTER (WHERE ever_failed AND NOT ever_passed) AS failed,
				COUNT(*) FILTER (WHERE ever_passed AND ever_failed) AS flaky,
				COUNT(*) FILTER (WHERE ever_skipped AND NOT ever_passed AND NOT ever_failed) AS skipped,
				COUNT(*) AS total
			  FROM %s_per_test
			 GROUP BY run_id
		)`, prefix, fromClause, wherePredicate, prefix, prefix)
}

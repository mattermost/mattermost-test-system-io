package reports

import (
	"regexp"
	"strings"

	"github.com/google/uuid"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/teststatus"
)

// retestLabelRE matches shard labels that are retest workers (Playwright
// "retest-…", Cypress "run-failed-tests"). Same idea as retestNamePattern.
var retestLabelRE = regexp.MustCompile(`(?i)retest|run[-_ ]?failed`)

// titleCase is one attempt of a title across shards for consolidated rollup.
type titleCase struct {
	ReportID   uuid.UUID
	ShardLabel string
	Project    string
	Status     string
}

func isRetestShardLabel(shardLabel string) bool {
	return retestLabelRE.MatchString(strings.TrimSpace(shardLabel))
}

func statusIsPass(s string, rule teststatus.Rule) bool {
	if teststatus.NormalizeRule(rule) == teststatus.RuleShared {
		return teststatus.IsPass(s)
	}
	return s == teststatus.Passed || s == teststatus.Flaky
}

func statusIsFail(s string, rule teststatus.Rule) bool {
	if teststatus.NormalizeRule(rule) == teststatus.RuleShared {
		return teststatus.IsFail(s)
	}
	return s == teststatus.Failed || s == teststatus.TimedOut
}

// rollupAttemptStatuses collapses attempts that share a report (in-shard retries).
func rollupAttemptStatuses(statuses []string, rule teststatus.Rule) string {
	if teststatus.NormalizeRule(rule) == teststatus.RuleShared {
		return teststatus.TestVerdict(statuses, false)
	}
	var hasPass, hasFail, hasSkip bool
	for _, s := range statuses {
		switch {
		case statusIsPass(s, rule):
			hasPass = true
		case statusIsFail(s, rule):
			hasFail = true
		case s == teststatus.Skipped:
			hasSkip = true
		}
	}
	if hasPass && hasFail {
		return teststatus.Flaky
	}
	if hasFail {
		return teststatus.Failed
	}
	if hasPass {
		for _, s := range statuses {
			if s == teststatus.Flaky {
				return teststatus.Flaky
			}
		}
		return teststatus.Passed
	}
	if hasSkip {
		return teststatus.Skipped
	}
	return teststatus.Passed
}

// specAttempt is one stored attempt of a spec in a suite, in ordinal order.
type specAttempt struct {
	Status string
	Retry  int
}

// suiteSpecOK is whether a spec's attempts in one suite ended well enough to
// show as passed, flaky or skipped: its final attempt passed or was skipped,
// or the retries leading to it roll up to flaky. A Playwright test.fail() test
// that passed and then failed on retry is flaky there, as countStatuses counts
// it, though its final attempt failed. Only the final attempt's own retry chain
// (retry counts rising up to it) counts: another Playwright project, or a
// retest upload, starts again at retry 0, and its pass is not this failure's
// retry.
func suiteSpecOK(attempts []specAttempt, rule teststatus.Rule) bool {
	if len(attempts) == 0 {
		return false
	}
	final := attempts[len(attempts)-1]
	shared := teststatus.NormalizeRule(rule) == teststatus.RuleShared
	if shared {
		if teststatus.IsPass(final.Status) || teststatus.IsSkip(final.Status) {
			return true
		}
		// Interrupted / timedOut / unknown retries are not treated as test.fail() flaky.
		if final.Status != teststatus.Failed {
			return false
		}
	} else if statusIsPass(final.Status, rule) || final.Status == teststatus.Skipped {
		return true
	}
	start := len(attempts) - 1
	for start > 0 && attempts[start-1].Retry < attempts[start].Retry {
		start--
	}
	chain := make([]string, 0, len(attempts)-start)
	for _, a := range attempts[start:] {
		chain = append(chain, a.Status)
	}
	return rollupAttemptStatuses(chain, rule) == teststatus.Flaky
}

// rollupTitleStatus is the consolidated verdict for one unique test title.
//
// Rules:
//  1. Collapse attempts inside each (report, project) pair (retries → flaky),
//     then fold independent project verdicts within the report with failure
//     precedence so a pass in one project never masks a failure in another.
//  2. Among primary (non-retest) shards: pass on one platform + fail on
//     another is failed — not flaky (ios vs android, linux vs macos).
//  3. A primary failure recovered by a retest shard is flaky (web
//     Playwright/Cypress retest survivors, including Cypress's generic
//     "run-failed-tests" job name).
func rollupTitleStatus(cases []titleCase, rule teststatus.Rule) string {
	if len(cases) == 0 {
		return teststatus.Passed
	}
	shared := teststatus.NormalizeRule(rule) == teststatus.RuleShared

	type reportGroup struct {
		shardLabel   string
		byProject    map[string][]string
		projectOrder []string
	}
	byReport := make(map[uuid.UUID]*reportGroup)
	order := make([]uuid.UUID, 0)
	for _, c := range cases {
		rg, ok := byReport[c.ReportID]
		if !ok {
			rg = &reportGroup{
				shardLabel: c.ShardLabel,
				byProject:  make(map[string][]string, 1),
			}
			byReport[c.ReportID] = rg
			order = append(order, c.ReportID)
		}
		if _, exists := rg.byProject[c.Project]; !exists {
			rg.projectOrder = append(rg.projectOrder, c.Project)
		}
		rg.byProject[c.Project] = append(rg.byProject[c.Project], c.Status)
	}

	var primaryFail, primaryPass, primaryFlaky, primarySkip bool
	var retestPass, retestFail bool
	primaryCount := 0

	for _, id := range order {
		rg := byReport[id]
		out := combineProjectVerdicts(rg.projectOrder, func(p string) string {
			return rollupAttemptStatuses(rg.byProject[p], rule)
		})
		if isRetestShardLabel(rg.shardLabel) {
			switch {
			case statusIsPass(out, rule):
				retestPass = true
			case statusIsFail(out, rule):
				retestFail = true
			}
			continue
		}
		primaryCount++
		switch out {
		case teststatus.Flaky:
			primaryFlaky = true
		case teststatus.Passed:
			primaryPass = true
		case teststatus.Skipped:
			primarySkip = true
		case teststatus.Failed, teststatus.TimedOut:
			primaryFail = true
		default:
			if shared {
				primaryFail = true
			}
		}
	}

	// Peer-platform divergence: one primary shard failed while another
	// primary passed/flaky (ios vs android). Retest recovery only applies
	// when there is no surviving peer-platform success alongside a failure.
	if primaryFail {
		if primaryCount > 1 && (primaryPass || primaryFlaky) {
			return teststatus.Failed
		}
		if retestPass {
			return teststatus.Flaky
		}
		return teststatus.Failed
	}
	if retestFail && !retestPass {
		return teststatus.Failed
	}
	if primaryFlaky {
		return teststatus.Flaky
	}
	if primaryPass || retestPass {
		return teststatus.Passed
	}
	if primarySkip {
		return teststatus.Skipped
	}
	return teststatus.Passed
}

func combineProjectVerdicts(projects []string, verdictOf func(string) string) string {
	var anyPass, anyFail, anyFlaky, anySkip bool
	for _, p := range projects {
		switch verdictOf(p) {
		case teststatus.Failed:
			anyFail = true
		case teststatus.Flaky:
			anyFlaky = true
		case teststatus.Passed:
			anyPass = true
		case teststatus.Skipped:
			anySkip = true
		}
	}
	switch {
	case anyFail:
		return teststatus.Failed
	case anyFlaky:
		return teststatus.Flaky
	case anyPass:
		return teststatus.Passed
	case anySkip:
		return teststatus.Skipped
	default:
		return ""
	}
}

package kpi

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// GradeStatus represents the canonical server-side health classification for a KPI value.
type GradeStatus string

// Canonical GradeStatus literals aligned with the KPI trend-first design spec.
const (
	GradeOnTrack       GradeStatus = "on_track"
	GradeAtRisk        GradeStatus = "at_risk"
	GradeOffTrack      GradeStatus = "off_track"
	GradeNotApplicable GradeStatus = "not_applicable"
)

const (
	// DefaultMinSampleSize is the minimum sample count required before grading or comparing a KPI.
	DefaultMinSampleSize = 5

	relativeAtRiskTolerance     = 0.10 + 1e-9
	gradeLabelOnTrack           = "On track"
	gradeLabelAtRisk            = "At risk"
	gradeLabelOffTrack          = "Off track"
	gradeGapWithinTarget        = "Within target"
	gradeGapWithinTargetAtLimit = "Within target · at limit"
)

// GradeResult captures the evaluated health status, human label, gap summary, and inputs.
type GradeResult struct {
	Status    GradeStatus `json:"status"`
	Label     string      `json:"label"`
	GapText   string      `json:"gap_text"`
	Value     *float64    `json:"value"`
	Target    float64     `json:"target"`
	Direction string      `json:"direction"`
}

// GradeWithCounts evaluates a KPI measurement using integer counts so GapText is
// expressed in unambiguous counts (never ambiguous percentage points) and enforces
// MIN_SAMPLE (5) on both current and previous periods.
func GradeWithCounts(
	metric string,
	value *float64,
	target TargetSpec,
	numer int,
	denom int,
	sampleSize int,
	previousValue *float64,
	prevSampleSize int,
	minSampleOverride int,
	naReason string,
) GradeResult {
	base := GradeResult{
		Target:    target.Threshold,
		Direction: target.Direction,
	}

	if value == nil || math.IsNaN(*value) || math.IsInf(*value, 0) {
		base.Status = GradeNotApplicable
		base.Label = nonEmptyOr(naReason, "Not tracked")
		return base
	}

	v := *value
	base.Value = &v

	if sampleSize <= 0 {
		base.Status = GradeNotApplicable
		base.Label = nonEmptyOr(naReason, "Not tracked")
		return base
	}

	minSample := max(DefaultMinSampleSize, max(target.MinSampleSize, minSampleOverride))
	if minSample > 0 && sampleSize < minSample {
		base.Status = GradeNotApplicable
		base.Label = nonEmptyOr(naReason, "Too few runs")
		return base
	}

	hasPrev := previousValue != nil && !math.IsNaN(*previousValue) && !math.IsInf(*previousValue, 0)
	if hasPrev && prevSampleSize > 0 && prevSampleSize < minSample {
		hasPrev = false
	}

	switch target.Direction {
	case DirectionGTE:
		if v >= target.Threshold {
			if hasPrev && v < *previousValue && !valuesEqualAtDisplayPrecision(metric, v, *previousValue) {
				base.Status = GradeAtRisk
				base.Label = gradeLabelAtRisk
			} else {
				base.Status = GradeOnTrack
				base.Label = gradeLabelOnTrack
			}
			base.GapText = formatCountGap(metric, v, target, numer, denom, true)
			return base
		}
		gap := target.Threshold - v
		if isWithinRelativeTolerance(gap, target.Threshold) {
			base.Status = GradeAtRisk
			base.Label = gradeLabelAtRisk
		} else {
			base.Status = GradeOffTrack
			base.Label = gradeLabelOffTrack
		}
		base.GapText = formatCountGap(metric, v, target, numer, denom, false)
		return base

	case DirectionLTE:
		if v <= target.Threshold {
			if hasPrev && v > *previousValue && !valuesEqualAtDisplayPrecision(metric, v, *previousValue) {
				base.Status = GradeAtRisk
				base.Label = gradeLabelAtRisk
			} else {
				base.Status = GradeOnTrack
				base.Label = gradeLabelOnTrack
			}
			base.GapText = formatCountGap(metric, v, target, numer, denom, true)
			return base
		}
		gap := v - target.Threshold
		if isWithinRelativeTolerance(gap, target.Threshold) {
			base.Status = GradeAtRisk
			base.Label = gradeLabelAtRisk
		} else {
			base.Status = GradeOffTrack
			base.Label = gradeLabelOffTrack
		}
		base.GapText = formatCountGap(metric, v, target, numer, denom, false)
		return base

	default:
		base.Status = GradeNotApplicable
		base.Label = nonEmptyOr(naReason, "Not tracked")
		return base
	}
}

func formatCountGap(metric string, val float64, target TargetSpec, numer, denom int, meets bool) string {
	switch metric {
	case MetricMainPassRate:
		if denom <= 0 {
			return gradeGapWithinTarget
		}
		req := int(math.Ceil((target.Threshold / 100.0) * float64(denom)))
		if meets {
			spare := max(0, numer-req)
			return fmt.Sprintf("Within target · %s %s to spare", formatIntComma(spare), pluralWord(spare, "run", "runs"))
		}
		needed := max(1, req-numer)
		return fmt.Sprintf("%s more green %s needed (%s of %s)",
			formatIntComma(needed), pluralWord(needed, "run", "runs"), formatIntComma(req), formatIntComma(denom))

	case MetricFirstTryTestRate:
		if denom <= 0 {
			return gradeGapWithinTarget
		}
		req := int(math.Ceil((target.Threshold / 100.0) * float64(denom)))
		if meets {
			return gradeGapWithinTarget
		}
		needed := max(1, req-numer)
		return fmt.Sprintf("%s more first-try %s needed",
			formatIntComma(needed), pluralWord(needed, "pass", "passes"))

	case MetricFlakyTestRate:
		if denom <= 0 {
			return gradeGapWithinTarget
		}
		limit := int(math.Floor((target.Threshold / 100.0) * float64(denom)))
		if meets {
			below := max(0, limit-numer)
			if below == 0 {
				// limit floors to 0 on small samples; zero flaky tests is not "at limit".
				if numer == 0 {
					return gradeGapWithinTarget
				}
				return gradeGapWithinTargetAtLimit
			}
			return fmt.Sprintf("Within target · %s %s below limit",
				formatIntComma(below), pluralWord(below, "test", "tests"))
		}
		over := max(1, numer-limit)
		return fmt.Sprintf("%s %s over the limit (limit is %s of %s)",
			formatIntComma(over), pluralWord(over, "test", "tests"), formatIntComma(limit), formatIntComma(denom))

	case MetricPRFalseRedRate:
		if denom <= 0 {
			return gradeGapWithinTarget
		}
		limit := int(math.Floor((target.Threshold / 100.0) * float64(denom)))
		if meets {
			spare := max(0, limit-numer)
			if spare == 0 {
				// limit floors to 0 on small samples; zero false reds is not "at limit".
				if numer == 0 {
					return gradeGapWithinTarget
				}
				return gradeGapWithinTargetAtLimit
			}
			return fmt.Sprintf("Within target · %s %s to spare",
				formatIntComma(spare), pluralWord(spare, "false red", "false reds"))
		}
		over := max(1, numer-limit)
		return fmt.Sprintf("%s %s over the limit (limit is %s of %s)",
			formatIntComma(over), pluralWord(over, "false red", "false reds"), formatIntComma(limit), formatIntComma(denom))

	case MetricPRRunTimeP50Ms:
		if meets {
			diffMs := int64(math.Round(target.Threshold - val))
			if diffMs <= 0 {
				return gradeGapWithinTarget
			}
			return formatDurationShort(diffMs) + " under target"
		}
		diffMs := int64(math.Round(val - target.Threshold))
		if diffMs <= 0 {
			diffMs = 1
		}
		return formatDurationShort(diffMs) + " over target"

	default:
		if meets {
			return gradeGapWithinTarget
		}
		gap := math.Abs(val - target.Threshold)
		if target.Direction == DirectionGTE {
			return formatGap(gap, target.Unit, "below target")
		}
		return formatGap(gap, target.Unit, "above target")
	}
}

func pluralWord(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}

func formatIntComma(n int) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.Itoa(n)
	if len(s) <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}
	var out strings.Builder
	rem := len(s) % 3
	if rem > 0 {
		out.WriteString(s[:rem])
	}
	for i := rem; i < len(s); i += 3 {
		if out.Len() > 0 {
			out.WriteByte(',')
		}
		out.WriteString(s[i : i+3])
	}
	if neg {
		return "-" + out.String()
	}
	return out.String()
}

func isWithinRelativeTolerance(gap, threshold float64) bool {
	if threshold <= 0 {
		return false
	}
	return (gap / threshold) <= relativeAtRiskTolerance
}

func formatGap(gap float64, unit, suffix string) string {
	switch unit {
	case UnitMs:
		ms := int64(math.Round(gap))
		if gap > 0 && ms == 0 {
			ms = 1
		}
		return formatDurationShort(ms) + " " + suffix
	default:
		if gap > 0 && gap < 0.05 {
			return "<0.1% " + suffix
		}
		rounded := math.Round(gap)
		if math.Abs(gap-rounded) < 0.05 {
			return fmt.Sprintf("%.0f%% %s", rounded, suffix)
		}
		return fmt.Sprintf("%.1f%% %s", gap, suffix)
	}
}

func formatDurationShort(ms int64) string {
	if ms < 0 {
		ms = -ms
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	totalSec := (ms + 500) / 1000
	hours := totalSec / 3600
	mins := (totalSec % 3600) / 60
	secs := totalSec % 60
	switch {
	case hours > 0 && mins > 0:
		return fmt.Sprintf("%dh %dm", hours, mins)
	case hours > 0:
		return fmt.Sprintf("%dh", hours)
	case mins > 0 && secs > 0:
		return fmt.Sprintf("%dm %ds", mins, secs)
	case mins > 0:
		return fmt.Sprintf("%dm", mins)
	default:
		return fmt.Sprintf("%ds", secs)
	}
}

func nonEmptyOr(s, fallback string) string {
	if trimmed := strings.TrimSpace(s); trimmed != "" {
		return trimmed
	}
	return fallback
}

func valuesEqualAtDisplayPrecision(metric string, a, b float64) bool {
	return FormatMetricValue(metric, &a) == FormatMetricValue(metric, &b)
}

// DirectionLabelWithSamples suppresses direction labels when either current or previous
// sample size is below DefaultMinSampleSize (5).
func DirectionLabelWithSamples(metric string, cur *float64, curSample int, prior *float64, priorSample int) string {
	if cur == nil || curSample < DefaultMinSampleSize || prior == nil || priorSample < DefaultMinSampleSize {
		return ""
	}
	c, p := *cur, *prior
	if math.IsNaN(c) || math.IsNaN(p) || math.IsInf(c, 0) || math.IsInf(p, 0) {
		return ""
	}
	const eps = 1e-6
	if math.Abs(c-p) <= eps || valuesEqualAtDisplayPrecision(metric, c, p) {
		return "Steady"
	}
	switch metric {
	case MetricPRRunTimeP50Ms:
		if c < p {
			return "Faster"
		}
		return "Slower"
	case MetricPRFalseRedRate, MetricFlakyTestRate:
		if c < p {
			return "Improving"
		}
		return "Worsening"
	default: // MetricMainPassRate, MetricFirstTryTestRate
		if c > p {
			return "Improving"
		}
		return "Worsening"
	}
}

// FormatMetricValue formats a KPI metric value cleanly using real units (never percentage-point deltas).
func FormatMetricValue(metric string, val *float64) string {
	if val == nil || math.IsNaN(*val) || math.IsInf(*val, 0) {
		return "N/A"
	}
	v := *val
	if metric == MetricPRRunTimeP50Ms {
		return formatDurationShort(int64(math.Round(v)))
	}
	rounded := math.Round(v)
	if math.Abs(v-rounded) < 0.05 {
		return fmt.Sprintf("%.0f%%", rounded)
	}
	return fmt.Sprintf("%.1f%%", v)
}

// FormatComparisonTextWithSamples formats period-over-period values without repeating the current
// value on missing prior data and suppressing comparisons when either period has < 5 samples.
func FormatComparisonTextWithSamples(metric string, cur *float64, curSample int, prior *float64, priorSample int) string {
	if cur == nil || math.IsNaN(*cur) || math.IsInf(*cur, 0) || curSample <= 0 {
		return "No data in window"
	}
	if curSample < DefaultMinSampleSize {
		return "Too few samples to compare"
	}
	if prior == nil || math.IsNaN(*prior) || math.IsInf(*prior, 0) || priorSample <= 0 {
		return "No prior period data"
	}
	if priorSample < DefaultMinSampleSize {
		return "Too few samples to compare"
	}
	return FormatMetricValue(metric, prior) + " → " + FormatMetricValue(metric, cur)
}

// FormatFractionText formats a percentage paired with its exact integer fraction, e.g. "60% (6 of 10 runs)".
func FormatFractionText(num, denom int, noun string) string {
	if denom <= 0 {
		return "No " + noun
	}
	pct := float64(num) * 100.0 / float64(denom)
	return fmt.Sprintf("%s (%s of %s %s)", FormatMetricValue(MetricMainPassRate, &pct), formatIntComma(num), formatIntComma(denom), noun)
}

package kpi

import (
	"math"
	"testing"
)

func floatPtr(v float64) *float64 { return &v }

func TestGrade_PrototypeSection23Examples(t *testing.T) {
	targets := DefaultTargets()

	tests := []struct {
		name        string
		metric      string
		val         *float64
		prev        *float64
		numer       int
		denom       int
		sampleSize  int
		minOverride int
		naReason    string
		wantStatus  GradeStatus
		wantLabel   string
		wantGap     string
	}{
		{
			name:       "main_pass_rate_68_vs_95_off_track",
			metric:     MetricMainPassRate,
			val:        floatPtr(68.0),
			numer:      19,
			denom:      28,
			sampleSize: 28,
			wantStatus: GradeOffTrack,
			wantLabel:  "Off track",
			wantGap:    "8 more green runs needed (27 of 28)",
		},
		{
			name:       "first_try_tests_97_vs_99_at_risk",
			metric:     MetricFirstTryTestRate,
			val:        floatPtr(97.0),
			numer:      970,
			denom:      1000,
			sampleSize: 1000,
			wantStatus: GradeAtRisk,
			wantLabel:  "At risk",
			wantGap:    "20 more first-try passes needed",
		},
		{
			name:       "first_try_tests_92_5_vs_99_at_risk",
			metric:     MetricFirstTryTestRate,
			val:        floatPtr(92.5),
			numer:      322,
			denom:      348,
			sampleSize: 348,
			wantStatus: GradeAtRisk,
			wantLabel:  "At risk",
			wantGap:    "23 more first-try passes needed",
		},
		{
			name:       "pr_false_red_3_6_vs_5_on_track",
			metric:     MetricPRFalseRedRate,
			val:        floatPtr(3.6),
			numer:      2,
			denom:      55,
			sampleSize: 55,
			wantStatus: GradeOnTrack,
			wantLabel:  gradeLabelOnTrack,
			wantGap:    gradeGapWithinTargetAtLimit,
		},
		{
			name:       "pr_false_red_7_1_vs_5_off_track_relative_42pct",
			metric:     MetricPRFalseRedRate,
			val:        floatPtr(7.1),
			numer:      1,
			denom:      14,
			sampleSize: 14,
			wantStatus: GradeOffTrack,
			wantLabel:  gradeLabelOffTrack,
			wantGap:    "1 false red over the limit (limit is 0 of 14)",
		},
		{
			name:       "flaky_rate_1_3_vs_1_5_on_track",
			metric:     MetricFlakyTestRate,
			val:        floatPtr(1.3),
			prev:       floatPtr(1.6),
			numer:      30,
			denom:      2311,
			sampleSize: 2311,
			wantStatus: GradeOnTrack,
			wantLabel:  gradeLabelOnTrack,
			wantGap:    "Within target · 4 tests below limit",
		},
		{
			name:       "flaky_rate_1_0_vs_1_5_worsening_at_risk",
			metric:     MetricFlakyTestRate,
			val:        floatPtr(1.0),
			prev:       floatPtr(0.2),
			numer:      9,
			denom:      937,
			sampleSize: 937,
			wantStatus: GradeAtRisk,
			wantLabel:  gradeLabelAtRisk,
			wantGap:    "Within target · 5 tests below limit",
		},
		{
			name:       "flaky_rate_4_9_vs_1_5_off_track",
			metric:     MetricFlakyTestRate,
			val:        floatPtr(4.9),
			numer:      17,
			denom:      348,
			sampleSize: 348,
			wantStatus: GradeOffTrack,
			wantLabel:  gradeLabelOffTrack,
			wantGap:    "12 tests over the limit (limit is 5 of 348)",
		},
		{
			name:       "pr_run_time_12m24s_vs_15m_on_track",
			metric:     MetricPRRunTimeP50Ms,
			val:        floatPtr(744_000),
			prev:       floatPtr(785_000),
			denom:      40,
			sampleSize: 40,
			wantStatus: GradeOnTrack,
			wantLabel:  gradeLabelOnTrack,
			wantGap:    "2m 36s under target",
		},
		{
			name:       "pr_run_time_unorchestrated_nil_not_tracked",
			metric:     MetricPRRunTimeP50Ms,
			val:        nil,
			sampleSize: 0,
			wantStatus: GradeNotApplicable,
			wantLabel:  "Not tracked",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := GradeWithCounts(tc.metric, tc.val, targets[tc.metric], tc.numer, tc.denom, tc.sampleSize, tc.prev, 0, tc.minOverride, tc.naReason)
			if got.Status != tc.wantStatus {
				t.Fatalf("Status = %q, want %q (got=%+v)", got.Status, tc.wantStatus, got)
			}
			if got.Label != tc.wantLabel {
				t.Fatalf("Label = %q, want %q", got.Label, tc.wantLabel)
			}
			if got.GapText != tc.wantGap {
				t.Fatalf("GapText = %q, want %q", got.GapText, tc.wantGap)
			}
		})
	}
}

func TestGrade_BoundariesAndEdgeCases(t *testing.T) {
	targets := DefaultTargets()

	// Exact relative 10% boundaries.
	t.Run("gte_exact_10pct_boundary", func(t *testing.T) {
		// 95 * 0.90 = 85.5 -> at_risk; 85.4 -> off_track
		rAt := GradeWithCounts(MetricMainPassRate, floatPtr(85.5), targets[MetricMainPassRate], 0, 0, 10, nil, 0, 0, "")
		if rAt.Status != GradeAtRisk {
			t.Fatalf("85.5 vs 95 status = %q, want at_risk", rAt.Status)
		}
		rOff := GradeWithCounts(MetricMainPassRate, floatPtr(85.4), targets[MetricMainPassRate], 0, 0, 10, nil, 0, 0, "")
		if rOff.Status != GradeOffTrack {
			t.Fatalf("85.4 vs 95 status = %q, want off_track", rOff.Status)
		}
	})

	t.Run("lte_exact_10pct_boundary", func(t *testing.T) {
		// 5.0 * 1.10 = 5.5 -> at_risk; 5.51 -> off_track
		rAt := GradeWithCounts(MetricPRFalseRedRate, floatPtr(5.5), targets[MetricPRFalseRedRate], 0, 0, 10, nil, 0, 0, "")
		if rAt.Status != GradeAtRisk {
			t.Fatalf("5.5 vs 5.0 status = %q, want at_risk", rAt.Status)
		}
		rOff := GradeWithCounts(MetricPRFalseRedRate, floatPtr(5.51), targets[MetricPRFalseRedRate], 0, 0, 10, nil, 0, 0, "")
		if rOff.Status != GradeOffTrack {
			t.Fatalf("5.51 vs 5.0 status = %q, want off_track", rOff.Status)
		}

		// 1.5 * 1.10 = 1.65 -> at_risk; 1.66 -> off_track
		fAt := GradeWithCounts(MetricFlakyTestRate, floatPtr(1.65), targets[MetricFlakyTestRate], 0, 0, 100, nil, 0, 0, "")
		if fAt.Status != GradeAtRisk {
			t.Fatalf("1.65 vs 1.5 status = %q, want at_risk", fAt.Status)
		}
		fOff := GradeWithCounts(MetricFlakyTestRate, floatPtr(1.66), targets[MetricFlakyTestRate], 0, 0, 100, nil, 0, 0, "")
		if fOff.Status != GradeOffTrack {
			t.Fatalf("1.66 vs 1.5 status = %q, want off_track", fOff.Status)
		}

		// 900_000ms * 1.10 = 990_000ms (16m 30s) -> at_risk; 1_050_000ms (17m 30s) -> off_track with duration gap
		dAt := GradeWithCounts(MetricPRRunTimeP50Ms, floatPtr(990_000), targets[MetricPRRunTimeP50Ms], 0, 10, 10, nil, 0, 0, "")
		if dAt.Status != GradeAtRisk || dAt.GapText != "1m 30s over target" {
			t.Fatalf("990s vs 900s = %+v, want at_risk '1m 30s over target'", dAt)
		}
		dOff := GradeWithCounts(MetricPRRunTimeP50Ms, floatPtr(1_050_000), targets[MetricPRRunTimeP50Ms], 0, 10, 10, nil, 0, 0, "")
		if dOff.Status != GradeOffTrack || dOff.GapText != "2m 30s over target" {
			t.Fatalf("1050s vs 900s = %+v, want off_track '2m 30s over target'", dOff)
		}
	})

	t.Run("meets_target_equal_improving_or_no_prev_is_on_track", func(t *testing.T) {
		rEq := GradeWithCounts(MetricMainPassRate, floatPtr(95.0), targets[MetricMainPassRate], 0, 0, 10, floatPtr(95.0), 10, 0, "")
		if rEq.Status != GradeOnTrack {
			t.Fatalf("equal previous status = %q, want on_track", rEq.Status)
		}
		rImp := GradeWithCounts(MetricMainPassRate, floatPtr(96.0), targets[MetricMainPassRate], 0, 0, 10, floatPtr(94.0), 10, 0, "")
		if rImp.Status != GradeOnTrack {
			t.Fatalf("improving previous status = %q, want on_track", rImp.Status)
		}
		rNilPrev := GradeWithCounts(MetricMainPassRate, floatPtr(96.0), targets[MetricMainPassRate], 0, 0, 10, nil, 0, 0, "")
		if rNilPrev.Status != GradeOnTrack {
			t.Fatalf("nil previous status = %q, want on_track", rNilPrev.Status)
		}
		// Meets target but strictly worse than previous -> at_risk
		rWorse := GradeWithCounts(MetricMainPassRate, floatPtr(95.5), targets[MetricMainPassRate], 0, 0, 10, floatPtr(98.0), 10, 0, "")
		if rWorse.Status != GradeAtRisk || rWorse.GapText != gradeGapWithinTarget {
			t.Fatalf("worsening gte status = %+v, want at_risk 'Within target'", rWorse)
		}
	})

	t.Run("low_sample_and_zero_sample_and_na_reason", func(t *testing.T) {
		// Lane with 3 runs (< minSampleOverride 5) preserves Value but grades not_applicable ("Too few runs").
		low := GradeWithCounts(MetricMainPassRate, floatPtr(100.0), targets[MetricMainPassRate], 3, 3, 3, nil, 0, 5, "")
		if low.Status != GradeNotApplicable || low.Label != "Too few runs" {
			t.Fatalf("low sample = %+v, want not_applicable 'Too few runs'", low)
		}
		if low.Value == nil || *low.Value != 100.0 {
			t.Fatalf("low sample Value = %v, want 100.0 preserved", low.Value)
		}

		// Custom naReason e.g. "No red runs" when sampleSize == 0.
		noRed := GradeWithCounts(MetricPRFalseRedRate, nil, targets[MetricPRFalseRedRate], 0, 0, 0, nil, 0, 5, "No red runs")
		if noRed.Status != GradeNotApplicable || noRed.Label != "No red runs" || noRed.Value != nil {
			t.Fatalf("noRed = %+v, want not_applicable 'No red runs' Value=nil", noRed)
		}

		// NaN and Inf guard.
		nanRes := GradeWithCounts(MetricMainPassRate, floatPtr(math.NaN()), targets[MetricMainPassRate], 0, 0, 10, nil, 0, 0, "")
		if nanRes.Status != GradeNotApplicable || nanRes.Value != nil {
			t.Fatalf("NaN = %+v, want not_applicable nil Value", nanRes)
		}
		infRes := GradeWithCounts(MetricMainPassRate, floatPtr(math.Inf(1)), targets[MetricMainPassRate], 0, 0, 10, nil, 0, 0, "")
		if infRes.Status != GradeNotApplicable || infRes.Value != nil {
			t.Fatalf("Inf = %+v, want not_applicable nil Value", infRes)
		}
	})

	t.Run("zero_threshold_guard", func(t *testing.T) {
		zeroTarget := TargetSpec{
			Metric:        MetricFlakyTestRate,
			Direction:     DirectionLTE,
			Threshold:     0.0,
			Unit:          UnitPercent,
			MinSampleSize: 1,
		}
		// 0.0 <= 0.0 -> on_track
		on := GradeWithCounts(MetricFlakyTestRate, floatPtr(0.0), zeroTarget, 0, 10, 10, nil, 0, 0, "")
		if on.Status != GradeOnTrack {
			t.Fatalf("0 vs 0 = %+v, want on_track", on)
		}
		// Any miss against 0 threshold cannot be "within 10% of 0" -> off_track (no divide-by-zero panic/Inf).
		off := GradeWithCounts(MetricFlakyTestRate, floatPtr(0.05), zeroTarget, 1, 10, 10, nil, 0, 0, "")
		if off.Status != GradeOffTrack {
			t.Fatalf("0.05 vs 0 = %+v, want off_track", off)
		}
	})

	t.Run("sub_rounding_positive_gaps_never_render_zero", func(t *testing.T) {
		subPctBelow := GradeWithCounts(MetricMainPassRate, floatPtr(94.96), targets[MetricMainPassRate], 19, 20, 20, nil, 0, 0, "")
		if subPctBelow.Status != GradeAtRisk {
			t.Fatalf("94.96 vs 95.0 = %+v, want at_risk", subPctBelow)
		}
		if got := formatGap(0.04, UnitPercent, "below target"); got != "<0.1% below target" {
			t.Fatalf("formatGap(0.04 below) = %q, want '<0.1%% below target'", got)
		}

		subPctAbove := GradeWithCounts(MetricFlakyTestRate, floatPtr(1.54), targets[MetricFlakyTestRate], 2, 100, 100, nil, 0, 0, "")
		if subPctAbove.Status != GradeAtRisk {
			t.Fatalf("1.54 vs 1.5 = %+v, want at_risk", subPctAbove)
		}
		if got := formatGap(0.04, UnitPercent, "above target"); got != "<0.1% above target" {
			t.Fatalf("formatGap(0.04 above) = %q, want '<0.1%% above target'", got)
		}

		subMs := GradeWithCounts(MetricPRRunTimeP50Ms, floatPtr(900_000.4), targets[MetricPRRunTimeP50Ms], 0, 10, 10, nil, 0, 0, "")
		if subMs.Status != GradeAtRisk || subMs.GapText != "1ms over target" {
			t.Fatalf("900000.4 vs 900000 = %+v, want at_risk '1ms over target'", subMs)
		}
		if got := formatGap(0.4, UnitMs, "above target"); got != "1ms above target" {
			t.Fatalf("formatGap(0.4 ms) = %q, want '1ms above target'", got)
		}
	})
}

func TestGradeWithCounts_And_SampleFloors(t *testing.T) {
	targets := DefaultTargets()

	t.Run("count_gaps_across_all_five_kpis", func(t *testing.T) {
		mainRes := GradeWithCounts(MetricMainPassRate, floatPtr(67.9), targets[MetricMainPassRate], 19, 28, 28, nil, 0, 0, "")
		if mainRes.GapText != "8 more green runs needed (27 of 28)" {
			t.Fatalf("main GapText = %q, want '8 more green runs needed (27 of 28)'", mainRes.GapText)
		}

		// 1900 of 1966 first-try = 96.6%; ceil(0.99*1966) = 1947 -> 47 more, or 96.6% of 1000 -> let's test exact numbers:
		// ceil(0.99 * 1000) - 944 = 990 - 944 = 46
		firstRes := GradeWithCounts(MetricFirstTryTestRate, floatPtr(94.4), targets[MetricFirstTryTestRate], 944, 1000, 1000, nil, 0, 0, "")
		if firstRes.GapText != "46 more first-try passes needed" {
			t.Fatalf("first_try GapText = %q, want '46 more first-try passes needed'", firstRes.GapText)
		}

		// Flaky: limit = floor(0.015 * 1243) = 18; 31 flaky -> 13 over the limit (limit is 18 of 1,243)
		flakyRes := GradeWithCounts(MetricFlakyTestRate, floatPtr(2.5), targets[MetricFlakyTestRate], 31, 1243, 1243, nil, 0, 0, "")
		if flakyRes.GapText != "13 tests over the limit (limit is 18 of 1,243)" {
			t.Fatalf("flaky GapText = %q, want '13 tests over the limit (limit is 18 of 1,243)'", flakyRes.GapText)
		}

		// False red within target: 1 of 28 (3.6% <= 5.0%); floor(0.05*28)=1 -> at limit
		frRes := GradeWithCounts(MetricPRFalseRedRate, floatPtr(3.6), targets[MetricPRFalseRedRate], 1, 28, 28, nil, 0, 0, "")
		if frRes.GapText != gradeGapWithinTargetAtLimit {
			t.Fatalf("false_red GapText = %q, want %q", frRes.GapText, gradeGapWithinTargetAtLimit)
		}

		// Run time: 744_000ms (12m 24s) vs 900_000ms (15m) -> 2m 36s under target
		rtRes := GradeWithCounts(MetricPRRunTimeP50Ms, floatPtr(744_000), targets[MetricPRRunTimeP50Ms], 10, 10, 10, nil, 0, 0, "")
		if rtRes.GapText != "2m 36s under target" {
			t.Fatalf("run_time GapText = %q, want '2m 36s under target'", rtRes.GapText)
		}
	})

	t.Run("min_sample_floor_current_and_previous", func(t *testing.T) {
		lowCur := GradeWithCounts(MetricMainPassRate, floatPtr(0), targets[MetricMainPassRate], 0, 2, 2, floatPtr(95.0), 20, 0, "")
		if lowCur.Status != GradeNotApplicable {
			t.Fatalf("low current sample status = %s, want not_applicable", lowCur.Status)
		}

		lowPrev := GradeWithCounts(MetricPRFalseRedRate, floatPtr(3.6), targets[MetricPRFalseRedRate], 1, 28, 28, floatPtr(0.0), 2, 0, "")
		if lowPrev.Status != GradeOnTrack {
			t.Fatalf("low prev sample downgraded worsening to %s, want on_track", lowPrev.Status)
		}

		const wantTooFew = "Too few samples to compare"
		if got := DirectionLabelWithSamples(MetricPRFalseRedRate, floatPtr(3.6), 28, floatPtr(100.0), 2); got != "" {
			t.Fatalf("DirectionLabelWithSamples = %q, want empty string", got)
		}
		if got := FormatComparisonTextWithSamples(MetricPRFalseRedRate, floatPtr(3.6), 28, floatPtr(100.0), 2); got != wantTooFew {
			t.Fatalf("FormatComparisonTextWithSamples = %q, want %q", got, wantTooFew)
		}
		if got := FormatComparisonTextWithSamples(MetricPRFalseRedRate, floatPtr(3.6), 28, nil, 0); got != "No prior period data" {
			t.Fatalf("FormatComparisonTextWithSamples(nil prior) = %q, want 'No prior period data'", got)
		}
		if got := FormatComparisonTextWithSamples(MetricPRFalseRedRate, floatPtr(3.6), 28, floatPtr(10.0), 20); got != "10% → 3.6%" {
			t.Fatalf("FormatComparisonTextWithSamples(valid) = %q, want '10%% → 3.6%%'", got)
		}
	})
}

// TestGradeWithCounts_AtLimitOnlyAtBoundary: a zero count must not read "at limit" even when
// floor(threshold*denom) is 0 on a small sample (0 of 10 false reds, 0 of 50 flaky tests).
func TestGradeWithCounts_AtLimitOnlyAtBoundary(t *testing.T) {
	targets := DefaultTargets()
	tests := []struct {
		name       string
		metric     string
		val        float64
		numer      int
		denom      int
		wantStatus GradeStatus
		wantGap    string
	}{
		{"false_red_zero_small_sample", MetricPRFalseRedRate, 0, 0, 10, GradeOnTrack, gradeGapWithinTarget},
		{"false_red_zero", MetricPRFalseRedRate, 0, 0, 40, GradeOnTrack, "Within target · 2 false reds to spare"},
		{"false_red_just_under", MetricPRFalseRedRate, 2.5, 1, 40, GradeOnTrack, "Within target · 1 false red to spare"},
		{"false_red_at_target", MetricPRFalseRedRate, 5.0, 2, 40, GradeOnTrack, gradeGapWithinTargetAtLimit},
		{"false_red_over", MetricPRFalseRedRate, 7.5, 3, 40, GradeOffTrack, "1 false red over the limit (limit is 2 of 40)"},
		{"flaky_zero_small_sample", MetricFlakyTestRate, 0, 0, 50, GradeOnTrack, gradeGapWithinTarget},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := GradeWithCounts(tt.metric, floatPtr(tt.val), targets[tt.metric], tt.numer, tt.denom, tt.denom, nil, 0, 0, "")
			if got.Status != tt.wantStatus || got.GapText != tt.wantGap {
				t.Fatalf("GradeWithCounts(%s %d/%d) = (%s, %q), want (%s, %q)",
					tt.metric, tt.numer, tt.denom, got.Status, got.GapText, tt.wantStatus, tt.wantGap)
			}
		})
	}
}

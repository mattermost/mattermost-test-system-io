package kpi

import (
	"math"
	"testing"
	"time"
)

func TestBuildUTCMondayWeeks_PartialAndFullBuckets(t *testing.T) {
	// Range: Wed Nov 11 .. Wed Nov 25, with now = Wed Nov 25 14:00 UTC.
	from := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 11, 25, 14, 0, 0, 0, time.UTC)

	weeks := BuildUTCMondayWeeks(from, to, now)
	if len(weeks) != 3 {
		t.Fatalf("len(weeks) = %d, want 3", len(weeks))
	}

	// Week 1: Mon Nov 09 .. Sun Nov 15 -> left-clipped (from=Nov 11) -> Partial week
	if weeks[0].WeekKey != "2026-11-09" || !weeks[0].IsPartial || weeks[0].BucketLabel != PartialWeekLabel {
		t.Fatalf("week[0] = %+v, want 2026-11-09 partial", weeks[0])
	}
	// Week 2: Mon Nov 16 .. Sun Nov 22 -> full completed interior week -> not partial
	if weeks[1].WeekKey != "2026-11-16" || weeks[1].IsPartial || weeks[1].BucketLabel != "" {
		t.Fatalf("week[1] = %+v, want 2026-11-16 full", weeks[1])
	}
	// Week 3: Mon Nov 23 .. Sun Nov 29 -> right-clipped & in progress -> Partial week
	if weeks[2].WeekKey != "2026-11-23" || !weeks[2].IsPartial || weeks[2].BucketLabel != PartialWeekLabel {
		t.Fatalf("week[2] = %+v, want 2026-11-23 partial", weeks[2])
	}

	// Exact Monday-Sunday past range with now after Sunday -> zero partial weeks.
	mon := time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC)
	sun := time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)
	later := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	fullWeeks := BuildUTCMondayWeeks(mon, sun, later)
	if len(fullWeeks) != 2 {
		t.Fatalf("len(fullWeeks) = %d, want 2", len(fullWeeks))
	}
	for i, w := range fullWeeks {
		if w.IsPartial || w.BucketLabel != "" {
			t.Fatalf("fullWeeks[%d] = %+v, want non-partial", i, w)
		}
	}

	// Same Mon..Sun where now is Sunday 12:00 UTC -> second week is still in progress -> partial.
	midSun := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	inProg := BuildUTCMondayWeeks(mon, sun, midSun)
	if !inProg[1].IsPartial || inProg[1].BucketLabel != PartialWeekLabel {
		t.Fatalf("inProg[1] = %+v, want partial while Sunday still in progress", inProg[1])
	}
}

func TestWeightedRatioAggregation_NeverAveragesPercentages(t *testing.T) {
	// Lane A: 1/1 (100%), Lane B: 1/99 (1.01%).
	// Unweighted average of percentages would be 50.5%; weighted sum is 2/100 = 2.0%.
	rate := pctPtr(1+1, 1+99)
	if rate == nil || math.Abs(*rate-2.0) > 1e-9 {
		t.Fatalf("pctPtr(2, 100) = %v, want 2.0", rate)
	}

	// Zero denominator -> nil rate (never 0% or NaN).
	if r := pctPtr(0, 0); r != nil {
		t.Fatalf("pctPtr(0, 0) = %v, want nil", *r)
	}

	// Verify buildWeeklyTrendPoints uses weighted bucket counts rather than averaging percentages.
	metas := []WeeklyBucketMeta{{WeekKey: "2026-11-09"}}
	pts := buildWeeklyTrendPoints(metas, weeklyTrendInputs{
		activityByWeek: map[string]bool{"2026-11-09": true},
		mainByWeek:     map[string]weeklyMainBucket{"2026-11-09": {firstPass: 2, testsRun: 100, lanesPass: 2, lanesTotal: 100}},
		falseRedByWeek: map[string]weeklyPRFalseRedBucket{"2026-11-09": {falseRed: 2, settledRed: 100}},
		flakyByWeek:    map[string]weeklyFlakyRateBucket{"2026-11-09": {flakyCount: 2, totalTests: 100}},
	})
	if len(pts) != 1 || pts[0].MainPassRate == nil || math.Abs(*pts[0].MainPassRate-2.0) > 1e-9 ||
		pts[0].FirstTryTestRate == nil || math.Abs(*pts[0].FirstTryTestRate-2.0) > 1e-9 ||
		pts[0].PRFalseRedRate == nil || math.Abs(*pts[0].PRFalseRedRate-2.0) > 1e-9 ||
		pts[0].FlakyTestRate == nil || math.Abs(*pts[0].FlakyTestRate-2.0) > 1e-9 {
		t.Fatalf("weighted weekly points = %+v, want 2.0 across rates", pts)
	}

	if r := ComputePRRunTimeMedian(floatPtr(1234), 0); r != nil {
		t.Fatalf("ComputePRRunTimeMedian(val, 0) = %v, want nil", *r)
	}
	if r := ComputePRRunTimeMedian(nil, 5); r != nil {
		t.Fatalf("ComputePRRunTimeMedian(nil, 5) = %v, want nil", *r)
	}
}

func TestBuildWeeklyTrendPoints_EmptyWeekIsNilNotZero(t *testing.T) {
	metas := []WeeklyBucketMeta{
		{WeekKey: "2026-11-09", IsPartial: true, BucketLabel: PartialWeekLabel},
		{WeekKey: "2026-11-16", IsPartial: false},
		{WeekKey: "2026-11-23", IsPartial: true, BucketLabel: PartialWeekLabel},
	}

	// Week 1 & Week 3 have activity; Week 2 (2026-11-16) is completely empty even if
	// rolling 14d flaky/failures maps contain entries for that week key.
	pts := buildWeeklyTrendPoints(metas, weeklyTrendInputs{
		activityByWeek: map[string]bool{
			"2026-11-09": true,
			"2026-11-23": true,
		},
		mainByWeek: map[string]weeklyMainBucket{
			"2026-11-09": {firstPass: 99, testsRun: 100, lanesPass: 19, lanesTotal: 20, strictPass: 18, strictTotal: 20},
			// 2026-11-23 has PR activity only (0 main tests/lanes) -> main rates stay nil
		},
		flakyByWeek: map[string]weeklyFlakyRateBucket{
			"2026-11-09": {flakyCount: 2, totalTests: 200},
			"2026-11-16": {flakyCount: 2, totalTests: 200}, // rolling window spillover on empty week
			"2026-11-23": {flakyCount: 0, totalTests: 50},
		},
		durByWeek: map[string]weeklyDurationBucket{
			"2026-11-23": {p50Ms: floatPtr(600_000), p90Ms: floatPtr(900_000), sampleCount: 4},
		},
		falseRedByWeek: map[string]weeklyPRFalseRedBucket{
			"2026-11-23": {falseRed: 1, settledRed: 10},
		},
		failuresByWeek: map[string]int{
			"2026-11-09": 3,
			"2026-11-16": 3, // spillover on empty week
			"2026-11-23": 0,
		},
		triageByWeek: map[string]*float64{
			"2026-11-09": floatPtr(80.0),
			"2026-11-16": floatPtr(0.0),
		},
	})

	if len(pts) != 3 {
		t.Fatalf("len(pts) = %d, want 3", len(pts))
	}

	// Empty week 2026-11-16: HasActivity=false and EVERY metric/count pointer MUST be nil.
	empty := pts[1]
	if empty.HasActivity {
		t.Fatalf("empty week HasActivity = true, want false")
	}
	if empty.MainPassRate != nil || empty.FirstTryTestRate != nil || empty.PRFalseRedRate != nil ||
		empty.FlakyTestRate != nil || empty.FlakyTestCount != nil || empty.FlakyTestsTotal != nil ||
		empty.E2EP50Ms != nil || empty.E2EP90Ms != nil || empty.RecurringFailuresCount != nil ||
		empty.TriageCoverageRate != nil || empty.MainTestsTotal != nil || empty.MainLanesTotal != nil {
		t.Fatalf("empty week must have all nil metrics, got %+v", empty)
	}

	// Week 1 checks
	w1 := pts[0]
	if !w1.IsPartial || w1.BucketLabel != PartialWeekLabel || !w1.HasActivity {
		t.Fatalf("w1 meta = %+v", w1)
	}
	if w1.MainPassRate == nil || *w1.MainPassRate != 95.0 {
		t.Fatalf("w1 MainPassRate = %v, want 95.0", w1.MainPassRate)
	}
	if w1.FirstTryTestRate == nil || *w1.FirstTryTestRate != 99.0 {
		t.Fatalf("w1 FirstTryTestRate = %v, want 99.0", w1.FirstTryTestRate)
	}
	if w1.FlakyTestRate == nil || *w1.FlakyTestRate != 1.0 {
		t.Fatalf("w1 FlakyTestRate = %v, want 1.0", w1.FlakyTestRate)
	}
	if w1.PRFalseRedRate != nil || w1.E2EP50Ms != nil {
		t.Fatalf("w1 missing PR metrics should be nil, got falseRed=%v p50=%v", w1.PRFalseRedRate, w1.E2EP50Ms)
	}

	// Week 3 checks: PR-only week has PR false red & duration & 0% flaky (50 tests > 0), nil main rates.
	w3 := pts[2]
	if w3.MainPassRate != nil || w3.FirstTryTestRate != nil {
		t.Fatalf("w3 main rates on PR-only week should be nil, got main=%v firstTry=%v", w3.MainPassRate, w3.FirstTryTestRate)
	}
	if w3.PRFalseRedRate == nil || *w3.PRFalseRedRate != 10.0 {
		t.Fatalf("w3 PRFalseRedRate = %v, want 10.0", w3.PRFalseRedRate)
	}
	if w3.FlakyTestRate == nil || *w3.FlakyTestRate != 0.0 {
		t.Fatalf("w3 FlakyTestRate = %v, want 0.0 (50 tests run, 0 flaky)", w3.FlakyTestRate)
	}
}

func TestTruncateToUTCWeekMonday_NormalizesTimezoneToUTC(t *testing.T) {
	// 2026-03-09 01:00:00 +05:00 is 2026-03-08 20:00:00 UTC (Sunday),
	// whose UTC Monday is 2026-03-02, not 2026-03-09.
	loc := time.FixedZone("UTC+5", 5*3600)
	nonUTC := time.Date(2026, 3, 9, 1, 0, 0, 0, loc)
	got := truncateToUTCWeekMonday(nonUTC)
	want := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("truncateToUTCWeekMonday(%v) = %v, want %v", nonUTC, got, want)
	}
}

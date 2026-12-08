package kpi

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

type testKeysetCursor struct {
	Score float64 `json:"score"`
	ID    string  `json:"id"`
	Ts    int64   `json:"ts"`
}

func testSliceFlakyCursorPage(filtered []FlakyTestRow, cur flakyCursor, hasCur bool, f FilterParams) ([]FlakyTestRow, *string, *string, bool, int) {
	p, err := sliceFlakyCursorPage(filtered, cur, hasCur, f)
	if err != nil {
		panic(fmt.Sprintf("sliceFlakyCursorPage: %v", err))
	}
	return p.Items, p.NextCursor, p.PrevCursor, p.HasNext, p.TotalCount
}

func testSliceFailuresCursorPage(filtered []RecurringFailureRow, cur failuresCursor, hasCur bool, f FilterParams) ([]RecurringFailureRow, *string, *string, bool, int) {
	p := sliceCursorPage(
		filtered, hasCur, hasCur && cur.Dir == cursorDirPrev, f.Limit,
		func(r RecurringFailureRow) bool { return failureRowBeforeCursor(r, cur, f.Sort) },
		func(r RecurringFailureRow) bool { return failureRowAfterCursor(r, cur, f.Sort) },
		func(r RecurringFailureRow, dir string) failuresCursor { return makeFailuresCursor(f.Sort, r, dir) },
	)
	return p.Items, p.NextCursor, p.PrevCursor, p.HasNext, p.TotalCount
}

func testPaginateTriageRows(filtered []PRTriageVerdictRow, cur triageCursor, hasCur bool, limit int) ([]PRTriageVerdictRow, *string, *string, bool, int) {
	p := sliceCursorPage(
		filtered, hasCur, hasCur && cur.Dir == cursorDirPrev, limit,
		func(r PRTriageVerdictRow) bool { return triageRowBeforeCursor(r, cur) },
		func(r PRTriageVerdictRow) bool { return triageRowAfterCursor(r, cur) },
		func(r PRTriageVerdictRow, dir string) triageCursor {
			return triageCursor{CreatedAt: r.CreatedAt, ID: r.ID, Dir: dir}
		},
	)
	return p.Items, p.NextCursor, p.PrevCursor, p.HasNext, p.TotalCount
}

func TestCursorCodec_RoundTripAndRejectsMalformed(t *testing.T) {
	in := testKeysetCursor{
		Score: 42.5,
		ID:    "550e8400-e29b-41d4-a716-446655440000",
		Ts:    time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC).Unix(),
	}
	tok, err := EncodeCursor(in)
	if err != nil {
		t.Fatalf("EncodeCursor: %v", err)
	}
	if tok == "" || strings.ContainsAny(tok, "+/=") {
		t.Fatalf("cursor token %q is not unpadded base64url", tok)
	}

	got, err := DecodeCursor[testKeysetCursor](tok)
	if err != nil {
		t.Fatalf("DecodeCursor: %v", err)
	}
	if got != in {
		t.Fatalf("DecodeCursor = %+v, want %+v", got, in)
	}

	badTokens := []string{
		"",
		"not!valid!base64",
		base64.RawURLEncoding.EncodeToString([]byte(`{"score":1,"id":"a","ts":1,"extra":true}`)),
		base64.RawURLEncoding.EncodeToString([]byte(`{"score":1,"id":"a","ts":1}{"score":2}`)),
		base64.RawURLEncoding.EncodeToString([]byte(`not-json`)),
		base64.RawURLEncoding.EncodeToString([]byte(`null`)),
		base64.RawURLEncoding.EncodeToString([]byte(`  null  `)),
		strings.Repeat("a", maxCursorLen+1),
	}
	for i, bad := range badTokens {
		if _, err := DecodeCursor[testKeysetCursor](bad); !errors.Is(err, ErrInvalidCursor) {
			t.Fatalf("badTokens[%d] err = %v, want ErrInvalidCursor", i, err)
		}
	}
}

func TestBidirectionalKeysetPagination_PrevCursorAndBacktrack(t *testing.T) {
	baseTime := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	flakyRows := make([]FlakyTestRow, 5)
	for i := range flakyRows {
		flakyRows[i] = FlakyTestRow{
			TestID:      fmt.Sprintf("10000000-0000-4000-8000-%012d", i+1),
			ImpactScore: 100 - i*10,
			LastFlakyAt: baseTime.Add(-time.Duration(i) * time.Hour),
			FullTitle:   fmt.Sprintf("Test %d", i+1),
		}
	}
	f := FilterParams{Sort: SortImpactDesc, Limit: 2}

	// Page 1: items [0, 1], prev_cursor nil, next_cursor set.
	p1, next1, prev1, hasNext1, total := testSliceFlakyCursorPage(flakyRows, flakyCursor{}, false, f)
	if total != 5 || !hasNext1 || prev1 != nil || next1 == nil || len(p1) != 2 || p1[0].TestID != flakyRows[0].TestID {
		t.Fatalf("page1 unexpected: len=%d hasNext=%v prev=%v next=%v", len(p1), hasNext1, prev1, next1)
	}

	// Page 2 via next1: items [2, 3], prev_cursor non-nil, next_cursor set.
	cur2, err := DecodeCursor[flakyCursor](*next1)
	if err != nil {
		t.Fatalf("DecodeCursor next1: %v", err)
	}
	p2, next2, prev2, hasNext2, _ := testSliceFlakyCursorPage(flakyRows, cur2, true, f)
	if !hasNext2 || prev2 == nil || next2 == nil || len(p2) != 2 || p2[0].TestID != flakyRows[2].TestID || p2[1].TestID != flakyRows[3].TestID {
		t.Fatalf("page2 unexpected: p2=%v hasNext=%v prev=%v next=%v", p2, hasNext2, prev2, next2)
	}

	// Backtrack to Page 1 via prev2: items [0, 1], prev_cursor nil, hasNext true.
	curBack, err := DecodeCursor[flakyCursor](*prev2)
	if err != nil {
		t.Fatalf("DecodeCursor prev2: %v", err)
	}
	p1Back, next1Back, prev1Back, hasNext1Back, _ := testSliceFlakyCursorPage(flakyRows, curBack, true, f)
	if !hasNext1Back || prev1Back != nil || next1Back == nil || len(p1Back) != 2 || p1Back[0].TestID != flakyRows[0].TestID || p1Back[1].TestID != flakyRows[1].TestID {
		t.Fatalf("page1 backtrack unexpected: p1Back=%v hasNext=%v prev=%v", p1Back, hasNext1Back, prev1Back)
	}

	// Triage rows forward + backward check.
	triageRows := make([]PRTriageVerdictRow, 4)
	for i := range triageRows {
		triageRows[i] = PRTriageVerdictRow{
			ID:        fmt.Sprintf("30000000-0000-4000-8000-%012d", 10-i),
			CreatedAt: baseTime.Add(-time.Duration(i) * time.Minute),
		}
	}
	tp1, tNext1, tPrev1, tHasNext1, _ := testPaginateTriageRows(triageRows, triageCursor{}, false, 2)
	if !tHasNext1 || tPrev1 != nil || tNext1 == nil || len(tp1) != 2 {
		t.Fatalf("triage p1 unexpected")
	}
	tCur2, _ := DecodeCursor[triageCursor](*tNext1)
	tp2, tNext2, tPrev2, tHasNext2, _ := testPaginateTriageRows(triageRows, tCur2, true, 2)
	if tHasNext2 || tNext2 != nil || tPrev2 == nil || len(tp2) != 2 || tp2[0].ID != triageRows[2].ID {
		t.Fatalf("triage p2 unexpected: len=%d hasNext=%v prev=%v", len(tp2), tHasNext2, tPrev2)
	}
	tCurBack, _ := DecodeCursor[triageCursor](*tPrev2)
	tp1Back, _, tPrev1Back, tHasNext1Back, _ := testPaginateTriageRows(triageRows, tCurBack, true, 2)
	if !tHasNext1Back || tPrev1Back != nil || len(tp1Back) != 2 || tp1Back[0].ID != triageRows[0].ID {
		t.Fatalf("triage p1 backtrack unexpected: len=%d hasNext=%v prev=%v", len(tp1Back), tHasNext1Back, tPrev1Back)
	}
}

func TestKeysetPagination_BoundaryInvariants(t *testing.T) {
	baseTime := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

	assertEmptyBoundary := func(name string, gotLen int, nextCur, prevCur *string, hasNext bool, total, wantTotal int) {
		t.Helper()
		if gotLen != 0 || nextCur != nil || prevCur != nil || hasNext || total != wantTotal {
			t.Fatalf("%s = len:%d next:%v prev:%v hasNext:%v total:%d, want len:0 next:nil prev:nil hasNext:false total:%d",
				name, gotLen, nextCur, prevCur, hasNext, total, wantTotal)
		}
	}

	// Flaky rows (3 items)
	flakyRows := make([]FlakyTestRow, 3)
	for i := range flakyRows {
		flakyRows[i] = FlakyTestRow{
			TestID:      fmt.Sprintf("10000000-0000-4000-8000-%012d", i+1),
			ImpactScore: 100 - i*10,
			LastFlakyAt: baseTime.Add(-time.Duration(i) * time.Hour),
			FullTitle:   fmt.Sprintf("Flaky %d", i+1),
		}
	}
	fFlaky := FilterParams{Sort: SortImpactDesc, Limit: 2}

	p, n, pr, hn, tot := testSliceFlakyCursorPage(flakyRows, makeFlakyCursor(SortImpactDesc, flakyRows[0], cursorDirPrev), true, fFlaky)
	assertEmptyBoundary("flaky prev at filtered[0]", len(p), n, pr, hn, tot, 3)

	beforeFlaky := flakyRows[0]
	beforeFlaky.ImpactScore = 999
	p, n, pr, hn, tot = testSliceFlakyCursorPage(flakyRows, makeFlakyCursor(SortImpactDesc, beforeFlaky, cursorDirPrev), true, fFlaky)
	assertEmptyBoundary("flaky prev before filtered[0]", len(p), n, pr, hn, tot, 3)

	p, n, pr, hn, tot = testSliceFlakyCursorPage(flakyRows, makeFlakyCursor(SortImpactDesc, flakyRows[2], ""), true, fFlaky)
	assertEmptyBoundary("flaky next past filtered[len-1]", len(p), n, pr, hn, tot, 3)

	// Failures rows (5 items) — bidirectional traversal + boundaries
	failureRows := make([]RecurringFailureRow, 5)
	for i := range failureRows {
		failureRows[i] = RecurringFailureRow{
			SignatureID:       fmt.Sprintf("20000000-0000-4000-8000-%012d", i+1),
			OccurrenceCount:   50 - i*5,
			LastSeenAt:        baseTime.Add(-time.Duration(i) * time.Minute),
			NormalizedMessage: fmt.Sprintf("Failure message %d", i+1),
		}
	}
	fFail := FilterParams{Sort: SortOccurrencesDesc, Limit: 2}

	fp1, fn1, fpr1, fhn1, ftot := testSliceFailuresCursorPage(failureRows, failuresCursor{}, false, fFail)
	if ftot != 5 || !fhn1 || fpr1 != nil || fn1 == nil || len(fp1) != 2 || fp1[0].SignatureID != failureRows[0].SignatureID {
		t.Fatalf("failures p1 unexpected: len=%d hasNext=%v prev=%v next=%v", len(fp1), fhn1, fpr1, fn1)
	}
	fCur2, err := DecodeCursor[failuresCursor](*fn1)
	if err != nil {
		t.Fatalf("DecodeCursor failures p1 next: %v", err)
	}
	fp2, fn2, fpr2, fhn2, _ := testSliceFailuresCursorPage(failureRows, fCur2, true, fFail)
	if !fhn2 || fpr2 == nil || fn2 == nil || len(fp2) != 2 || fp2[0].SignatureID != failureRows[2].SignatureID || fp2[1].SignatureID != failureRows[3].SignatureID {
		t.Fatalf("failures p2 unexpected: len=%d hasNext=%v prev=%v next=%v", len(fp2), fhn2, fpr2, fn2)
	}
	fCur3, err := DecodeCursor[failuresCursor](*fn2)
	if err != nil {
		t.Fatalf("DecodeCursor failures p2 next: %v", err)
	}
	fp3, fn3, fpr3, fhn3, _ := testSliceFailuresCursorPage(failureRows, fCur3, true, fFail)
	if fhn3 || fn3 != nil || fpr3 == nil || len(fp3) != 1 || fp3[0].SignatureID != failureRows[4].SignatureID {
		t.Fatalf("failures p3 unexpected: len=%d hasNext=%v prev=%v next=%v", len(fp3), fhn3, fpr3, fn3)
	}
	fCurBack2, err := DecodeCursor[failuresCursor](*fpr3)
	if err != nil {
		t.Fatalf("DecodeCursor failures p3 prev: %v", err)
	}
	fp2Back, fn2Back, fpr2Back, fhn2Back, _ := testSliceFailuresCursorPage(failureRows, fCurBack2, true, fFail)
	if !fhn2Back || fn2Back == nil || fpr2Back == nil || len(fp2Back) != 2 || fp2Back[0].SignatureID != failureRows[2].SignatureID || fp2Back[1].SignatureID != failureRows[3].SignatureID {
		t.Fatalf("failures p2 backtrack unexpected: len=%d hasNext=%v prev=%v next=%v", len(fp2Back), fhn2Back, fpr2Back, fn2Back)
	}
	fCurBack1, err := DecodeCursor[failuresCursor](*fpr2Back)
	if err != nil {
		t.Fatalf("DecodeCursor failures p2 prev: %v", err)
	}
	fp1Back, fn1Back, fpr1Back, fhn1Back, _ := testSliceFailuresCursorPage(failureRows, fCurBack1, true, fFail)
	if !fhn1Back || fn1Back == nil || fpr1Back != nil || len(fp1Back) != 2 || fp1Back[0].SignatureID != failureRows[0].SignatureID || fp1Back[1].SignatureID != failureRows[1].SignatureID {
		t.Fatalf("failures p1 backtrack unexpected: len=%d hasNext=%v prev=%v next=%v", len(fp1Back), fhn1Back, fpr1Back, fn1Back)
	}

	fp, fn, fpr, fhn, ftot := testSliceFailuresCursorPage(failureRows, makeFailuresCursor(SortOccurrencesDesc, failureRows[0], cursorDirPrev), true, fFail)
	assertEmptyBoundary("failures prev at filtered[0]", len(fp), fn, fpr, fhn, ftot, 5)

	beforeFailure := failureRows[0]
	beforeFailure.OccurrenceCount = 999
	fp, fn, fpr, fhn, ftot = testSliceFailuresCursorPage(failureRows, makeFailuresCursor(SortOccurrencesDesc, beforeFailure, cursorDirPrev), true, fFail)
	assertEmptyBoundary("failures prev before filtered[0]", len(fp), fn, fpr, fhn, ftot, 5)

	fp, fn, fpr, fhn, ftot = testSliceFailuresCursorPage(failureRows, makeFailuresCursor(SortOccurrencesDesc, failureRows[4], ""), true, fFail)
	assertEmptyBoundary("failures next past filtered[len-1]", len(fp), fn, fpr, fhn, ftot, 5)

	// Triage rows (3 items)
	triageRows := make([]PRTriageVerdictRow, 3)
	for i := range triageRows {
		triageRows[i] = PRTriageVerdictRow{
			ID:        fmt.Sprintf("30000000-0000-4000-8000-%012d", 10-i),
			CreatedAt: baseTime.Add(-time.Duration(i) * time.Minute),
		}
	}
	tp, tn, tpr, tHasNext, ttot := testPaginateTriageRows(triageRows, triageCursor{CreatedAt: triageRows[0].CreatedAt, ID: triageRows[0].ID, Dir: cursorDirPrev}, true, 2)
	assertEmptyBoundary("triage prev at filtered[0]", len(tp), tn, tpr, tHasNext, ttot, 3)

	tp, tn, tpr, tHasNext, ttot = testPaginateTriageRows(triageRows, triageCursor{CreatedAt: triageRows[0].CreatedAt.Add(time.Minute), ID: triageRows[0].ID, Dir: cursorDirPrev}, true, 2)
	assertEmptyBoundary("triage prev before filtered[0]", len(tp), tn, tpr, tHasNext, ttot, 3)

	tp, tn, tpr, tHasNext, ttot = testPaginateTriageRows(triageRows, triageCursor{CreatedAt: triageRows[2].CreatedAt, ID: triageRows[2].ID}, true, 2)
	assertEmptyBoundary("triage next past filtered[len-1]", len(tp), tn, tpr, tHasNext, ttot, 3)
}

func TestKeysetPagination_SortNameAscAndCursorSize(t *testing.T) {
	baseTime := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

	// Realistic 420-char normalized messages under SortNameAsc must fit within maxCursorLen (2048)
	// and paginate bidirectionally without dropping items.
	longMsgA := "A_" + strings.Repeat("x", 420)
	longMsgB := "B_" + strings.Repeat("y", 420)
	longMsgC := "C_" + strings.Repeat("z", 420)
	failureRows := []RecurringFailureRow{
		{SignatureID: "40000000-0000-4000-8000-000000000001", LastSeenAt: baseTime, NormalizedMessage: longMsgA},
		{SignatureID: "40000000-0000-4000-8000-000000000002", LastSeenAt: baseTime, NormalizedMessage: longMsgB},
		{SignatureID: "40000000-0000-4000-8000-000000000003", LastSeenAt: baseTime, NormalizedMessage: longMsgC},
	}
	fName := FilterParams{Sort: SortNameAsc, Limit: 1}
	p1, n1, _, hn1, _ := testSliceFailuresCursorPage(failureRows, failuresCursor{}, false, fName)
	if !hn1 || n1 == nil || len(p1) != 1 || p1[0].SignatureID != failureRows[0].SignatureID {
		t.Fatalf("failures SortNameAsc p1 unexpected")
	}
	if len(*n1) <= 512 || len(*n1) > maxCursorLen {
		t.Fatalf("failures SortNameAsc cursor len = %d, want (512, %d]", len(*n1), maxCursorLen)
	}
	c2, err := DecodeCursor[failuresCursor](*n1)
	if err != nil {
		t.Fatalf("DecodeCursor long SortNameAsc: %v", err)
	}
	p2, n2, pr2, hn2, _ := testSliceFailuresCursorPage(failureRows, c2, true, fName)
	if !hn2 || n2 == nil || pr2 == nil || len(p2) != 1 || p2[0].SignatureID != failureRows[1].SignatureID {
		t.Fatalf("failures SortNameAsc p2 unexpected")
	}

	// Non-name sorts omit NormMsg/FullTitle so even oversized strings keep cursors compact.
	hugeTitle := strings.Repeat("Q", 3000)
	flakyRowsHuge := []FlakyTestRow{
		{TestID: "50000000-0000-4000-8000-000000000001", ImpactScore: 20, LastFlakyAt: baseTime, FullTitle: hugeTitle},
		{TestID: "50000000-0000-4000-8000-000000000002", ImpactScore: 10, LastFlakyAt: baseTime, FullTitle: hugeTitle},
	}
	_, fnCompact, _, fhnCompact, _ := testSliceFlakyCursorPage(flakyRowsHuge, flakyCursor{}, false, FilterParams{Sort: SortImpactDesc, Limit: 1})
	if !fhnCompact || fnCompact == nil {
		t.Fatalf("expected non-name flaky sort to succeed despite 3000-char title")
	}
	if len(*fnCompact) >= 400 {
		t.Fatalf("expected compact non-name flaky cursor, got len=%d", len(*fnCompact))
	}

	// Oversized FullTitle (> 3,072 bytes) under SortNameAsc must still produce bounded cursors
	// and paginate bidirectionally without falsely ending pagination.
	sharedPrefix := strings.Repeat("Q", 3500)
	flakyOversized := []FlakyTestRow{
		{TestID: "50000000-0000-4000-8000-000000000001", LastFlakyAt: baseTime, FullTitle: sharedPrefix + "_A"},
		{TestID: "50000000-0000-4000-8000-000000000002", LastFlakyAt: baseTime, FullTitle: sharedPrefix + "_B"},
		{TestID: "50000000-0000-4000-8000-000000000003", LastFlakyAt: baseTime, FullTitle: sharedPrefix + "_C"},
	}
	op1, on1, opr1, ohn1, _ := testSliceFlakyCursorPage(flakyOversized, flakyCursor{}, false, FilterParams{Sort: SortNameAsc, Limit: 1})
	if len(op1) != 1 || op1[0].TestID != flakyOversized[0].TestID || !ohn1 || on1 == nil || opr1 != nil {
		t.Fatalf("oversized SortNameAsc p1 unexpected: len=%d next=%v prev=%v hasNext=%v", len(op1), on1, opr1, ohn1)
	}
	if len(*on1) > maxCursorLen {
		t.Fatalf("oversized SortNameAsc cursor len = %d > max %d", len(*on1), maxCursorLen)
	}
	oc2, err := DecodeCursor[flakyCursor](*on1)
	if err != nil {
		t.Fatalf("DecodeCursor oversized SortNameAsc p1 next: %v", err)
	}
	op2, on2, opr2, ohn2, _ := testSliceFlakyCursorPage(flakyOversized, oc2, true, FilterParams{Sort: SortNameAsc, Limit: 1})
	if len(op2) != 1 || op2[0].TestID != flakyOversized[1].TestID || !ohn2 || on2 == nil || opr2 == nil {
		t.Fatalf("oversized SortNameAsc p2 unexpected: len=%d items=%v next=%v prev=%v hasNext=%v", len(op2), op2, on2, opr2, ohn2)
	}
	ocBack1, err := DecodeCursor[flakyCursor](*opr2)
	if err != nil {
		t.Fatalf("DecodeCursor oversized SortNameAsc p2 prev: %v", err)
	}
	op1Back, _, opr1Back, ohn1Back, _ := testSliceFlakyCursorPage(flakyOversized, ocBack1, true, FilterParams{Sort: SortNameAsc, Limit: 1})
	if len(op1Back) != 1 || op1Back[0].TestID != flakyOversized[0].TestID || !ohn1Back || opr1Back != nil {
		t.Fatalf("oversized SortNameAsc p1 backtrack unexpected: len=%d items=%v prev=%v hasNext=%v", len(op1Back), op1Back, opr1Back, ohn1Back)
	}

	// If EncodeCursor still fails, sliceCursorPageErr must return an error rather than
	// falsely signaling end-of-list (has_next: false) or dropping prev_cursor.
	type hugeCursor struct {
		Pad string `json:"pad"`
		Dir string `json:"dir,omitempty"`
	}
	rows3 := []int{1, 2, 3}
	if _, err := sliceCursorPageErr(
		rows3, false, false, 1,
		func(r int) bool { return r < 1 },
		func(r int) bool { return r > 1 },
		func(_ int, dir string) hugeCursor { return hugeCursor{Pad: strings.Repeat("X", 4000), Dir: dir} },
	); err == nil {
		t.Fatal("expected sliceCursorPageErr to return error when NextCursor exceeds maxCursorLen")
	}
	if _, err := sliceCursorPageErr(
		rows3, true, false, 2,
		func(r int) bool { return r < 2 },
		func(r int) bool { return r > 1 },
		func(_ int, dir string) hugeCursor {
			if dir == cursorDirPrev {
				return hugeCursor{Pad: strings.Repeat("X", 4000), Dir: dir}
			}
			return hugeCursor{Pad: "ok", Dir: dir}
		},
	); err == nil {
		t.Fatal("expected sliceCursorPageErr to return error when PrevCursor exceeds maxCursorLen")
	}
}

func TestSliceFailuresCursorPage_ThreePageMultiSortRoundTrip(t *testing.T) {
	baseTime := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

	for _, sortBy := range []string{SortRateDesc, SortNameAsc} {
		t.Run(sortBy, func(t *testing.T) {
			rows := make([]RecurringFailureRow, 6)
			for i := range rows {
				rate := float64(60-i*5) / 2.0
				rows[i] = RecurringFailureRow{
					SignatureID:       fmt.Sprintf("60000000-0000-4000-8000-%012d", i+1),
					OccurrenceCount:   60 - i*5,
					RatePer1k:         &rate,
					LastSeenAt:        baseTime.Add(-time.Duration(i) * time.Minute),
					NormalizedMessage: fmt.Sprintf("%c_failure_msg", 'A'+i),
				}
			}
			f := FilterParams{Sort: sortBy, Limit: 2}

			// Forward: Page 1 -> Page 2 -> Page 3
			p1, n1, pr1, hn1, total := testSliceFailuresCursorPage(rows, failuresCursor{}, false, f)
			if total != 6 || !hn1 || pr1 != nil || n1 == nil || len(p1) != 2 ||
				p1[0].SignatureID != rows[0].SignatureID || p1[1].SignatureID != rows[1].SignatureID {
				t.Fatalf("p1 unexpected: total=%d hasNext=%v prev=%v next=%v p1=%v", total, hn1, pr1, n1, p1)
			}

			c2, err := DecodeCursor[failuresCursor](*n1)
			if err != nil {
				t.Fatalf("DecodeCursor n1: %v", err)
			}
			p2, n2, pr2, hn2, _ := testSliceFailuresCursorPage(rows, c2, true, f)
			if !hn2 || pr2 == nil || n2 == nil || len(p2) != 2 ||
				p2[0].SignatureID != rows[2].SignatureID || p2[1].SignatureID != rows[3].SignatureID {
				t.Fatalf("p2 unexpected: hasNext=%v prev=%v next=%v p2=%v", hn2, pr2, n2, p2)
			}

			c3, err := DecodeCursor[failuresCursor](*n2)
			if err != nil {
				t.Fatalf("DecodeCursor n2: %v", err)
			}
			p3, n3, pr3, hn3, _ := testSliceFailuresCursorPage(rows, c3, true, f)
			if hn3 || n3 != nil || pr3 == nil || len(p3) != 2 ||
				p3[0].SignatureID != rows[4].SignatureID || p3[1].SignatureID != rows[5].SignatureID {
				t.Fatalf("p3 unexpected: hasNext=%v prev=%v next=%v p3=%v", hn3, pr3, n3, p3)
			}

			// Backward: Page 3 -> Page 2 -> Page 1
			cb2, err := DecodeCursor[failuresCursor](*pr3)
			if err != nil {
				t.Fatalf("DecodeCursor pr3: %v", err)
			}
			p2Back, n2Back, pr2Back, hn2Back, _ := testSliceFailuresCursorPage(rows, cb2, true, f)
			if !hn2Back || n2Back == nil || pr2Back == nil || len(p2Back) != 2 ||
				p2Back[0].SignatureID != rows[2].SignatureID || p2Back[1].SignatureID != rows[3].SignatureID {
				t.Fatalf("p2Back unexpected: hasNext=%v prev=%v next=%v p2Back=%v", hn2Back, pr2Back, n2Back, p2Back)
			}

			cb1, err := DecodeCursor[failuresCursor](*pr2Back)
			if err != nil {
				t.Fatalf("DecodeCursor pr2Back: %v", err)
			}
			p1Back, n1Back, pr1Back, hn1Back, _ := testSliceFailuresCursorPage(rows, cb1, true, f)
			if !hn1Back || n1Back == nil || pr1Back != nil || len(p1Back) != 2 ||
				p1Back[0].SignatureID != rows[0].SignatureID || p1Back[1].SignatureID != rows[1].SignatureID {
				t.Fatalf("p1Back unexpected: hasNext=%v prev=%v next=%v p1Back=%v", hn1Back, pr1Back, n1Back, p1Back)
			}
		})
	}
}

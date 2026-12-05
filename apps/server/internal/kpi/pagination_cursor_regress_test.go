package kpi

import (
	"strings"
	"testing"
	"time"
)

func TestSliceFailuresCursorPage_NameSortLongNonASCIIKeepsHasNext(t *testing.T) {
	base := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	rate := 12.5
	msgA := strings.Repeat("チ", 500) // errorsig caps NormalizedMessage at 500 runes
	msgB := strings.Repeat("<", 499) + "z"
	rows := []RecurringFailureRow{
		{SignatureID: "60000000-0000-4000-8000-000000000001", OccurrenceCount: 9, RatePer1k: &rate, DeltaRatePer1k: &rate, RatePer1k14d: &rate, LastSeenAt: base, NormalizedMessage: msgB},
		{SignatureID: "60000000-0000-4000-8000-000000000002", OccurrenceCount: 8, RatePer1k: &rate, DeltaRatePer1k: &rate, RatePer1k14d: &rate, LastSeenAt: base, NormalizedMessage: msgA},
		{SignatureID: "60000000-0000-4000-8000-000000000003", OccurrenceCount: 7, RatePer1k: &rate, LastSeenAt: base, NormalizedMessage: "zzz"},
	}
	_, next, _, hasNext, _ := testSliceFailuresCursorPage(rows, failuresCursor{}, false, FilterParams{Sort: SortNameAsc, Limit: 1})
	if !hasNext || next == nil {
		t.Fatalf("page 1 ('<'*499 key): hasNext=%v next=%v; rows remain", hasNext, next)
	}
	_, next2, _, hasNext2, _ := testSliceFailuresCursorPage(rows[1:], failuresCursor{}, false, FilterParams{Sort: SortNameAsc, Limit: 1})
	if !hasNext2 || next2 == nil {
		t.Fatalf("page (CJK*500 key): hasNext=%v next=%v; rows remain", hasNext2, next2)
	}
}

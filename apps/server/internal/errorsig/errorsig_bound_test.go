package errorsig

import (
	"runtime"
	"strings"
	"testing"
)

func TestComputeBoundsHugeInput(t *testing.T) {
	const allocBudget = 16 << 20
	const lineCap = 16 << 10

	tests := []struct {
		name string
		msg  string
	}{
		{"single huge line", "Error: boom " + strings.Repeat("12345 abc 0xdeadbeef ", 400_000)},
		{"huge multi-line", "Error: boom\n" + strings.Repeat("line 12345 abc\n", 600_000)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if len(tc.msg) < 8<<20 {
				t.Fatalf("fixture too small: %d", len(tc.msg))
			}
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			got := Compute(Input{ErrorMessage: tc.msg, ErrorStack: tc.msg})
			runtime.ReadMemStats(&after)
			if alloc := after.TotalAlloc - before.TotalAlloc; alloc > allocBudget {
				t.Fatalf("Compute allocated %d bytes, budget %d", alloc, allocBudget)
			}
			want := Compute(Input{ErrorMessage: tc.msg[:lineCap], ErrorStack: tc.msg[:lineCap]})
			if got.Fingerprint != want.Fingerprint {
				t.Fatalf("fingerprint differs from capped prefix: %s vs %s", got.Fingerprint, want.Fingerprint)
			}
		})
	}
}

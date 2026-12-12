package errorsig

import (
	"runtime"
	"strings"
	"testing"
)

func measureComputeAllocs(in Input) (Signature, uint64) {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	got := Compute(in)
	runtime.ReadMemStats(&after)
	return got, after.TotalAlloc - before.TotalAlloc
}

func TestComputeBoundsHugeInput(t *testing.T) {
	const lineCap = maxLineBytes

	tests := []struct {
		name string
		msg  string
	}{
		{"single huge line", "Error: boom " + strings.Repeat("12345 abc 0xdeadbeef ", 400_000)},
		{"huge multi-line", "Error: boom\n" + strings.Repeat("line 12345 abc\n", 600_000)},
		{"huge whitespace-only", strings.Repeat(" \t\n", 3_000_000)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if len(tc.msg) < 8<<20 {
				t.Fatalf("fixture too small: %d", len(tc.msg))
			}
			// Warm up once so one-time regex/sync setup does not skew cappedAlloc.
			capped := tc.msg[:maxRawBytes]
			_ = Compute(Input{ErrorMessage: capped, ErrorStack: capped})

			_, cappedAlloc := measureComputeAllocs(Input{ErrorMessage: capped, ErrorStack: capped})
			got, hugeAlloc := measureComputeAllocs(Input{ErrorMessage: tc.msg, ErrorStack: tc.msg})
			// Huge 8+ MiB input must stay bounded relative to the 64 KiB cap (O(1) in input size),
			// including under -race where escape analysis is disabled.
			if maxAllowed := cappedAlloc*2 + (1 << 20); hugeAlloc > maxAllowed {
				t.Fatalf("Compute allocated %d bytes on %d-byte input, expected <= %d (2*capped(%d) + 1 MiB)",
					hugeAlloc, len(tc.msg), maxAllowed, cappedAlloc)
			}
			want := Compute(Input{ErrorMessage: tc.msg[:lineCap], ErrorStack: tc.msg[:lineCap]})
			if got.Fingerprint != want.Fingerprint {
				t.Fatalf("fingerprint differs from capped prefix: %s vs %s", got.Fingerprint, want.Fingerprint)
			}
		})
	}
}

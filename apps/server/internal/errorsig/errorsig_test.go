package errorsig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

type goldenCorpus struct {
	GoldenCases       []goldenCase       `json:"golden_cases"`
	ValidationSamples []validationSample `json:"validation_samples"`
}

type goldenCase struct {
	Name           string `json:"name"`
	Framework      string `json:"framework"`
	Status         string `json:"status"`
	ErrorMessage   string `json:"error_message"`
	ErrorStack     string `json:"error_stack"`
	WantErrorClass string `json:"want_error_class"`
	WantNormalized string `json:"want_normalized"`
	WantTopFrame   string `json:"want_top_frame"`
	WantFallback   string `json:"want_fallback"`
}

type validationSample struct {
	ID           string `json:"id"`
	Framework    string `json:"framework"`
	Status       string `json:"status"`
	Cluster      string `json:"cluster"`
	ErrorMessage string `json:"error_message"`
	ErrorStack   string `json:"error_stack"`
}

type validationMetrics struct {
	TotalSamples       int
	DistinctClusters   int
	DistinctSignatures int
	FalseSplits        int
	FalseMerges        int
}

func loadGoldenCorpus(t *testing.T) goldenCorpus {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "golden_corpus.json"))
	if err != nil {
		t.Fatalf("read golden_corpus.json: %v", err)
	}
	var c goldenCorpus
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatalf("unmarshal golden_corpus.json: %v", err)
	}
	return c
}

func TestGoldenCorpus(t *testing.T) {
	corpus := loadGoldenCorpus(t)
	if len(corpus.GoldenCases) == 0 {
		t.Fatal("expected non-empty golden_cases")
	}

	seenFrameworks := map[string]bool{}
	seenFallbacks := map[string]bool{}

	for _, tc := range corpus.GoldenCases {
		t.Run(tc.Name, func(t *testing.T) {
			seenFrameworks[tc.Framework] = true
			sig := Compute(Input{
				Framework:    tc.Framework,
				Status:       tc.Status,
				ErrorMessage: tc.ErrorMessage,
				ErrorStack:   tc.ErrorStack,
			})

			if sig.AlgoVersion != AlgoVersion {
				t.Fatalf("AlgoVersion = %d, want %d", sig.AlgoVersion, AlgoVersion)
			}
			if sig.ErrorClass != tc.WantErrorClass {
				t.Errorf("ErrorClass = %q, want %q", sig.ErrorClass, tc.WantErrorClass)
			}
			if sig.NormalizedMessage != tc.WantNormalized {
				t.Errorf("NormalizedMessage = %q, want %q", sig.NormalizedMessage, tc.WantNormalized)
			}
			if sig.TopFrame != tc.WantTopFrame {
				t.Errorf("TopFrame = %q, want %q", sig.TopFrame, tc.WantTopFrame)
			}
			if sig.Fallback != tc.WantFallback {
				t.Errorf("Fallback = %q, want %q", sig.Fallback, tc.WantFallback)
			}
			if len(sig.Fingerprint) != 64 {
				t.Errorf("Fingerprint length = %d, want 64 hex chars", len(sig.Fingerprint))
			}
			if utf8.RuneCountInString(sig.NormalizedMessage) > maxNormalizedRunes {
				t.Errorf("NormalizedMessage rune count exceeded %d", maxNormalizedRunes)
			}
			if sig.Fallback != "" {
				key := sig.Fallback
				if strings.HasPrefix(key, "no-error:") {
					key = "no-error"
				}
				seenFallbacks[key] = true
			}
		})
	}

	for _, fw := range []string{"playwright", "cypress", "detox", "maestro"} {
		if !seenFrameworks[fw] {
			t.Errorf("missing golden case for framework %q", fw)
		}
	}
	for _, fb := range []string{"spec-did-not-run", "interrupted", "timeout", "no-error"} {
		if !seenFallbacks[fb] {
			t.Errorf("missing golden case for fallback %q", fb)
		}
	}
}

func TestVersion2FingerprintEncodingPinned(t *testing.T) {
	// Pinned SHA-256 of "1:2|12:TimeoutError|47:TimeoutError: waiting for #submit-1 after <dur>|19:specs/login.spec.ts"
	const wantFingerprint = "636a198c578ed4f6d4b0b57c8add532d14741cfcf1773280e28f1c0edd7ee24f"

	sig := Compute(Input{
		Framework:    "playwright",
		Status:       "failed",
		ErrorMessage: "TimeoutError: waiting for #submit-1 after 3000ms",
		ErrorStack:   "    at specs/login.spec.ts:10:2",
	})

	if sig.AlgoVersion != 2 {
		t.Fatalf("AlgoVersion = %d, want 2", sig.AlgoVersion)
	}
	if sig.ErrorClass != "TimeoutError" {
		t.Fatalf("ErrorClass = %q, want TimeoutError", sig.ErrorClass)
	}
	if sig.NormalizedMessage != "TimeoutError: waiting for #submit-1 after <dur>" {
		t.Fatalf("NormalizedMessage = %q", sig.NormalizedMessage)
	}
	if sig.TopFrame != "specs/login.spec.ts:10:2" {
		t.Fatalf("TopFrame = %q, want specs/login.spec.ts:10:2", sig.TopFrame)
	}
	if sig.Fingerprint != wantFingerprint {
		t.Fatalf("Fingerprint = %s, want pinned %s", sig.Fingerprint, wantFingerprint)
	}

	// Line-number shift in the same spec file preserves fingerprint; different spec file separates it.
	shifted := Compute(Input{
		Framework:    "playwright",
		Status:       "failed",
		ErrorMessage: "TimeoutError: waiting for #submit-1 after 3000ms",
		ErrorStack:   "    at specs/login.spec.ts:99:5",
	})
	if shifted.Fingerprint != sig.Fingerprint {
		t.Fatalf("line shift changed fingerprint: %s vs %s", shifted.Fingerprint, sig.Fingerprint)
	}
	otherFile := Compute(Input{
		Framework:    "playwright",
		Status:       "failed",
		ErrorMessage: "TimeoutError: waiting for #submit-1 after 3000ms",
		ErrorStack:   "    at specs/other.spec.ts:10:2",
	})
	if otherFile.Fingerprint == sig.Fingerprint {
		t.Fatalf("different spec file collided on fingerprint %s", otherFile.Fingerprint)
	}
}

func TestNormalizeMessageUTF8TruncationAndDeterminism(t *testing.T) {
	prefix := "Error: " + strings.Repeat("界", 520)
	got := NormalizeMessage(prefix)
	if !utf8.ValidString(got) {
		t.Fatalf("NormalizeMessage returned invalid UTF-8: %q", got)
	}
	if n := utf8.RuneCountInString(got); n != maxNormalizedRunes {
		t.Fatalf("rune count = %d, want %d", n, maxNormalizedRunes)
	}

	in := Input{
		Framework:    "playwright",
		Status:       "failed",
		ErrorMessage: "Error: request to https://host-1.example/api failed for 550e8400-e29b-41d4-a716-446655440000",
		ErrorStack:   "    at specs/a.spec.ts:10:2",
	}
	s1 := Compute(in)
	in.ErrorMessage = "Error: request to https://host-2.example/other failed for 11111111-2222-3333-4444-555555555555"
	in.ErrorStack = "    at specs/a.spec.ts:99:1"
	s2 := Compute(in)
	if s1.Fingerprint != s2.Fingerprint {
		t.Errorf("expected same fingerprint across dynamic values and line shift, got %s vs %s", s1.Fingerprint, s2.Fingerprint)
	}
	if s1.SampleMessage == s2.SampleMessage {
		t.Errorf("expected SampleMessage to preserve raw first line, got identical %q", s1.SampleMessage)
	}
	in.ErrorStack = "    at specs/b.spec.ts:99:1"
	s3 := Compute(in)
	if s1.Fingerprint == s3.Fingerprint {
		t.Errorf("expected different fingerprint across spec files, got identical %s", s1.Fingerprint)
	}
}

func TestTop50ValidationComparison(t *testing.T) {
	corpus := loadGoldenCorpus(t)
	if len(corpus.ValidationSamples) < 50 {
		t.Fatalf("validation_samples = %d, want >= 50", len(corpus.ValidationSamples))
	}

	withFile := evaluateCorpus(corpus.ValidationSamples, false)
	withTF := evaluateCorpus(corpus.ValidationSamples, true)

	t.Logf("samples=%d clusters=%d | frame_file: sigs=%d splits=%d merges=%d | with_top_frame: sigs=%d splits=%d merges=%d",
		withFile.TotalSamples, withFile.DistinctClusters,
		withFile.DistinctSignatures, withFile.FalseSplits, withFile.FalseMerges,
		withTF.DistinctSignatures, withTF.FalseSplits, withTF.FalseMerges,
	)

	// Record framework no-usable-error distribution for SEC-11524 validation report.
	noErrByFW := map[string]int{}
	totalByFW := map[string]int{}
	for _, s := range corpus.ValidationSamples {
		totalByFW[s.Framework]++
		sig := Compute(Input{
			Framework:    s.Framework,
			Status:       s.Status,
			ErrorMessage: s.ErrorMessage,
			ErrorStack:   s.ErrorStack,
		})
		if sig.Fallback != "" {
			noErrByFW[s.Framework]++
		}
	}
	t.Logf("framework totals=%v fallbacks=%v", totalByFW, noErrByFW)

	if withFile.FalseMerges != 0 {
		t.Errorf("frame_file false merges = %d, want 0", withFile.FalseMerges)
	}
	if withTF.FalseSplits <= withFile.FalseSplits {
		t.Errorf("expected with_top_frame to produce more false splits than frame_file (%d vs %d)",
			withTF.FalseSplits, withFile.FalseSplits)
	}
	if withFile.FalseSplits+withFile.FalseMerges >= withTF.FalseSplits+withTF.FalseMerges {
		t.Errorf("expected frame_file total clustering errors (%d) < with_top_frame (%d)",
			withFile.FalseSplits+withFile.FalseMerges, withTF.FalseSplits+withTF.FalseMerges)
	}
}

func evaluateCorpus(samples []validationSample, includeTopFrame bool) validationMetrics {
	clusterSigs := map[string]map[string]bool{}
	sigClusters := map[string]map[string]bool{}

	for _, s := range samples {
		sig := computeWithOptions(Input{
			Framework:    s.Framework,
			Status:       s.Status,
			ErrorMessage: s.ErrorMessage,
			ErrorStack:   s.ErrorStack,
		}, includeTopFrame)

		if clusterSigs[s.Cluster] == nil {
			clusterSigs[s.Cluster] = map[string]bool{}
		}
		clusterSigs[s.Cluster][sig.Fingerprint] = true

		if sigClusters[sig.Fingerprint] == nil {
			sigClusters[sig.Fingerprint] = map[string]bool{}
		}
		sigClusters[sig.Fingerprint][s.Cluster] = true
	}

	var falseSplits, falseMerges int
	for _, sigs := range clusterSigs {
		if len(sigs) > 1 {
			falseSplits += len(sigs) - 1
		}
	}
	for _, clusters := range sigClusters {
		if len(clusters) > 1 {
			falseMerges += len(clusters) - 1
		}
	}

	return validationMetrics{
		TotalSamples:       len(samples),
		DistinctClusters:   len(clusterSigs),
		DistinctSignatures: len(sigClusters),
		FalseSplits:        falseSplits,
		FalseMerges:        falseMerges,
	}
}

func TestEdgeCaseRegressions(t *testing.T) {
	const (
		errClassError   = "Error"
		testFrameA      = "specs/a.spec.ts:10:2"
		noErrPlaywright = "no-error:unknown:playwright"
	)

	t.Run("non_selector_brackets_and_unpaired_bracket", func(t *testing.T) {
		got := NormalizeMessage("Error: [worker 3] expected [10, 20] got [10, 30]")
		want := "Error: [worker <num>] expected [<num>, <num>] got [<num>, <num>]"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}

		got2 := NormalizeMessage(`Error: array[0 failed after 3000ms at [data-testid="x-1"]`)
		want2 := `Error: array[<num> failed after <dur> at [data-testid="x-1"]`
		if got2 != want2 {
			t.Errorf("got %q, want %q", got2, want2)
		}
	})

	t.Run("chained_css_selectors_preserved", func(t *testing.T) {
		got := NormalizeMessage("Error: element .foo-1.bar-2 not visible")
		want := "Error: element .foo-1.bar-2 not visible"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}

		got2 := NormalizeMessage(`Error: #id-1.cls-2[data-testid="x-3"].active-4 missing after 200ms`)
		want2 := `Error: #id-1.cls-2[data-testid="x-3"].active-4 missing after <dur>`
		if got2 != want2 {
			t.Errorf("got %q, want %q", got2, want2)
		}
	})

	t.Run("nested_parens_in_locators", func(t *testing.T) {
		got := NormalizeMessage("Error: locator('div:nth-child(2) > button.item-3') not found")
		want := "Error: locator('div:nth-child(2) > button.item-3') not found"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}

		got2 := NormalizeMessage("Error: getByRole('button', { name: 'Foo (1)' }) timed out after 5000ms")
		want2 := "Error: getByRole('button', { name: 'Foo (1)' }) timed out after <dur>"
		if got2 != want2 {
			t.Errorf("got %q, want %q", got2, want2)
		}
	})

	t.Run("frame_normalization_and_internal_runtime_filter", func(t *testing.T) {
		if got := ExtractTopFrame("    at Object.<anonymous> (/opt/actions/work/mattermost/mattermost/e2e/foo.spec.ts:10:2)", ""); got != "Object.<anonymous> (<repo>/e2e/foo.spec.ts:10:2)" {
			t.Errorf("runner prefix frame = %q", got)
		}
		if got := ExtractTopFrame("    at Context.eval (webpack:///./src/foo.ts:12:3)", ""); got != "Context.eval (src/foo.ts:12:3)" {
			t.Errorf("webpack triple-slash frame = %q", got)
		}
		if got := ExtractTopFrame("    at internal/main/run_main_module.js:17:47\n    at specs/my.spec.ts:10:1", ""); got != "specs/my.spec.ts:10:1" {
			t.Errorf("node internal frame not skipped: %q", got)
		}
		if got := ExtractTopFrame("    at apps/server/internal/errorsig/foo.go:42", ""); got != "apps/server/internal/errorsig/foo.go:42" {
			t.Errorf("app internal dir wrongly skipped: %q", got)
		}
	})

	t.Run("compound_durations", func(t *testing.T) {
		got := NormalizeMessage("TimeoutError: failed after 1m30s (total 2h5m)")
		want := "TimeoutError: failed after <dur> (total <dur>)"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("prose_id_normalized_while_selector_attrs_preserved", func(t *testing.T) {
		got := NormalizeMessage(`Error: failed for user id: "987654" in attempt 3 for id="row_9" testID="btn_1" accessibilityLabel="tab-2"`)
		want := `Error: failed for user id: "<num>" in attempt <num> for id="row_9" testID="btn_1" accessibilityLabel="tab-2"`
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("bare_error_header_multiline", func(t *testing.T) {
		s1 := Compute(Input{
			Framework:    "playwright",
			Status:       "failed",
			ErrorMessage: "Error:\nConnection refused to http://127.0.0.1:8065\n    at specs/a.spec.ts:10:2",
		})
		s2 := Compute(Input{
			Framework:    "playwright",
			Status:       "failed",
			ErrorMessage: "Error:\nTimeout after 3000ms\n    at specs/b.spec.ts:20:3",
		})
		if s1.ErrorClass != errClassError || s1.NormalizedMessage != "Error: Connection refused to <url>" {
			t.Errorf("unexpected s1: class=%q norm=%q", s1.ErrorClass, s1.NormalizedMessage)
		}
		if s1.TopFrame != testFrameA {
			t.Errorf("unexpected s1.TopFrame = %q", s1.TopFrame)
		}
		if s1.Fingerprint == s2.Fingerprint {
			t.Errorf("unrelated bare Error: failures collided on fingerprint %s", s1.Fingerprint)
		}

		s3 := Compute(Input{
			Framework:    "detox",
			Status:       "failed",
			ErrorMessage: "Error\nExpected true, got false",
		})
		if s3.ErrorClass != errClassError || s3.NormalizedMessage != "Error: Expected true, got false" {
			t.Errorf("unexpected s3: class=%q norm=%q", s3.ErrorClass, s3.NormalizedMessage)
		}

		s4 := Compute(Input{
			Framework:    "playwright",
			Status:       "failed",
			ErrorMessage: "Error:\n    at " + testFrameA,
		})
		if s4.NormalizedMessage != "Error:" || s4.TopFrame != testFrameA {
			t.Errorf("unexpected s4: norm=%q frame=%q", s4.NormalizedMessage, s4.TopFrame)
		}
	})

	t.Run("nul_sentinel_collision_and_short_invalid_utf8", func(t *testing.T) {
		got := NormalizeMessage("Error: weird \x00SEL0\x00 in #btn-1")
		want := "Error: weird SEL0 in #btn-1"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}

		sig := Compute(Input{
			Framework:    "playwright",
			Status:       "failed",
			ErrorMessage: "Error: bad\xff\xfeutf8\x00",
			ErrorStack:   "    at specs/a.spec.ts:1:1\xff",
		})
		for _, field := range []string{sig.NormalizedMessage, sig.SampleMessage, sig.TopFrame} {
			if !utf8.ValidString(field) || strings.ContainsRune(field, 0) {
				t.Errorf("invalid UTF-8 or NUL in field %q", field)
			}
		}

		emptyInvalid := Compute(Input{
			Framework:    "playwright",
			Status:       "failed",
			ErrorMessage: "\xff\xfe",
		})
		if emptyInvalid.Fallback != noErrPlaywright {
			t.Errorf("Fallback = %q, want %s", emptyInvalid.Fallback, noErrPlaywright)
		}
	})

	t.Run("stack_only_uses_fallback_while_preserving_header_and_top_frame", func(t *testing.T) {
		timedOutSig := Compute(Input{
			Framework:  "playwright",
			Status:     "timedOut",
			ErrorStack: "    at " + testFrameA,
		})
		if timedOutSig.Fallback != fallbackTimeout || timedOutSig.NormalizedMessage != fallbackTimeout {
			t.Errorf("timedOut stack-only got fallback=%q norm=%q, want timeout", timedOutSig.Fallback, timedOutSig.NormalizedMessage)
		}
		if timedOutSig.TopFrame != testFrameA {
			t.Errorf("timedOut TopFrame = %q, want %s", timedOutSig.TopFrame, testFrameA)
		}

		interruptedSig := Compute(Input{
			Framework:  "cypress",
			Status:     "interrupted",
			ErrorStack: "    at " + testFrameA,
		})
		if interruptedSig.Fallback != "interrupted" || interruptedSig.NormalizedMessage != "interrupted" {
			t.Errorf("interrupted stack-only got fallback=%q norm=%q, want interrupted", interruptedSig.Fallback, interruptedSig.NormalizedMessage)
		}

		noErrA := Compute(Input{
			Framework:  "playwright",
			Status:     "failed",
			ErrorStack: "    at " + testFrameA,
		})
		noErrAShift := Compute(Input{
			Framework:  "playwright",
			Status:     "failed",
			ErrorStack: "specs/a.spec.ts:99:1",
		})
		noErrB := Compute(Input{
			Framework:  "playwright",
			Status:     "failed",
			ErrorStack: "specs/b.spec.ts:99:1",
		})
		if noErrA.Fallback != noErrPlaywright || noErrB.Fallback != noErrPlaywright {
			t.Errorf("unexpected fallbacks: %q, %q", noErrA.Fallback, noErrB.Fallback)
		}
		if noErrA.Fingerprint != noErrAShift.Fingerprint {
			t.Errorf("stack-only default fingerprint differed across line shift: %s vs %s", noErrA.Fingerprint, noErrAShift.Fingerprint)
		}
		if noErrA.Fingerprint == noErrB.Fingerprint {
			t.Errorf("stack-only default fingerprint collided across filenames: %s", noErrA.Fingerprint)
		}
		if noErrA.TopFrame != testFrameA || noErrB.TopFrame != "specs/b.spec.ts:99:1" {
			t.Errorf("unexpected top frames: %q, %q", noErrA.TopFrame, noErrB.TopFrame)
		}

		withHeader := Compute(Input{
			Framework:  "playwright",
			Status:     "failed",
			ErrorStack: "Error: boom\n    at " + testFrameA,
		})
		if withHeader.ErrorClass != errClassError || withHeader.NormalizedMessage != "Error: boom" || withHeader.Fallback != "" {
			t.Errorf("stack header not preserved: class=%q norm=%q fallback=%q", withHeader.ErrorClass, withHeader.NormalizedMessage, withHeader.Fallback)
		}
		if withHeader.TopFrame != testFrameA {
			t.Errorf("TopFrame = %q, want %s", withHeader.TopFrame, testFrameA)
		}
	})

	t.Run("error_header_excluded_from_top_frame", func(t *testing.T) {
		if got := ExtractTopFrame("Error: Failed to load config.ts:12\n    at "+testFrameA, ""); got != testFrameA {
			t.Errorf("got %q, want %s", got, testFrameA)
		}
		if got := ExtractTopFrame("Error: Failed to load config.ts:12\nsrc/foo.ts:12:3", ""); got != "src/foo.ts:12:3" {
			t.Errorf("bare frame got %q, want src/foo.ts:12:3", got)
		}
		if got := ExtractTopFrame("Error: Failed to load config.ts:12", ""); got != "" {
			t.Errorf("header-only stack got %q, want empty", got)
		}
	})

	t.Run("windows_workspace_prefix_normalized_before_slashes", func(t *testing.T) {
		if got := ExtractTopFrame(`    at C:\a\repo\repo\specs\a.spec.ts:10:2`, ""); got != "<repo>/specs/a.spec.ts:10:2" {
			t.Errorf("windows frame = %q, want <repo>/specs/a.spec.ts:10:2", got)
		}
		if got := ExtractTopFrame(`    at Object.<anonymous> (C:\a\org\repo\specs\a.spec.ts:10:2)`, ""); got != "Object.<anonymous> (<repo>/specs/a.spec.ts:10:2)" {
			t.Errorf("windows callee frame = %q", got)
		}
	})

	t.Run("bare_absolute_frame_paths_with_spaces", func(t *testing.T) {
		const winFrame = `C:\Users\Jane Doe\project\specs\a.spec.ts:10:2`
		const wantWin = "C:/Users/Jane Doe/project/specs/a.spec.ts:10:2"
		if got := ExtractTopFrame(winFrame, ""); got != wantWin {
			t.Errorf("windows bare frame = %q, want %q", got, wantWin)
		}

		const posixFrame = "/Users/Jane Doe/project/specs/a.spec.ts:10:2"
		if got := ExtractTopFrame(posixFrame, ""); got != posixFrame {
			t.Errorf("posix bare frame = %q, want %q", got, posixFrame)
		}

		if got := ExtractTopFrame("file://"+posixFrame, ""); got != posixFrame {
			t.Errorf("file URI posix frame = %q, want %q", got, posixFrame)
		}
		if got := ExtractTopFrame("file:///C:/Users/Jane Doe/project/specs/a.spec.ts:10:2", ""); got != "/"+wantWin {
			t.Errorf("file URI windows frame = %q, want %q", got, "/"+wantWin)
		}

		if got := ExtractTopFrame("    at /Users/Jane Doe/actions/work/org/org/specs/a.spec.ts:10:2", ""); got != "<repo>/specs/a.spec.ts:10:2" {
			t.Errorf("work prefix with spaces = %q, want <repo>/specs/a.spec.ts:10:2", got)
		}
		if got := ExtractTopFrame("    at Object.<anonymous> (/Users/Jane Doe/actions/work/org/org/specs/a.spec.ts:10:2)", ""); got != "Object.<anonymous> (<repo>/specs/a.spec.ts:10:2)" {
			t.Errorf("callee work prefix with spaces = %q", got)
		}

		timedOutSig := Compute(Input{
			Framework:  "playwright",
			Status:     "timedOut",
			ErrorStack: winFrame,
		})
		if timedOutSig.Fallback != fallbackTimeout || timedOutSig.NormalizedMessage != fallbackTimeout {
			t.Errorf("timedOut bare windows frame got fallback=%q norm=%q, want timeout", timedOutSig.Fallback, timedOutSig.NormalizedMessage)
		}
		if timedOutSig.TopFrame != wantWin {
			t.Errorf("timedOut TopFrame = %q, want %q", timedOutSig.TopFrame, wantWin)
		}

		headerSig := Compute(Input{
			Framework:    "playwright",
			Status:       "failed",
			ErrorMessage: "Error:\n" + winFrame,
		})
		if headerSig.NormalizedMessage != "Error:" || headerSig.TopFrame != wantWin {
			t.Errorf("bare header + windows frame got norm=%q frame=%q", headerSig.NormalizedMessage, headerSig.TopFrame)
		}

		for _, prose := range []string{
			"Error: Failed to load config.ts:12",
			"Error: " + winFrame,
			"Failed to load specs/a.spec.ts:10:2",
			"// Failed to load config.ts:12",
			"/ Failed to load config.ts:12",
			`C:\ Failed to load config.ts:12`,
			"C: Failed to load config.ts:12",
			"/api/v1/users failed in config.ts:12",
			"/health check timed out in server.go:42",
			"/* comment mentioning config.ts:12",
			"/* see /foo/config.ts:12",
			"//comment/config.ts:12",
			"file:///api/v1/users failed in config.ts:12",
			"file://request failed in config.ts:12",
			`C:\Users\foo failed to load config.ts:12`,
			`C:\Users\Jane Doe\failed in config.ts:12`,
			"/api/v1/users failed in src/config.ts:12",
			"/api/v1/users failed while loading ./config.ts:12",
			"/foo/bar failed in baz/config.ts:12",
			"/var/log/test failed to import apps/server/config.go:42",
			"/GET /api/v1/users -> 500 in apps/api/handler.ts:42",
			`C:\Users\foo failed to load src\config.ts:12`,
			`C:\a (b failed in c\config.ts:12`,
			`C:\a (b failed in c)\d\config.ts:12`,
			`C:\Users\Jane Doe\something failed in src/config.ts:12`,
			"file://foo/bar failed in baz/config.ts:12",
			"file:///api/v1/users failed in src/config.ts:12",
			"/* see /foo/bar/config.ts:12",
			"// see /foo/bar/config.ts:12",
			"/ see /foo/bar/config.ts:12",
			`C:\Users\foo (2) failed in config.ts:10:2`,
			"/api/v1/users (2) failed in config.ts:10:2",
			`C:\Users\a (b) config.ts:10:2`,
		} {
			if got := ExtractTopFrame(prose, ""); got != "" {
				t.Errorf("prose %q wrongly matched as frame %q", prose, got)
			}
			if sig := Compute(Input{Framework: "playwright", Status: "failed", ErrorStack: prose}); sig.Fallback != "" {
				t.Errorf("prose %q wrongly collapsed to fallback %q", prose, sig.Fallback)
			}
		}
	})

	t.Run("dir_parens_and_unparenthesized_work_callees", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			in   string
			want string
		}{
			{"win_x86", `C:\Program Files (x86)\App\specs\a.spec.ts:10:2`, "C:/Program Files (x86)/App/specs/a.spec.ts:10:2"},
			{"win_x86_copy_number", `C:\Program Files (x86)\App\specs\a (1).spec.ts:10:2`, "C:/Program Files (x86)/App/specs/a (1).spec.ts:10:2"},
			{"win_x86_copy_number_callee", `    at myFunc (C:\Program Files (x86)\App\specs\a (1).spec.ts:10:2)`, "myFunc (C:/Program Files (x86)/App/specs/a (1).spec.ts:10:2)"},
			{"win_leading_paren_dir", `C:\(x86)\App\specs\a.spec.ts:10:2`, "C:/(x86)/App/specs/a.spec.ts:10:2"},
			{"win_x86_cy", `C:\Program Files (x86)\App\test.cy.ts:1`, "C:/Program Files (x86)/App/test.cy.ts:1"},
			{"posix_paren", "/Users/Jane (test)/project/specs/a.spec.ts:10:2", "/Users/Jane (test)/project/specs/a.spec.ts:10:2"},
			{"win_x86_work", `C:\Program Files (x86)\actions\work\org\org\specs\a.spec.ts:10:2`, "<repo>/specs/a.spec.ts:10:2"},
			{"win_x86_callee_work", `    at Object.<anonymous> (C:\Program Files (x86)\actions\work\org\org\specs\a.spec.ts:10:2)`, "Object.<anonymous> (<repo>/specs/a.spec.ts:10:2)"},
			{"win_unparen_callee_work", `    at myFunc C:\Users\Jane Doe\actions\work\org\org\specs\a.spec.ts:10:2`, "myFunc <repo>/specs/a.spec.ts:10:2"},
			{"uri_unparen_callee_work", "    at myFunc file:///Users/Jane Doe/actions/work/org/org/specs/a.spec.ts:10:2", "myFunc <repo>/specs/a.spec.ts:10:2"},
			{"win_root_work_paren", `    at myFunc (C:\work\org\org\specs\a.spec.ts:10:2)`, "myFunc (<repo>/specs/a.spec.ts:10:2)"},
			{"posix_root_work_paren", "    at myFunc (/work/org/org/specs/a.spec.ts:10:2)", "myFunc (<repo>/specs/a.spec.ts:10:2)"},
			{"win_root_work_unparen", `    at myFunc C:\work\org\org\specs\a.spec.ts:10:2`, "myFunc <repo>/specs/a.spec.ts:10:2"},
			{"posix_root_work_unparen", "    at myFunc /work/org/org/specs/a.spec.ts:10:2", "myFunc <repo>/specs/a.spec.ts:10:2"},
			{"mixed_root_work_unparen", `    at myFunc /work/org/org\specs\a.spec.ts:10:2`, "myFunc <repo>/specs/a.spec.ts:10:2"},
			{"uri_win_runner_work", "    at myFunc (file:///C:/Users/runner/work/org/org/specs/a.spec.ts:10:2)", "myFunc (<repo>/specs/a.spec.ts:10:2)"},
			{"uri_posix_runner_work", "    at myFunc (file:///Users/runner/work/org/org/specs/a.spec.ts:10:2)", "myFunc (<repo>/specs/a.spec.ts:10:2)"},
			{"bracket_slash_callee_paren", "    at Object.fn [as /bar] (/Users/Jane/work/org/org/specs/a.spec.ts:10:2)", "Object.fn [as /bar] (<repo>/specs/a.spec.ts:10:2)"},
			{"bracket_slash_callee_unparen", "    at Object.fn [as /bar] /Users/Jane/work/org/org/specs/a.spec.ts:10:2", "Object.fn [as /bar] <repo>/specs/a.spec.ts:10:2"},
			{"nested_gh_work_not_rechopped", "    at myFunc (/home/runner/work/org/repo/packages/work/a/a/b.ts:10:2)", "myFunc (<repo>/packages/work/a/a/b.ts:10:2)"},
			{"nested_win_work_not_rechopped", `    at myFunc (C:\a\org\repo\packages\work\a\a\b.ts:10:2)`, "myFunc (<repo>/packages/work/a/a/b.ts:10:2)"},
			{"nested_custom_work_not_rechopped", "    at myFunc (/opt/actions/work/mattermost/mattermost/apps/work/a/a/b.ts:10:2)", "myFunc (<repo>/apps/work/a/a/b.ts:10:2)"},
			{"unrooted_relative_work_untouched", "    at myFunc (src/work/a/a/b.ts:10:2)", "myFunc (src/work/a/a/b.ts:10:2)"},
			{"unmatched_trailing_paren", "    at interactive_dialog_plugin_helper.ts:224:78)", "interactive_dialog_plugin_helper.ts:224:78"},
			{"extra_trailing_paren_keeps_balanced_group", "    at myFunc (src/a.ts:10:2))", "myFunc (src/a.ts:10:2)"},
		} {
			if got := ExtractTopFrame(tc.in, ""); got != tc.want {
				t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
			}
		}

		timedOutSig := Compute(Input{
			Framework:  "playwright",
			Status:     "timedOut",
			ErrorStack: `C:\Program Files (x86)\App\test.cy.ts:1`,
		})
		if timedOutSig.Fallback != fallbackTimeout || timedOutSig.NormalizedMessage != fallbackTimeout {
			t.Errorf("timedOut x86 frame got fallback=%q norm=%q, want timeout", timedOutSig.Fallback, timedOutSig.NormalizedMessage)
		}
		if timedOutSig.TopFrame != "C:/Program Files (x86)/App/test.cy.ts:1" {
			t.Errorf("timedOut TopFrame = %q", timedOutSig.TopFrame)
		}

		copyNumTimedOut := Compute(Input{
			Framework:  "playwright",
			Status:     "timedOut",
			ErrorStack: `C:\Program Files (x86)\App\specs\a (1).spec.ts:10:2`,
		})
		if copyNumTimedOut.Fallback != fallbackTimeout || copyNumTimedOut.NormalizedMessage != fallbackTimeout {
			t.Errorf("timedOut copy-number frame got fallback=%q norm=%q, want timeout", copyNumTimedOut.Fallback, copyNumTimedOut.NormalizedMessage)
		}
		if copyNumTimedOut.TopFrame != "C:/Program Files (x86)/App/specs/a (1).spec.ts:10:2" {
			t.Errorf("timedOut copy-number TopFrame = %q", copyNumTimedOut.TopFrame)
		}
	})

	t.Run("sep_prefixed_hex_and_generic_playwright_separation", func(t *testing.T) {
		got := NormalizeMessage("Error: ABAC-RemoveRule-a1b2c3d failed for @test-user_name.3295f9 and user-abcdef vs user-123456")
		want := "Error: ABAC-RemoveRule-<hex> failed for @test-user_name.<hex> and user-abcdef vs user-<num>"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
		s1 := Compute(Input{
			Framework:    "playwright",
			Status:       "failed",
			ErrorMessage: "Error: expect(locator).toBeVisible() failed",
			ErrorStack:   "    at e2e-tests/playwright/specs/a.spec.ts:12:4",
		})
		s2 := Compute(Input{
			Framework:    "playwright",
			Status:       "failed",
			ErrorMessage: "Error: expect(locator).toBeVisible() failed",
			ErrorStack:   "    at e2e-tests/playwright/specs/a.spec.ts:45:9",
		})
		s3 := Compute(Input{
			Framework:    "playwright",
			Status:       "failed",
			ErrorMessage: "Error: expect(locator).toBeVisible() failed",
			ErrorStack:   "    at e2e-tests/playwright/specs/b.spec.ts:12:4",
		})
		if s1.Fingerprint != s2.Fingerprint {
			t.Errorf("same spec line shift split fingerprint: %s vs %s", s1.Fingerprint, s2.Fingerprint)
		}
		if s1.Fingerprint == s3.Fingerprint {
			t.Errorf("different spec files merged generic assertion: %s", s1.Fingerprint)
		}

		// Wrapper callee prefix (e.g. Context.eval (...)) hashes the same frame file
		// as a bare frame under Compute, while ComputeWithOptions(in, true) distinguishes them.
		bareIn := Input{
			Framework:    "playwright",
			Status:       "failed",
			ErrorMessage: "Error: expect(locator).toBeVisible() failed",
			ErrorStack:   "    at specs/a.spec.ts:10:2",
		}
		wrappedIn := Input{
			Framework:    "playwright",
			Status:       "failed",
			ErrorMessage: "Error: expect(locator).toBeVisible() failed",
			ErrorStack:   "    at Context.eval (specs/a.spec.ts:99:5)",
		}
		bareSig, wrappedSig := Compute(bareIn), Compute(wrappedIn)
		if bareSig.Fingerprint != wrappedSig.Fingerprint {
			t.Errorf("callee wrapper changed default fingerprint: %s vs %s", bareSig.Fingerprint, wrappedSig.Fingerprint)
		}
		if wrappedSig.TopFrame != "Context.eval (specs/a.spec.ts:99:5)" {
			t.Errorf("TopFrame mutated: %q", wrappedSig.TopFrame)
		}
		if computeWithOptions(bareIn, true).Fingerprint == computeWithOptions(wrappedIn, true).Fingerprint {
			t.Errorf("expected full top_frame mode to distinguish bare vs wrapped frame")
		}
	})
}

func TestSelectorAndFrameRegressions(t *testing.T) {
	t.Parallel()

	t.Run("protect_selectors_before_dynamic_tokens_and_nested_markers", func(t *testing.T) {
		gotA := NormalizeMessage("Error: getByTestId('row-550e8400-e29b-41d4-a716-446655440000') missing for 11111111-1111-1111-1111-111111111111")
		gotB := NormalizeMessage("Error: getByTestId('row-660e8400-e29b-41d4-a716-446655440000') missing for 22222222-2222-2222-2222-222222222222")
		if gotA == gotB || !strings.Contains(gotA, "row-550e8400-") || !strings.Contains(gotA, "missing for <uuid>") {
			t.Fatalf("selector UUID not protected cleanly: A=%q B=%q", gotA, gotB)
		}

		nested := NormalizeMessage(`Error: [data-testid="getByText('Save 1')"] timed out after 3000ms`)
		wantNested := `Error: [data-testid="getByText('Save 1')"] timed out after <dur>`
		if nested != wantNested || strings.ContainsRune(nested, 0) {
			t.Fatalf("nested selector got %q, want %q", nested, wantNested)
		}
	})

	t.Run("frame_only_message_matches_stack_only", func(t *testing.T) {
		sig := Compute(Input{
			Framework:    "playwright",
			Status:       "timedOut",
			ErrorMessage: "at specs/a.spec.ts:10:2",
		})
		if sig.Fallback != fallbackTimeout || sig.NormalizedMessage != fallbackTimeout || sig.TopFrame != "specs/a.spec.ts:10:2" {
			t.Fatalf("got %+v, want timeout fallback with TopFrame", sig)
		}
	})

	t.Run("skip_synthetic_promise_all_and_keep_app_kotlin_namespace", func(t *testing.T) {
		gotPromise := ExtractTopFrame("    at async Promise.all (index 0)\n    at async run (specs/login.spec.ts:10:2)", "")
		if gotPromise != "async run (specs/login.spec.ts:10:2)" {
			t.Fatalf("promise frame got %q", gotPromise)
		}

		gotKotlin := ExtractTopFrame("    at kotlin.ResultKt.throwOnFailure(Result.kt:1)\n    at com.example.kotlin.LoginTest.run(LoginTest.kt:42)", "")
		if gotKotlin != "com.example.kotlin.LoginTest.run(LoginTest.kt:42)" {
			t.Fatalf("kotlin frame got %q", gotKotlin)
		}
	})

	t.Run("accept_spaced_basename_in_bare_os_path", func(t *testing.T) {
		sig := Compute(Input{
			Framework:  "playwright",
			Status:     "timedOut",
			ErrorStack: "/work/org/org/specs/login copy.spec.ts:10:2",
		})
		if sig.Fallback != fallbackTimeout || sig.TopFrame != "<repo>/specs/login copy.spec.ts:10:2" {
			t.Fatalf("got %+v", sig)
		}
	})

	t.Run("comparison_mode_length_prefixed_and_bare_header_runtime_detail", func(t *testing.T) {
		s1 := computeWithOptions(Input{Framework: "playwright", Status: "failed", ErrorMessage: "Error: A|B", ErrorStack: "    at specs/c.ts:10:2"}, true)
		s2 := computeWithOptions(Input{Framework: "playwright", Status: "failed", ErrorMessage: "Error: A", ErrorStack: "    at B|specs/c.ts:10:2"}, true)
		if s1.Fingerprint == s2.Fingerprint {
			t.Fatalf("pipe-delimited comparison hash collision: %s", s1.Fingerprint)
		}

		grpc := Compute(Input{
			Framework:    "playwright",
			Status:       "failed",
			ErrorMessage: "Error:\nio.grpc.StatusRuntimeException: UNAVAILABLE",
		})
		if grpc.NormalizedMessage != "Error: io.grpc.StatusRuntimeException: UNAVAILABLE" {
			t.Fatalf("bare header detail dropped: %q", grpc.NormalizedMessage)
		}
	})

	t.Run("url_frame_prose_and_resplit", func(t *testing.T) {
		if got := NormalizeMessage("Error: fetch https://host/files/550e8400-e29b-41d4-a716-446655440000/run-a failed"); got != "Error: fetch <url> failed" {
			t.Fatalf("url with embedded uuid got %q, want Error: fetch <url> failed", got)
		}
		if got := NormalizeMessage("at specs/a.spec.ts:10:2"); got != "" {
			t.Fatalf("frame-only NormalizeMessage got %q, want empty", got)
		}
		if got := ExtractTopFrame("", "at specs/a.spec.ts:10:2\nat specs/b.spec.ts:20:3"); got != "specs/a.spec.ts:10:2" {
			t.Fatalf("multi-line frame-only message got %q", got)
		}
		proseSig := Compute(Input{
			Framework:    "playwright",
			Status:       "failed",
			ErrorMessage: "at least one visible element is required",
		})
		if proseSig.Fallback != "" || proseSig.TopFrame != "" || proseSig.NormalizedMessage != "at least one visible element is required" {
			t.Fatalf("at-prefixed prose misclassified as frame: %+v", proseSig)
		}
		if got := ExtractTopFrame("    at myFunc (/home/runner/work/repo/repo/specs/a.ts:10:2))", ""); got != "myFunc (<repo>/specs/a.ts:10:2)" {
			t.Fatalf("extra trailing paren resplit got %q", got)
		}
	})

	t.Run("ipv6_ws_nodemodules_strict_at_frame", func(t *testing.T) {
		if got := NormalizeMessage("Error: connect http://[::1]:8065/login failed"); got != "Error: connect <url> failed" {
			t.Fatalf("ipv6 url with path got %q", got)
		}
		if got := NormalizeMessage("http://[::1]"); got != "<url>" {
			t.Fatalf("bare ipv6 url got %q", got)
		}
		if got := NormalizeMessage(`Error: [data-testid="row  1"]   missing`); got != `Error: [data-testid="row  1"] missing` {
			t.Fatalf("selector inner whitespace collapsed: %q", got)
		}
		if got := ExtractTopFrame("    at /src/not_node_modules/specs/login.ts:42:7\n    at specs/other.ts:1:1", ""); got != "/src/not_node_modules/specs/login.ts:42:7" {
			t.Fatalf("not_node_modules misclassified as runtime: %q", got)
		}
		proseLine := Compute(Input{
			Framework:    "playwright",
			Status:       "failed",
			ErrorMessage: "at least one rule must be defined in config.ts:12",
		})
		if proseLine.Fallback != "" || proseLine.TopFrame != "" || proseLine.NormalizedMessage != "at least one rule must be defined in config.ts:<num>" {
			t.Fatalf("at-prefixed prose with trailing line misclassified: %+v", proseLine)
		}
	})

	t.Run("url_parens_css_sibling_native_frames", func(t *testing.T) {
		a := NormalizeMessage("Error: download https://ci.example/artifacts/run(1)/worker-a.log failed")
		b := NormalizeMessage("Error: download https://ci.example/artifacts/run(1)/worker-b.log failed")
		if a != "Error: download <url> failed" || a != b {
			t.Fatalf("url with balanced parens not fully masked: %q vs %q", a, b)
		}
		for _, raw := range []string{
			"Error: download http://[::1]:8065/run(1)/worker-a.log failed",
			"Error: download https://ci.example/run((1))/worker-a.log failed",
		} {
			if got := NormalizeMessage(raw); got != "Error: download <url> failed" {
				t.Fatalf("url path parens not fully masked: %q -> %q", raw, got)
			}
		}
		if got := NormalizeMessage("Error: see (https://ci.example/run/1) for details"); got != "Error: see (<url>) for details" {
			t.Fatalf("unmatched closing paren swallowed into url: %q", got)
		}

		if got := NormalizeMessage("Error: #menu-1+.row-2 and #menu-1~.row-3 not visible after 3 tries"); got != "Error: #menu-1+.row-2 and #menu-1~.row-3 not visible after <num> tries" {
			t.Fatalf("css sibling combinator class not protected: %q", got)
		}

		if got := ExtractTopFrame("    at Array.map (<anonymous>)\n    at specs/login.ts:42:7", ""); got != "specs/login.ts:42:7" {
			t.Fatalf("native callback frame chosen over app frame: %q", got)
		}
		onlyNative := Compute(Input{Framework: "playwright", Status: "timedOut", ErrorStack: "    at Array.map (<anonymous>)"})
		if onlyNative.Fallback != fallbackTimeout || onlyNative.TopFrame != "Array.map (<anonymous>)" {
			t.Fatalf("native-only stack: %+v", onlyNative)
		}

		prose := Compute(Input{Framework: "playwright", Status: "timedOut", ErrorMessage: "at login (retry:2)"})
		if prose.Fallback != "" || prose.TopFrame != "" {
			t.Fatalf("numeric suffix alone accepted as frame location: %+v", prose)
		}
		for _, frame := range []string{"at login (login.ts:2)", "at Object.readFileSync (node:fs:453:20)", "at sun.reflect.NativeMethodAccessorImpl.invoke0(Native Method)"} {
			if !isFrameLine(frame) {
				t.Fatalf("%q no longer recognized as a frame", frame)
			}
		}

		spaced := Compute(Input{Framework: "playwright", Status: "timedOut", ErrorStack: "    at /work/org/org/specs/login smoke test.spec.ts:10:2"})
		if spaced.Fallback != fallbackTimeout || spaced.TopFrame != "<repo>/specs/login smoke test.spec.ts:10:2" {
			t.Fatalf("multiword basename in explicit at-frame: %+v", spaced)
		}

		nodeOnly := Compute(Input{Framework: "playwright", Status: "timedOut", ErrorStack: "    at node:internal/process/task_queues:95:5"})
		if nodeOnly.Fallback != fallbackTimeout || nodeOnly.TopFrame != "" {
			t.Fatalf("extensionless node runtime frame used as error text: %+v", nodeOnly)
		}
		if cls := ExtractErrorClass("io.grpc.StatusRuntimeException: UNAVAILABLE"); cls != "io.grpc.StatusRuntimeException" {
			t.Fatalf("runtime error header lost its class: %q", cls)
		}
		grpc := Compute(Input{Framework: "maestro", Status: "failed", ErrorMessage: "io.grpc.StatusRuntimeException: UNAVAILABLE"})
		if grpc.Fallback != "" || grpc.NormalizedMessage != "io.grpc.StatusRuntimeException: UNAVAILABLE" {
			t.Fatalf("runtime error header treated as frame: %+v", grpc)
		}
	})
}

func TestFallbackSignaturesAllFrameworksAndWhitespace(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		in       Input
		wantFB   string
		wantNorm string
	}{
		{
			name:     "spec_did_not_run_case_and_ansi",
			in:       Input{Framework: "playwright", Status: "failed", ErrorMessage: "\x1b[31m  SPEC-DID-NOT-RUN \x1b[0m\n"},
			wantFB:   "spec-did-not-run",
			wantNorm: "spec-did-not-run",
		},
		{
			name:     "interrupted_empty_message",
			in:       Input{Framework: "detox", Status: "interrupted", ErrorMessage: "\n────\n   "},
			wantFB:   "interrupted",
			wantNorm: "interrupted",
		},
		{
			name:     "timeout_timedOut_status",
			in:       Input{Framework: "playwright", Status: "timedOut"},
			wantFB:   "timeout",
			wantNorm: "timeout",
		},
		{
			name:     "timeout_lowercase_status",
			in:       Input{Framework: "cypress", Status: "timeout"},
			wantFB:   "timeout",
			wantNorm: "timeout",
		},
		{
			name:     "no_error_playwright",
			in:       Input{Framework: "playwright", Status: "failed", ErrorMessage: "   \n=====\n"},
			wantFB:   "no-error:unknown:playwright",
			wantNorm: "no-error:unknown:playwright",
		},
		{
			name:     "no_error_cypress",
			in:       Input{Framework: "cypress", Status: "failed"},
			wantFB:   "no-error:unknown:cypress",
			wantNorm: "no-error:unknown:cypress",
		},
		{
			name:     "no_error_detox_mixed_case",
			in:       Input{Framework: " Detox ", Status: "failed"},
			wantFB:   "no-error:unknown:detox",
			wantNorm: "no-error:unknown:detox",
		},
		{
			name:     "no_error_maestro",
			in:       Input{Framework: "maestro", Status: "failed"},
			wantFB:   "no-error:unknown:maestro",
			wantNorm: "no-error:unknown:maestro",
		},
		{
			name:     "no_error_empty_framework",
			in:       Input{Framework: "", Status: "failed"},
			wantFB:   "no-error:unknown:unknown",
			wantNorm: "no-error:unknown:unknown",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sig := Compute(tc.in)
			if sig.Fallback != tc.wantFB {
				t.Fatalf("Fallback = %q, want %q", sig.Fallback, tc.wantFB)
			}
			if sig.NormalizedMessage != tc.wantNorm {
				t.Fatalf("NormalizedMessage = %q, want %q", sig.NormalizedMessage, tc.wantNorm)
			}
		})
	}
}

func TestNormalizationAndHeadingRegressions(t *testing.T) {
	t.Parallel()

	t.Run("windows_temp_profile_with_spaces", func(t *testing.T) {
		a := NormalizeMessage(`Error: ENOENT C:\Users\Jane Doe\AppData\Local\Temp\run-alpha\out.log`)
		b := NormalizeMessage(`Error: ENOENT C:\Users\Jane Doe\AppData\Local\Temp\run-beta\out.log`)
		if a != "Error: ENOENT <tmp>" || a != b {
			t.Errorf("spaced profile not masked: a=%q b=%q", a, b)
		}
		single := NormalizeMessage(`Error: ENOENT C:\Users\jane\AppData\Local\Temp\run-alpha\out.log`)
		if single != "Error: ENOENT <tmp>" {
			t.Errorf("single-word profile got %q", single)
		}
	})

	t.Run("element_qualified_selectors_kept", func(t *testing.T) {
		cases := map[string][2]string{
			"Expected to find element: 'button.row-2'":    {"Expected to find element: 'button.row-2'", "Expected to find element: 'button.row-3'"},
			"Expected to find element: 'button#submit-2'": {"Expected to find element: 'button#submit-2'", "Expected to find element: 'button#submit-3'"},
			"Expected to find element: 'h2.title-1'":      {"Expected to find element: 'h2.title-1'", "Expected to find element: 'h2.title-2'"},
		}
		for name, in := range cases {
			a, b := NormalizeMessage(in[0]), NormalizeMessage(in[1])
			if a != in[0] || a == b {
				t.Errorf("%s: a=%q b=%q", name, a, b)
			}
		}
		if got := NormalizeMessage("Timed out after 5000ms waiting for 3 items"); got != "Timed out after <dur> waiting for <num> items" {
			t.Errorf("standalone numbers got %q", got)
		}
		if got := NormalizeMessage("Error: expected 3 to equal 4"); got != "Error: expected <num> to equal <num>" {
			t.Errorf("standalone numbers got %q", got)
		}
	})

	t.Run("non_element_prefix_still_masked", func(t *testing.T) {
		cases := map[string]string{
			"Error: open 'report.ab12cd34-5678-90ab-cdef-1234567890ab' failed": "Error: open 'report.<uuid>' failed",
			"Error: missing posts.k3x9p2m7q8r1t5w6y4z0a2b3c4 in cache":         "Error: missing posts.<hex> in cache",
		}
		for in, want := range cases {
			if got := NormalizeMessage(in); got != want {
				t.Errorf("%q: got %q want %q", in, got, want)
			}
		}
	})

	t.Run("non_error_single_token_headings_not_merged", func(t *testing.T) {
		for _, h := range []string{"Failed", "Timeout", "Warning", "PASS", "Expected", "index.js", "e.g."} {
			s := Compute(Input{Framework: "playwright", Status: "failed", ErrorMessage: h + "\nExpected Save to be visible"})
			if s.ErrorClass != "" || s.NormalizedMessage != h {
				t.Errorf("%q: class=%q norm=%q", h, s.ErrorClass, s.NormalizedMessage)
			}
		}
		s := Compute(Input{Framework: "playwright", Status: "failed", ErrorMessage: "java.lang.IllegalStateException\nbad state"})
		if s.ErrorClass != "java.lang.IllegalStateException" || s.NormalizedMessage != "java.lang.IllegalStateException: bad state" {
			t.Errorf("dotted exception: class=%q norm=%q", s.ErrorClass, s.NormalizedMessage)
		}
	})

	t.Run("colonless_class_heading_merges_next_line", func(t *testing.T) {
		s1 := Compute(Input{Framework: "playwright", Status: "failed", ErrorMessage: "AssertionError\nExpected Save to be visible"})
		s2 := Compute(Input{Framework: "playwright", Status: "failed", ErrorMessage: "AssertionError\nExpected true, got false"})
		if s1.ErrorClass != "AssertionError" || s1.NormalizedMessage != "AssertionError: Expected Save to be visible" {
			t.Errorf("unexpected s1: class=%q norm=%q", s1.ErrorClass, s1.NormalizedMessage)
		}
		if s1.Fingerprint == s2.Fingerprint {
			t.Errorf("colonless headings collided on fingerprint %s", s1.Fingerprint)
		}
	})

	t.Run("selectors_capped_decor_prefix_and_native_fallback", func(t *testing.T) {
		gotAttr := NormalizeMessage(`Error: request-id="550e8400-e29b-41d4-a716-446655440000" for id="row_9" data-testid="item-1" data-cy="cy-2" data-test="t-3" data-qa="q-4" testID="btn_1" accessibilityLabel="tab-2"`)
		wantAttr := `Error: request-id="<uuid>" for id="row_9" data-testid="item-1" data-cy="cy-2" data-test="t-3" data-qa="q-4" testID="btn_1" accessibilityLabel="tab-2"`
		if gotAttr != wantAttr {
			t.Errorf("hyphenated attribute boundary:\ngot:  %q\nwant: %q", gotAttr, wantAttr)
		}

		decorPrefix := strings.Repeat("=", maxLineBytes) + "boom"
		sigStackFallback := Compute(Input{
			Framework:    "playwright",
			Status:       "failed",
			ErrorMessage: decorPrefix,
			ErrorStack:   "Error: connection lost\n    at specs/login.ts:10:2",
		})
		if sigStackFallback.ErrorClass != "Error" || sigStackFallback.NormalizedMessage != "Error: connection lost" || sigStackFallback.TopFrame != "specs/login.ts:10:2" || sigStackFallback.Fallback != "" {
			t.Errorf("capped decorative prefix did not fall back to stack: %+v", sigStackFallback)
		}

		sigEmptyFallback := Compute(Input{
			Framework:    "playwright",
			Status:       "failed",
			ErrorMessage: decorPrefix,
		})
		if sigEmptyFallback.Fallback != "no-error:unknown:playwright" || sigEmptyFallback.NormalizedMessage != "no-error:unknown:playwright" {
			t.Errorf("capped decorative prefix without stack did not hit empty fallback: %+v", sigEmptyFallback)
		}

		const loginFrame = "specs/login.ts:42:7"
		if got := ExtractTopFrame("    at Array.map (<anonymous>)", "    at "+loginFrame); got != loginFrame {
			t.Errorf("msg app frame should beat stack native callback, got %q", got)
		}

		if got := ExtractTopFrame("    at Array.map (<anonymous>))\n    at "+loginFrame, ""); got != loginFrame {
			t.Errorf("repaired native callback with extra paren not deprioritized: %q", got)
		}
		if got := ExtractTopFrame("    at Array.map (<anonymous>))", ""); got != "Array.map (<anonymous>)" {
			t.Errorf("repaired native callback alone got %q", got)
		}
	})
}

func TestFingerprintFrameFileEquivalence(t *testing.T) {
	t.Parallel()

	fp := func(msg, stack string) string {
		return Compute(Input{Framework: "playwright", Status: "failed", ErrorMessage: msg, ErrorStack: stack}).Fingerprint
	}
	const msg = "Error: boom"

	for _, tc := range []struct {
		name string
		a, b string
		same bool
	}{
		{"github_workspace_matches_relative", "    at specs/a.spec.ts:10:2", "    at /home/runner/work/org/org/specs/a.spec.ts:10:2", true},
		{"windows_workspace_matches_relative", "    at specs/a.spec.ts:10:2", `    at D:\a\org\org\specs\a.spec.ts:10:2`, true},
		{"unparenthesised_callee_matches_parenthesised", "    at myFunc (/home/runner/work/org/org/specs/a.spec.ts:10:2)", "    at myFunc /home/runner/work/org/org/specs/a.spec.ts:10:2", true},
		{"async_callee_on_webpack_frame_matches_parenthesised", "    at async webpack://mm/./e2e/x.js:1:2", "    at Context.eval (webpack://mm/./e2e/x.js:1:2)", true},
		{"different_file_differs", "    at specs/a.spec.ts:10:2", "    at /home/runner/work/org/org/specs/b.spec.ts:10:2", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := fp(msg, tc.a) == fp(msg, tc.b); got != tc.same {
				t.Fatalf("equal fingerprints = %v, want %v", got, tc.same)
			}
		})
	}

	t.Run("pipe_in_message_does_not_collide_with_frame", func(t *testing.T) {
		if fp("Error: A|B", "    at specs/c.ts:1:1") == fp("Error: A", "    at B|specs/c.ts:1:1") {
			t.Fatal("field-boundary collision")
		}
	})
}

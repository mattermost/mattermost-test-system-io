package kpi

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCachedQueryConditional_SkipsPoisoningOnDegraded(t *testing.T) {
	s := &Store{CacheTTL: 5 * time.Second, CacheMaxEntries: 16}

	var calls atomic.Int32
	gate := make(chan struct{})
	leaderStarted := make(chan struct{})
	const workers = 10
	var wg sync.WaitGroup
	results := make([]int, workers)
	errs := make([]error, workers)

	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			val, err := cachedQueryConditional(t.Context(), s, "degraded-key", func(context.Context) (int, bool, error) {
				if calls.Add(1) == 1 {
					close(leaderStarted)
					<-gate
				}
				return 99, false, nil // shouldCache = false (degraded)
			})
			results[idx] = val
			errs[idx] = err
		}(i)
	}

	<-leaderStarted
	close(gate)
	wg.Wait()

	for i := range workers {
		if errs[i] != nil {
			t.Fatalf("worker %d err = %v", i, errs[i])
		}
		if results[i] != 99 {
			t.Fatalf("worker %d got %d, want 99", i, results[i])
		}
	}

	c := s.getCache()
	c.mu.Lock()
	_, stored := c.entries["degraded-key"]
	c.mu.Unlock()
	if stored {
		t.Fatal("degraded entry should not remain in cache entries")
	}

	// Next healthy call must compute fresh and store in cache.
	prevCalls := calls.Load()
	val, err := cachedQueryConditional(t.Context(), s, "degraded-key", func(context.Context) (int, bool, error) {
		calls.Add(1)
		return 100, true, nil
	})
	if err != nil {
		t.Fatalf("healthy call err = %v", err)
	}
	if val != 100 {
		t.Fatalf("healthy call got %d, want 100", val)
	}
	if calls.Load() != prevCalls+1 {
		t.Fatalf("expected healthy call to execute compute, calls=%d prev=%d", calls.Load(), prevCalls)
	}

	// Cached hit should not re-execute compute.
	val2, err := cachedQueryConditional(t.Context(), s, "degraded-key", func(context.Context) (int, bool, error) {
		calls.Add(1)
		return 101, true, nil
	})
	if err != nil || val2 != 100 {
		t.Fatalf("cached hit got (%d, %v), want (100, nil)", val2, err)
	}
	if calls.Load() != prevCalls+1 {
		t.Fatalf("expected cache hit without compute, calls=%d prev=%d", calls.Load(), prevCalls)
	}
}

func TestParseKPIEndpointQueryAndAllowlistHelpers(t *testing.T) {
	now := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)

	sq, vals := ParseKPIEndpointQuery("window=invalid&limit=9999&bad=%ZZ&sort=bogus&ok=yes", now, AllowlistOptions{
		DefaultWindow:  Window14d,
		WithPagination: true,
		AllowedSorts:   []string{SortImpactDesc, SortOccurrencesDesc},
		DefaultSort:    SortImpactDesc,
	})
	if sq.Filters.Window != Window14d {
		t.Fatalf("Window = %q, want %q", sq.Filters.Window, Window14d)
	}
	if sq.Filters.Limit != 100 {
		t.Fatalf("Limit = %d, want 100", sq.Filters.Limit)
	}
	if sq.Filters.Sort != SortImpactDesc {
		t.Fatalf("Sort = %q, want %q", sq.Filters.Sort, SortImpactDesc)
	}
	if len(sq.Notices) == 0 {
		t.Fatal("expected notices for invalid query params")
	}
	if vals.Get("ok") != "yes" {
		t.Fatalf("expected valid param ok=yes preserved, got %q", vals.Get("ok"))
	}

	var notices []string
	AppendNoticeUnique(&notices, "first")
	AppendNoticeUnique(&notices, "first")
	AppendNoticeUnique(&notices, "")
	if len(notices) != 1 {
		t.Fatalf("AppendNoticeUnique len = %d, want 1", len(notices))
	}

	type curPayload struct {
		Score float64 `json:"s"`
		ID    string  `json:"id"`
	}
	if _, ok := DecodeCursorPermissive[curPayload]("not-valid-base64!", nil, &notices); ok {
		t.Fatal("expected malformed cursor to return ok=false")
	}
	if len(notices) != 2 {
		t.Fatalf("expected notice appended for invalid cursor, notices=%v", notices)
	}

	encoded, err := EncodeCursor(curPayload{Score: 42.5, ID: "abc"})
	if err != nil {
		t.Fatalf("EncodeCursor: %v", err)
	}
	decoded, ok := DecodeCursorPermissive(encoded, func(c curPayload) bool { return c.ID != "" }, &notices)
	if !ok || decoded.ID != "abc" || decoded.Score != 42.5 {
		t.Fatalf("DecodeCursorPermissive valid = (%+v, %v)", decoded, ok)
	}

	gotEnum := SanitizeEnumParam("verdict", "INVALID", "all", []string{"all", "blocked", "unblocked"}, nil, &notices)
	if gotEnum != "all" {
		t.Fatalf("SanitizeEnumParam fallback = %q, want all", gotEnum)
	}
	gotAlias := SanitizeEnumParam("metric", "main-pass", MetricMainPassRate, []string{MetricMainPassRate, MetricFirstTryTestRate}, map[string]string{"main-pass": MetricMainPassRate}, &notices)
	if gotAlias != MetricMainPassRate {
		t.Fatalf("SanitizeEnumParam alias = %q, want %q", gotAlias, MetricMainPassRate)
	}

	longQ := strings.Repeat("x", 150) + "\x01"
	sanitizedQ := SanitizeSearchQuery(longQ, 128, &notices)
	if len([]rune(sanitizedQ)) != 128 {
		t.Fatalf("SanitizeSearchQuery len = %d, want 128", len([]rune(sanitizedQ)))
	}
	if got := EscapeILIKE(`100%_test\path`); got != `100\%\_test\\path` {
		t.Fatalf("EscapeILIKE = %q", got)
	}
}

func TestGradeFormattingHelpers(t *testing.T) {
	p := func(v float64) *float64 { return &v }
	const improving = "Improving"

	if got := DirectionLabelWithSamples(MetricMainPassRate, p(88), 10, p(82), 10); got != improving {
		t.Fatalf("DirectionLabelWithSamples main-pass up = %q", got)
	}
	if got := DirectionLabelWithSamples(MetricPRFalseRedRate, p(12), 10, p(20), 10); got != improving {
		t.Fatalf("DirectionLabelWithSamples false-red down = %q", got)
	}
	if got := DirectionLabelWithSamples(MetricPRRunTimeP50Ms, p(740_000), 10, p(850_000), 10); got != "Faster" {
		t.Fatalf("DirectionLabelWithSamples runtime down = %q", got)
	}
	if got := DirectionLabelWithSamples(MetricMainPassRate, p(80), 10, nil, 0); got != "" {
		t.Fatalf("DirectionLabelWithSamples nil prior = %q", got)
	}

	if got := FormatComparisonTextWithSamples(MetricMainPassRate, p(68), 10, p(61), 10); got != "61% → 68%" {
		t.Fatalf("FormatComparisonTextWithSamples pct = %q", got)
	}
	if got := FormatComparisonTextWithSamples(MetricPRRunTimeP50Ms, p(744_000), 10, p(850_000), 10); !strings.Contains(got, "→") || strings.Contains(got, "pp") {
		t.Fatalf("FormatComparisonTextWithSamples duration = %q", got)
	}
	if got := FormatFractionText(6, 10, "runs"); got != "60% (6 of 10 runs)" {
		t.Fatalf("FormatFractionText = %q", got)
	}
}

func TestFailureClassificationAndDomainTokens(t *testing.T) {
	cat, cls, summary := ClassifyAndSummarizeFailure(nil, "TimeoutError: waiting for selector \"#submit\" failed: timeout 15000ms exceeded")
	if cat != "UI Timeout" || cls == "" || summary == "" {
		t.Fatalf("ClassifyAndSummarizeFailure = (%q, %q, %q)", cat, cls, summary)
	}

	tokens := ExtractDomainTokens("Error: /api/v4/channels/12345 returned 502 Bad Gateway at playwright/e2e/channels_spec.ts:44", nil)
	if len(tokens) == 0 {
		t.Fatal("expected domain tokens from failure message")
	}

	if got := CauseSQLPredicate("gr", CauseFlakyRerun); got == "" || !strings.Contains(got, "gr.") {
		t.Fatalf("CauseSQLPredicate(flaky_rerun) = %q", got)
	}
	if got := CauseSQLPredicate("gr", "unknown"); got != "" {
		t.Fatalf("CauseSQLPredicate(unknown) = %q, want empty", got)
	}
	if got := RepoDisplayName(repoMattermost); got != "Web & Server" {
		t.Fatalf("RepoDisplayName = %q", got)
	}

	if isValidFlakyCursor(SortImpactDesc, flakyCursor{Sort: SortImpactDesc, TestID: "not-a-uuid"}) {
		t.Fatal("expected non-UUID flakyCursor.TestID to be rejected")
	}
	if !isValidFlakyCursor(SortImpactDesc, flakyCursor{Sort: SortImpactDesc, TestID: "11111111-1111-1111-1111-111111111111"}) {
		t.Fatal("expected valid UUID flakyCursor.TestID to be accepted")
	}
}

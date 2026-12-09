package reports

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestGroupedCache_BoundsEntriesWhenAllInFlight(t *testing.T) {
	c := &groupedCache{
		ttl:        5 * time.Second,
		maxEntries: 2,
		entries:    map[string]*groupedCacheEntry{},
	}

	release := make(chan struct{})
	var entered atomic.Int32
	var wg sync.WaitGroup
	const workers = 5
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			got, err := c.get(t.Context(), 50, idx*50, "", "", RunFilterParams{}, func(context.Context) ([]byte, error) {
				entered.Add(1)
				<-release
				return []byte(fmt.Sprintf(`{"page":%d}`, idx)), nil
			})
			if err != nil {
				t.Errorf("worker %d err: %v", idx, err)
			}
			if len(got) == 0 {
				t.Errorf("worker %d returned empty body", idx)
			}
		}(i)
	}

	deadline := time.Now().Add(time.Second)
	for entered.Load() < workers && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}

	c.mu.Lock()
	n := len(c.entries)
	c.mu.Unlock()
	close(release)
	wg.Wait()

	if n > 2 {
		t.Fatalf("entries during full in-flight saturation = %d, want <= 2", n)
	}
}

func TestParseRunFilterParamsWithNotices(t *testing.T) {
	validQ, _ := url.ParseQuery("event=pr&status=failed&cause=flaky_rerun&lane=+desktop-main+")
	f, notices := ParseRunFilterParamsWithNotices(validQ)
	if f.Event != "pr" || f.Status != "failed" || f.Cause != "flaky_rerun" || f.Lane != "desktop-main" || len(notices) != 0 {
		t.Fatalf("valid parse = (%+v, %v), want pr/failed/flaky_rerun/desktop-main with 0 notices", f, notices)
	}

	badQ, _ := url.ParseQuery("event=bogus&status=nope&cause=weird&lane=" + strings.Repeat("x", 257))
	fBad, badNotices := ParseRunFilterParamsWithNotices(badQ)
	if fBad.Active() {
		t.Fatalf("expected inactive filters on bogus values, got %+v", fBad)
	}
	if len(badNotices) != 4 {
		t.Fatalf("expected 4 fallback notices, got %v", badNotices)
	}

	nulQ := url.Values{"lane": {"bad\x00lane"}}
	fNul, nulNotices := ParseRunFilterParamsWithNotices(nulQ)
	if fNul.Lane != "" || len(nulNotices) != 1 {
		t.Fatalf("expected cleared lane with 1 notice on NUL byte, got (%+v, %v)", fNul, nulNotices)
	}

	for _, tc := range []struct {
		name string
		lane string
	}{
		{name: "bell", lane: "bad\x07lane"},
		{name: "escape", lane: "bad\x1blane"},
		{name: "del", lane: "bad\x7flane"},
		{name: "interior_newline", lane: "bad\nlane"},
	} {
		fCtrl, ctrlNotices := ParseRunFilterParamsWithNotices(url.Values{"lane": {tc.lane}})
		if fCtrl.Lane != "" || len(ctrlNotices) != 1 {
			t.Fatalf("%s: expected cleared lane with 1 notice, got (%+v, %v)", tc.name, fCtrl, ctrlNotices)
		}
	}

	utf8Q := url.Values{"lane": {"  release-10.0-café  "}}
	fUTF8, utf8Notices := ParseRunFilterParamsWithNotices(utf8Q)
	if fUTF8.Lane != "release-10.0-café" || len(utf8Notices) != 0 {
		t.Fatalf("expected trimmed valid UTF-8 lane with 0 notices, got (%+v, %v)", fUTF8, utf8Notices)
	}
}

func TestRunFilterParamsLaneAppendSQLAndCacheKey(t *testing.T) {
	var b strings.Builder
	args := []any{}
	RunFilterParams{Event: RunStageMain, Lane: "mobile-main-detox-ios"}.AppendSQL(&b, &args, "report_groups")
	wantSQL := " AND report_groups.stage = $1 AND report_groups.name = $2"
	if b.String() != wantSQL {
		t.Fatalf("sql = %q, want %q", b.String(), wantSQL)
	}
	if len(args) != 2 || args[0] != RunStageMain || args[1] != "mobile-main-detox-ios" {
		t.Fatalf("args = %v, want [main mobile-main-detox-ios]", args)
	}

	c := newGroupedCache(time.Minute)
	gotA, err := c.get(t.Context(), 50, 0, "", "", RunFilterParams{Lane: "lane-a"}, func(context.Context) ([]byte, error) {
		return []byte(`{"lane":"a"}`), nil
	})
	if err != nil {
		t.Fatalf("cache get lane-a: %v", err)
	}
	gotB, err := c.get(t.Context(), 50, 0, "", "", RunFilterParams{Lane: "lane-b"}, func(context.Context) ([]byte, error) {
		return []byte(`{"lane":"b"}`), nil
	})
	if err != nil {
		t.Fatalf("cache get lane-b: %v", err)
	}
	if string(gotA) == string(gotB) {
		t.Fatalf("expected distinct cache entries per lane, got %q == %q", gotA, gotB)
	}

	gotIOS, err := c.get(t.Context(), 50, 0, "", "", RunFilterParams{Platform: "ios"}, func(context.Context) ([]byte, error) {
		return []byte(`{"platform":"ios"}`), nil
	})
	if err != nil {
		t.Fatalf("cache get platform=ios: %v", err)
	}
	gotAndroid, err := c.get(t.Context(), 50, 0, "", "", RunFilterParams{Platform: "android"}, func(context.Context) ([]byte, error) {
		return []byte(`{"platform":"android"}`), nil
	})
	if err != nil {
		t.Fatalf("cache get platform=android: %v", err)
	}
	if string(gotIOS) == string(gotAndroid) {
		t.Fatalf("expected distinct cache entries per platform, got %q == %q", gotIOS, gotAndroid)
	}
}

func TestRunFilterParamsStatusFailedAndFlakySQL(t *testing.T) {
	var b strings.Builder
	args := []any{}
	RunFilterParams{Event: RunStagePR, Status: runStatusFailed}.AppendSQL(&b, &args, "report_groups")
	sqlStr := b.String()
	for _, needle := range []string{
		"kpi_group_rollups gr",
		"gr.is_red = true",
		"->>'Failed'",
		"->>'failed'",
	} {
		if !strings.Contains(sqlStr, needle) {
			t.Fatalf("failed SQL missing %q: %s", needle, sqlStr)
		}
	}

	b.Reset()
	args = nil
	RunFilterParams{Status: runStatusFlaky}.AppendSQL(&b, &args, "report_groups")
	flakySQL := b.String()
	for _, needle := range []string{"->>'Flaky'", "->>'flaky'"} {
		if !strings.Contains(flakySQL, needle) {
			t.Fatalf("flaky SQL missing %q: %s", needle, flakySQL)
		}
	}

	// V2: window + settled predicates and parsing.
	fV2, noticesV2 := ParseRunFilterParamsWithNotices(url.Values{
		"event":   {"pr"},
		"status":  {"failed"},
		"window":  {"30d"},
		"settled": {"1"},
	})
	if fV2.Window != "30d" || !fV2.Settled || len(noticesV2) != 0 {
		t.Fatalf("unexpected V2 ParseRunFilterParamsWithNotices: %+v notices=%v", fV2, noticesV2)
	}
	b.Reset()
	args = nil
	fV2.AppendSQL(&b, &args, "report_groups")
	v2SQL := b.String()
	for _, needle := range []string{
		"AT TIME ZONE 'UTC')::date >=",
		"gr.group_created_at <",
		"kpi_e2e_lanes",
	} {
		if !strings.Contains(v2SQL, needle) {
			t.Fatalf("V2 SQL missing %q: %s", needle, v2SQL)
		}
	}
}

func TestGroupedCache_CallerCancelDoesNotPoisonConcurrentWaiter(t *testing.T) {
	c := newGroupedCache(5 * time.Second)
	started := make(chan struct{})
	release := make(chan struct{})
	var computeCalls atomic.Int32

	compute := func(ctx context.Context) ([]byte, error) {
		if computeCalls.Add(1) == 1 {
			close(started)
			<-release
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return []byte(`{"ok":true}`), nil
	}

	ctxA, cancelA := context.WithCancel(t.Context())
	defer cancelA()

	type res struct {
		body []byte
		err  error
	}
	resA := make(chan res, 1)
	go func() {
		body, err := c.get(ctxA, 50, 0, "mattermost/desktop", "", RunFilterParams{Event: "main", Lane: "desktop-main"}, compute)
		resA <- res{body: body, err: err}
	}()

	<-started

	resB := make(chan res, 1)
	go func() {
		body, err := c.get(t.Context(), 50, 0, "mattermost/desktop", "", RunFilterParams{Event: "main", Lane: "desktop-main"}, compute)
		resB <- res{body: body, err: err}
	}()

	// Wait until Caller B is registered as an active waiter on the shared entry.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		var activeCount int
		for _, e := range c.entries {
			activeCount = e.active
		}
		c.mu.Unlock()
		if activeCount >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	cancelA()
	gotA := <-resA
	if !errors.Is(gotA.err, context.Canceled) {
		t.Fatalf("caller A err = %v, want context.Canceled", gotA.err)
	}

	close(release)
	gotB := <-resB
	if gotB.err != nil {
		t.Fatalf("caller B err = %v, want nil", gotB.err)
	}
	if string(gotB.body) != `{"ok":true}` {
		t.Fatalf("caller B body = %q, want {\"ok\":true}", gotB.body)
	}
	if computeCalls.Load() != 1 {
		t.Fatalf("compute calls = %d, want 1", computeCalls.Load())
	}
}

func TestGroupedCache_AllCallersCancelCancelsFlight(t *testing.T) {
	c := newGroupedCache(5 * time.Second)
	started := make(chan struct{})
	flightCanceled := make(chan struct{})

	compute := func(ctx context.Context) ([]byte, error) {
		close(started)
		<-ctx.Done()
		close(flightCanceled)
		return nil, ctx.Err()
	}

	ctxA, cancelA := context.WithCancel(t.Context())
	ctxB, cancelB := context.WithCancel(t.Context())

	errA := make(chan error, 1)
	go func() {
		_, err := c.get(ctxA, 50, 0, "mattermost/mattermost", "", RunFilterParams{}, compute)
		errA <- err
	}()
	<-started

	errB := make(chan error, 1)
	go func() {
		_, err := c.get(ctxB, 50, 0, "mattermost/mattermost", "", RunFilterParams{}, compute)
		errB <- err
	}()

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		var activeCount int
		for _, e := range c.entries {
			activeCount = e.active
		}
		c.mu.Unlock()
		if activeCount >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Canceling A alone must NOT cancel the shared flight.
	cancelA()
	if !errors.Is(<-errA, context.Canceled) {
		t.Fatal("expected caller A to return context.Canceled")
	}
	select {
	case <-flightCanceled:
		t.Fatal("shared flight canceled while caller B was still active")
	case <-time.After(30 * time.Millisecond):
	}

	// Canceling the last active caller B must cancel the shared flight and evict entry.
	cancelB()
	if !errors.Is(<-errB, context.Canceled) {
		t.Fatal("expected caller B to return context.Canceled")
	}
	select {
	case <-flightCanceled:
	case <-time.After(time.Second):
		t.Fatal("shared flight was not canceled after all callers left")
	}

	c.mu.Lock()
	remaining := len(c.entries)
	c.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("entries after all callers canceled = %d, want 0", remaining)
	}
}

func TestGroupedCache_BoundedRetryOnCanceledCompute(t *testing.T) {
	c := &groupedCache{
		ttl:        5 * time.Second,
		maxEntries: 8,
		entries:    map[string]*groupedCacheEntry{},
	}
	var calls atomic.Int32
	_, err := c.get(t.Context(), 50, 0, "", "", RunFilterParams{}, func(context.Context) ([]byte, error) {
		calls.Add(1)
		return nil, context.Canceled
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if got := calls.Load(); got > 4 {
		t.Fatalf("calls = %d, want bounded (<= 4)", got)
	}
}

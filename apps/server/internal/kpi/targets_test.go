package kpi

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestDefaultTargets_Section23Values(t *testing.T) {
	defaults := DefaultTargets()
	if len(defaults) != 5 {
		t.Fatalf("len(DefaultTargets()) = %d, want 5", len(defaults))
	}

	cases := []struct {
		metric    string
		direction string
		threshold float64
		unit      string
	}{
		{MetricMainPassRate, DirectionGTE, 95.0, UnitPercent},
		{MetricFirstTryTestRate, DirectionGTE, 99.0, UnitPercent},
		{MetricPRFalseRedRate, DirectionLTE, 5.0, UnitPercent},
		{MetricFlakyTestRate, DirectionLTE, 1.5, UnitPercent},
		{MetricPRRunTimeP50Ms, DirectionLTE, 900_000.0, UnitMs},
	}

	for _, tc := range cases {
		spec, ok := defaults[tc.metric]
		if !ok {
			t.Fatalf("missing default target for %s", tc.metric)
		}
		if spec.Direction != tc.direction || spec.Threshold != tc.threshold || spec.Unit != tc.unit {
			t.Fatalf("%s = %+v, want dir=%s thresh=%v unit=%s", tc.metric, spec, tc.direction, tc.threshold, tc.unit)
		}
		if spec.Label != DefaultTargetLabel {
			t.Fatalf("%s label = %q, want %q", tc.metric, spec.Label, DefaultTargetLabel)
		}
		if spec.MinSampleSize != DefaultMinSampleSize {
			t.Fatalf("%s min_sample_size = %d, want %d", tc.metric, spec.MinSampleSize, DefaultMinSampleSize)
		}
	}

	// Verify DefaultTargets returns a fresh map copy.
	delete(defaults, MetricMainPassRate)
	if _, ok := DefaultTargets()[MetricMainPassRate]; !ok {
		t.Fatal("mutating returned DefaultTargets map affected subsequent call")
	}
}

func TestMergeTargets_EffectiveFromAndRepoOverride(t *testing.T) {
	dJan := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	dJun := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	dDec := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	rows := []TargetSpec{
		// Global target tightened in June, and scheduled for December (future relative to Oct).
		{Metric: MetricMainPassRate, Repository: "", Direction: DirectionGTE, Threshold: 92.0, Unit: UnitPercent, MinSampleSize: 1, Label: "Baseline", EffectiveFrom: dJan},
		{Metric: MetricMainPassRate, Repository: "", Direction: DirectionGTE, Threshold: 96.0, Unit: UnitPercent, MinSampleSize: 1, Label: "Q2 target", EffectiveFrom: dJun},
		{Metric: MetricMainPassRate, Repository: "", Direction: DirectionGTE, Threshold: 99.0, Unit: UnitPercent, MinSampleSize: 1, Label: "Future target", EffectiveFrom: dDec},
		// Per-repo override for mattermost-mobile effective from Jan; should beat global Q2 target.
		{Metric: MetricMainPassRate, Repository: "mattermost/mattermost-mobile", Direction: DirectionGTE, Threshold: 90.0, Unit: UnitPercent, MinSampleSize: 3, Label: "Mobile target", EffectiveFrom: dJan},
		// Different repo should be ignored when resolving mobile or server.
		{Metric: MetricPRFalseRedRate, Repository: "mattermost/mattermost-desktop", Direction: DirectionLTE, Threshold: 3.0, Unit: UnitPercent, MinSampleSize: 1, Label: "Desktop target", EffectiveFrom: dJan},
	}

	asOfOct := time.Date(2026, 10, 15, 14, 0, 0, 0, time.UTC)

	// Global resolution (empty repo): picks June 96.0 (ignores Dec 99.0 and repo overrides).
	globalTargets := mergeTargets(rows, "", asOfOct)
	if got := globalTargets[MetricMainPassRate]; got.Threshold != 96.0 || got.Label != "Q2 target" {
		t.Fatalf("global main_pass_rate = %+v, want threshold 96.0", got)
	}
	if got := globalTargets[MetricPRFalseRedRate]; got.Threshold != 5.0 {
		t.Fatalf("global pr_false_red_rate = %+v, want default 5.0", got)
	}

	// Global resolution as of March (before June): picks Jan 92.0.
	asOfMar := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	marTargets := mergeTargets(rows, "", asOfMar)
	if got := marTargets[MetricMainPassRate]; got.Threshold != 92.0 {
		t.Fatalf("march global main_pass_rate = %+v, want 92.0", got)
	}

	// Repo override with .git normalization & mixed case.
	mobileTargets := mergeTargets(rows, "Mattermost/mattermost-mobile.git", asOfOct)
	if got := mobileTargets[MetricMainPassRate]; got.Threshold != 90.0 || got.MinSampleSize != 3 || got.Label != "Mobile target" {
		t.Fatalf("mobile main_pass_rate = %+v, want 90.0 override", got)
	}

	// Short repo slug fallback.
	desktopTargets := mergeTargets(rows, "mattermost-desktop", asOfOct)
	if got := desktopTargets[MetricPRFalseRedRate]; got.Threshold != 3.0 || got.Label != "Desktop target" {
		t.Fatalf("desktop pr_false_red_rate = %+v, want 3.0 override", got)
	}

	// Future date activates Dec target for global.
	asOfDec := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	decTargets := mergeTargets(rows, "", asOfDec)
	if got := decTargets[MetricMainPassRate]; got.Threshold != 99.0 {
		t.Fatalf("dec global main_pass_rate = %+v, want 99.0", got)
	}
}

func TestTargetSpec_JSONEffectiveFromDateFormat(t *testing.T) {
	spec := DefaultTargets()[MetricMainPassRate]
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("json.Marshal(TargetSpec): %v", err)
	}
	var decodedMap map[string]any
	if err := json.Unmarshal(raw, &decodedMap); err != nil {
		t.Fatalf("json.Unmarshal map: %v", err)
	}
	if decodedMap["effective_from"] != "2026-01-01" {
		t.Fatalf("effective_from JSON = %v, want %q", decodedMap["effective_from"], "2026-01-01")
	}

	var roundTrip TargetSpec
	if err := json.Unmarshal(raw, &roundTrip); err != nil {
		t.Fatalf("json.Unmarshal TargetSpec: %v", err)
	}
	if !roundTrip.EffectiveFrom.Equal(spec.EffectiveFrom) {
		t.Fatalf("roundTrip.EffectiveFrom = %v, want %v", roundTrip.EffectiveFrom, spec.EffectiveFrom)
	}
}

func TestTargetSpec_JSONNonUTCLocationZeroAndInvalid(t *testing.T) {
	ist := time.FixedZone("IST", 5*3600+30*60)
	est := time.FixedZone("EST", -5*3600)

	cases := []struct {
		name string
		eff  time.Time
		want string
	}{
		{
			name: "positive offset shifts UTC date backward",
			eff:  time.Date(2026, 6, 1, 0, 0, 0, 0, ist), // 2026-05-31T18:30:00Z
			want: "2026-05-31",
		},
		{
			name: "negative offset shifts UTC date forward",
			eff:  time.Date(2026, 6, 1, 20, 0, 0, 0, est), // 2026-06-02T01:00:00Z
			want: "2026-06-02",
		},
		{
			name: "zero time marshals to empty string",
			eff:  time.Time{},
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(TargetSpec{
				Metric:        MetricMainPassRate,
				EffectiveFrom: tc.eff,
			})
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}
			var decoded map[string]any
			if err := json.Unmarshal(raw, &decoded); err != nil {
				t.Fatalf("json.Unmarshal map: %v", err)
			}
			if decoded["effective_from"] != tc.want {
				t.Fatalf("effective_from = %v, want %q", decoded["effective_from"], tc.want)
			}
		})
	}

	t.Run("unmarshal RFC3339 offset normalizes to UTC midnight", func(t *testing.T) {
		var got TargetSpec
		if err := json.Unmarshal([]byte(`{"metric":"main_pass_rate","effective_from":"2026-06-01T01:00:00+05:30"}`), &got); err != nil {
			t.Fatalf("json.Unmarshal RFC3339: %v", err)
		}
		want := time.Date(2026, 5, 31, 0, 0, 0, 0, time.UTC)
		if !got.EffectiveFrom.Equal(want) || got.EffectiveFrom.Location() != time.UTC {
			t.Fatalf("EffectiveFrom = %v (%v), want %v (UTC)", got.EffectiveFrom, got.EffectiveFrom.Location(), want)
		}
	})

	t.Run("unmarshal empty string yields zero time", func(t *testing.T) {
		var got TargetSpec
		if err := json.Unmarshal([]byte(`{"metric":"main_pass_rate","effective_from":"   "}`), &got); err != nil {
			t.Fatalf("json.Unmarshal empty: %v", err)
		}
		if !got.EffectiveFrom.IsZero() {
			t.Fatalf("EffectiveFrom = %v, want zero time", got.EffectiveFrom)
		}
	})

	t.Run("unmarshal invalid date returns error", func(t *testing.T) {
		for _, bad := range []string{"not-a-date", "2026-13-45"} {
			var got TargetSpec
			if err := json.Unmarshal([]byte(`{"metric":"main_pass_rate","effective_from":"`+bad+`"}`), &got); err == nil {
				t.Fatalf("expected error for invalid effective_from %q, got nil", bad)
			}
		}
	})
}

type stubRow struct {
	val string
	err error
}

func (r stubRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	if len(dest) > 0 {
		if sp, ok := dest[0].(*string); ok {
			*sp = r.val
		}
	}
	return nil
}

type stubRepoQuerier struct {
	calls int
	fn    func(call int) stubRow
}

func (q *stubRepoQuerier) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, errors.New("unexpected Query call")
}

func (q *stubRepoQuerier) QueryRow(context.Context, string, ...any) pgx.Row {
	q.calls++
	return q.fn(q.calls)
}

func TestResolveCanonicalRepo_ErrorClassification(t *testing.T) {
	ctx := context.Background()

	t.Run("empty slug returns ErrNotFound without querying DB", func(t *testing.T) {
		q := &stubRepoQuerier{fn: func(int) stubRow { return stubRow{val: "should-not-run"} }}
		_, err := ResolveCanonicalRepo(ctx, q, "   ")
		if !errors.Is(err, ErrNotFound) || q.calls != 0 {
			t.Fatalf("got (err=%v, calls=%d), want (ErrNotFound, 0)", err, q.calls)
		}
	})

	t.Run("pgx.ErrNoRows maps to ErrNotFound", func(t *testing.T) {
		q := &stubRepoQuerier{fn: func(int) stubRow { return stubRow{err: pgx.ErrNoRows} }}
		_, err := ResolveCanonicalRepo(ctx, q, "unknown/repo")
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("got err=%v, want ErrNotFound", err)
		}
	})

	t.Run("transient DB error is wrapped and NOT ErrNotFound", func(t *testing.T) {
		connErr := errors.New("conn reset")
		q := &stubRepoQuerier{fn: func(int) stubRow { return stubRow{err: connErr} }}
		_, err := ResolveCanonicalRepo(ctx, q, repoMattermost)
		if err == nil || errors.Is(err, ErrNotFound) || !errors.Is(err, connErr) {
			t.Fatalf("got err=%v, want wrapped connErr (not ErrNotFound)", err)
		}
	})

	t.Run("valid match returns canonical repo", func(t *testing.T) {
		q := &stubRepoQuerier{fn: func(int) stubRow { return stubRow{val: repoMattermostMobile} }}
		got, err := ResolveCanonicalRepo(ctx, q, "mobile")
		if err != nil || got != repoMattermostMobile {
			t.Fatalf("got (%q, %v), want (%s, nil)", got, err, repoMattermostMobile)
		}
	})
}

func TestValidateRepoFilter_TransientErrorDoesNotPoisonCache(t *testing.T) {
	ctx := context.Background()
	store := &Store{CacheTTL: time.Minute}

	q := &stubRepoQuerier{
		fn: func(call int) stubRow {
			switch call {
			case 1:
				return stubRow{err: errors.New("canceling statement due to statement timeout")}
			case 2:
				return stubRow{val: repoMattermost}
			default:
				return stubRow{err: pgx.ErrNoRows}
			}
		},
	}

	// 1. Transient DB error must NOT clear f.Repo, must NOT emit unknown notice, and must NOT cache "".
	f1 := FilterParams{Repo: repoMattermost}
	var n1 []string
	store.validateRepoFilter(ctx, q, &f1, &n1)
	if f1.Repo != repoMattermost || len(n1) != 0 {
		t.Fatalf("after transient error: repo=%q notices=%v, want preserved repo & no notices", f1.Repo, n1)
	}

	// 2. Subsequent healthy call hits DB (not poisoned cache), resolves canonical repo, and caches it.
	f2 := FilterParams{Repo: repoMattermost}
	var n2 []string
	store.validateRepoFilter(ctx, q, &f2, &n2)
	if f2.Repo != repoMattermost || len(n2) != 0 || q.calls != 2 {
		t.Fatalf("after recovery: repo=%q notices=%v calls=%d, want (%s, nil, 2)", f2.Repo, n2, q.calls, repoMattermost)
	}

	// 3. Third call hits cache (calls remains 2).
	f3 := FilterParams{Repo: repoMattermost}
	var n3 []string
	store.validateRepoFilter(ctx, q, &f3, &n3)
	if f3.Repo != repoMattermost || q.calls != 2 {
		t.Fatalf("cached hit: repo=%q calls=%d, want (%s, 2)", f3.Repo, q.calls, repoMattermost)
	}

	// 4. Genuine ErrNotFound clears f.Repo, appends notice, and caches "" so repeat call avoids DB.
	f4 := FilterParams{Repo: "unknown/repo"}
	var n4 []string
	store.validateRepoFilter(ctx, q, &f4, &n4)
	if f4.Repo != "" || len(n4) != 1 || q.calls != 3 {
		t.Fatalf("unknown repo first call: repo=%q notices=%v calls=%d", f4.Repo, n4, q.calls)
	}
	f5 := FilterParams{Repo: "unknown/repo"}
	var n5 []string
	store.validateRepoFilter(ctx, q, &f5, &n5)
	if f5.Repo != "" || len(n5) != 1 || q.calls != 3 {
		t.Fatalf("unknown repo cached call: repo=%q notices=%v calls=%d", f5.Repo, n5, q.calls)
	}
}

func TestResolveCanonicalRepo_RejectsInvalidBytesWithoutDB(t *testing.T) {
	ctx := context.Background()
	store := &Store{CacheTTL: time.Minute}

	cases := []struct {
		name string
		slug string
	}{
		{"nul byte", "bad\x00repo"},
		{"nul byte owner/repo", "bad\x00owner/bad\x00repo"},
		{"control char", "bad\x1frepo"},
		{"del char", "bad\x7frepo"},
		{"invalid utf8", "\xff"},
		{"invalid utf8 middle", "bad\xffrepo"},
		{"oversized", strings.Repeat("a", maxRepoLen+1)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := &stubRepoQuerier{fn: func(int) stubRow { return stubRow{val: "should-not-run"} }}
			got, err := ResolveCanonicalRepo(ctx, q, tc.slug)
			if !errors.Is(err, ErrNotFound) || got != "" || q.calls != 0 {
				t.Fatalf("ResolveCanonicalRepo(%q) = (%q, %v) calls=%d, want (\"\", ErrNotFound, 0)", tc.slug, got, err, q.calls)
			}

			f := FilterParams{Repo: tc.slug}
			var notices []string
			store.validateRepoFilter(ctx, q, &f, &notices)
			if f.Repo != "" || len(notices) == 0 || q.calls != 0 {
				t.Fatalf("validateRepoFilter(%q) = (repo=%q notices=%v calls=%d), want cleared with notice and 0 DB calls",
					tc.slug, f.Repo, notices, q.calls)
			}

			merged := mergeTargets([]TargetSpec{{
				Metric:        MetricMainPassRate,
				Repository:    "mattermost/mattermost",
				Direction:     DirectionGTE,
				Threshold:     88.0,
				Unit:          UnitPercent,
				EffectiveFrom: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			}}, tc.slug, time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))
			if merged[MetricMainPassRate].Threshold != 95.0 {
				t.Fatalf("mergeTargets(%q) unexpectedly matched repo override: %+v", tc.slug, merged[MetricMainPassRate])
			}
		})
	}
}

func TestMergeTargets_RejectsNonFiniteThresholds(t *testing.T) {
	dJan := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	dJun := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	rows := []TargetSpec{
		{Metric: MetricMainPassRate, Repository: "", Direction: DirectionGTE, Threshold: 93.0, Unit: UnitPercent, MinSampleSize: 1, Label: "Finite global", EffectiveFrom: dJan},
		{Metric: MetricMainPassRate, Repository: "mattermost/mattermost", Direction: DirectionGTE, Threshold: math.NaN(), Unit: UnitPercent, MinSampleSize: 1, Label: "NaN override", EffectiveFrom: dJun},
		{Metric: MetricFirstTryTestRate, Repository: "mattermost/mattermost", Direction: DirectionGTE, Threshold: math.Inf(1), Unit: UnitPercent, MinSampleSize: 1, Label: "+Inf override", EffectiveFrom: dJun},
		{Metric: MetricPRFalseRedRate, Repository: "mattermost/mattermost", Direction: DirectionLTE, Threshold: math.Inf(-1), Unit: UnitPercent, MinSampleSize: 1, Label: "-Inf override", EffectiveFrom: dJun},
	}

	got := mergeTargets(rows, "mattermost/mattermost", dJun)
	if got[MetricMainPassRate].Threshold != 93.0 {
		t.Fatalf("MainPassRate threshold = %v, want finite 93.0", got[MetricMainPassRate].Threshold)
	}
	if got[MetricFirstTryTestRate].Threshold != 99.0 {
		t.Fatalf("FirstTryTestRate threshold = %v, want finite default 99.0", got[MetricFirstTryTestRate].Threshold)
	}
	if got[MetricPRFalseRedRate].Threshold != 5.0 {
		t.Fatalf("PRFalseRedRate threshold = %v, want finite default 5.0", got[MetricPRFalseRedRate].Threshold)
	}
	if _, err := json.Marshal(got); err != nil {
		t.Fatalf("json.Marshal(mergeTargets) failed: %v", err)
	}
}

type captureQueryRowQuerier struct {
	sql  string
	args []any
}

func (q *captureQueryRowQuerier) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, errors.New("unexpected Query call")
}

func (q *captureQueryRowQuerier) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	q.sql = sql
	q.args = args
	return stubRow{val: repoMattermostMobile}
}

func TestResolveCanonicalRepo_MobileAliasPrecedenceQuery(t *testing.T) {
	q := &captureQueryRowQuerier{}
	got, err := ResolveCanonicalRepo(context.Background(), q, "mobile")
	if err != nil || got != repoMattermostMobile {
		t.Fatalf("ResolveCanonicalRepo(mobile) = (%q, %v), want (%s, nil)", got, err, repoMattermostMobile)
	}
	if len(q.args) < 3 || q.args[2] != repoMattermostMobile {
		t.Fatalf("expected explicit alias arg %q, got %v", repoMattermostMobile, q.args)
	}
	if !strings.Contains(q.sql, "lower(repository) = $3") {
		t.Fatalf("expected SQL ORDER BY to prioritize explicit alias $3, got:\n%s", q.sql)
	}
}

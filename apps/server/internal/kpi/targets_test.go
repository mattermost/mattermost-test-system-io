package kpi

import (
	"context"
	"errors"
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
		})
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

func TestValidateRepoFilter_TransientErrorMapsMobileAlias(t *testing.T) {
	for _, tc := range []struct {
		name string
		repo string
		want string
	}{
		{"mobile alias", "mobile", repoMattermostMobile},
		{"mobile alias mixed case", " Mobile ", repoMattermostMobile},
		{"other slug stays raw", "desktop", "desktop"},
		{"full repo stays raw", repoMattermost, repoMattermost},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := &stubRepoQuerier{fn: func(int) stubRow { return stubRow{err: errors.New("conn reset")} }}
			f := FilterParams{Repo: tc.repo}
			var notices []string
			(&Store{CacheTTL: time.Minute}).validateRepoFilter(t.Context(), q, &f, &notices)
			if f.Repo != tc.want || len(notices) != 0 {
				t.Fatalf("repo=%q notices=%v, want %q with no notices", f.Repo, notices, tc.want)
			}
		})
	}
}

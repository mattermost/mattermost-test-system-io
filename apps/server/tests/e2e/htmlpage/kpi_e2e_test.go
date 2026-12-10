//go:build e2e
// +build e2e

package htmlpagee2e

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
	"github.com/mattermost/mattermost-test-system-io/apps/server/tests/e2e/testenv"
)

const (
	kpiPageTitleMarker = `class="kpi-page-title"`
	unknownUUID        = "019a0000-0000-7000-8000-000000000999"
)

var kpiV2Pages = []struct {
	path    string
	heading string
}{
	{"/kpi", "Test Health KPIs"},
	{"/kpi/main-pass", "Main pass rate"},
	{"/kpi/first-try", "First-try test pass rate"},
	{"/kpi/run-time", "PR run time (median)"},
	{"/kpi/flaky", "Flaky tests"},
	{"/kpi/false-red", "PR false-red rate"},
	{"/kpi/triage", "AI triage"},
	{"/kpi/failures", "Failure patterns"},
}

func TestKPISSRPages_DisabledWhenHTMLViewFalse(t *testing.T) {
	env := testenv.Start(t, testenv.WithReaperDisabled())

	paths := []string{
		"/kpi/prs",
		"/kpi/tests/" + unknownUUID,
		"/kpi/triage/" + unknownUUID,
		"/kpi/failures/019a1234-5678-7abc-8def-0123456789ab",
	}
	for _, p := range kpiV2Pages {
		paths = append(paths, p.path)
	}
	for _, path := range paths {
		resp, err := http.Get(env.ServerURL + path) //nolint:gosec
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()

		s := string(body)
		for _, ssrMarker := range []string{
			kpiPageTitleMarker,
			`Test Health KPIs`,
			`PR false-red rate`,
			`kpi-failure-hero`,
			`kpi-cards-grid`,
		} {
			if strings.Contains(s, ssrMarker) {
				t.Fatalf("GET %s with HTMLViewEnabled=false unexpectedly served KPI SSR HTML (%q)", path, ssrMarker)
			}
		}
	}
}

func TestKPISSRPages_EmptyStates(t *testing.T) {
	env := testenv.Start(t, testenv.WithHTMLView(), testenv.WithReaperDisabled())

	for _, p := range kpiV2Pages {
		body := getHTML(t, env.ServerURL+p.path, http.StatusOK)
		for _, want := range []string{kpiPageTitleMarker, p.heading} {
			if !strings.Contains(body, want) {
				t.Fatalf("empty %s missing %q", p.path, want)
			}
		}
		assertNoKPIGuardrailViolations(t, p.path+" (empty)", body, nil)
	}

	getHTML(t, env.ServerURL+"/kpi/tests/not-a-uuid", http.StatusBadRequest)
	getHTML(t, env.ServerURL+"/kpi/tests/"+unknownUUID, http.StatusNotFound)
	getHTML(t, env.ServerURL+"/kpi/triage/not-a-uuid", http.StatusBadRequest)
	getHTML(t, env.ServerURL+"/kpi/triage/"+unknownUUID, http.StatusNotFound)
	getHTML(t, env.ServerURL+"/kpi/failures/not-a-uuid", http.StatusBadRequest)
	getHTML(t, env.ServerURL+"/kpi/failures/"+unknownUUID, http.StatusNotFound)
}

func TestKPISSRPages_PRsRedirectsToFalseRed(t *testing.T) {
	env := testenv.Start(t, testenv.WithHTMLView(), testenv.WithReaperDisabled())
	noRedir := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	for _, tc := range []struct{ req, want string }{
		{"/kpi/prs", "/kpi/false-red"},
		{"/kpi/prs?app=mattermost&window=14d", "/kpi/false-red?app=mattermost&window=14d"},
	} {
		resp, err := noRedir.Get(env.ServerURL + tc.req) //nolint:gosec
		if err != nil {
			t.Fatalf("GET %s: %v", tc.req, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusMovedPermanently || resp.Header.Get("Location") != tc.want {
			t.Fatalf("GET %s = (%d, %q), want (301, %q)", tc.req, resp.StatusCode, resp.Header.Get("Location"), tc.want)
		}
	}
}

func TestKPISSRPages_LenientQueryParams(t *testing.T) {
	env := testenv.Start(t, testenv.WithHTMLView(), testenv.WithReaperDisabled())

	for _, p := range kpiV2Pages {
		for _, q := range []string{"?window=3d", "?sort=bogus", "?page=-1", "?page=999999999999999999", "?limit=abc"} {
			body := getHTML(t, env.ServerURL+p.path+q, http.StatusOK)
			if !strings.Contains(body, p.heading) {
				t.Fatalf("GET %s%s missing %q", p.path, q, p.heading)
			}
		}
	}
}

func TestKPISSRPages_SeededDataFiltersDetailsAndNoSecrets(t *testing.T) {
	env := testenv.Start(t, testenv.WithHTMLView(), testenv.WithReaperDisabled())
	ctx := t.Context()

	now := time.Now().UTC().Truncate(time.Second)
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)
	if today.After(now) {
		today = today.Add(-24 * time.Hour)
	}

	const (
		mmRepo  = "mattermost/mattermost"
		mobRepo = "mattermost/mattermost-mobile"

		sentinelSecret1 = "TSIO_SENTINEL_SECRET_DO_NOT_LEAK_94827"
		sentinelSecret2 = "SECRET_ENV_VALUE_7731"
	)

	// Seed tests across repos.
	tMainPass := seedTest(t, ctx, env.Pool, mmRepo, "playwright", "k:main-pass", "Main > pass test")
	tActive := seedTest(t, ctx, env.Pool, mmRepo, "playwright", "k:active-fail", "Auth > active failure")
	tFlaky := seedTest(t, ctx, env.Pool, mmRepo, "playwright", "k:flaky-test", "Channel > flaky test")
	tQuiet := seedTest(t, ctx, env.Pool, mmRepo, "playwright", "k:quiet-test", "Search > quiet failure")
	tLowRuns := seedTest(t, ctx, env.Pool, mmRepo, "playwright", "k:low-runs", "Admin > low runs failure")
	tResurfaced := seedTest(t, ctx, env.Pool, mmRepo, "playwright", "k:resurfaced", "Files > resurfaced failure")
	tMobile := seedTest(t, ctx, env.Pool, mobRepo, "detox", "k:mobile-fail", "Mobile > login fail")

	// Seed failure signatures covering Active, Quiet, Not enough runs, and Resurfaced.
	sigActive := seedFailureSignature(t, ctx, env.Pool, "TimeoutError", "waiting for #login-submit button", "e2e/login.spec.ts:42", today.AddDate(0, 0, -20))
	sigQuiet := seedFailureSignature(t, ctx, env.Pool, "NetworkError", "ECONNRESET on search index", "e2e/search.spec.ts:19", today.AddDate(0, 0, -15))
	sigNotEnough := seedFailureSignature(t, ctx, env.Pool, "AssertionError", "expected badge count to equal 2", "e2e/admin.spec.ts:88", today.AddDate(0, 0, -12))
	sigResurfaced := seedFailureSignature(t, ctx, env.Pool, "ReferenceError", "window.__MM_STATE__ is undefined", "e2e/files.spec.ts:15", today.AddDate(0, 0, -24))

	prPtr := func(n int) *int { return &n }
	durPtr := func(ms int64) *int64 { return &ms }

	// 1. Main stage run (2d ago): attempt 1 with pass + flaky + active failure (sigActive on main!).
	gMain := seedGroup(t, ctx, env.Pool, seedGroupSpec{
		Framework: "playwright", Name: "e2e-pw-main", Status: "completed",
		Repo: mmRepo, Branch: "main", Commit: "main-sha-1", RunID: "run-main-1", Attempt: "1",
		Stage: "main", CreatedAt: now.Add(-46 * time.Hour), DurMs: durPtr(600000),
	})
	seedOrchRun(t, ctx, env.Pool, mmRepo, "main-sha-1", "run-main-1", "e2e-pw-main", "1", "completed", 1, true, now.Add(-46*time.Hour))
	rMain := seedReport(t, ctx, env.Pool, gMain, "e2e-pw-main", "")
	sMain := seedSuite(t, ctx, env.Pool, rMain, "MainSuite")
	seedCase(t, ctx, env.Pool, sMain, tMainPass, nil, "pass test", "passed", 0, 0)
	seedCase(t, ctx, env.Pool, sMain, tFlaky, nil, "flaky test", "failed", 0, 1)
	seedCase(t, ctx, env.Pool, sMain, tFlaky, nil, "flaky test", "passed", 1, 2)
	seedCase(t, ctx, env.Pool, sMain, tActive, &sigActive, "active failure", "failed", 0, 3)
	mustRefreshRollups(t, ctx, env.Pool, gMain)

	// Second commit for tFlaky so KPI 3 (>=2 flaky commits in 14d) counts it.
	gMain2 := seedGroup(t, ctx, env.Pool, seedGroupSpec{
		Framework: "playwright", Name: "e2e-pw-main", Status: "completed",
		Repo: mmRepo, Branch: "main", Commit: "main-sha-2", RunID: "run-main-2", Attempt: "1",
		Stage: "main", CreatedAt: now.Add(-30 * time.Hour), DurMs: durPtr(550000),
	})
	seedOrchRun(t, ctx, env.Pool, mmRepo, "main-sha-2", "run-main-2", "e2e-pw-main", "1", "completed", 0, true, now.Add(-30*time.Hour))
	rMain2 := seedReport(t, ctx, env.Pool, gMain2, "e2e-pw-main", "")
	sMain2 := seedSuite(t, ctx, env.Pool, rMain2, "MainSuite")
	seedCase(t, ctx, env.Pool, sMain2, tFlaky, nil, "flaky test", "failed", 0, 0)
	seedCase(t, ctx, env.Pool, sMain2, tFlaky, nil, "flaky test", "passed", 1, 1)
	mustRefreshRollups(t, ctx, env.Pool, gMain2)

	// 2. Settled PR #201 (-48h): playwright-full red attempt 1 -> went green on rerun attempt 2 (false red!).
	gPR201 := seedGroup(t, ctx, env.Pool, seedGroupSpec{
		Framework: "playwright", Name: "playwright-full", Status: "completed",
		Repo: mmRepo, Branch: "pr-201", Commit: "sha-pr-201", RunID: "run-pr-201", Attempt: "1",
		PRNum: prPtr(201), Stage: "pr", CreatedAt: now.Add(-48 * time.Hour), DurMs: durPtr(900000),
	})
	seedOrchRun(t, ctx, env.Pool, mmRepo, "sha-pr-201", "run-pr-201", "playwright-full", "1", "completed", 1, false, now.Add(-48*time.Hour))
	r201 := seedReport(t, ctx, env.Pool, gPR201, "playwright-full", "")
	s201 := seedSuite(t, ctx, env.Pool, r201, "PR201")
	seedCase(t, ctx, env.Pool, s201, tActive, &sigActive, "active failure", "failed", 0, 0)
	mustRefreshRollups(t, ctx, env.Pool, gPR201)

	gPR201Rerun := seedGroup(t, ctx, env.Pool, seedGroupSpec{
		Framework: "playwright", Name: "playwright-full", Status: "completed",
		Repo: mmRepo, Branch: "pr-201", Commit: "sha-pr-201", RunID: "run-pr-201", Attempt: "2",
		PRNum: prPtr(201), Stage: "pr", CreatedAt: now.Add(-47 * time.Hour), DurMs: durPtr(840000),
	})
	seedOrchRun(t, ctx, env.Pool, mmRepo, "sha-pr-201", "run-pr-201", "playwright-full", "2", "completed", 0, false, now.Add(-47*time.Hour))
	r201R := seedReport(t, ctx, env.Pool, gPR201Rerun, "playwright-full", "")
	s201R := seedSuite(t, ctx, env.Pool, r201R, "PR201")
	seedCase(t, ctx, env.Pool, s201R, tActive, nil, "active failure", "passed", 0, 0)
	mustRefreshRollups(t, ctx, env.Pool, gPR201Rerun)

	// 3. Settled PR #202 (-45h): playwright-full red with sigActive (also failing on main within ±24h) -> failing_elsewhere.
	gPR202 := seedGroup(t, ctx, env.Pool, seedGroupSpec{
		Framework: "playwright", Name: "playwright-full", Status: "completed",
		Repo: mmRepo, Branch: "pr-202", Commit: "sha-pr-202", RunID: "run-pr-202", Attempt: "1",
		PRNum: prPtr(202), Stage: "pr", CreatedAt: now.Add(-45 * time.Hour), DurMs: durPtr(1200000),
	})
	seedOrchRun(t, ctx, env.Pool, mmRepo, "sha-pr-202", "run-pr-202", "playwright-full", "1", "completed", 1, false, now.Add(-45*time.Hour))
	r202 := seedReport(t, ctx, env.Pool, gPR202, "playwright-full", "")
	s202 := seedSuite(t, ctx, env.Pool, r202, "PR202")
	seedCase(t, ctx, env.Pool, s202, tActive, &sigActive, "active failure", "failed", 0, 0)
	mustRefreshRollups(t, ctx, env.Pool, gPR202)

	// 4. Unsettled PR #203 (-3h): playwright-full still red now with sigActive + sigResurfaced -> "E2E red" + "Unsettled (<24h)".
	gPR203 := seedGroup(t, ctx, env.Pool, seedGroupSpec{
		Framework: "playwright", Name: "playwright-full", Status: "completed",
		Repo: mmRepo, Branch: "pr-203", Commit: "sha-pr-203", RunID: "run-pr-203", Attempt: "1",
		PRNum: prPtr(203), Stage: "pr", CreatedAt: now.Add(-3 * time.Hour), DurMs: durPtr(720000),
	})
	seedOrchRun(t, ctx, env.Pool, mmRepo, "sha-pr-203", "run-pr-203", "playwright-full", "1", "completed", 2, false, now.Add(-3*time.Hour))
	r203 := seedReport(t, ctx, env.Pool, gPR203, "playwright-full", "")
	s203 := seedSuite(t, ctx, env.Pool, r203, "PR203")
	seedCase(t, ctx, env.Pool, s203, tActive, &sigActive, "active failure", "failed", 0, 0)
	seedCase(t, ctx, env.Pool, s203, tResurfaced, &sigResurfaced, "resurfaced failure", "failed", 0, 1)
	mustRefreshRollups(t, ctx, env.Pool, gPR203)

	// 5. Prior-14d occurrence for sigActive (-20d) on non-E2E lane so 14d vs prior 14d comparison has real prior data without altering PR E2E false-red denominator.
	gPriorSig := seedGroup(t, ctx, env.Pool, seedGroupSpec{
		Framework: "playwright", Name: "e2e-unit-pr", Status: "completed",
		Repo: mmRepo, Branch: "pr-190", Commit: "sha-pr-190", RunID: "run-pr-190", Attempt: "1",
		PRNum: prPtr(190), Stage: "pr", CreatedAt: now.AddDate(0, 0, -20), DurMs: durPtr(650000),
	})
	rPriorSig := seedReport(t, ctx, env.Pool, gPriorSig, "e2e-unit-pr", "")
	sPriorSig := seedSuite(t, ctx, env.Pool, rPriorSig, "Prior")
	seedCase(t, ctx, env.Pool, sPriorSig, tActive, &sigActive, "active failure", "failed", 0, 0)
	mustRefreshRollups(t, ctx, env.Pool, gPriorSig)

	// 6. Quiet signature (-10d) + >=500 runs of tQuiet in trailing 7d.
	gQuiet := seedGroup(t, ctx, env.Pool, seedGroupSpec{
		Framework: "playwright", Name: "e2e-unit-pr", Status: "completed",
		Repo: mmRepo, Branch: "pr-195", Commit: "sha-pr-195", RunID: "run-pr-195", Attempt: "1",
		PRNum: prPtr(195), Stage: "pr", CreatedAt: now.AddDate(0, 0, -10),
	})
	rQuiet := seedReport(t, ctx, env.Pool, gQuiet, "e2e-unit-pr", "")
	sQuiet := seedSuite(t, ctx, env.Pool, rQuiet, "Quiet")
	seedCase(t, ctx, env.Pool, sQuiet, tQuiet, &sigQuiet, "quiet failure", "failed", 0, 0)
	mustRefreshRollups(t, ctx, env.Pool, gQuiet)
	seedTestExecutions(t, ctx, env.Pool, today.AddDate(0, 0, -2), mmRepo, "mattermost", "pr", "e2e-unit-pr", tQuiet, 600)

	// 7. Not-enough-runs signature (-10d) with <500 runs in trailing 7d.
	gLow := seedGroup(t, ctx, env.Pool, seedGroupSpec{
		Framework: "playwright", Name: "e2e-unit-pr", Status: "completed",
		Repo: mmRepo, Branch: "pr-196", Commit: "sha-pr-196", RunID: "run-pr-196", Attempt: "1",
		PRNum: prPtr(196), Stage: "pr", CreatedAt: now.AddDate(0, 0, -10),
	})
	rLow := seedReport(t, ctx, env.Pool, gLow, "e2e-unit-pr", "")
	sLow := seedSuite(t, ctx, env.Pool, rLow, "LowRuns")
	seedCase(t, ctx, env.Pool, sLow, tLowRuns, &sigNotEnough, "low runs failure", "failed", 0, 0)
	mustRefreshRollups(t, ctx, env.Pool, gLow)

	// 8. Resurfaced signature: initial occurrence -24d, >=500 quiet runs in [-20d..-14d], resurfaced today in gPR203.
	gResurfOld := seedGroup(t, ctx, env.Pool, seedGroupSpec{
		Framework: "playwright", Name: "e2e-unit-pr", Status: "completed",
		Repo: mmRepo, Branch: "pr-180", Commit: "sha-pr-180", RunID: "run-pr-180", Attempt: "1",
		PRNum: prPtr(180), Stage: "pr", CreatedAt: now.AddDate(0, 0, -24),
	})
	rResurf := seedReport(t, ctx, env.Pool, gResurfOld, "e2e-unit-pr", "")
	sResurf := seedSuite(t, ctx, env.Pool, rResurf, "ResurfacedOld")
	seedCase(t, ctx, env.Pool, sResurf, tResurfaced, &sigResurfaced, "resurfaced failure", "failed", 0, 0)
	mustRefreshRollups(t, ctx, env.Pool, gResurfOld)
	seedTestExecutions(t, ctx, env.Pool, today.AddDate(0, 0, -16), mmRepo, "mattermost", "pr", "e2e-unit-pr", tResurfaced, 550)

	// 9. Mobile failure on mattermost/mattermost-mobile so app filter dropdowns have 2 distinct apps.
	gMob := seedGroup(t, ctx, env.Pool, seedGroupSpec{
		Framework: "detox", Name: "mobile-pr", Status: "completed",
		Repo: mobRepo, Branch: "pr-55", Commit: "sha-mob-55", RunID: "run-mob-55", Attempt: "1",
		PRNum: prPtr(55), Stage: "pr", CreatedAt: now.Add(-2 * time.Hour),
	})
	rMob := seedReport(t, ctx, env.Pool, gMob, "mobile-pr", "ios")
	sMob := seedSuite(t, ctx, env.Pool, rMob, "Mobile")
	seedCase(t, ctx, env.Pool, sMob, tMobile, &sigActive, "mobile active failure", "failed", 0, 0)
	mustRefreshRollups(t, ctx, env.Pool, gMob)

	// 10. Seed verdicts (including sensitive error_context sentinel that MUST NEVER appear in any SSR page).
	vOriginID := seedVerdict(t, ctx, env.Pool, gPR201, mmRepo, tActive, sigActive, "flaky-infra",
		"Known infra timeout in login", "https://github.com/mattermost/mattermost/actions/runs/999",
		nil, sentinelSecret1, now.Add(-47*time.Hour))
	_ = seedVerdict(t, ctx, env.Pool, gPR203, mmRepo, tActive, sigActive, "flaky-infra",
		"Known infra timeout in login", "https://github.com/mattermost/mattermost/actions/runs/999",
		&vOriginID, sentinelSecret2, now.Add(-2*time.Hour))

	// Refresh groups that received verdicts afterwards so triage rollups reflect verdicts.
	mustRefreshRollups(t, ctx, env.Pool, gPR201)
	mustRefreshRollups(t, ctx, env.Pool, gPR203)

	secrets := []string{sentinelSecret1, sentinelSecret2}
	mustContain := func(label, body string, wants ...string) {
		t.Helper()
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Fatalf("%s missing %q", label, want)
			}
		}
	}

	ovHTML := getHTML(t, env.ServerURL+"/kpi", http.StatusOK)
	mustContain("GET /kpi", ovHTML,
		`Test Health KPIs`, `Weekly KPI Trends`, `Repository scorecard`, `Where to act: failure patterns`,
		`Web &amp; Server`, `Mobile`,
		`/kpi/failures/`+sigActive.String(), `/kpi/false-red`, `/kpi/flaky`)
	assertNoKPIGuardrailViolations(t, "GET /kpi", ovHTML, secrets)

	for _, path := range []string{"/kpi?show=all", "/kpi?repo=mattermost/mattermost", "/kpi?app=mattermost&window=14d"} {
		body := getHTML(t, env.ServerURL+path, http.StatusOK)
		mustContain("GET "+path, body, `Test Health KPIs`)
		assertNoKPIGuardrailViolations(t, "GET "+path, body, secrets)
	}

	for _, tc := range []struct {
		path string
		want []string
	}{
		{"/kpi/main-pass", []string{`Main pass rate`, `Weekly trend by repo`, `Main lanes, worst first`, `Failed main runs`, `e2e-pw-main`}},
		{"/kpi/first-try", []string{`First-try test pass rate`, `Weekly trend by repo`, `Main lanes by first-try rate, worst first`}},
		{"/kpi/run-time", []string{`PR run time (median)`, `PR lanes, slowest first`, `Slowest orchestrated PR runs`, `playwright-full`}},
	} {
		body := getHTML(t, env.ServerURL+tc.path, http.StatusOK)
		mustContain("GET "+tc.path, body, tc.want...)
		assertNoKPIGuardrailViolations(t, "GET "+tc.path, body, secrets)
	}

	flakyHTML := getHTML(t, env.ServerURL+"/kpi/flaky", http.StatusOK)
	mustContain("GET /kpi/flaky", flakyHTML,
		`Flaky tests`, `Tracked flaky tests`, `Weekly flaky test rate`, `Channel &gt; flaky test`, `/kpi/tests/`)
	assertNoKPIGuardrailViolations(t, "GET /kpi/flaky", flakyHTML, secrets)

	falseRedHTML := getHTML(t, env.ServerURL+"/kpi/false-red", http.StatusOK)
	mustContain("GET /kpi/false-red", falseRedHTML,
		`PR false-red rate`, `By repo`, `Red PR runs this period`, `Tests behind false reds`,
		`Flaky rerun`, `Shared or main issue`, `#201`, `#202`, `Auth &gt; active failure`)
	if strings.Contains(falseRedHTML, `>Blocked<`) {
		t.Fatal("GET /kpi/false-red must not label E2E red runs as 'Blocked'")
	}
	assertNoKPIGuardrailViolations(t, "GET /kpi/false-red", falseRedHTML, secrets)

	falseRedLimit := getHTML(t, env.ServerURL+"/kpi/false-red?limit=1", http.StatusOK)
	mustContain("GET /kpi/false-red?limit=1", falseRedLimit, `Showing 1 of 2 red PR runs`)
	assertNoKPIGuardrailViolations(t, "GET /kpi/false-red?limit=1", falseRedLimit, secrets)

	testHTML := getHTML(t, env.ServerURL+"/kpi/tests/"+tActive.String(), http.StatusOK)
	mustContain("GET /kpi/tests/{id}", testHTML,
		`Auth &gt; active failure`, `Where it flakes`, `Recent runs`, `playwright-full`)
	assertNoKPIGuardrailViolations(t, "GET /kpi/tests/{id}", testHTML, secrets)

	triageHTML := getHTML(t, env.ServerURL+"/kpi/triage", http.StatusOK)
	mustContain("GET /kpi/triage", triageHTML,
		`AI triage`, `All verdicts`, `flaky-infra`, `Known infra timeout in login`, `/kpi/triage/`+gPR201.String())
	assertNoKPIGuardrailViolations(t, "GET /kpi/triage", triageHTML, secrets)

	triageDetailHTML := getHTML(t, env.ServerURL+"/kpi/triage/"+gPR201.String(), http.StatusOK)
	mustContain("GET /kpi/triage/{id}", triageDetailHTML,
		`playwright-full`, `AI Triage Summary`, `Recorded Verdicts`, `flaky-infra`, `Known infra timeout in login`)
	assertNoKPIGuardrailViolations(t, "GET /kpi/triage/{id}", triageDetailHTML, secrets)

	failuresHTML := getHTML(t, env.ServerURL+"/kpi/failures", http.StatusOK)
	mustContain("GET /kpi/failures", failuresHTML,
		`id="kpi-failures-table-title">Failure patterns<`, `waiting for #login-submit button`, `/kpi/failures/`+sigActive.String())
	if strings.Contains(failuresHTML, `Recurring failure patterns`) {
		t.Fatal("GET /kpi/failures still shows the old Recurring failure patterns title")
	}
	assertNoKPIGuardrailViolations(t, "GET /kpi/failures", failuresHTML, secrets)

	detailHTML := getHTML(t, env.ServerURL+"/kpi/failures/"+sigActive.String(), http.StatusOK)
	mustContain("GET /kpi/failures/{id}", detailHTML,
		`TimeoutError`, `waiting for #login-submit button`, `e2e/login.spec.ts:42`,
		`Impact`, `Daily failure activity`, `Affected tests`, `Auth &gt; active failure`, `Affected repositories`,
		`Latest AI verdict`, `flaky-infra`, `Known infra timeout in login`, `Active`)
	assertNoKPIGuardrailViolations(t, "GET /kpi/failures/{id}", detailHTML, secrets)
}

func assertNoKPIGuardrailViolations(t *testing.T, label, htmlBody string, secrets []string) {
	t.Helper()
	for _, s := range secrets {
		if strings.Contains(htmlBody, s) {
			t.Fatalf("%s leaked verdicts.error_context sentinel %q", label, s)
		}
	}
	forbidden := []string{`error_context`, `id="connection-status"`}
	if !strings.Contains(label, "/kpi/flaky") {
		forbidden = append(forbidden, `Fixed`)
	}
	for _, forbid := range forbidden {
		if strings.Contains(htmlBody, forbid) {
			t.Fatalf("%s must not contain %q", label, forbid)
		}
	}
}

func getHTML(t *testing.T, rawURL string, wantStatus int) string {
	t.Helper()
	resp, err := http.Get(rawURL) //nolint:gosec
	if err != nil {
		t.Fatalf("GET %s: %v", rawURL, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus {
		t.Fatalf("GET %s status = %d, want %d (body=%s)", rawURL, resp.StatusCode, wantStatus, string(body))
	}
	return string(body)
}

type seedGroupSpec struct {
	Framework string
	Name      string
	Status    string
	Repo      string
	Branch    string
	Commit    string
	RunID     string
	Attempt   string
	PRNum     *int
	Stage     string
	CreatedAt time.Time
	DurMs     *int64
}

func seedTest(t *testing.T, ctx context.Context, pool *pgxpool.Pool, repo, framework, testKey, fullTitle string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO tests (repository, framework, test_key, file, full_title)
		VALUES ($1, $2, $3, 'e2e/test.spec.ts', $4)
		RETURNING id
	`, repo, framework, testKey, fullTitle).Scan(&id); err != nil {
		t.Fatalf("seed test %s: %v", testKey, err)
	}
	return id
}

func seedFailureSignature(t *testing.T, ctx context.Context, pool *pgxpool.Pool, errClass, normMsg, topFrame string, firstSeenAt time.Time) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO failure_signatures (fingerprint, algo_version, error_class, normalized_message, top_frame, first_seen_at)
		VALUES ($1, 2, $2, $3, $4, $5)
		RETURNING id
	`, uuid.NewString(), errClass, normMsg, topFrame, firstSeenAt).Scan(&id); err != nil {
		t.Fatalf("seed failure_signature: %v", err)
	}
	return id
}

func seedGroup(t *testing.T, ctx context.Context, pool *pgxpool.Pool, s seedGroupSpec) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO report_groups (
			framework, name, status, repository, branch, commit_sha, gh_run_id, gh_run_attempt,
			gh_pr_number, stage, total_duration_ms, created_at, updated_at, last_upload_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $12, $12)
		RETURNING id
	`, s.Framework, s.Name, s.Status, s.Repo, s.Branch, s.Commit, s.RunID, s.Attempt,
		s.PRNum, s.Stage, s.DurMs, s.CreatedAt).Scan(&id); err != nil {
		t.Fatalf("seed report_group %s/%s: %v", s.Name, s.Commit, err)
	}
	return id
}

func seedOrchRun(t *testing.T, ctx context.Context, pool *pgxpool.Pool, repo, commit, runID, name, attempt, status string, failCount int, hasRetried bool, startedAt time.Time) {
	t.Helper()
	var orchID uuid.UUID
	termAt := startedAt.Add(time.Minute)
	passCount := 1
	if failCount > 0 {
		passCount = 0
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO orchestration_runs (
			repository, commit_sha, gh_run_id, name, gh_run_attempt, framework,
			lease_timeout_ms, idle_timeout_ms, status,
			pending_count, completed_pass_count, completed_fail_count, total_units,
			dispatch_units_hash, started_at, last_activity_at, terminal_at, owner_oidc_subject
		) VALUES (
			$1, $2, $3, $4, $5, 'playwright',
			60000, 60000, $6,
			0, $7, $8, $9,
			'\xdeadbeef'::bytea, $10, $10, $11, 'test-oidc'
		)
		RETURNING id
	`, repo, commit, runID, name, attempt, status, passCount, failCount, passCount+failCount, startedAt, termAt).Scan(&orchID); err != nil {
		t.Fatalf("seed orchestration_run %s: %v", name, err)
	}
	if hasRetried {
		if _, err := pool.Exec(ctx, `
			INSERT INTO dispatch_units (run_id, dispatch_seq, spec_path, state, lease_count, fail_count, outcome_set_at)
			VALUES ($1, 0, 'e2e/retried.spec.ts', 'completed_pass', 2, 1, $2)
		`, orchID, termAt); err != nil {
			t.Fatalf("seed dispatch_unit: %v", err)
		}
	}
}

func seedReport(t *testing.T, ctx context.Context, pool *pgxpool.Pool, groupID uuid.UUID, name, platform string) uuid.UUID {
	t.Helper()
	var plat *string
	if platform != "" {
		plat = &platform
	}
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO reports (report_group_id, name, status, platform)
		VALUES ($1, $2, 'complete', $3)
		RETURNING id
	`, groupID, name, plat).Scan(&id); err != nil {
		t.Fatalf("seed report: %v", err)
	}
	return id
}

func seedSuite(t *testing.T, ctx context.Context, pool *pgxpool.Pool, reportID uuid.UUID, title string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO suites (report_id, title, file, ordinal)
		VALUES ($1, $2, 'e2e/test.spec.ts', 0)
		RETURNING id
	`, reportID, title).Scan(&id); err != nil {
		t.Fatalf("seed suite: %v", err)
	}
	return id
}

func seedCase(t *testing.T, ctx context.Context, pool *pgxpool.Pool, suiteID, testID uuid.UUID, sigID *uuid.UUID, title, status string, retry, ordinal int) {
	t.Helper()
	if _, err := pool.Exec(ctx, `
		INSERT INTO test_cases (suite_id, title, full_title, status, retry_count, ordinal, test_id, signature_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, suiteID, title, "Suite > "+title, status, retry, ordinal, testID, sigID); err != nil {
		t.Fatalf("seed test_case %s: %v", title, err)
	}
}

func seedTestExecutions(t *testing.T, ctx context.Context, pool *pgxpool.Pool, metricDate time.Time, repo, app, stage, lane string, testID uuid.UUID, runs int) {
	t.Helper()
	if _, err := pool.Exec(ctx, `
		INSERT INTO kpi_daily_test_executions (
			metric_date, repository, app, stage, lane, platform, test_id, run_count, pass_count
		) VALUES ($1, $2, $3, $4, $5, '', $6, $7, $7)
		ON CONFLICT (metric_date, repository, stage, lane, platform, test_id)
		DO UPDATE SET run_count = kpi_daily_test_executions.run_count + EXCLUDED.run_count,
		              pass_count = kpi_daily_test_executions.pass_count + EXCLUDED.pass_count
	`, metricDate.UTC().Format("2006-01-02"), repo, app, stage, lane, testID, runs); err != nil {
		t.Fatalf("seed kpi_daily_test_executions: %v", err)
	}
}

func seedVerdict(t *testing.T, ctx context.Context, pool *pgxpool.Pool, groupID uuid.UUID, repo string, testID, sigID uuid.UUID, label, summary, triageURL string, reusedFrom *uuid.UUID, secretVal string, createdAt time.Time) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	errCtx := `{"secret_token":"` + secretVal + `"}`
	if err := pool.QueryRow(ctx, `
		INSERT INTO verdicts (
			report_group_id, repository, test_id, signature_id,
			label, decided_by, rule, confidence, summary, model, triage_url,
			error_context, reused_from_id, created_at
		) VALUES ($1, $2, $3, $4, $5, 'llm', 'sig-match', 0.91, $6, 'claude-sonnet', $7, $8::jsonb, $9, $10)
		RETURNING id
	`, groupID, repo, testID, sigID, label, summary, triageURL, errCtx, reusedFrom, createdAt).Scan(&id); err != nil {
		t.Fatalf("seed verdict: %v", err)
	}
	return id
}

func mustRefreshRollups(t *testing.T, ctx context.Context, pool *pgxpool.Pool, groupID uuid.UUID) {
	t.Helper()
	if err := kpi.RefreshGroupRollups(ctx, pool, groupID); err != nil {
		t.Fatalf("RefreshGroupRollups(%s): %v", groupID, err)
	}
}

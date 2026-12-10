package htmlpage

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

func failureDetailSeeded() kpi.FailureDetailResponse {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	quiet := 4
	return kpi.FailureDetailResponse{
		ComputedAt:           time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC),
		Filters:              kpi.FilterParams{Window: kpi.Window30d, WindowDays: 30},
		RequestedSignatureID: fxSigID,
		CanonicalSignatureID: fxSigID,
		MergedSignatureIDs:   []string{fxSigID, "019a1234-5678-7abc-8def-0123456789ce"},
		ErrorClass:           strPtr(`<script>alert("err")</script>`),
		NormalizedMessage:    "Timeout on <script>alert(1)</script> password=" + fxSecret,
		ShortSummary:         "Timed out on login password=" + fxSecret,
		TopFrame:             strPtr("spec.ts:10 <img src=x onerror=alert(1)>"),
		SampleMessage:        strPtr("raw <script>alert(2)</script> token=" + fxSecret),
		Category:             "UI Timeout",
		State:                "Fixed",
		QuietDays:            &quiet,
		OccurrenceCount:      90,
		GroupCount:           4,
		GroupCount7d:         2,
		AffectedTestCount:    7,
		AffectedTestRuns:     300,
		RatePer1k:            fp(300),
		AffectedRunPct:       fp(30),
		Occurrences7d:        4,
		AffectedRuns7d:       100,
		LastSeenAt:           &now,
		FirstSeen: kpi.FailureFirstSeen{
			FirstSeenAt: now.Add(-10 * 24 * time.Hour),
			Repository:  strPtr("mattermost/mattermost"),
			Lane:        strPtr("e2e-pr"),
			Branch:      strPtr("pr-999"),
			CommitSHA:   strPtr("deadbeef1234"),
			GHPRNumber:  intPtr(999),
			RunURL:      "/reports/mattermost/main/1111111/e2e-pr",
		},
		LatestRunURL: "/reports/mattermost/main/2222222/e2e-pr",
		LatestVerdict: &kpi.FailureVerdict{
			Label:      "kept_red",
			DecidedBy:  strPtr("ai"),
			Confidence: fp(0.92),
			Summary:    strPtr("Intermittent <script>alert(3)</script> timeout password=" + fxSecret),
			TriageURL:  strPtr("javascript:alert(1)"),
			CreatedAt:  now.Add(-time.Hour),
		},
		DailySeries: []kpi.FailureDailyPoint{
			{Date: "2026-11-24"},
			{Date: "2026-11-25", OccurrenceCount: 5, AffectedTestRuns: 100},
			{Date: "2026-11-26", OccurrenceCount: 2, AffectedTestRuns: 50},
		},
		AffectedTests: []kpi.FailureAffectedTest{{
			TestID: tdTestID, FullTitle: "Login <script>alert(4)</script> password=" + fxSecret, File: "e2e/login.ts", ZephyrKey: strPtr("MM-T1"),
			Repository: "mattermost/mattermost", Framework: "playwright", FailCount: 9, RunCount: 300, GroupCount: 4, LastSeenAt: now,
		}},
		AffectedTestsTruncated: true,
		AffectedTestsLimit:     1,
		AffectedRepos: []kpi.FailureAffectedRepo{
			{Repository: "mattermost/mattermost", App: "mattermost/mattermost", OccurrenceCount: 9, GroupCount: 4, AffectedRuns: 300, AffectedRunPct: fp(3), Lanes: []string{"e2e-pr"}},
			{Repository: "mattermost/desktop", App: "desktop", OccurrenceCount: 1, GroupCount: 1, AffectedRuns: 10, RatePer1k: fp(100), Lanes: []string{"desktop-pr", "desktop-main"}},
		},
		PRNumbers: []int{999, 1001},
	}
}

func renderFailureDetail(t *testing.T, resp kpi.FailureDetailResponse, rawQuery string) string {
	t.Helper()
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	out, err := RenderKPIFailureDetail(BuildKPIFailureDetailPage(SiteInfo{}, resp, q, nil, now))
	if err != nil {
		t.Fatalf("RenderKPIFailureDetail: %v", err)
	}
	return string(out)
}

func TestRenderKPIFailureDetail_SeededRedactsAndEscapes(t *testing.T) {
	resp := failureDetailSeeded()
	for name, s := range map[string]string{
		"normalized": resp.NormalizedMessage, "summary": resp.ShortSummary, "sample": derefString(resp.SampleMessage),
		"verdict": derefString(resp.LatestVerdict.Summary), "test": resp.AffectedTests[0].FullTitle,
	} {
		if !strings.Contains(s, fxSecret) {
			t.Fatalf("fixture %s must carry the secret before redaction", name)
		}
	}
	out := renderFailureDetail(t, resp, "repo=mattermost/mattermost")
	for _, want := range []string{
		"Timed out on login", "[REDACTED]", "UI Timeout",
		"Dormant", "Last seen", "View latest run &rarr;", "/reports/mattermost/main/2222222/e2e-pr",
		"Impact", "90 hits", "4 CI runs · 7 tests · 30% of test runs", "Last 7 days: 4 hits across 2 CI runs (100 test runs)",
		"First seen", "Web &amp; Server", "e2e-pr", "pr-999", "deadbee", "PR #999", "View first run &rarr;",
		"Latest AI verdict", "Blocked", "AI · 92%", "Intermittent",
		"Daily failure activity", "Nov 25", "Show data table", "Daily failure activity counts",
		"Affected tests", "Showing top 1 of 7 affected tests in this window.", "e2e/login.ts · MM-T1", "Web &amp; Server &middot; playwright", "300",
		"Affected repositories", "desktop-pr, desktop-main", "3% of test runs", "10% of test runs",
		"This pattern combines 2 merged error signatures into one canonical group.",
		"Back to failure patterns",
		"role=\"img\" aria-label=\"Daily failure occurrences for Timed out on login password=[REDACTED]",
		"<caption class=\"kpi-sr-only\">Tests affected by this failure signature</caption>",
		"<caption class=\"kpi-sr-only\">Repositories affected by this failure signature</caption>",
		"<th scope=\"col\">Test</th>", "<th scope=\"col\">Repository</th>",
		"href=\"/kpi/tests/" + tdTestID + "?repo=mattermost%2Fmattermost&amp;window=30d\"",
		"href=\"/kpi/failures?repo=mattermost%2Fmattermost&amp;window=30d\"",
		"aria-label=\"Sample failure message\"",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, forbid := range []string{
		fxSecret, "<script>alert", "<img src=x", "javascript:alert", "Fixed", "error_context", "/kpi/prs",
	} {
		if strings.Contains(out, forbid) {
			t.Errorf("must not contain %q", forbid)
		}
	}
	if strings.Contains(strings.ToLower(strings.ReplaceAll(out, "Blocked", "")), "blocked") {
		t.Error("unexpected blocked wording")
	}
	if !strings.Contains(out, `aria-current="page"`) {
		t.Error("nav active state missing aria-current")
	}
}

func TestBuildKPIFailureDetailPage_PRLinksAndSingleRepo(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	resp := failureDetailSeeded()
	page := BuildKPIFailureDetailPage(SiteInfo{}, resp, url.Values{}, nil, now)
	for _, l := range page.FirstSeen.PRLinks {
		if l.Href != "" {
			t.Errorf("multi-repo PR chip %q must stay unlinked: %q", l.Label, l.Href)
		}
	}
	if !strings.Contains(page.FirstSeen.PRURL, "/mattermost/mattermost/pull/999") {
		t.Errorf("first-seen PR url = %q", page.FirstSeen.PRURL)
	}

	resp.AffectedRepos = resp.AffectedRepos[:1]
	page = BuildKPIFailureDetailPage(SiteInfo{}, resp, url.Values{}, nil, now)
	if len(page.FirstSeen.PRLinks) != 1 || !strings.Contains(page.FirstSeen.PRLinks[0].Href, "/mattermost/mattermost/pull/1001") {
		t.Errorf("single-repo PR chips must link: %+v", page.FirstSeen.PRLinks)
	}
}

func TestRenderKPIFailureDetail_SmallSampleAndEmptyDaily(t *testing.T) {
	msg := "Assertion is false: id: mute-unmute is visible"
	resp := kpi.FailureDetailResponse{
		Filters:              kpi.FilterParams{Window: kpi.Window30d, WindowDays: 30},
		RequestedSignatureID: fxSigID,
		NormalizedMessage:    msg,
		SampleMessage:        strPtr(msg),
		State:                kpi.FailureStateNotEnoughRuns,
		OccurrenceCount:      3,
		GroupCount:           1,
		AffectedTestCount:    3,
		AffectedTestRuns:     3,
		RatePer1k:            fp(1000),
		DailySeries:          []kpi.FailureDailyPoint{{Date: "2026-11-21"}, {Date: "2026-11-22"}},
	}
	out := renderFailureDetail(t, resp, "")
	for _, want := range []string{
		"Too few runs", "3 hits", "1 CI run · 3 tests", "No data for this period.",
		"No affected tests recorded in this window.", "No affected repositories recorded in this window.",
		"No AI triage verdict recorded for this signature yet.", "No data: first-seen context unavailable", "Not triaged",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, forbid := range []string{"Show data table", "aria-label=\"Sample failure message\"", "Not enough runs", "1 runs", "1000.0 / 1k"} {
		if strings.Contains(out, forbid) {
			t.Errorf("must not contain %q", forbid)
		}
	}
}

func TestKPIFailureDetailHandler_Errors(t *testing.T) {
	rec := httptest.NewRecorder()
	(&Handler{}).ServeKPIFailureDetail(rec, httptest.NewRequest(http.MethodGet, "/kpi/failures/"+fxSigID, nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no store: status = %d, want 503", rec.Code)
	}

	router := chi.NewRouter()
	router.Get("/kpi/failures/{id}", (&Handler{KPI: &kpi.Store{Pool: new(pgxpool.Pool)}}).ServeKPIFailureDetail)
	for _, path := range []string{"/kpi/failures/not-a-uuid", "/kpi/failures/" + fxSigID + "?window=%ZZ"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s: status = %d, want 400", path, rec.Code)
		}
	}

	for _, tc := range []struct {
		err  error
		want int
	}{
		{kpi.ErrNotFound, http.StatusNotFound},
		{context.DeadlineExceeded, http.StatusServiceUnavailable},
		{kpi.ErrOverloaded, http.StatusServiceUnavailable},
		{errors.New("boom"), http.StatusInternalServerError},
	} {
		rec := httptest.NewRecorder()
		writeKPIFailureDetailError(rec, nil, tc.err)
		if rec.Code != tc.want {
			t.Errorf("%v: status = %d, want %d", tc.err, rec.Code, tc.want)
		}
		if tc.want == http.StatusNotFound && !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
			t.Errorf("not found must be plain text, got %q", rec.Header().Get("Content-Type"))
		}
	}
}

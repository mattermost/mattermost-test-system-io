package htmlpage

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/kpi"
)

func intPtr(v int) *int       { return &v }
func strPtr(v string) *string { return &v }

func TestKPIViewModelsHaveNoAuthorOrErrorContextFields(t *testing.T) {
	forbidden := []string{"author", "committer", "errorcontext", "error_context"}
	var checkStruct func(t *testing.T, typ reflect.Type, path string)
	visited := map[reflect.Type]bool{}
	checkStruct = func(t *testing.T, typ reflect.Type, path string) {
		t.Helper()
		for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Array {
			typ = typ.Elem()
		}
		if typ.Kind() != reflect.Struct || visited[typ] {
			return
		}
		visited[typ] = true
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			lower := strings.ToLower(f.Name)
			for _, bad := range forbidden {
				if strings.Contains(lower, bad) {
					t.Fatalf("forbidden field %s.%s matching %q", path, f.Name, bad)
				}
			}
			checkStruct(t, f.Type, path+"."+f.Name)
		}
	}
	checkStruct(t, reflect.TypeOf(KPIOverviewPage{}), "KPIOverviewPage")
	checkStruct(t, reflect.TypeOf(KPIFalseRedPage{}), "KPIFalseRedPage")
	checkStruct(t, reflect.TypeOf(KPIFlakyPage{}), "KPIFlakyPage")
	checkStruct(t, reflect.TypeOf(KPIFailuresPage{}), "KPIFailuresPage")
	checkStruct(t, reflect.TypeOf(KPIFailureDetailPage{}), "KPIFailureDetailPage")
	checkStruct(t, reflect.TypeOf(KPITriagePage{}), "KPITriagePage")
	checkStruct(t, reflect.TypeOf(KPITriageDetailPage{}), "KPITriageDetailPage")
}

func TestKPIHandlers_ValidationAndNilStore(t *testing.T) {
	// Nil KPI store -> 503 across all 4 KPI handlers.
	hNil := &Handler{Logger: slog.New(slog.DiscardHandler)}
	for _, tc := range []struct {
		name string
		fn   http.HandlerFunc
		path string
	}{
		{"overview_nil", hNil.ServeKPIOverview, "/kpi"},
		{"false_red_nil", hNil.ServeKPIFalseRed, "/kpi/false-red"},
		{"flaky_nil", hNil.ServeKPIFlaky, "/kpi/flaky"},
		{"failures_nil", hNil.ServeKPIFailures, "/kpi/failures"},
		{"failure_nil", hNil.ServeKPIFailureDetail, "/kpi/failures/019a1234-5678-7abc-8def-0123456789ab"},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		tc.fn(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s: status = %d, want 503", tc.name, rec.Code)
		}
	}

	// Verify chi router mounts /kpi, /kpi/prs, /kpi/flaky, /kpi/failures/{id} when ServeKPI* wired.
	r := chi.NewRouter()
	h := &Handler{}
	r.Get("/kpi", h.ServeKPIOverview)
	r.Get("/kpi/false-red", h.ServeKPIFalseRed)
	r.Get("/kpi/flaky", h.ServeKPIFlaky)
	r.Get("/kpi/failures", h.ServeKPIFailures)
	r.Get("/kpi/failures/{id}", h.ServeKPIFailureDetail)
	for _, path := range []string{"/kpi", "/kpi/false-red", "/kpi/flaky", "/kpi/failures", "/kpi/failures/not-a-uuid"} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("GET %s with nil store = %d, want 503", path, rec.Code)
		}
	}
}

func TestKPIHardening_URLSanitizationPathEscapeUTF8AndMobileCSS(t *testing.T) {
	// 3. Multi-byte UTF-8 rune truncation in shortSignatureLabel.
	multiByte := strings.Repeat("日本語テスト", 12) // 72 runes, 216 bytes
	gotLabel := shortSignatureLabel(nil, multiByte)
	if !utf8.ValidString(gotLabel) {
		t.Fatalf("shortSignatureLabel produced invalid UTF-8: %q", gotLabel)
	}
	if runeLen := utf8.RuneCountInString(gotLabel); runeLen != 64 {
		t.Fatalf("shortSignatureLabel rune count = %d, want 64 (%q)", runeLen, gotLabel)
	}
	if !strings.HasSuffix(gotLabel, "...") {
		t.Fatalf("shortSignatureLabel missing ellipsis: %q", gotLabel)
	}

	// 4. Verify 480px wrapping CSS rules exist in embedded styleCSS.
	if !strings.Contains(styleCSS, ".site-header-bar {\n  display: flex;\n  flex-wrap: wrap;") {
		t.Fatal("expected .site-header-bar to include flex-wrap: wrap")
	}
	if !strings.Contains(styleCSS, ".kpi-card-substats > div {\n  display: flex;\n  flex-wrap: wrap;") {
		t.Fatal("expected .kpi-card-substats > div to include flex-wrap: wrap")
	}
}

func TestPR151CodeRabbitFixes(t *testing.T) {
	// 1. Small-sample failure rate avoids extrapolating <50 affected runs per 1k.
	d := 50.0
	if got, isLow := formatFailureRate(&d, 2, 40); !isLow || got != "5% (2 of 40)" {
		t.Fatalf("formatFailureRate(&50, 2, 40) = (%q, %v), want (5%% (2 of 40), true)", got, isLow)
	}
}

func TestKPIURLAndPaginationHardening(t *testing.T) {
	// safeExternalURL rejects control characters and non-HTTP(S) schemes.
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{"https://github.com/mattermost/mattermost/issues/1", "https://github.com/mattermost/mattermost/issues/1"},
		{"https://github.com/a\nb", ""},
		{"http://example.com/\tfoo", ""},
		{"javascript:alert(1)", ""},
		{"https://", ""},
	} {
		raw := tc.raw
		if got := safeExternalURL(&raw); got != tc.want {
			t.Errorf("safeExternalURL(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	// isSafeLocalReportHref rejects external hosts and control chars.
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{"/", true},
		{"/reports/mattermost/main/abcdef1/e2e", true},
		{"https://evil.example/reports/1", false},
		{"//evil.example/reports/1", false},
		{"/\t/reports/1", false},
		{"/other/path", false},
	} {
		if got := isSafeLocalReportHref(tc.raw); got != tc.want {
			t.Errorf("isSafeLocalReportHref(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}

	// ServeHome, ServeRepo, and ServeKPIOverview reject overflowing pages & malformed queries with 400.
	h := &Handler{
		Pool: new(pgxpool.Pool),
		KPI:  &kpi.Store{Pool: new(pgxpool.Pool)},
	}
	r := chi.NewRouter()
	r.Get("/", h.ServeHome)
	r.Get("/reports/{repo}", h.ServeRepo)
	r.Get("/kpi", h.ServeKPIOverview)

	for _, path := range []string{
		"/?page=1001",
		"/reports/mattermost?page=1001",
		"/kpi?window=%ZZ",
	} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s status = %d, want 400", path, rec.Code)
		}
	}

	// GitHub URL validation.
	if githubPRURL("../evil", 10) != "" || githubCommitURL("mattermost/desktop", "not-a-sha!") != "" {
		t.Fatal("GitHub URL helpers must reject unsafe repo slugs or non-hex SHAs")
	}
}

func TestFailureFormatAndOverviewRedesign(t *testing.T) {
	cases := []struct {
		name      string
		errClass  *string
		msg       string
		wantCat   string
		wantSub   string
		forbidSub string
	}{
		{
			name:    "detox timeout",
			msg:     `Test Failed: Timed out while waiting for expectation: TOEXIST WITH MATCHER(id == “interactive_dialog.screen”) TIMEOUT(<dur>)`,
			wantCat: "UI Timeout",
			wantSub: "Timed out waiting for interactive_dialog.screen",
		},
		{
			name:    "detox element missing",
			msg:     `Test Failed: No elements found for “MATCHER(id == “interactive_dialog.screen”)”`,
			wantCat: "Element Missing",
			wantSub: "Element not found: interactive_dialog.screen",
		},
		{
			name:     "cypress element timeout",
			errClass: strPtr("AssertionError"),
			msg:      "AssertionError: Timed out retrying after <dur>: Expected to find element: `.react-select__option`, but never found it. Queried from:",
			wantCat:  "UI Timeout",
			wantSub:  "Element .react-select__option not found",
		},
		{
			name:    "playwright selector timeout",
			msg:     `Error: Timed out waiting for selector ".sectionNoticeButton.btn-primary" to be visible`,
			wantCat: "UI Timeout",
			wantSub: "Timed out waiting for .sectionNoticeButton.btn-primary",
		},
		{
			name:    "playwright locator timeout",
			msg:     "TimeoutError: locator.scrollIntoViewIfNeeded: Timeout <dur> exceeded.",
			wantCat: "UI Timeout",
			wantSub: "locator.scrollIntoViewIfNeeded timed out",
		},
		{
			name:    "browser closed",
			msg:     "Error: page.waitForSelector: Target page, context or browser has been closed",
			wantCat: "Browser Closed",
			wantSub: "Browser or page closed during page.waitForSelector",
		},
		{
			name:      "api json error",
			errClass:  strPtr("Error"),
			msg:       `Error: apiSetChannelAttributeFieldRequired: {"id":"api.property_field.required.channels_missing_values.app_error","message":"This attribute can't be marked as required yet.","detailed_error":"","request_id":"<hex>","status_code":<num>}`,
			wantCat:   "API Error",
			wantSub:   "apiSetChannelAttributeFieldRequired: This attribute can't be marked as required yet.",
			forbidSub: "request_id",
		},
		{
			name:      "android login unreachable",
			errClass:  strPtr("Error"),
			msg:       "Error: waitForAndroidLoginAvailable: usernameInput not reachable within <dur>",
			wantCat:   "UI Timeout",
			wantSub:   "waitForAndroidLoginAvailable: usernameInput not reachable (timed out)",
			forbidSub: "<dur>",
		},
		{
			name:    "envoy upstream connection refused",
			msg:     `Error: apiCleanupClassification: admin login failed: "upstream connect error or disconnect/reset before headers. reset reason: remote connection failure, transport failure reason: delayed connect error: Connection refused"`,
			wantCat: "Infra",
			wantSub: "apiCleanupClassification: upstream connection refused",
		},
		{
			name:    "hook timeout",
			msg:     `Error: thrown: "Exceeded timeout of <dur> for a hook.`,
			wantCat: "Hook Timeout",
			wantSub: "Test hook exceeded timeout",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cat, _, sum := classifyAndSummarizeFailure(tc.errClass, tc.msg)
			if cat != tc.wantCat {
				t.Fatalf("category = %q, want %q", cat, tc.wantCat)
			}
			if sum != tc.wantSub {
				t.Fatalf("summary = %q, want %q", sum, tc.wantSub)
			}
			if tc.forbidSub != "" && strings.Contains(sum, tc.forbidSub) {
				t.Fatalf("summary unexpectedly contained %q: %q", tc.forbidSub, sum)
			}
			if strings.Contains(sum, "Fixed") {
				t.Fatalf("summary violated copy guardrail: %q", sum)
			}
		})
	}

	if got := shortFrameLocation("postSlashCommandDirect (<repo>/detox/e2e/support/interactive_dialog_plugin_helper.ts:224:78)"); got != "interactive_dialog_plugin_helper.ts" {
		t.Fatalf("shortFrameLocation(detox) = %q", got)
	}
	if got := shortFrameLocation("e2e/interactive_dialog_multiselect.spec.ts:25:7"); got != "interactive_dialog_multiselect.spec.ts" {
		t.Fatalf("shortFrameLocation(spec) = %q", got)
	}

}

func TestPR155CodeRabbitSSRFixes(t *testing.T) {
	// 1. Turkish dotted 'İ' changes UTF-8 byte length under strings.ToLower; ASCII folding keeps byte slices valid.
	in := "İstep Failed: upstream connect error or disconnect"
	if got := extractErrorPrefix(in, "upstream connect error"); got != "İstep Failed" {
		t.Fatalf("extractErrorPrefix with 'İ' = %q, want %q", got, "İstep Failed")
	}
}

package htmlpage

import (
	"context"
	"errors"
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

func TestKPIHandlers_NilStoreAndMalformedQuery(t *testing.T) {
	const id = "019a1234-5678-7abc-8def-0123456789ab"
	routes := []struct {
		pattern, path string
		serve         func(h *Handler) http.HandlerFunc
	}{
		{"/kpi", "/kpi", func(h *Handler) http.HandlerFunc { return h.ServeKPIOverview }},
		{"/kpi/main-pass", "/kpi/main-pass", func(h *Handler) http.HandlerFunc { return h.ServeKPIMetric("main-pass") }},
		{"/kpi/first-try", "/kpi/first-try", func(h *Handler) http.HandlerFunc { return h.ServeKPIMetric("first-try") }},
		{"/kpi/run-time", "/kpi/run-time", func(h *Handler) http.HandlerFunc { return h.ServeKPIMetric("run-time") }},
		{"/kpi/flaky", "/kpi/flaky", func(h *Handler) http.HandlerFunc { return h.ServeKPIFlaky }},
		{"/kpi/false-red", "/kpi/false-red", func(h *Handler) http.HandlerFunc { return h.ServeKPIFalseRed }},
		{"/kpi/failures", "/kpi/failures", func(h *Handler) http.HandlerFunc { return h.ServeKPIFailures }},
		{"/kpi/failures/{id}", "/kpi/failures/" + id, func(h *Handler) http.HandlerFunc { return h.ServeKPIFailureDetail }},
		{"/kpi/tests/{id}", "/kpi/tests/" + id, func(h *Handler) http.HandlerFunc { return h.ServeKPITestDetail }},
		{"/kpi/triage", "/kpi/triage", func(h *Handler) http.HandlerFunc { return h.ServeKPITriage }},
		{"/kpi/triage/{id}", "/kpi/triage/" + id, func(h *Handler) http.HandlerFunc { return h.ServeKPITriageDetail }},
	}
	live := &Handler{KPI: &kpi.Store{Pool: new(pgxpool.Pool)}}
	for _, rt := range routes {
		get := func(h *Handler, path string) int {
			r := chi.NewRouter()
			r.Get(rt.pattern, rt.serve(h))
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			return rec.Code
		}
		valid, malformed := []string{rt.path}, []string{rt.path + "?window=%ZZ"}
		if strings.HasSuffix(rt.pattern, "{id}") {
			notUUID := strings.TrimSuffix(rt.path, id) + "not-a-uuid"
			valid = append(valid, notUUID)
			malformed = append(malformed, notUUID)
		}
		for _, h := range []*Handler{{Logger: slog.New(slog.DiscardHandler)}, {KPI: &kpi.Store{}}} {
			for _, path := range valid {
				if got := get(h, path); got != http.StatusServiceUnavailable {
					t.Errorf("GET %s with nil store = %d, want 503", path, got)
				}
			}
		}
		for _, path := range malformed {
			if got := get(live, path); got != http.StatusBadRequest {
				t.Errorf("GET %s = %d, want 400", path, got)
			}
		}
	}

	for _, slug := range []string{"bogus", "false-red", ""} {
		rec := httptest.NewRecorder()
		(&Handler{}).ServeKPIMetric(slug)(rec, httptest.NewRequest(http.MethodGet, "/kpi/"+slug, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("slug %q: status = %d, want 404", slug, rec.Code)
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
		handleKPIHTMLError(rec, nil, "", "", tc.err)
		if rec.Code != tc.want {
			t.Errorf("%v: status = %d, want %d", tc.err, rec.Code, tc.want)
		}
		if tc.want == http.StatusNotFound && !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
			t.Errorf("not found must be plain text, got %q", rec.Header().Get("Content-Type"))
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

	// ServeHome and ServeRepo reject overflowing pages with 400.
	h := &Handler{Pool: new(pgxpool.Pool)}
	r := chi.NewRouter()
	r.Get("/", h.ServeHome)
	r.Get("/reports/{repo}", h.ServeRepo)

	for _, path := range []string{
		"/?page=1001",
		"/reports/mattermost?page=1001",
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

func TestShortFrameLocation(t *testing.T) {
	if got := shortFrameLocation("postSlashCommandDirect (<repo>/detox/e2e/support/interactive_dialog_plugin_helper.ts:224:78)"); got != "interactive_dialog_plugin_helper.ts" {
		t.Fatalf("shortFrameLocation(detox) = %q", got)
	}
	if got := shortFrameLocation("e2e/interactive_dialog_multiselect.spec.ts:25:7"); got != "interactive_dialog_multiselect.spec.ts" {
		t.Fatalf("shortFrameLocation(spec) = %q", got)
	}
}

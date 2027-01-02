package kpi

import (
	"strings"
	"testing"
)

func TestClassifyAndSummarizeFailure(t *testing.T) {
	strPtr := func(v string) *string { return &v }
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
			cat, _, sum := ClassifyAndSummarizeFailure(tc.errClass, tc.msg)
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

	in := "İstep Failed: upstream connect error or disconnect"
	if got := extractErrorPrefix(in, "upstream connect error"); got != "İstep Failed" {
		t.Fatalf("extractErrorPrefix with 'İ' = %q, want %q", got, "İstep Failed")
	}
}

func TestExtractErrorPrefixMultibyteLowercase(t *testing.T) {
	const marker = "upstream connect error"
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"shrinking lowercase", strings.Repeat("İ", 40) + ": " + marker, strings.Repeat("İ", 40)},
		{"growing lowercase", strings.Repeat("Ⱥ", 40) + ": " + marker, strings.Repeat("Ⱥ", 40)},
		{"growing lowercase mixed ascii", "ctx: " + strings.Repeat("Ⱥ", 40) + "x: " + marker, "ctx"},
		{"growing lowercase after ascii marker text", strings.Repeat("Ⱥ", 40) + " Upstream Connect Error", strings.Repeat("Ⱥ", 40)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("extractErrorPrefix panicked: %v", r)
				}
			}()
			if got := extractErrorPrefix(tc.raw, marker); got != tc.want {
				t.Fatalf("extractErrorPrefix = %q, want %q", got, tc.want)
			}
		})
	}
}

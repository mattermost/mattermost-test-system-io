package ingest

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/mattermost/mattermost-test-system-io/apps/server/internal/teststatus"
)

func TestExtractPlaywright_RetryAttempts(t *testing.T) {
	type attempt struct {
		status string
		retry  int
		err    string
	}
	cases := []struct {
		name       string
		test       string
		attempts   []attempt
		wantCounts [4]int // passed, failed, flaky, unique
	}{
		{
			name:       "no retry",
			test:       `{"status":"expected","results":[{"status":"passed","retry":0}]}`,
			attempts:   []attempt{{"passed", 0, ""}},
			wantCounts: [4]int{1, 0, 0, 1},
		},
		{
			name:       "failed then passed on retry is flaky, and each attempt keeps its own status",
			test:       `{"status":"flaky","results":[{"status":"failed","retry":0,"errors":[{"message":"Error: first"}]},{"status":"passed","retry":1}]}`,
			attempts:   []attempt{{"failed", 0, "Error: first"}, {"passed", 1, ""}},
			wantCounts: [4]int{0, 0, 1, 1},
		},
		{
			name:       "timed out then passed on retry is flaky",
			test:       `{"status":"flaky","results":[{"status":"timedOut","retry":0,"errors":[{"message":"Test timeout of 30000ms exceeded."}]},{"status":"passed","retry":1}]}`,
			attempts:   []attempt{{"timedOut", 0, "Test timeout of 30000ms exceeded."}, {"passed", 1, ""}},
			wantCounts: [4]int{0, 0, 1, 1},
		},
		{
			name:       "a test.fail() test that passed then failed is flaky, as Playwright says",
			test:       `{"status":"flaky","expectedStatus":"failed","results":[{"status":"passed","retry":0},{"status":"failed","retry":1,"errors":[{"message":"Error: expected"}]}]}`,
			attempts:   []attempt{{"passed", 0, ""}, {"failed", 1, "Error: expected"}},
			wantCounts: [4]int{0, 0, 1, 1},
		},
		{
			name:       "failed on every attempt is one failure",
			test:       `{"status":"unexpected","results":[{"status":"failed","retry":0,"errors":[{"message":"Error: first"}]},{"status":"failed","retry":1,"errors":[{"message":"Error: second"}]}]}`,
			attempts:   []attempt{{"failed", 0, "Error: first"}, {"failed", 1, "Error: second"}},
			wantCounts: [4]int{0, 1, 0, 1},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			seq := 0
			body := []byte(`{"suites":[{"title":"a.spec.ts","file":"a.spec.ts","specs":[{"title":"t","tests":[` + tc.test + `]}]}]}`)
			suites := extractPlaywright(body, &seq, teststatus.RuleLegacy)
			if len(suites) != 1 {
				t.Fatalf("got %d suites, want 1", len(suites))
			}
			got := suites[0].Cases
			if len(got) != len(tc.attempts) {
				t.Fatalf("got %d cases, want %d", len(got), len(tc.attempts))
			}
			for i, want := range tc.attempts {
				c := got[i]
				if c.Status != want.status || c.RetryCount != want.retry {
					t.Errorf("attempt %d: status %q retry %d, want %q retry %d", i, c.Status, c.RetryCount, want.status, want.retry)
				}
				if want.err != "" && (c.ErrorMessage == nil || *c.ErrorMessage != want.err) {
					t.Errorf("attempt %d: error %v, want %q", i, c.ErrorMessage, want.err)
				}
			}
			passed, failed, _, flaky, unique := countStatuses(got, teststatus.RuleLegacy)
			if [4]int{passed, failed, flaky, unique} != tc.wantCounts {
				t.Errorf("counts passed/failed/flaky/unique = %d/%d/%d/%d, want %v", passed, failed, flaky, unique, tc.wantCounts)
			}
		})
	}
}

func TestCountStatuses_FlakyStatusWithoutOutcome(t *testing.T) {
	// A case stored as flaky with no Outcome (any extractor that still writes the
	// verdict into Status) is flaky, not passed.
	_, _, _, flaky, unique := countStatuses([]ExtractedCase{
		{Title: "t", FullTitle: "s > t", Status: StatusFlaky},
	}, teststatus.RuleLegacy)
	if flaky != 1 || unique != 1 {
		t.Fatalf("flaky=%d unique=%d, want 1 and 1", flaky, unique)
	}
}

func TestCountStatuses_CanonicalRules(t *testing.T) {
	passed, failed, skipped, flaky, unique := countStatuses([]ExtractedCase{
		{Title: "p", FullTitle: "s > p", Status: StatusPassed},
		{Title: "fl", FullTitle: "s > fl", Status: StatusPassed},
		{Title: "fl", FullTitle: "s > fl", Status: StatusFailed},
		{Title: "int", FullTitle: "s > int", Status: StatusInterrupted},
		{Title: "unk", FullTitle: "s > unk", Status: "unknown"},
		{Title: "pend", FullTitle: "s > pend", Status: "pending"},
		{Title: "notitle", FullTitle: "   ", Status: StatusPassed},
		{Title: "nostatus", FullTitle: "s > nostatus", Status: ""},
	}, teststatus.RuleShared)
	if passed != 1 || failed != 2 || skipped != 2 || flaky != 1 || unique != 6 {
		t.Fatalf("counts p=%d f=%d s=%d fl=%d u=%d, want 1/2/2/1/6", passed, failed, skipped, flaky, unique)
	}
	if got := mapPlaywrightStatus("pending", teststatus.RuleShared); got != StatusSkipped {
		t.Fatalf("mapPlaywrightStatus(pending) = %q, want skipped", got)
	}
	if got := mapPlaywrightStatus("unknown", teststatus.RuleShared); got != StatusFailed {
		t.Fatalf("mapPlaywrightStatus(unknown) = %q, want failed", got)
	}
	if got := mapPlaywrightStatus("", teststatus.RuleShared); got != StatusSkipped {
		t.Fatalf("mapPlaywrightStatus(blank) = %q, want skipped", got)
	}
	if got := mapPlaywrightStatus("", teststatus.RuleLegacy); got != StatusPassed {
		t.Fatalf("legacy mapPlaywrightStatus(blank) = %q, want passed", got)
	}
	if got := mapPlaywrightStatus("bogus", teststatus.RuleShared); got != StatusFailed {
		t.Fatalf("mapPlaywrightStatus(bogus) = %q, want failed", got)
	}
	if got := detoxStatus(""); got != StatusSkipped {
		t.Fatalf("detoxStatus(blank) = %q, want skipped", got)
	}
	if got := detoxStatus(""); got != StatusSkipped {
		t.Fatalf("legacy detoxStatus(blank) = %q, want skipped", got)
	}
	if got := cypressStatus(cypressTest{}, teststatus.RuleShared); got != StatusSkipped {
		t.Fatalf("cypressStatus(blank) = %q, want skipped", got)
	}
	if got := cypressStatus(cypressTest{}, teststatus.RuleLegacy); got != StatusPassed {
		t.Fatalf("legacy cypressStatus(blank) = %q, want passed", got)
	}
	if got := detoxStatus("unknown"); got != StatusFailed {
		t.Fatalf("detoxStatus(unknown) = %q, want failed", got)
	}
	if got := cypressStatus(cypressTest{State: "unknown"}, teststatus.RuleShared); got != StatusFailed {
		t.Fatalf("cypressStatus(unknown) = %q, want failed", got)
	}
}

func TestCountStatuses_CrossProjectDoesNotHideFailure(t *testing.T) {
	chr := "chromium"
	ff := "firefox"
	passed, failed, skipped, flaky, unique := countStatuses([]ExtractedCase{
		// chromium passes, firefox fails -> failed (not flaky)
		{Title: "login", FullTitle: "s > login", Project: &chr, Status: StatusPassed, RetryCount: 0},
		{Title: "login", FullTitle: "s > login", Project: &ff, Status: StatusFailed, RetryCount: 0},
		// chromium retries and passes (flaky), firefox fails -> failed
		{Title: "save", FullTitle: "s > save", Project: &chr, Status: StatusFailed, RetryCount: 0},
		{Title: "save", FullTitle: "s > save", Project: &chr, Status: StatusPassed, RetryCount: 1},
		{Title: "save", FullTitle: "s > save", Project: &ff, Status: StatusFailed, RetryCount: 0},
		// chromium retries and passes (flaky), firefox passes -> flaky
		{Title: "edit", FullTitle: "s > edit", Project: &chr, Status: StatusFailed, RetryCount: 0},
		{Title: "edit", FullTitle: "s > edit", Project: &chr, Status: StatusPassed, RetryCount: 1},
		{Title: "edit", FullTitle: "s > edit", Project: &ff, Status: StatusPassed, RetryCount: 0},
	}, teststatus.RuleShared)
	if passed != 0 || failed != 2 || skipped != 0 || flaky != 1 || unique != 3 {
		t.Fatalf("counts p=%d f=%d s=%d fl=%d u=%d, want 0/2/0/1/3", passed, failed, skipped, flaky, unique)
	}
}

func TestExtractPlaywright_MetadataAndErrors(t *testing.T) {
	body := []byte(`{
		"suites": [{
			"title": "auth.spec.ts",
			"file": "auth.spec.ts",
			"tags": ["@suite-file"],
			"suites": [{
				"title": "Login",
				"tags": ["@suite-nested"],
				"specs": [{
					"title": "logs in",
					"tags": ["smoke", "fast"],
					"tests": [{
						"projectName": "chromium",
						"tags": ["@test-level"],
						"annotations": [
							{"type": "issue", "description": "SEC-1"},
							{"type": "slow"}
						],
						"status": "unexpected",
						"results": [
							{
								"status": "failed",
								"retry": 0,
								"annotations": [
									{"description": "SEC-1", "type": "issue"},
									{"type": "retry-note", "description": "first"}
								],
								"errors": [{"message": "Error: boom\n    at auth.spec.ts:10:3", "stack": "Error: boom\n    at auth.spec.ts:10:3", "location": {"file": "auth.spec.ts", "line": 10, "column": 3}}]
							},
							{
								"status": "failed",
								"retry": 1,
								"errors": [{"message": "Error: singular boom\n    at auth.spec.ts:12:3", "stack": "Error: singular boom\n    at auth.spec.ts:12:3", "location": {"file": "auth.spec.ts", "line": 12, "column": 3}}],
								"error": {"message": "Error: singular boom\n    at auth.spec.ts:12:3", "stack": "Error: singular boom\n    at auth.spec.ts:12:3", "location": {"file": "auth.spec.ts", "line": 12, "column": 3}}
							}
						]
					}]
				}]
			}]
		}]
	}`)

	seq := 0
	suites := extractPlaywright(body, &seq, teststatus.RuleLegacy)
	if len(suites) != 1 || len(suites[0].Cases) != 2 {
		t.Fatalf("got %d suites, want 1 suite with 2 cases", len(suites))
	}

	wantTags := []string{"smoke", "fast"}
	for i, c := range suites[0].Cases {
		if c.Project == nil || *c.Project != "chromium" {
			t.Errorf("case %d: project = %v, want chromium", i, c.Project)
		}
		if !reflect.DeepEqual(c.Tags, wantTags) {
			t.Errorf("case %d: tags = %v, want %v", i, c.Tags, wantTags)
		}
	}

	c0 := suites[0].Cases[0]
	if len(c0.Annotations) != 3 {
		t.Errorf("case 0: annotations len = %d, want 3 (deduped test + result): %s", len(c0.Annotations), c0.Annotations)
	}
	if c0.ErrorMessage == nil || *c0.ErrorMessage != "Error: boom\n    at auth.spec.ts:10:3" {
		t.Errorf("case 0: error_message = %v, want boom message", c0.ErrorMessage)
	}
	if c0.ErrorStack != nil {
		t.Errorf("case 0: error_stack = %v, want nil", *c0.ErrorStack)
	}

	c1 := suites[0].Cases[1]
	if len(c1.Annotations) != 2 {
		t.Errorf("case 1: annotations len = %d, want 2", len(c1.Annotations))
	}
	if c1.ErrorMessage == nil || *c1.ErrorMessage != "Error: singular boom\n    at auth.spec.ts:12:3" {
		t.Errorf("case 1: error_message = %v, want singular boom", c1.ErrorMessage)
	}
	if c1.ErrorStack != nil {
		t.Errorf("case 1: error_stack = %v, want nil", *c1.ErrorStack)
	}
}

func TestExtractPlaywright_MinimalBackwardCompat(t *testing.T) {
	seq := 0
	suites := extractPlaywright([]byte(`{"suites":[{"title":"a.spec.ts","file":"a.spec.ts","specs":[{"title":"t","tests":[{"status":"expected","results":[{"status":"passed","retry":0}]}]}]}]}`), &seq, teststatus.RuleLegacy)
	if len(suites) != 1 || len(suites[0].Cases) != 1 {
		t.Fatalf("got %d suites, want 1 suite with 1 case", len(suites))
	}
	if c := suites[0].Cases[0]; c.Project != nil || len(c.Tags) != 0 || len(c.Annotations) != 0 || c.ErrorStack != nil {
		t.Errorf("unexpected metadata on minimal payload: %+v", c)
	}
}

func TestExtractPlaywright_StackOnlyErrorFallback(t *testing.T) {
	seq := 0
	suites := extractPlaywright([]byte(`{"suites":[{"title":"a.spec.ts","file":"a.spec.ts","specs":[{"title":"t","tests":[{"status":"unexpected","results":[{"status":"failed","retry":0,"errors":[{"message":"","stack":"Error: stack only\n    at a.spec.ts:5:1"}]}]}]}]}]}`), &seq, teststatus.RuleShared)
	if len(suites) != 1 || len(suites[0].Cases) != 1 {
		t.Fatalf("got %d suites, want 1 suite with 1 case", len(suites))
	}
	c := suites[0].Cases[0]
	if c.ErrorMessage == nil || *c.ErrorMessage != "Error: stack only\n    at a.spec.ts:5:1" {
		t.Errorf("error_message = %v, want stack fallback", c.ErrorMessage)
	}
}

func TestMergeAnnotations_SkipsNonObjects(t *testing.T) {
	got := mergeAnnotations(
		[]json.RawMessage{
			json.RawMessage(`null`),
			json.RawMessage(`"str"`),
			json.RawMessage(`123`),
			json.RawMessage(`true`),
			json.RawMessage(`["arr"]`),
			json.RawMessage(`{invalid`),
			json.RawMessage(`{"type":"trailing"}{"extra":1}`),
			json.RawMessage(`{"type":"issue","description":"SEC-1","id":9007199254740993}`),
		},
		[]json.RawMessage{
			json.RawMessage(`{"description":"SEC-1","id":9007199254740993,"type":"issue"}`),
			json.RawMessage(`{"type":"slow"}`),
		},
	)
	want := []string{
		`{"description":"SEC-1","id":9007199254740993,"type":"issue"}`,
		`{"type":"slow"}`,
	}
	if len(got) != len(want) {
		t.Fatalf("len(got) = %d (%s), want %d (%v)", len(got), got, len(want), want)
	}
	for i := range want {
		if string(got[i]) != want[i] {
			t.Errorf("got[%d] = %s, want %s", i, got[i], want[i])
		}
	}
}

func TestMergeAnnotations_CanonicalNumberDedupAndRange(t *testing.T) {
	got := mergeAnnotations([]json.RawMessage{
		json.RawMessage(`{"id":1}`),
		json.RawMessage(`{"id":1.0}`),
		json.RawMessage(`{"id":1e0}`),
		json.RawMessage(`{"id":9007199254740993}`),
		json.RawMessage(`{"id":9007199254740992}`),
		json.RawMessage(`{"id":[{"n":1e200000}]}`),
	})
	want := []string{`{"id":1}`, `{"id":9007199254740993}`, `{"id":9007199254740992}`}
	if len(got) != len(want) {
		t.Fatalf("len(got) = %d (%s), want %d (%v)", len(got), got, len(want), want)
	}
	for i := range want {
		if string(got[i]) != want[i] {
			t.Errorf("got[%d] = %s, want %s", i, got[i], want[i])
		}
	}
}

func TestCountStatuses_RuleSwitch(t *testing.T) {
	cases := []struct {
		name     string
		statuses []string
		rule     teststatus.Rule
		want     [5]int
	}{
		{"interrupted legacy", []string{StatusInterrupted}, teststatus.RuleLegacy, [5]int{1, 0, 0, 0, 1}},
		{"interrupted unset", []string{StatusInterrupted}, "", [5]int{1, 0, 0, 0, 1}},
		{"interrupted shared", []string{StatusInterrupted}, teststatus.RuleShared, [5]int{0, 1, 0, 0, 1}},
		{"passed then failed legacy", []string{StatusPassed, StatusFailed}, teststatus.RuleLegacy, [5]int{0, 1, 0, 0, 1}},
		{"passed then failed shared", []string{StatusPassed, StatusFailed}, teststatus.RuleShared, [5]int{0, 0, 0, 1, 1}},
		{"passed then skipped legacy", []string{StatusPassed, StatusSkipped}, teststatus.RuleLegacy, [5]int{0, 0, 1, 0, 1}},
		{"passed then skipped shared", []string{StatusPassed, StatusSkipped}, teststatus.RuleShared, [5]int{1, 0, 0, 0, 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := make([]ExtractedCase, 0, len(tc.statuses))
			for _, s := range tc.statuses {
				in = append(in, ExtractedCase{Title: "t", FullTitle: "s > t", Status: s})
			}
			p, f, s, fl, u := countStatuses(in, tc.rule)
			if got := [5]int{p, f, s, fl, u}; got != tc.want {
				t.Fatalf("passed/failed/skipped/flaky/unique = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestStatusMappers_RuleSwitch(t *testing.T) {
	cases := []struct {
		name string
		got  func(teststatus.Rule) string
		want map[teststatus.Rule]string
	}{
		{"playwright unknown", func(r teststatus.Rule) string { return mapPlaywrightStatus("unknown", r) },
			map[teststatus.Rule]string{"": StatusPassed, teststatus.RuleLegacy: StatusPassed, teststatus.RuleShared: StatusFailed}},
		{"playwright flaky", func(r teststatus.Rule) string { return mapPlaywrightStatus(StatusFlaky, r) },
			map[teststatus.Rule]string{"": StatusPassed, teststatus.RuleLegacy: StatusPassed, teststatus.RuleShared: StatusFlaky}},
		{"cypress unknown", func(r teststatus.Rule) string { return cypressStatus(cypressTest{State: "unknown"}, r) },
			map[teststatus.Rule]string{"": StatusPassed, teststatus.RuleLegacy: StatusPassed, teststatus.RuleShared: StatusFailed}},
		{"cypress timedOut", func(r teststatus.Rule) string { return cypressStatus(cypressTest{State: StatusTimedOut}, r) },
			map[teststatus.Rule]string{"": StatusPassed, teststatus.RuleLegacy: StatusPassed, teststatus.RuleShared: StatusTimedOut}},
		{"cypress interrupted", func(r teststatus.Rule) string { return cypressStatus(cypressTest{State: StatusInterrupted}, r) },
			map[teststatus.Rule]string{"": StatusPassed, teststatus.RuleLegacy: StatusPassed, teststatus.RuleShared: StatusInterrupted}},
		{"detox unknown", func(_ teststatus.Rule) string { return detoxStatus("unknown") },
			map[teststatus.Rule]string{"": StatusFailed, teststatus.RuleLegacy: StatusFailed, teststatus.RuleShared: StatusFailed}},
		{"detox blank", func(_ teststatus.Rule) string { return detoxStatus("") },
			map[teststatus.Rule]string{"": StatusSkipped, teststatus.RuleLegacy: StatusSkipped, teststatus.RuleShared: StatusSkipped}},
	}
	for _, tc := range cases {
		for rule, want := range tc.want {
			t.Run(tc.name+"/"+string(rule), func(t *testing.T) {
				if got := tc.got(rule); got != want {
					t.Fatalf("got %q, want %q", got, want)
				}
			})
		}
	}
}

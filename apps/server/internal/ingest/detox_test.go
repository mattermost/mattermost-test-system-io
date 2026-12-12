package ingest

import (
	"testing"
	"time"
)

func TestExtractDetox_Formats(t *testing.T) {
	type wantCase struct {
		title      string
		fullTitle  string
		status     string
		durationMs int64
		retryCount int
		errMsg     string
		seq        int
	}
	type wantSuite struct {
		title     string
		filePath  string
		startUnix int64 // unix ms; 0 means nil
		cases     []wantCase
	}

	cases := []struct {
		name       string
		body       string
		wantSuites []wantSuite
	}{
		{
			name: "native Jest --json with passed, failed, and skipped assertions",
			body: `{
				"numTotalTestSuites": 1,
				"numTotalTests": 4,
				"testResults": [
					{
						"name": "/home/runner/work/mattermost-mobile/mattermost-mobile/detox/e2e/test/smoke_test/channels.e2e.ts",
						"startTime": 1700000001000,
						"endTime": 1700000015000,
						"status": "failed",
						"assertionResults": [
							{
								"ancestorTitles": ["Smoke", "Channels"],
								"title": "creates a channel",
								"fullName": "Smoke Channels creates a channel",
								"status": "passed",
								"duration": 1234,
								"failureMessages": []
							},
							{
								"ancestorTitles": ["Smoke", "Channels"],
								"title": "renames a channel",
								"fullName": "Smoke Channels renames a channel",
								"status": "failed",
								"duration": 5678,
								"failureMessages": ["Error: expected header", "at channels.e2e.ts:42"]
							},
							{
								"ancestorTitles": ["Smoke", "Channels"],
								"title": "archives a channel",
								"fullName": "Smoke Channels archives a channel",
								"status": "pending",
								"duration": null,
								"failureMessages": []
							},
							{
								"ancestorTitles": ["Smoke", "Channels"],
								"title": "deletes a channel",
								"fullName": "Smoke Channels deletes a channel",
								"status": "skipped",
								"duration": null,
								"failureMessages": []
							}
						]
					}
				]
			}`,
			wantSuites: []wantSuite{
				{
					title:     "Smoke > Channels",
					filePath:  "detox/e2e/test/smoke_test/channels.e2e.ts",
					startUnix: 1700000001000,
					cases: []wantCase{
						{
							title:      "creates a channel",
							fullTitle:  "Smoke Channels creates a channel",
							status:     StatusPassed,
							durationMs: 1234,
							seq:        0,
						},
						{
							title:      "renames a channel",
							fullTitle:  "Smoke Channels renames a channel",
							status:     StatusFailed,
							durationMs: 5678,
							errMsg:     "Error: expected header\nat channels.e2e.ts:42",
							seq:        1,
						},
						{
							title:      "archives a channel",
							fullTitle:  "Smoke Channels archives a channel",
							status:     StatusSkipped,
							durationMs: 0,
							seq:        2,
						},
						{
							title:      "deletes a channel",
							fullTitle:  "Smoke Channels deletes a channel",
							status:     StatusSkipped,
							durationMs: 0,
							seq:        3,
						},
					},
				},
			},
		},
		{
			name: "legacy jest-stare schema remains supported",
			body: `{
				"testResults": [
					{
						"testFilePath": "detox/e2e/test/legacy.e2e.ts",
						"perfStats": {"start": 1700000002000},
						"testResults": [
							{
								"ancestorTitles": ["Legacy"],
								"title": "loads home",
								"fullName": "Legacy loads home",
								"status": "passed",
								"duration": 420,
								"failureMessages": []
							},
							{
								"ancestorTitles": ["Legacy"],
								"title": "todo case",
								"fullName": "Legacy todo case",
								"status": "todo",
								"duration": null,
								"failureMessages": []
							}
						]
					}
				]
			}`,
			wantSuites: []wantSuite{
				{
					title:     "Legacy",
					filePath:  "detox/e2e/test/legacy.e2e.ts",
					startUnix: 1700000002000,
					cases: []wantCase{
						{
							title:      "loads home",
							fullTitle:  "Legacy loads home",
							status:     StatusPassed,
							durationMs: 420,
							seq:        0,
						},
						{
							title:      "todo case",
							fullTitle:  "Legacy todo case",
							status:     StatusSkipped,
							durationMs: 0,
							seq:        1,
						},
					},
				},
			},
		},
		{
			name: "native Jest --json with retries and no ancestorTitles falls back to filePath",
			body: `{
				"testResults": [
					{
						"name": "e2e/detox/test/login.e2e.ts",
						"startTime": 1700000003000,
						"endTime": 1700000009000,
						"assertionResults": [
							{
								"ancestorTitles": [],
								"title": "logs in",
								"fullName": "logs in",
								"status": "passed",
								"duration": 900,
								"failureMessages": [],
								"retryReasons": ["Error: timeout waiting for button"]
							}
						]
					}
				]
			}`,
			wantSuites: []wantSuite{
				{
					title:     "e2e/detox/test/login.e2e.ts",
					filePath:  "e2e/detox/test/login.e2e.ts",
					startUnix: 1700000003000,
					cases: []wantCase{
						{
							title:      "logs in",
							fullTitle:  "logs in",
							status:     StatusFailed,
							durationMs: 0,
							retryCount: 0,
							errMsg:     "Error: timeout waiting for button",
							seq:        0,
						},
						{
							title:      "logs in",
							fullTitle:  "logs in",
							status:     StatusPassed,
							durationMs: 900,
							retryCount: 1,
							seq:        1,
						},
					},
				},
			},
		},
		{
			name: "native Jest --json with empty assertionResults yields no suites",
			body: `{
				"testResults": [
					{
						"name": "detox/e2e/test/empty.e2e.ts",
						"startTime": 1700000004000,
						"endTime": 1700000005000,
						"assertionResults": []
					}
				]
			}`,
			wantSuites: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			seq := 0
			got := extractDetox([]byte(tc.body), &seq)
			if len(got) != len(tc.wantSuites) {
				t.Fatalf("got %d suites, want %d", len(got), len(tc.wantSuites))
			}
			for i, ws := range tc.wantSuites {
				gs := got[i]
				if gs.Title != ws.title {
					t.Errorf("suite[%d].Title = %q, want %q", i, gs.Title, ws.title)
				}
				gotPath := ""
				if gs.FilePath != nil {
					gotPath = *gs.FilePath
				}
				if gotPath != ws.filePath {
					t.Errorf("suite[%d].FilePath = %q, want %q", i, gotPath, ws.filePath)
				}
				if ws.startUnix == 0 {
					if gs.StartTime != nil {
						t.Errorf("suite[%d].StartTime = %v, want nil", i, gs.StartTime)
					}
				} else {
					wantTime := time.UnixMilli(ws.startUnix).UTC()
					if gs.StartTime == nil || !gs.StartTime.Equal(wantTime) {
						t.Errorf("suite[%d].StartTime = %v, want %v", i, gs.StartTime, wantTime)
					}
				}
				if len(gs.Cases) != len(ws.cases) {
					t.Fatalf("suite[%d] got %d cases, want %d", i, len(gs.Cases), len(ws.cases))
				}
				for j, wc := range ws.cases {
					gc := gs.Cases[j]
					if gc.Title != wc.title || gc.FullTitle != wc.fullTitle {
						t.Errorf("case[%d] title/fullTitle = %q/%q, want %q/%q", j, gc.Title, gc.FullTitle, wc.title, wc.fullTitle)
					}
					if gc.Status != wc.status {
						t.Errorf("case[%d] status = %q, want %q", j, gc.Status, wc.status)
					}
					if gc.DurationMs != wc.durationMs {
						t.Errorf("case[%d] durationMs = %d, want %d", j, gc.DurationMs, wc.durationMs)
					}
					if gc.RetryCount != wc.retryCount {
						t.Errorf("case[%d] retryCount = %d, want %d", j, gc.RetryCount, wc.retryCount)
					}
					if gc.Sequence != wc.seq {
						t.Errorf("case[%d] sequence = %d, want %d", j, gc.Sequence, wc.seq)
					}
					gotErr := ""
					if gc.ErrorMessage != nil {
						gotErr = *gc.ErrorMessage
					}
					if gotErr != wc.errMsg {
						t.Errorf("case[%d] errorMessage = %q, want %q", j, gotErr, wc.errMsg)
					}
					if ws.startUnix > 0 {
						wantTime := time.UnixMilli(ws.startUnix).UTC()
						if gc.StartTime == nil || !gc.StartTime.Equal(wantTime) {
							t.Errorf("case[%d] startTime = %v, want %v", j, gc.StartTime, wantTime)
						}
					}
				}
			}
		})
	}
}

func TestExtractDetox_RetryAttempts(t *testing.T) {
	type attempt struct {
		status string
		retry  int
		err    string
	}
	cases := []struct {
		name       string
		result     string
		attempts   []attempt
		wantCounts [4]int // passed, failed, flaky, unique
	}{
		{
			name:       "no retry",
			result:     `{"title":"t","fullName":"S t","ancestorTitles":["S"],"status":"passed","failureMessages":[]}`,
			attempts:   []attempt{{"passed", 0, ""}},
			wantCounts: [4]int{1, 0, 0, 1},
		},
		{
			name:       "failed then passed on retry is flaky, and the failure is kept",
			result:     `{"title":"t","fullName":"S t","ancestorTitles":["S"],"status":"passed","failureMessages":[],"retryReasons":["Error: element not found"]}`,
			attempts:   []attempt{{"failed", 0, "Error: element not found"}, {"passed", 1, ""}},
			wantCounts: [4]int{0, 0, 1, 1},
		},
		{
			name:       "failed on every attempt is one failure",
			result:     `{"title":"t","fullName":"S t","ancestorTitles":["S"],"status":"failed","failureMessages":["Error: second"],"retryReasons":["Error: first"]}`,
			attempts:   []attempt{{"failed", 0, "Error: first"}, {"failed", 1, "Error: second"}},
			wantCounts: [4]int{0, 1, 0, 1},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			seq := 0
			body := []byte(`{"testResults":[{"testFilePath":"detox/e2e/test/a.e2e.ts","testResults":[` + tc.result + `]}]}`)
			suites := extractDetox(body, &seq)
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
				if c.FullTitle != "S t" || c.Sequence != i {
					t.Errorf("attempt %d: full title %q sequence %d", i, c.FullTitle, c.Sequence)
				}
			}
			passed, failed, _, flaky, unique := countStatuses(got)
			if [4]int{passed, failed, flaky, unique} != tc.wantCounts {
				t.Errorf("counts passed/failed/flaky/unique = %d/%d/%d/%d, want %v", passed, failed, flaky, unique, tc.wantCounts)
			}
		})
	}
}

func TestExtractDetox_UnrecognisedStatusIsCheckValid(t *testing.T) {
	valid := map[string]bool{StatusPassed: true, StatusFailed: true, StatusSkipped: true, StatusFlaky: true, StatusTimedOut: true, StatusInterrupted: true}
	cases := []struct {
		name   string
		status string
		want   string
	}{
		{"blank", "", StatusSkipped},
		{"unrecognized", "weird", StatusFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"testResults":[{"testFilePath":"detox/e2e/test/a.e2e.ts","testResults":[{"title":"t","fullName":"S t","ancestorTitles":["S"],"status":"` + tc.status + `","failureMessages":[]}]}]}`)
			suites := extractDetox(body, new(int))
			if len(suites) != 1 || len(suites[0].Cases) != 1 {
				t.Fatalf("got %+v, want one suite with one case", suites)
			}
			got := suites[0].Cases[0].Status
			if !valid[got] || got != tc.want {
				t.Fatalf("status %q, want %q (CHECK-valid)", got, tc.want)
			}
		})
	}
}

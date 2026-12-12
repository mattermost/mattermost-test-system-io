package ingest

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"time"
)

type detoxReport struct {
	TestResults []detoxTestFile `json:"testResults"`
}

type detoxTestFile struct {
	// Legacy jest-stare / merge-jest-results-for-tsio.js fields.
	TestFilePath string            `json:"testFilePath"`
	PerfStats    *detoxPerfStats   `json:"perfStats"`
	TestResults  []detoxTestResult `json:"testResults"`

	// Native Jest --json fields.
	Name             string            `json:"name"`
	StartTime        int64             `json:"startTime"` // unix ms
	EndTime          int64             `json:"endTime"`   // unix ms
	AssertionResults []detoxTestResult `json:"assertionResults"`
}

type detoxPerfStats struct {
	Start int64 `json:"start"` // unix ms
}

type detoxTestResult struct {
	AncestorTitles  []string `json:"ancestorTitles"`
	Duration        *int64   `json:"duration"`
	FailureMessages []string `json:"failureMessages"`
	FullName        string   `json:"fullName"`
	Status          string   `json:"status"`
	Title           string   `json:"title"`
	// Jest's retryTimes reruns a failing test inside the same run and reports
	// only the last attempt's status, with each earlier attempt's error here.
	RetryReasons []string `json:"retryReasons"`
}

// extractDetox parses a Detox (Jest) JSON report. Jest reports per-file with
// a nested ancestorTitles describe chain; we group by the joined chain into
// one ExtractedSuite per unique chain within a file.
func extractDetox(body []byte, seq *int) []ExtractedSuite {
	var r detoxReport
	if err := json.Unmarshal(body, &r); err != nil {
		return nil
	}

	var out []ExtractedSuite
	for _, file := range r.TestResults {
		rawPath := file.TestFilePath
		if rawPath == "" {
			rawPath = file.Name
		}
		filePath := relativeDetoxPath(rawPath)

		var fileStart *time.Time
		if file.PerfStats != nil && file.PerfStats.Start > 0 {
			t := time.UnixMilli(file.PerfStats.Start).UTC()
			fileStart = &t
		} else if file.StartTime > 0 {
			t := time.UnixMilli(file.StartTime).UTC()
			fileStart = &t
		}

		results := file.TestResults
		if len(results) == 0 {
			results = file.AssertionResults
		}

		bucketOrder := []string{}
		buckets := map[string][]ExtractedCase{}
		for _, t := range results {
			key := strings.Join(t.AncestorTitles, " > ")
			if _, ok := buckets[key]; !ok {
				bucketOrder = append(bucketOrder, key)
			}
			dur := int64(0)
			if t.Duration != nil {
				dur = *t.Duration
			}
			// Each earlier attempt becomes a failed case ahead of the final one,
			// numbered like Playwright retries. Reported as the last attempt alone,
			// a test that failed and then passed was stored as passed: the run
			// counted it as clean and its history never showed the failure.
			for i, reason := range t.RetryReasons {
				msg := reason
				buckets[key] = append(buckets[key], ExtractedCase{
					Title:        t.Title,
					FullTitle:    t.FullName,
					Status:       StatusFailed,
					RetryCount:   i,
					ErrorMessage: &msg,
					Sequence:     *seq,
					StartTime:    fileStart,
				})
				*seq++
			}
			var errMsg *string
			if len(t.FailureMessages) > 0 {
				msg := strings.Join(t.FailureMessages, "\n")
				errMsg = &msg
			}
			c := ExtractedCase{
				Title:        t.Title,
				FullTitle:    t.FullName,
				Status:       detoxStatus(t.Status),
				DurationMs:   dur,
				RetryCount:   len(t.RetryReasons),
				ErrorMessage: errMsg,
				Sequence:     *seq,
				StartTime:    fileStart,
			}
			*seq++
			buckets[key] = append(buckets[key], c)
		}

		for _, key := range bucketOrder {
			title := key
			if title == "" {
				if filePath != "" {
					title = filePath
				} else {
					title = "Root"
				}
			}
			var fp *string
			if filePath != "" {
				f := filePath
				fp = &f
			}
			out = append(out, ExtractedSuite{
				Title:     title,
				FilePath:  fp,
				StartTime: fileStart,
				Cases:     buckets[key],
			})
		}
	}
	return out
}

func detoxStatus(s string) string {
	switch s {
	case StatusPassed:
		return StatusPassed
	case StatusFailed:
		return StatusFailed
	case StatusFlaky:
		return StatusFlaky
	case StatusTimedOut:
		return StatusTimedOut
	case StatusInterrupted:
		return StatusInterrupted
	case "", cypressStatePending, StatusSkipped, "todo", "disabled":
		return StatusSkipped
	default:
		return StatusFailed
	}
}

// relativeDetoxPath normalizes a Detox/Jest suite path to a stable
// repo-relative form. Layout-agnostic: does not assume detox/e2e vs e2e/detox.
//
//   - Already-relative paths are returned unchanged.
//   - Absolute CI paths (.../work/<repo>/<repo>/<rel>) have the workspace
//     prefix stripped when recognizable; otherwise the input is returned.
func relativeDetoxPath(p string) string {
	if p == "" {
		return ""
	}
	// filepath.ToSlash only rewrites the host OS separator; force '\' → '/' so
	// Windows-style paths normalize identically on Linux ingest hosts.
	normalized := filepath.ToSlash(p)
	normalized = strings.ReplaceAll(normalized, `\`, "/")
	normalized = strings.TrimPrefix(normalized, "./")

	// Repo-relative already — keep identity stable across folder moves.
	if !isNormalizedAbs(p, normalized) {
		return normalized
	}

	// GitHub Actions / common nested workspaces: .../work/<repo>/<repo>/<relative>
	if i := strings.Index(normalized, "/work/"); i >= 0 {
		rest := normalized[i+len("/work/"):]
		// rest = "<repo>/<repo>/<relative...>"
		parts := strings.SplitN(rest, "/", 3)
		if len(parts) == 3 && parts[0] == parts[1] && parts[2] != "" {
			return parts[2]
		}
	}

	return normalized
}

// isNormalizedAbs reports whether the path is absolute on any common platform.
// filepath.IsAbs is host-OS-specific, so Windows drive-letter and UNC forms
// (already slash-normalized) must be detected when ingesting on Linux.
func isNormalizedAbs(original, normalized string) bool {
	if filepath.IsAbs(original) || strings.HasPrefix(normalized, "/") {
		return true
	}
	// Drive letter: C:/...
	if len(normalized) >= 3 && normalized[1] == ':' && normalized[2] == '/' {
		c := normalized[0]
		return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
	}
	return false
}

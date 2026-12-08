package kpi

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
)

// SearchPageMatch represents a matching KPI page route in global ⌘K search.
type SearchPageMatch struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Href        string `json:"href"`
}

// SearchRepoMatch represents a matching repository in global ⌘K search.
type SearchRepoMatch struct {
	Repository  string `json:"repository"`
	DisplayName string `json:"display_name"`
	Href        string `json:"href"`
}

// SearchLaneMatch represents a matching CI lane in global ⌘K search.
type SearchLaneMatch struct {
	Repository  string `json:"repository"`
	DisplayName string `json:"display_name"`
	Lane        string `json:"lane"`
	Href        string `json:"href"`
}

// SearchTestMatch represents a matching test in global ⌘K search.
type SearchTestMatch struct {
	TestID     string  `json:"test_id"`
	FullTitle  string  `json:"full_title"`
	File       string  `json:"file"`
	Repository string  `json:"repository"`
	ZephyrKey  *string `json:"zephyr_key"`
	Href       string  `json:"href"`
}

// SearchSignatureMatch represents a matching canonical failure signature in global ⌘K search.
type SearchSignatureMatch struct {
	SignatureID  string `json:"signature_id"`
	Category     string `json:"category"`
	ShortSummary string `json:"short_summary"`
	Href         string `json:"href"`
}

// SearchResponse is the wire shape for GET /api/v1/kpi/search.
type SearchResponse struct {
	ComputedAt        time.Time              `json:"computed_at"`
	Query             string                 `json:"query"`
	Limit             int                    `json:"limit"`
	Notices           []string               `json:"notices"`
	Pages             []SearchPageMatch      `json:"pages"`
	Repos             []SearchRepoMatch      `json:"repos"`
	Lanes             []SearchLaneMatch      `json:"lanes"`
	Tests             []SearchTestMatch      `json:"tests"`
	FailureSignatures []SearchSignatureMatch `json:"failure_signatures"`
}

var kpiSearchPages = []SearchPageMatch{
	{Title: "KPI Overview", Description: "Headline CI test health metrics and trends", Href: "/kpi"},
	{Title: "Main pass rate", Description: "Attempt-1 main branch lane pass rate", Href: "/kpi/main-pass"},
	{Title: "First-try test pass rate", Description: "Main branch tests passing without retry", Href: "/kpi/first-try"},
	{Title: "PR false-red rate", Description: "Settled red PR E2E lanes going green on rerun", Href: "/kpi/false-red"},
	{Title: "Flaky tests", Description: "Tests flaking across commits ranked by impact", Href: "/kpi/flaky"},
	{Title: "Failure patterns", Description: "Recurring canonical error signatures and shared root causes", Href: "/kpi/failures"},
	{Title: "AI triage", Description: "AI triage verdicts, conflicts, and confidence distribution", Href: "/kpi/triage"},
	{Title: "PR run time (median)", Description: "Orchestrated PR E2E p50 duration", Href: "/kpi/run-time"},
}

// QuerySearch searches pages, repos, lanes, tests, and canonical failure signatures
// safely using escaped ILIKE queries and zero error_context/author fields.
func (s *Store) QuerySearch(ctx context.Context, rawQ string, limit int) (SearchResponse, error) {
	if s == nil || s.Pool == nil {
		return SearchResponse{}, errors.New("kpi store pool is nil")
	}
	var notices []string
	q := SanitizeSearchQuery(rawQ, 128, &notices)
	if limit <= 0 {
		limit = 5
	}
	if limit > 10 {
		limit = 10
		AppendNoticeUnique(&notices, "limit clamped to 10")
	}

	raw, err := s.withBulkhead(ctx, func(ctx context.Context) (any, error) {
		return s.querySearchUncached(ctx, q, limit)
	})
	if err != nil {
		return SearchResponse{}, err
	}
	res := raw.(SearchResponse)
	res.Notices = notices
	return res, nil
}

func (s *Store) querySearchUncached(ctx context.Context, q string, limit int) (SearchResponse, error) {
	pages := matchSearchPages(q, limit)
	if q == "" {
		return SearchResponse{
			ComputedAt:        s.now(),
			Query:             q,
			Limit:             limit,
			Notices:           []string{},
			Pages:             pages,
			Repos:             []SearchRepoMatch{},
			Lanes:             []SearchLaneMatch{},
			Tests:             []SearchTestMatch{},
			FailureSignatures: []SearchSignatureMatch{},
		}, nil
	}

	pattern := "%" + EscapeILIKE(q) + "%"
	var (
		repos    []SearchRepoMatch
		lanes    []SearchLaneMatch
		tests    []SearchTestMatch
		sigs     []SearchSignatureMatch
		reposErr error
		lanesErr error
		testsErr error
		sigsErr  error
	)

	var wg sync.WaitGroup
	wg.Add(4)

	go func() {
		defer wg.Done()
		repos, reposErr = s.searchRepos(ctx, pattern, limit)
	}()

	go func() {
		defer wg.Done()
		lanes, lanesErr = s.searchLanes(ctx, pattern, limit)
	}()

	go func() {
		defer wg.Done()
		tests, testsErr = s.searchTests(ctx, pattern, limit)
	}()

	go func() {
		defer wg.Done()
		sigs, sigsErr = s.searchFailureSignatures(ctx, q, pattern, limit)
	}()

	wg.Wait()

	for _, err := range []error{reposErr, lanesErr, testsErr, sigsErr} {
		if err != nil {
			return SearchResponse{}, err
		}
	}

	return SearchResponse{
		ComputedAt:        s.now(),
		Query:             q,
		Limit:             limit,
		Notices:           []string{},
		Pages:             pages,
		Repos:             repos,
		Lanes:             lanes,
		Tests:             tests,
		FailureSignatures: sigs,
	}, nil
}

func matchSearchPages(q string, limit int) []SearchPageMatch {
	if q == "" {
		if len(kpiSearchPages) > limit {
			return append([]SearchPageMatch(nil), kpiSearchPages[:limit]...)
		}
		return append([]SearchPageMatch(nil), kpiSearchPages...)
	}
	low := strings.ToLower(q)
	out := make([]SearchPageMatch, 0, limit)
	for _, p := range kpiSearchPages {
		if strings.Contains(strings.ToLower(p.Title), low) ||
			strings.Contains(strings.ToLower(p.Description), low) ||
			strings.Contains(strings.ToLower(p.Href), low) {
			out = append(out, p)
			if len(out) >= limit {
				break
			}
		}
	}
	return out
}

func (s *Store) searchRepos(ctx context.Context, pattern string, limit int) ([]SearchRepoMatch, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT DISTINCT repository
		  FROM (
		      SELECT repository FROM apps WHERE repository <> ''
		      UNION
		      SELECT DISTINCT repository FROM kpi_daily_lane_metrics WHERE is_all_platforms = true AND repository <> ''
		  ) r
		 WHERE repository ILIKE $1 ESCAPE '\'
		 ORDER BY repository ASC
		 LIMIT $2
	`, pattern, limit)
	if err != nil {
		return nil, fmt.Errorf("search repos: %w", err)
	}
	defer rows.Close()

	out := []SearchRepoMatch{}
	for rows.Next() {
		var repo string
		if err := rows.Scan(&repo); err != nil {
			return nil, err
		}
		out = append(out, SearchRepoMatch{
			Repository:  repo,
			DisplayName: RepoDisplayName(repo),
			Href:        "/kpi?repo=" + url.QueryEscape(repo),
		})
	}
	return out, rows.Err()
}

func (s *Store) searchLanes(ctx context.Context, pattern string, limit int) ([]SearchLaneMatch, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT DISTINCT repository, lane
		  FROM kpi_daily_lane_metrics
		 WHERE is_all_platforms = true
		   AND lane ILIKE $1 ESCAPE '\'
		 ORDER BY lane ASC, repository ASC
		 LIMIT $2
	`, pattern, limit)
	if err != nil {
		return nil, fmt.Errorf("search lanes: %w", err)
	}
	defer rows.Close()

	out := []SearchLaneMatch{}
	for rows.Next() {
		var repo, lane string
		if err := rows.Scan(&repo, &lane); err != nil {
			return nil, err
		}
		out = append(out, SearchLaneMatch{
			Repository:  repo,
			DisplayName: RepoDisplayName(repo),
			Lane:        lane,
			Href:        "/kpi/main-pass?repo=" + url.QueryEscape(repo) + "&lane=" + url.QueryEscape(lane),
		})
	}
	return out, rows.Err()
}

func (s *Store) searchTests(ctx context.Context, pattern string, limit int) ([]SearchTestMatch, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id::text, full_title, file, repository, zephyr_key
		  FROM tests
		 WHERE full_title ILIKE $1 ESCAPE '\'
		    OR file ILIKE $1 ESCAPE '\'
		    OR test_key ILIKE $1 ESCAPE '\'
		    OR COALESCE(zephyr_key, '') ILIKE $1 ESCAPE '\'
		 ORDER BY first_seen_at DESC, id ASC
		 LIMIT $2
	`, pattern, limit)
	if err != nil {
		return nil, fmt.Errorf("search tests: %w", err)
	}
	defer rows.Close()

	out := []SearchTestMatch{}
	for rows.Next() {
		var item SearchTestMatch
		if err := rows.Scan(&item.TestID, &item.FullTitle, &item.File, &item.Repository, &item.ZephyrKey); err != nil {
			return nil, err
		}
		item.Href = "/kpi/tests/" + item.TestID
		out = append(out, item)
	}
	return out, rows.Err()
}

func normalizeSearchText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := true
	for _, r := range strings.ToLower(s) {
		if r == '_' || r == '.' || r == '-' || r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		b.WriteRune(r)
		lastSpace = false
	}
	return strings.TrimSpace(b.String())
}

var allFailureCategories = []string{
	"Hook Timeout",
	"Browser Closed",
	"Infra",
	"UI Timeout",
	"Element Missing",
	"API Error",
	"Assertion",
	"Failure",
}

func matchingSearchCategories(normQuery string) []string {
	if normQuery == "" {
		return nil
	}
	var matched []string
	for _, cat := range allFailureCategories {
		if strings.Contains(normalizeSearchText(cat), normQuery) {
			matched = append(matched, cat)
		}
	}
	return matched
}

// failureCategorySQLExpr mirrors ClassifyFailure(errorClass, raw) in SQL.
const failureCategorySQLExpr = `(
	CASE
		WHEN strpos(low_raw, 'exceeded timeout of') > 0 AND strpos(low_raw, 'for a hook') > 0 THEN 'Hook Timeout'
		WHEN strpos(low_raw, 'target page, context or browser has been closed') > 0 THEN 'Browser Closed'
		WHEN strpos(low_raw, 'upstream connect error') > 0
		  OR strpos(low_raw, 'connection refused') > 0
		  OR strpos(low_raw, 'econnrefused') > 0
		  OR strpos(low_raw, 'econnreset') > 0
		  OR strpos(low_raw, 'fetch failed') > 0
		  OR strpos(low_raw, 'server container exited') > 0
		  OR strpos(low_raw, 'docker inspect') > 0
		  OR strpos(low_raw, 'socket hang up') > 0
		  OR strpos(low_raw, 'etimedout') > 0 THEN 'Infra'
		WHEN (strpos(low_raw, 'toexist') > 0 AND strpos(low_raw, 'timeout') > 0)
		  OR strpos(low_raw, 'timed out retrying') > 0
		  OR strpos(low_raw, 'timed out waiting for') > 0
		  OR strpos(low_raw, 'timeouterror') > 0
		  OR strpos(low_raw, 'not reachable within') > 0
		  OR (strpos(low_raw, 'timeout ') > 0 AND strpos(low_raw, ' exceeded') > 0)
		  OR cls_low = 'timeouterror' THEN 'UI Timeout'
		WHEN strpos(low_raw, 'no elements found for') > 0
		  OR strpos(low_raw, 'failed expectation:') > 0
		  OR strpos(low_raw, 'expected to find element') > 0
		  OR strpos(low_raw, 'did not mount') > 0
		  OR strpos(low_raw, 'elementnotfound') > 0
		  OR cls_low = 'elementnotfound' THEN 'Element Missing'
		WHEN strpos(low_raw, '"app_error"') > 0
		  OR strpos(low_raw, '"status_code"') > 0
		  OR strpos(low_raw, '"request_id"') > 0
		  OR strpos(low_raw, 'api.context.') > 0
		  OR strpos(low_raw, 'app.') > 0
		  OR strpos(low_raw, 'api 500') > 0
		  OR strpos(low_raw, 'status 500') > 0
		  OR (strpos(low_raw, 'api') > 0 AND strpos(raw_txt, '{') > 0 AND strpos(low_raw, '"message"') > 0) THEN 'API Error'
		WHEN cls_low = 'assertionerror'
		  OR strpos(low_raw, 'assertionerror') > 0
		  OR strpos(low_raw, 'expect(') > 0 THEN 'Assertion'
		ELSE 'Failure'
	END
)`

func buildFailureSignatureSearchQuery(normQuery string) (string, bool) {
	matchedCats := matchingSearchCategories(normQuery)
	if len(matchedCats) == 0 {
		return `
		SELECT id::text, error_class, normalized_message
		  FROM failure_signatures
		 WHERE merged_into_id IS NULL
		   AND (
		       normalized_message ILIKE $1 ESCAPE '\'
		       OR COALESCE(error_class, '') ILIKE $1 ESCAPE '\'
		   )
		 ORDER BY (normalized_message ILIKE $1 ESCAPE '\') DESC, first_seen_at DESC, id ASC
		 LIMIT $2
		`, false
	}
	return `
		WITH norm AS (
			SELECT id, error_class, normalized_message, first_seen_at,
			       COALESCE(NULLIF(btrim(regexp_replace(normalized_message, '[[:space:]]+', ' ', 'g')), ''), btrim(COALESCE(error_class, ''))) AS raw_txt
			  FROM failure_signatures
			 WHERE merged_into_id IS NULL
		),
		classified AS (
			SELECT id, error_class, normalized_message, first_seen_at, raw_txt,
			       lower(raw_txt) AS low_raw,
			       lower(btrim(COALESCE(error_class, ''))) AS cls_low
			  FROM norm
		)
		SELECT id::text, error_class, normalized_message
		  FROM classified
		 WHERE normalized_message ILIKE $1 ESCAPE '\'
		    OR COALESCE(error_class, '') ILIKE $1 ESCAPE '\'
		    OR ` + failureCategorySQLExpr + ` = ANY($3::text[])
		 ORDER BY (normalized_message ILIKE $1 ESCAPE '\') DESC, first_seen_at DESC, id ASC
		 LIMIT $2
	`, true
}

func (s *Store) searchFailureSignatures(ctx context.Context, rawQuery, pattern string, limit int) ([]SearchSignatureMatch, error) {
	fetchLimit := limit * 8
	if fetchLimit < 40 {
		fetchLimit = 40
	}
	normQuery := normalizeSearchText(rawQuery)
	querySQL, hasCats := buildFailureSignatureSearchQuery(normQuery)
	args := []any{pattern, fetchLimit}
	if hasCats {
		args = append(args, matchingSearchCategories(normQuery))
	}
	rows, err := s.Pool.Query(ctx, querySQL, args...)
	if err != nil {
		return nil, fmt.Errorf("search failure signatures: %w", err)
	}
	defer rows.Close()

	out := []SearchSignatureMatch{}
	seen := make(map[string]struct{}, limit)
	for rows.Next() {
		var sigID, normMsg string
		var errCls *string
		if err := rows.Scan(&sigID, &errCls, &normMsg); err != nil {
			return nil, err
		}
		cat, _, shortSum := ClassifyAndSummarizeFailure(errCls, normMsg)
		if normQuery != "" && !strings.Contains(normalizeSearchText(cat+" "+shortSum), normQuery) {
			continue
		}
		dedupKey := strings.ToLower(cat + "\x1f" + shortSum)
		if _, dup := seen[dedupKey]; dup {
			continue
		}
		seen[dedupKey] = struct{}{}
		out = append(out, SearchSignatureMatch{
			SignatureID:  sigID,
			Category:     cat,
			ShortSummary: shortSum,
			Href:         "/kpi/failures/" + sigID,
		})
		if len(out) >= limit {
			break
		}
	}
	return out, rows.Err()
}

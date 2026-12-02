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

	res, err := cachedQuery(ctx, s, fmt.Sprintf("search:%q:%d", q, limit), func(ctx context.Context) (SearchResponse, error) {
		return s.querySearchUncached(ctx, q, limit)
	})
	if err != nil {
		return SearchResponse{}, err
	}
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

func (s *Store) searchFailureSignatures(ctx context.Context, rawQuery, pattern string, limit int) ([]SearchSignatureMatch, error) {
	fetchLimit := limit * 8
	if fetchLimit < 40 {
		fetchLimit = 40
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT id::text, error_class, normalized_message
		  FROM failure_signatures
		 WHERE merged_into_id IS NULL
		   AND (
		       normalized_message ILIKE $1 ESCAPE '\'
		       OR COALESCE(error_class, '') ILIKE $1 ESCAPE '\'
		   )
		 ORDER BY (normalized_message ILIKE $1 ESCAPE '\') DESC, first_seen_at DESC, id ASC
		 LIMIT $2
	`, pattern, fetchLimit)
	if err != nil {
		return nil, fmt.Errorf("search failure signatures: %w", err)
	}
	defer rows.Close()

	normQuery := normalizeSearchText(rawQuery)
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

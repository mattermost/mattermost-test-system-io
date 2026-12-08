package kpi

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestQuerySearch_BypassesKPICache(t *testing.T) {
	s := &Store{
		Pool:            new(pgxpool.Pool),
		CacheTTL:        30 * time.Second,
		CacheMaxEntries: 16,
	}

	resp, err := s.QuerySearch(t.Context(), "", 5)
	if err != nil {
		t.Fatalf("QuerySearch empty err = %v", err)
	}
	if len(resp.Pages) == 0 {
		t.Fatal("expected static pages for empty search query")
	}

	c := s.getCache()
	c.mu.Lock()
	gotEntries := len(c.entries)
	c.mu.Unlock()
	if gotEntries != 0 {
		t.Fatalf("QuerySearch populated %d kpiCache entries, want 0", gotEntries)
	}
}

func TestMatchingSearchCategoriesAndSQL(t *testing.T) {
	cats := matchingSearchCategories(normalizeSearchText("infra"))
	if !slices.Equal(cats, []string{"Infra"}) {
		t.Fatalf("matchingSearchCategories(infra) = %v, want [Infra]", cats)
	}
	sqlStr, hasCats := buildFailureSignatureSearchQuery(normalizeSearchText("infra"))
	if !hasCats || !strings.Contains(sqlStr, "ANY($3::text[])") || !strings.Contains(sqlStr, "connection refused") {
		t.Fatalf("expected category-aware SQL for infra search, got hasCats=%v:\n%s", hasCats, sqlStr)
	}

	timeoutCats := matchingSearchCategories(normalizeSearchText("timeout"))
	if !slices.Equal(timeoutCats, []string{"Hook Timeout", "UI Timeout"}) {
		t.Fatalf("matchingSearchCategories(timeout) = %v, want [Hook Timeout UI Timeout]", timeoutCats)
	}

	literalSQL, hasLiteralCats := buildFailureSignatureSearchQuery(normalizeSearchText("login"))
	if hasLiteralCats || strings.Contains(literalSQL, "$3") {
		t.Fatalf("literal query should not add category predicate, got hasCats=%v", hasLiteralCats)
	}
}

package kpi

import (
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

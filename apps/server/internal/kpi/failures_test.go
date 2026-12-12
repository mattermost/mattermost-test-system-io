package kpi

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestResolveFailureLatestRunURL_DegradesGracefullyWithoutCaching(t *testing.T) {
	s := &Store{}
	sigID := uuid.New()
	f := FilterParams{
		CurFromDate: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		CurToDate:   time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC),
	}

	errQ := &mockQuerier{rowErr: errors.New("transient db error")}
	url, shouldCache := s.resolveFailureLatestRunURL(t.Context(), errQ, sigID, []uuid.UUID{sigID}, f)
	if url != "" {
		t.Fatalf("expected empty LatestRunURL on error, got %q", url)
	}
	if shouldCache {
		t.Fatal("expected shouldCache=false when loadFailureLatestRunURLQ fails")
	}
}

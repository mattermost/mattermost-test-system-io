package kpi

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRunPanel_SuccessTimeoutAndErrors(t *testing.T) {
	ok := RunPanel(t.Context(), 50*time.Millisecond, func(context.Context) (int, error) {
		return 42, nil
	})
	if ok.Error != nil || ok.Data == nil || *ok.Data != 42 {
		t.Fatalf("ok = %+v, want data=42", ok)
	}

	// Timeout returns PANEL_TIMEOUT with TimedOut=true without failing caller.
	timedOut := RunPanel(t.Context(), 20*time.Millisecond, func(ctx context.Context) (int, error) {
		<-ctx.Done()
		return 0, ctx.Err()
	})
	if timedOut.Data != nil || timedOut.Error == nil || timedOut.Error.Code != "PANEL_TIMEOUT" || !timedOut.Error.TimedOut {
		t.Fatalf("timedOut = %+v, want PANEL_TIMEOUT TimedOut=true", timedOut)
	}

	// Late nil-error return after deadline expiration must still classify as PANEL_TIMEOUT.
	lateNil := RunPanel(t.Context(), 20*time.Millisecond, func(ctx context.Context) (int, error) {
		<-ctx.Done()
		return 42, nil
	})
	if lateNil.Data != nil || lateNil.Error == nil || lateNil.Error.Code != "PANEL_TIMEOUT" || !lateNil.Error.TimedOut {
		t.Fatalf("lateNil = %+v, want PANEL_TIMEOUT TimedOut=true", lateNil)
	}

	// Overloaded
	overloaded := RunPanel(t.Context(), 50*time.Millisecond, func(context.Context) (int, error) {
		return 0, ErrOverloaded
	})
	if overloaded.Error == nil || overloaded.Error.Code != "OVERLOADED" || overloaded.Error.TimedOut {
		t.Fatalf("overloaded = %+v, want OVERLOADED", overloaded)
	}

	// NotFound
	notFound := RunPanel(t.Context(), 50*time.Millisecond, func(context.Context) (int, error) {
		return 0, ErrNotFound
	})
	if notFound.Error == nil || notFound.Error.Code != "NOT_FOUND" {
		t.Fatalf("notFound = %+v, want NOT_FOUND", notFound)
	}

	// Generic error does not leak raw internal error text
	genErr := RunPanel(t.Context(), 50*time.Millisecond, func(context.Context) (int, error) {
		return 0, errors.New("pq: secret internal detail")
	})
	if genErr.Error == nil || genErr.Error.Code != "PANEL_ERROR" || genErr.Error.Message != "panel query failed" {
		t.Fatalf("genErr = %+v, want sanitized PANEL_ERROR", genErr)
	}

	// Panic recovery
	panicked := RunPanel(t.Context(), 50*time.Millisecond, func(context.Context) (int, error) {
		panic("boom")
	})
	if panicked.Error == nil || panicked.Error.Code != "PANEL_ERROR" {
		t.Fatalf("panicked = %+v, want PANEL_ERROR", panicked)
	}
}

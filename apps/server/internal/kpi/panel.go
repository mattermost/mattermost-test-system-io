package kpi

import (
	"context"
	"errors"
	"time"
)

// DefaultPanelTimeout bounds per-section DB queries so panels degrade independently.
const DefaultPanelTimeout = 3 * time.Second

// PanelError describes a typed, non-leaking partial error for a single KPI panel.
type PanelError struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	TimedOut bool   `json:"timed_out"`
}

// PanelResult wraps an independently degradable panel payload or typed PanelError.
type PanelResult[T any] struct {
	Data  *T          `json:"data"`
	Error *PanelError `json:"error"`
}

// RunPanel executes fn under a per-panel timeout (defaulting to DefaultPanelTimeout when <= 0),
// recovering panics and mapping failures into a typed PanelResult without failing sibling panels.
func RunPanel[T any](
	ctx context.Context,
	timeout time.Duration,
	fn func(context.Context) (T, error),
) (res PanelResult[T]) {
	if timeout <= 0 {
		timeout = DefaultPanelTimeout
	}
	pCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	defer func() {
		if r := recover(); r != nil {
			res = PanelResult[T]{
				Error: &PanelError{
					Code:    "PANEL_ERROR",
					Message: "panel failed unexpectedly",
				},
			}
		}
	}()

	val, err := fn(pCtx)
	if err != nil {
		return PanelResult[T]{Error: classifyPanelError(err)}
	}
	if pErr := pCtx.Err(); pErr != nil {
		return PanelResult[T]{Error: classifyPanelError(pErr)}
	}
	return PanelResult[T]{Data: &val}
}

func classifyPanelError(err error) *PanelError {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return &PanelError{
			Code:     "PANEL_TIMEOUT",
			Message:  "panel query timed out",
			TimedOut: true,
		}
	case errors.Is(err, ErrOverloaded):
		return &PanelError{
			Code:    "OVERLOADED",
			Message: "kpi store temporarily overloaded",
		}
	case errors.Is(err, ErrNotFound):
		return &PanelError{
			Code:    "NOT_FOUND",
			Message: "requested resource not found",
		}
	case errors.Is(err, ErrInvalidCursor):
		return &PanelError{
			Code:    "INVALID_CURSOR",
			Message: "invalid pagination cursor",
		}
	default:
		return &PanelError{
			Code:    "PANEL_ERROR",
			Message: "panel query failed",
		}
	}
}

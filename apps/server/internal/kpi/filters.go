package kpi

import (
	"errors"
	"time"
)

// ErrValidation indicates an invalid KPI query parameter.
var ErrValidation = errors.New("invalid KPI query parameter")

// WindowDays returns the number of UTC days in a window literal.
func WindowDays(w string) (int, bool) {
	switch w {
	case Window7d:
		return 7, true
	case Window14d:
		return 14, true
	case Window30d:
		return 30, true
	case Window90d:
		return 90, true
	default:
		return 0, false
	}
}

// WindowBounds returns inclusive UTC date bounds (midnight UTC) for the
// current window of length days ending on today(now) and the immediately
// preceding non-overlapping window of equal length.
func WindowBounds(now time.Time, days int) (curFrom, curTo, priorFrom, priorTo time.Time) {
	u := now.UTC()
	today := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	curTo = today
	curFrom = today.AddDate(0, 0, -(days - 1))
	priorTo = curFrom.AddDate(0, 0, -1)
	priorFrom = curFrom.AddDate(0, 0, -days)
	return curFrom, curTo, priorFrom, priorTo
}

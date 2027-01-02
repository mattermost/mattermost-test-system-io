package kpi

import (
	"time"
)

func truncateToUTCWeekMonday(d time.Time) time.Time {
	d = d.UTC()
	u := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
	offset := (int(u.Weekday()) + 6) % 7 // Monday = 0, Sunday = 6
	return u.AddDate(0, 0, -offset)
}

func diffFloatPtr(cur, prior *float64) *float64 {
	if cur == nil || prior == nil {
		return nil
	}
	d := *cur - *prior
	return &d
}

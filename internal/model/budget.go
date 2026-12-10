package model

import "time"

// BudgetPeriod returns the full accounting period for a budget. The returned
// start is inclusive and end is exclusive. Rolling windows end at now.
func BudgetPeriod(period string, now time.Time) (time.Time, time.Time) {
	now = now.UTC()
	switch period {
	case "daily":
		start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		return start, start.AddDate(0, 0, 1)
	case "monthly":
		start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
		return start, start.AddDate(0, 1, 0)
	default:
		return now.AddDate(0, 0, -30), now
	}
}

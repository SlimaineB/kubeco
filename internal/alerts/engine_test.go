package alerts

import (
	"testing"
	"time"
)

func TestPeriodRange(t *testing.T) {
	now := time.Date(2026, 3, 15, 14, 30, 0, 0, time.UTC)

	from, to := periodRange("daily", now)
	if !from.Equal(time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC)) || !to.Equal(now) {
		t.Fatalf("unexpected daily range %v - %v", from, to)
	}

	from, to = periodRange("monthly", now)
	if !from.Equal(time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)) || !to.Equal(now) {
		t.Fatalf("unexpected monthly range %v - %v", from, to)
	}

	from, to = periodRange("rolling30d", now)
	if !from.Equal(now.AddDate(0, 0, -30)) || !to.Equal(now) {
		t.Fatalf("unexpected rolling range %v - %v", from, to)
	}
}

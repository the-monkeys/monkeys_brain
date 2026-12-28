package analytics

import (
	"testing"
	"time"
)

func TestActivityPeriod(t *testing.T) {
	for _, tt := range []struct{ at, period, day string }{
		{"2026-12-31T18:29:59Z", "today", "2026-12-31"},
		{"2026-12-31T18:30:00Z", "month", "2027-01-01"},
		{"2027-01-03T18:29:59Z", "week", "2026-12-28"},
		{"2027-01-03T18:30:00Z", "week", "2027-01-04"},
		{"2027-02-28T19:30:00Z", "today", "2027-03-01"},
	} {
		at, err := time.Parse(time.RFC3339, tt.at)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := PeriodStart(tt.period, at)
		if !ok || got.Format(time.RFC3339) != tt.day+"T00:00:00+05:30" {
			t.Errorf("%v: %v", tt, got)
		}
	}
	if _, ok := PeriodStart("all", time.Now()); ok {
		t.Fatal("unbounded range")
	}
}

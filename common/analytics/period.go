package analytics

import "time"

// Fixed IST keeps the reporting calendar identical on minimal images without tzdata.
var ActivityZone = time.FixedZone("IST", 19800)

const MaxActiveReads = 12000
const ActivityLimit = 25

func PeriodStart(period string, at time.Time) (time.Time, bool) {
	t := at.In(ActivityZone)
	start := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, ActivityZone)
	switch period {
	case "today":
	case "week":
		start = start.AddDate(0, 0, -(int(t.Weekday())+6)%7)
	case "month":
		start = start.AddDate(0, 0, 1-t.Day())
	default:
		return time.Time{}, false
	}
	return start, true
}

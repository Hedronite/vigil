package ui

import (
	"fmt"
	"strconv"
	"time"
)

// clockTime is the time of day in UTC, the zone every document time is in.
func clockTime(t time.Time) string { return t.UTC().Format("15:04:05Z") }

// span of time as a reader says it: seconds, then minutes, then hours.
func duration(d time.Duration) string {
	d = d.Truncate(time.Second)
	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d/time.Second)) + "s"
	case d < time.Hour:
		return fmt.Sprintf("%dm%ds", d/time.Minute, d%time.Minute/time.Second)
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh%dm", d/time.Hour, d%time.Hour/time.Minute)
	}
	return strconv.Itoa(int(d/(24*time.Hour))) + "d"
}

// age is how old a document's own time was when the summary was built, or a
// dash where there is none. Both times are the server's clock.
func age(generated string, observed *string) string {
	if observed == nil {
		return "-"
	}
	now, errNow := time.Parse(time.RFC3339Nano, generated)
	then, errThen := time.Parse(time.RFC3339Nano, *observed)
	if errNow != nil || errThen != nil {
		return "-"
	}
	return duration(max(0, now.Sub(then)))
}

// size is a byte count in binary units.
func size(n int64) string {
	const unit = 1024
	if n < unit {
		return strconv.FormatInt(n, 10) + " B"
	}
	value, prefix := float64(n)/unit, 0
	for value >= unit && prefix < len("KMGT")-1 {
		value /= unit
		prefix++
	}
	return fmt.Sprintf("%.1f %ciB", value, "KMGT"[prefix])
}

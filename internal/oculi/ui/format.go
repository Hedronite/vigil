package ui

import (
	"fmt"
	"math"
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

// skewed stands where an age would for a time later than the summary's own.
const skewed = "clock skew"

// age is how old a row is now: how old it was when the summary was built, by
// the server's clock, and then how long the summary has been held, as the
// header counts it. A row from after its own summary has no age.
func age(generated string, observed *string, held time.Duration) string {
	if observed == nil {
		return "age -"
	}
	built, errBuilt := time.Parse(time.RFC3339Nano, generated)
	then, errThen := time.Parse(time.RFC3339Nano, *observed)
	if errBuilt != nil || errThen != nil {
		return "age -"
	}
	if then.After(built) {
		return skewed
	}
	// A very old time already fills the type, so nothing may be added past it.
	old := built.Sub(then)
	return "age " + duration(old+min(held, math.MaxInt64-old))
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

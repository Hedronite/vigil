package augurdoc

import (
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/exitcode"
)

// TestLess pins the block's order on one pair at a time, so every clause of it
// is held on its own: a clause that says "less or equal" would make the order
// depend on the input.
func TestLess(t *testing.T) {
	at := time.Date(2026, 1, 15, 11, 0, 0, 0, time.UTC)
	alert := func(name, host, severity string, starts time.Time) Alert {
		return Alert{Name: name, Host: host, Severity: severity, Status: "active", StartsAt: starts}
	}
	for _, tc := range []struct {
		name string
		a, b Alert
		want bool
	}{
		{"RED before YELLOW", alert("Same", "core", exitcode.SeverityRed, at), alert("Same", "core", exitcode.SeverityYellow, at), true},
		{"YELLOW after RED", alert("Same", "core", exitcode.SeverityYellow, at), alert("Same", "core", exitcode.SeverityRed, at), false},
		{"the older starts first", alert("Same", "core", exitcode.SeverityYellow, at), alert("Same", "core", exitcode.SeverityYellow, at.Add(time.Minute)), true},
		{"the newer starts later", alert("Same", "core", exitcode.SeverityYellow, at.Add(time.Minute)), alert("Same", "core", exitcode.SeverityYellow, at), false},
		{"the lower host first", alert("Same", "annex", exitcode.SeverityYellow, at), alert("Same", "core", exitcode.SeverityYellow, at), true},
		{"the higher host later", alert("Same", "core", exitcode.SeverityYellow, at), alert("Same", "annex", exitcode.SeverityYellow, at), false},
		{"the lower name first", alert("Alpha", "core", exitcode.SeverityYellow, at), alert("Zulu", "core", exitcode.SeverityYellow, at), true},
		{"the higher name later", alert("Zulu", "core", exitcode.SeverityYellow, at), alert("Alpha", "core", exitcode.SeverityYellow, at), false},
		{"an alert is not before itself", alert("Alpha", "core", exitcode.SeverityYellow, at), alert("Alpha", "core", exitcode.SeverityYellow, at), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := less(tc.a, tc.b); got != tc.want {
				t.Errorf("less = %v, want %v", got, tc.want)
			}
		})
	}
}

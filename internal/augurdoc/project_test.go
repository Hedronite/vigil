package augurdoc_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/augurdoc"
	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/reasons"
)

// casesDir is the vendored Augur cases.
func casesDir(tb testing.TB) string {
	tb.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		tb.Fatal("cannot locate the test file")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "testdata", "augur")
}

// caseNames is every vendored case, and there are fourteen of them.
func caseNames(tb testing.TB) []string {
	tb.Helper()
	entries, err := os.ReadDir(casesDir(tb))
	if err != nil {
		tb.Fatalf("read the cases: %v", err)
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	if len(names) != 14 {
		tb.Fatalf("found %d vendored cases, want 14", len(names))
	}
	return names
}

func readFile(tb testing.TB, path string) []byte {
	tb.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		tb.Fatalf("read %s: %v", path, err)
	}
	return body
}

// canonical is the goldens' encoding: two-space indent, no HTML escaping, a
// trailing newline.
func canonical(tb testing.TB, value any) []byte {
	tb.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(value); err != nil {
		tb.Fatalf("encode: %v", err)
	}
	return buf.Bytes()
}

// decodeCase reads and decodes one vendored verdict.
func decodeCase(tb testing.TB, name string) *augurdoc.Document {
	tb.Helper()
	doc, err := augurdoc.Decode(readFile(tb, filepath.Join(casesDir(tb), name, "verdict.json")))
	if err != nil {
		tb.Fatalf("%s: decode: %v", name, err)
	}
	return doc
}

// TestProjectMatchesTheVendoredGoldens: for every vendored case, the entry and
// the block are byte for byte what Augur's own mapping produced from the same
// verdict. The goldens are the oracle.
func TestProjectMatchesTheVendoredGoldens(t *testing.T) {
	for _, name := range caseNames(t) {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(casesDir(t), name)
			entry, block := augurdoc.Project(decodeCase(t, name), false)
			if got, want := canonical(t, entry), readFile(t, filepath.Join(dir, "verdict_entry.json")); !bytes.Equal(got, want) {
				t.Errorf("entry = %s, want %s", got, want)
			}
			if got, want := canonical(t, block), readFile(t, filepath.Join(dir, "block.json")); !bytes.Equal(got, want) {
				t.Errorf("block = %s, want %s", got, want)
			}
		})
	}
}

// TestProjectState: the state word is Vigil's, the colour and the reasons are
// Augur's, and a stale file keeps the colour it published.
func TestProjectState(t *testing.T) {
	for _, name := range caseNames(t) {
		doc := decodeCase(t, name)
		for _, tc := range []struct {
			stale bool
			want  string
		}{{false, reasons.StateOK}, {true, reasons.StateStale}} {
			entry, _ := augurdoc.Project(doc, tc.stale)
			if entry.State != tc.want {
				t.Errorf("%s: state = %q, want %q", name, entry.State, tc.want)
			}
			if entry.Source != augurdoc.Source || entry.Severity != doc.Overall {
				t.Errorf("%s: entry = %+v, want source augur and severity %s", name, entry, doc.Overall)
			}
			if len(entry.Reasons) != len(doc.Reasons) {
				t.Errorf("%s: reasons = %v, want the published %v", name, entry.Reasons, doc.Reasons)
			}
		}
	}
}

// TestProjectObservedFalse: an unobserved verdict passes through as published.
// Vigil adds nothing to it: the entry keeps the colour Augur gave it.
func TestProjectObservedFalse(t *testing.T) {
	doc := decodeCase(t, "blind-unreachable")
	if doc.Observed == nil || *doc.Observed {
		t.Fatalf("observed = %v, want false", doc.Observed)
	}
	entry, block := augurdoc.Project(doc, false)
	if entry.State != reasons.StateOK || entry.Severity != exitcode.SeverityRed {
		t.Errorf("entry = %+v, want ok RED", entry)
	}
	if block.Counts.Total != 0 || len(block.Alerts) != 0 || block.Omitted != 0 {
		t.Errorf("block = %+v, want an empty raising set", block)
	}
	if block.AlertmanagerLastOK == nil {
		t.Error("alertmanager_last_ok = nil, want the published last_ok")
	}
}

// TestPartition: every alert lands in exactly one column, and the four columns
// always sum to the total.
func TestPartition(t *testing.T) {
	start := time.Date(2026, 1, 15, 11, 45, 0, 0, time.UTC)
	alert := func(severity, status string, expected bool) augurdoc.Alert {
		return augurdoc.Alert{Name: "NodeExporterDown", Host: "unmapped", Severity: severity, Status: status, Expected: expected, StartsAt: start}
	}
	for _, tc := range []struct {
		name  string
		doc   *augurdoc.Document
		want  augurdoc.Counts
		raise int
	}{
		{"empty", &augurdoc.Document{}, augurdoc.Counts{}, 0},
		{"one red", &augurdoc.Document{Alerts: []augurdoc.Alert{alert(exitcode.SeverityRed, "active", false)}},
			augurdoc.Counts{Total: 1, Raising: augurdoc.Raising{Red: 1}}, 1},
		{"one yellow", &augurdoc.Document{Alerts: []augurdoc.Alert{alert(exitcode.SeverityYellow, "active", false)}},
			augurdoc.Counts{Total: 1, Raising: augurdoc.Raising{Yellow: 1}}, 1},
		{"expected red", &augurdoc.Document{Alerts: []augurdoc.Alert{alert(exitcode.SeverityRed, "active", true)}},
			augurdoc.Counts{Total: 1, Expected: 1}, 0},
		{"suppressed red", &augurdoc.Document{Alerts: []augurdoc.Alert{alert(exitcode.SeverityRed, "suppressed", false)}},
			augurdoc.Counts{Total: 1, Suppressed: 1}, 0},
		{"expected and suppressed is expected", &augurdoc.Document{Alerts: []augurdoc.Alert{alert(exitcode.SeverityYellow, "suppressed", true)}},
			augurdoc.Counts{Total: 1, Expected: 1}, 0},
		{"a green that is not expected raises as yellow", &augurdoc.Document{Alerts: []augurdoc.Alert{alert(exitcode.SeverityGreen, "active", false)}},
			augurdoc.Counts{Total: 1, Raising: augurdoc.Raising{Yellow: 1}}, 1},
		{"all four", &augurdoc.Document{Alerts: []augurdoc.Alert{
			alert(exitcode.SeverityRed, "active", false),
			alert(exitcode.SeverityYellow, "active", false),
			alert(exitcode.SeverityYellow, "active", true),
			alert(exitcode.SeverityYellow, "suppressed", false),
		}}, augurdoc.Counts{Total: 4, Raising: augurdoc.Raising{Red: 1, Yellow: 1}, Expected: 1, Suppressed: 1}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, block := augurdoc.Project(tc.doc, false)
			if block.Counts != tc.want {
				t.Fatalf("counts = %+v, want %+v", block.Counts, tc.want)
			}
			if len(block.Alerts) != tc.raise || block.Omitted != 0 {
				t.Errorf("alerts = %d, omitted = %d; want %d and 0", len(block.Alerts), block.Omitted, tc.raise)
			}
			got := block.Counts.Raising.Red + block.Counts.Raising.Yellow + block.Counts.Expected + block.Counts.Suppressed
			if got != block.Counts.Total {
				t.Errorf("the columns sum to %d, total is %d", got, block.Counts.Total)
			}
		})
	}
}

// TestSort: RED before YELLOW, then the oldest start, then host, then name.
func TestSort(t *testing.T) {
	at := func(hour, minute int) time.Time { return time.Date(2026, 1, 15, hour, minute, 0, 0, time.UTC) }
	alert := func(name, host, severity string, starts time.Time) augurdoc.Alert {
		return augurdoc.Alert{Name: name, Host: host, Severity: severity, Status: "active", StartsAt: starts}
	}
	doc := &augurdoc.Document{Alerts: []augurdoc.Alert{
		alert("Zulu", "core", exitcode.SeverityYellow, at(11, 0)),
		alert("Alpha", "core", exitcode.SeverityYellow, at(11, 0)),
		alert("Alpha", "core", exitcode.SeverityRed, at(11, 50)),
		alert("Bravo", "core", exitcode.SeverityYellow, at(10, 30)),
		alert("Zulu", "annex", exitcode.SeverityYellow, at(11, 0)),
		alert("Alpha", "annex", exitcode.SeverityYellow, at(11, 0)),
	}}
	_, block := augurdoc.Project(doc, false)
	want := [][3]string{
		{"Alpha", "core", exitcode.SeverityRed},
		{"Bravo", "core", exitcode.SeverityYellow},
		{"Alpha", "annex", exitcode.SeverityYellow},
		{"Zulu", "annex", exitcode.SeverityYellow},
		{"Alpha", "core", exitcode.SeverityYellow},
		{"Zulu", "core", exitcode.SeverityYellow},
	}
	if len(block.Alerts) != len(want) {
		t.Fatalf("got %d alerts, want %d", len(block.Alerts), len(want))
	}
	for i, expected := range want {
		got := block.Alerts[i]
		if got.Name != expected[0] || got.Host != expected[1] || got.Severity != expected[2] {
			t.Errorf("alert %d = %s/%s/%s, want %s/%s/%s", i, got.Name, got.Host, got.Severity,
				expected[0], expected[1], expected[2])
		}
	}
}

// TestSortIgnoresTheInputOrder: a GREEN alert that raises is published as
// YELLOW, and the order is the documented key, never the order the file lists.
func TestSortIgnoresTheInputOrder(t *testing.T) {
	at := time.Date(2026, 1, 15, 11, 0, 0, 0, time.UTC)
	green := augurdoc.Alert{Name: "Zulu", Host: "core", Severity: exitcode.SeverityGreen, Status: "active", StartsAt: at}
	yellow := augurdoc.Alert{Name: "Alpha", Host: "core", Severity: exitcode.SeverityYellow, Status: "active", StartsAt: at}
	_, first := augurdoc.Project(&augurdoc.Document{Alerts: []augurdoc.Alert{green, yellow}}, false)
	_, second := augurdoc.Project(&augurdoc.Document{Alerts: []augurdoc.Alert{yellow, green}}, false)
	if got, want := canonical(t, first), canonical(t, second); !bytes.Equal(got, want) {
		t.Errorf("the input order decided the block:\n%s\nwant\n%s", got, want)
	}
	if len(first.Alerts) != 2 || first.Alerts[0].Name != "Alpha" || first.Alerts[1].Name != "Zulu" {
		t.Fatalf("alerts = %+v, want Alpha then Zulu", first.Alerts)
	}
	for _, alert := range first.Alerts {
		if alert.Severity != exitcode.SeverityYellow {
			t.Errorf("%s is published as %s, want YELLOW", alert.Name, alert.Severity)
		}
	}
}

// TestCapAtTheGreenBoundary: fifty-five raising alerts at one starts_at, thirty
// GREEN and then twenty-five YELLOW. Both are published as YELLOW, so the names
// decide: the YELLOW ones are listed first and the tail of the GREEN ones is
// what the cap leaves out.
func TestCapAtTheGreenBoundary(t *testing.T) {
	at := time.Date(2026, 1, 15, 11, 0, 0, 0, time.UTC)
	alerts := make([]augurdoc.Alert, 0, 55)
	for i := range 30 {
		alerts = append(alerts, augurdoc.Alert{
			Name: fmt.Sprintf("z%02d", i), Host: "core", Severity: exitcode.SeverityGreen,
			Status: "active", StartsAt: at,
		})
	}
	for i := range 25 {
		alerts = append(alerts, augurdoc.Alert{
			Name: fmt.Sprintf("a%02d", i), Host: "core", Severity: exitcode.SeverityYellow,
			Status: "active", StartsAt: at,
		})
	}
	_, block := augurdoc.Project(&augurdoc.Document{Alerts: alerts}, false)
	if len(block.Alerts) != augurdoc.MaxAlerts || block.Omitted != 5 {
		t.Fatalf("alerts = %d, omitted = %d; want %d and 5", len(block.Alerts), block.Omitted, augurdoc.MaxAlerts)
	}
	for i, alert := range block.Alerts {
		want := fmt.Sprintf("a%02d", i)
		if i >= 25 {
			want = fmt.Sprintf("z%02d", i-25)
		}
		if alert.Name != want || alert.Severity != exitcode.SeverityYellow {
			t.Fatalf("alert %d = %s/%s, want %s/YELLOW", i, alert.Name, alert.Severity, want)
		}
	}
	if block.Counts.Raising.Yellow != 55 || block.Counts.Total != 55 || block.Counts.Raising.Red != 0 {
		t.Errorf("counts = %+v, want all 55 raising YELLOW", block.Counts)
	}
}

// TestCap: the list stops at fifty, and omitted names exactly how many raising
// alerts were left behind, so nothing is hidden.
func TestCap(t *testing.T) {
	alerts := make([]augurdoc.Alert, 0, augurdoc.MaxAlerts+7)
	for i := range augurdoc.MaxAlerts + 7 {
		alerts = append(alerts, augurdoc.Alert{
			Name:     "NodeExporterDown",
			Host:     "core",
			Severity: exitcode.SeverityYellow,
			Status:   "active",
			StartsAt: time.Date(2026, 1, 15, 11, 0, 0, i, time.UTC),
		})
	}
	_, block := augurdoc.Project(&augurdoc.Document{Alerts: alerts}, false)
	if len(block.Alerts) != augurdoc.MaxAlerts || block.Omitted != 7 {
		t.Fatalf("alerts = %d, omitted = %d; want %d and 7", len(block.Alerts), block.Omitted, augurdoc.MaxAlerts)
	}
	if block.Counts.Raising.Yellow != augurdoc.MaxAlerts+7 || block.Counts.Total != augurdoc.MaxAlerts+7 {
		t.Errorf("counts = %+v, want all %d counted", block.Counts, augurdoc.MaxAlerts+7)
	}
	// The oldest survive the cut: the sort runs before the cap.
	if block.Alerts[0].StartsAt != "2026-01-15T11:00:00Z" {
		t.Errorf("first alert starts at %s, want the oldest", block.Alerts[0].StartsAt)
	}
}

// TestEmptyListsAreWritten: a list the block has nothing for is [], never null.
func TestEmptyListsAreWritten(t *testing.T) {
	_, block := augurdoc.Project(&augurdoc.Document{}, false)
	body := canonical(t, block)
	for _, want := range []string{`"alerts": []`, `"last_seen": null`, `"alertmanager_last_ok": null`, `"omitted": 0`} {
		if !bytes.Contains(body, []byte(want)) {
			t.Errorf("block does not carry %s:\n%s", want, body)
		}
	}
	entry, _ := augurdoc.Project(&augurdoc.Document{}, false)
	if !bytes.Contains(canonical(t, entry), []byte(`"reasons": []`)) {
		t.Errorf("entry reasons are not an empty list: %s", canonical(t, entry))
	}
}

// TestProjectTargetOrder: two targets on one (name, host) keep both, ordered by
// target after name; a targetless alert keeps the key out.
func TestProjectTargetOrder(t *testing.T) {
	starts := time.Date(2026, 1, 15, 11, 0, 0, 0, time.UTC)
	alert := func(name, target string) augurdoc.Alert {
		return augurdoc.Alert{
			Name: name, Host: "host-a", Target: target, Severity: exitcode.SeverityYellow,
			Status: "active", StartsAt: starts, Replicas: []string{}, Reasons: []string{},
		}
	}
	t.Run("target breaks a name tie", func(t *testing.T) {
		_, block := augurdoc.Project(&augurdoc.Document{Alerts: []augurdoc.Alert{
			alert("DiskSpaceCritical", "/Volumes/Media"),
			alert("DiskSpaceCritical", "/Volumes/Image"),
		}}, false)
		if len(block.Alerts) != 2 || block.Alerts[0].Target != "/Volumes/Image" || block.Alerts[1].Target != "/Volumes/Media" {
			t.Fatalf("alerts = %+v, want Image then Media", block.Alerts)
		}
	})
	t.Run("name breaks a host tie", func(t *testing.T) {
		_, block := augurdoc.Project(&augurdoc.Document{Alerts: []augurdoc.Alert{
			alert("Zulu", "/Volumes/Image"),
			alert("Alpha", "/Volumes/Image"),
		}}, false)
		if len(block.Alerts) != 2 || block.Alerts[0].Name != "Alpha" || block.Alerts[1].Name != "Zulu" {
			t.Fatalf("alerts = %+v, want Alpha then Zulu", block.Alerts)
		}
	})
	t.Run("absent target is omitted", func(t *testing.T) {
		_, block := augurdoc.Project(&augurdoc.Document{Alerts: []augurdoc.Alert{alert("DiskSpaceCritical", "")}}, false)
		if bytes.Contains(canonical(t, block), []byte(`"target"`)) {
			t.Fatalf("a targetless block carries the key:\n%s", canonical(t, block))
		}
	})
}

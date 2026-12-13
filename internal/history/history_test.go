package history

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/summary"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// base is the instant every test observes at unless it says otherwise.
var base = time.Date(2026, 12, 13, 19, 58, 0, 0, time.UTC)

// colour returns a pointer to a colour word, which is what a summary carries.
func colour(c string) *string { return &c }

// observed builds a summary document carrying one colour per verdict.
func observed(overall *string, verdicts ...summary.Verdict) *summary.Document {
	return &summary.Document{
		APIVersion:  summary.Version,
		GeneratedAt: base.Format(time.RFC3339),
		Overall:     overall,
		Verdicts:    verdicts,
	}
}

// verdict builds one verdict row.
func verdict(source string, severity *string, reasons ...string) summary.Verdict {
	at := base.Format(time.RFC3339)
	return summary.Verdict{
		Source: source, State: "ok", Severity: severity,
		Reasons: append([]string{}, reasons...), ObservedAt: &at,
	}
}

// subjects returns the subjects of a snapshot in order, which is what the
// ordering tests compare.
func subjects(doc Document) []string {
	out := make([]string, 0, len(doc.Events))
	for _, e := range doc.Events {
		out = append(out, e.Subject)
	}
	return out
}

// TestNewBoundsTheRing: zero and negative sizes fall back to the default, and a
// positive one is used as given.
func TestNewBoundsTheRing(t *testing.T) {
	for _, size := range []int{0, -1, -72} {
		r := New(size)
		if got := len(r.events); got != DefaultCap {
			t.Errorf("New(%d) holds %d events, want the default %d", size, got, DefaultCap)
		}
	}
	if got := len(New(7).events); got != 7 {
		t.Errorf("New(7) holds %d events, want 7", got)
	}
}

// TestNilDocumentRecordsNothing: a nil document is not an observation, and an
// empty history still encodes its events as a list rather than null.
func TestNilDocumentRecordsNothing(t *testing.T) {
	r := New(0)
	r.Observe(nil, base)
	doc := r.Snapshot(0, base)
	if doc.APIVersion != Version {
		t.Errorf("apiVersion = %q, want %q", doc.APIVersion, Version)
	}
	if doc.Events == nil {
		t.Fatal("events is nil, want an empty list")
	}
	if len(doc.Events) != 0 {
		t.Fatalf("%d events after a nil document, want 0", len(doc.Events))
	}
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"apiVersion":"vigil.history/v0","generated_at":"2026-12-13T19:58:00Z","events":[]}`
	if string(body) != want {
		t.Fatalf("empty history = %s, want %s", body, want)
	}
}

// TestFirstObservationIsATransitionFromNull: the first colour seen for a
// subject is recorded from null, in document order, and a subject that had no
// colour is not recorded at all until it has one.
func TestFirstObservationIsATransitionFromNull(t *testing.T) {
	r := New(0)
	r.Observe(observed(colour("GREEN"),
		verdict("simplex", colour("GREEN"), "source_stale"),
		verdict("augur", nil),
	), base)
	doc := r.Snapshot(0, base)
	if got := subjects(doc); len(got) != 2 || got[0] != Overall || got[1] != "simplex" {
		t.Fatalf("subjects = %v, want [overall simplex]", got)
	}
	overall := doc.Events[0]
	if overall.From != nil {
		t.Errorf("overall from = %q, want null", *overall.From)
	}
	if overall.To == nil || *overall.To != "GREEN" {
		t.Errorf("overall to = %v, want GREEN", overall.To)
	}
	if overall.ObservedAt != "2026-12-13T19:58:00Z" || overall.GeneratedAt != "2026-12-13T19:58:00Z" {
		t.Errorf("stamps = %q %q, want the observed and generated instants", overall.ObservedAt, overall.GeneratedAt)
	}
	if len(overall.Reasons) != 1 || overall.Reasons[0] != "source_stale" {
		t.Errorf("overall reasons = %v, want the verdict's reasons once", overall.Reasons)
	}
	simplex := doc.Events[1]
	if simplex.From != nil || simplex.To == nil || *simplex.To != "GREEN" {
		t.Errorf("simplex = %v -> %v, want null -> GREEN", simplex.From, simplex.To)
	}
}

// TestUnchangedColourAddsNoEvent: the same colour observed again is not news.
func TestUnchangedColourAddsNoEvent(t *testing.T) {
	r := New(0)
	doc := observed(colour("GREEN"), verdict("simplex", colour("GREEN")))
	r.Observe(doc, base)
	r.Observe(doc, base.Add(time.Minute))
	r.Observe(doc, base.Add(2*time.Minute))
	if got := r.Snapshot(0, base).Events; len(got) != 2 {
		t.Fatalf("%d events for one unchanged colour pair, want 2", len(got))
	}
	// A second verdict whose colour is unchanged is not news either, and a
	// change to one subject leaves the other alone.
	doc.Verdicts = append(doc.Verdicts, verdict("augur", colour("GREEN")))
	r.Observe(doc, base.Add(3*time.Minute))
	if got := len(r.Snapshot(0, base).Events); got != 3 {
		t.Fatalf("%d events, want 3 after the first observation of augur", got)
	}
}

// TestColourChangeRecordsOneEvent: a change is one event, naming what it was
// and what it became.
func TestColourChangeRecordsOneEvent(t *testing.T) {
	r := New(0)
	r.Observe(observed(colour("GREEN"), verdict("simplex", colour("GREEN"))), base)
	r.Observe(observed(colour("YELLOW"), verdict("simplex", colour("YELLOW"), "source_stale")), base.Add(time.Minute))
	events := r.Snapshot(0, base).Events
	if len(events) != 4 {
		t.Fatalf("%d events, want 4 (two subjects, two observations)", len(events))
	}
	newest := events[0]
	if newest.Subject != Overall || newest.From == nil || *newest.From != "GREEN" {
		t.Fatalf("newest = %+v, want overall GREEN -> YELLOW", newest)
	}
	if newest.To == nil || *newest.To != "YELLOW" {
		t.Fatalf("newest to = %v, want YELLOW", newest.To)
	}
	if len(newest.Reasons) != 1 || newest.Reasons[0] != "source_stale" {
		t.Errorf("newest reasons = %v, want the new verdict's reasons", newest.Reasons)
	}
	if newest.ObservedAt != "2026-12-13T19:59:00Z" {
		t.Errorf("newest observed_at = %q, want the second instant", newest.ObservedAt)
	}
}

// TestColourToNullIsAChange: when nothing is readable, overall becomes null,
// and that is a change worth recording.
func TestColourToNullIsAChange(t *testing.T) {
	r := New(0)
	r.Observe(observed(colour("RED"), verdict("simplex", colour("RED"))), base)
	r.Observe(observed(nil, verdict("simplex", nil)), base.Add(time.Minute))
	events := r.Snapshot(0, base).Events
	if len(events) != 4 {
		t.Fatalf("%d events, want 4", len(events))
	}
	for _, e := range events[:2] {
		if e.To != nil {
			t.Errorf("%s to = %q, want null", e.Subject, *e.To)
		}
		if e.From == nil || *e.From != "RED" {
			t.Errorf("%s from = %v, want RED", e.Subject, e.From)
		}
	}
}

// TestFirstColourAfterNullIsStillATransition: a subject first seen without a
// colour records nothing until it has one, and then records it from null.
func TestFirstColourAfterNullIsStillATransition(t *testing.T) {
	r := New(0)
	r.Observe(observed(nil, verdict("augur", nil)), base)
	if got := r.Snapshot(0, base).Events; len(got) != 0 {
		t.Fatalf("%d events for an uncoloured pair, want 0", len(got))
	}
	r.Observe(observed(colour("GREEN"), verdict("augur", colour("GREEN"))), base.Add(time.Minute))
	events := r.Snapshot(0, base).Events
	if len(events) != 2 {
		t.Fatalf("%d events, want 2", len(events))
	}
	for _, e := range events {
		if e.From != nil {
			t.Errorf("%s from = %q, want null", e.Subject, *e.From)
		}
	}
}

// TestRecordedValuesAreCopies: the ring holds its own copy, and a snapshot
// hands out its own, so neither caller can edit the other's history.
func TestRecordedValuesAreCopies(t *testing.T) {
	r := New(0)
	doc := observed(colour("GREEN"), verdict("simplex", colour("GREEN"), "source_stale"))
	r.Observe(doc, base)

	// Editing the document after the observation moves nothing: the first
	// observation still says null -> GREEN for both subjects.
	*doc.Overall = "RED"
	*doc.Verdicts[0].Severity = "RED"
	doc.Verdicts[0].Reasons[0] = "rewritten"
	r.Observe(observed(colour("YELLOW"), verdict("simplex", colour("YELLOW"), "source_stale")), base.Add(time.Minute))
	first := r.Snapshot(0, base)
	if len(first.Events) != 4 {
		t.Fatalf("%d events, want 4", len(first.Events))
	}
	oldest := first.Events[len(first.Events)-1]
	if oldest.From != nil || oldest.To == nil || *oldest.To != "GREEN" {
		t.Fatalf("oldest = %+v, want the GREEN the observation saw", oldest)
	}
	if len(oldest.Reasons) != 1 || oldest.Reasons[0] != "source_stale" {
		t.Fatalf("oldest reasons = %v, want the reasons the observation saw", oldest.Reasons)
	}

	// Editing a snapshot moves nothing either.
	newest := &first.Events[0]
	*newest.To = "RED"
	*newest.From = "RED"
	newest.Reasons[0] = "rewritten"
	second := r.Snapshot(0, base)
	if second.Events[0].To == nil || *second.Events[0].To != "YELLOW" {
		t.Fatalf("first snapshot edit changed the ring: to = %v", second.Events[0].To)
	}
	if second.Events[0].From == nil || *second.Events[0].From != "GREEN" {
		t.Fatalf("first snapshot edit changed the ring: from = %v", second.Events[0].From)
	}
	if second.Events[0].Reasons[0] != "source_stale" {
		t.Fatalf("first snapshot edit changed the ring: reasons = %v", second.Events[0].Reasons)
	}
}

// TestCapacityEviction: a full ring drops its oldest event, never its newest.
func TestCapacityEviction(t *testing.T) {
	r := New(2)
	for i, c := range []string{"GREEN", "YELLOW", "RED"} {
		r.Observe(observed(colour(c)), base.Add(time.Duration(i)*time.Minute))
	}
	events := r.Snapshot(0, base).Events
	if len(events) != 2 {
		t.Fatalf("%d events, want the 2 the ring holds", len(events))
	}
	if *events[0].To != "RED" || *events[1].To != "YELLOW" {
		t.Fatalf("held %q then %q, want RED then YELLOW", *events[0].To, *events[1].To)
	}
	for _, e := range events {
		if e.Subject != Overall {
			t.Errorf("subject %q, want overall", e.Subject)
		}
	}
}

// TestWraparoundKeepsNewestFirst: the buffer is a ring, so the event that
// arrives after a wrap leads the document.
func TestWraparoundKeepsNewestFirst(t *testing.T) {
	r := New(3)
	colours := []string{"GREEN", "YELLOW", "RED", "GREEN", "YELLOW"}
	for i, c := range colours {
		r.Observe(observed(colour(c)), base.Add(time.Duration(i)*time.Minute))
	}
	events := r.Snapshot(0, base).Events
	if len(events) != 3 {
		t.Fatalf("%d events, want 3", len(events))
	}
	want := []string{"20:02:00", "20:01:00", "20:00:00"}
	for i, e := range events {
		if e.ObservedAt != "2026-12-13T"+want[i]+"Z" {
			t.Errorf("event %d observed_at = %q, want %s", i, e.ObservedAt, want[i])
		}
	}
	if *events[0].To != "YELLOW" || *events[1].To != "GREEN" || *events[2].To != "RED" {
		t.Fatalf("held %q %q %q, want YELLOW GREEN RED", *events[0].To, *events[1].To, *events[2].To)
	}
}

// TestSnapshotLimit: a positive limit under the buffer length takes the newest
// events; anything else returns everything the ring holds.
func TestSnapshotLimit(t *testing.T) {
	r := New(8)
	for i := 0; i < 4; i++ {
		r.Observe(observed(colour([]string{"GREEN", "YELLOW", "RED", "GREEN"}[i])), base.Add(time.Duration(i)*time.Minute))
	}
	cases := []struct {
		limit int
		want  int
		first string
	}{
		{0, 4, "20:01:00"},
		{-1, 4, "20:01:00"},
		{1, 1, "20:01:00"},
		{3, 3, "20:01:00"},
		{4, 4, "20:01:00"},
		{9, 4, "20:01:00"},
	}
	for _, c := range cases {
		events := r.Snapshot(c.limit, base).Events
		if len(events) != c.want {
			t.Errorf("limit %d: %d events, want %d", c.limit, len(events), c.want)
			continue
		}
		if got := events[0].ObservedAt; got != "2026-12-13T"+c.first+"Z" {
			t.Errorf("limit %d: first observed_at = %q", c.limit, got)
		}
	}
}

// TestSameInstantKeepsTheLatestObservationFirst: a pinned clock makes every
// observation share an instant, and the latest one still leads while one
// observation keeps document order.
func TestSameInstantKeepsTheLatestObservationFirst(t *testing.T) {
	r := New(0)
	r.Observe(observed(colour("GREEN"),
		verdict("simplex", colour("GREEN")),
		verdict("augur", colour("GREEN")),
	), base)
	first := subjects(r.Snapshot(0, base))
	want := []string{Overall, "simplex", "augur"}
	if len(first) != len(want) {
		t.Fatalf("subjects = %v, want %v", first, want)
	}
	for i := range want {
		if first[i] != want[i] {
			t.Fatalf("subjects = %v, want %v", first, want)
		}
	}

	r.Observe(observed(colour("RED"),
		verdict("simplex", colour("YELLOW")),
		verdict("augur", colour("GREEN")),
	), base)
	second := subjects(r.Snapshot(0, base))
	want = []string{Overall, "simplex", Overall, "simplex", "augur"}
	if len(second) != len(want) {
		t.Fatalf("subjects = %v, want %v", second, want)
	}
	for i := range want {
		if second[i] != want[i] {
			t.Fatalf("subjects = %v, want %v (the latest observation first, then document order)", second, want)
		}
	}

	// A third observation at the same instant leads both earlier ones. It
	// changes only the summary's colour, so its block of one event is
	// distinguishable from the earlier blocks of two and three.
	r.Observe(observed(colour("YELLOW"),
		verdict("simplex", colour("YELLOW")),
		verdict("augur", colour("GREEN")),
	), base)
	third := subjects(r.Snapshot(0, base))
	want = []string{Overall, Overall, "simplex", Overall, "simplex", "augur"}
	if len(third) != len(want) {
		t.Fatalf("subjects = %v, want %v", third, want)
	}
	for i := range want {
		if third[i] != want[i] {
			t.Fatalf("subjects = %v, want %v (three observations at one instant, latest first)", third, want)
		}
	}
}

// TestBackwardsClockStillReadsNewestFirst: the document orders by the instant
// observed, so an observation stamped earlier does not lead.
func TestBackwardsClockStillReadsNewestFirst(t *testing.T) {
	r := New(0)
	r.Observe(observed(colour("GREEN")), base.Add(time.Minute))
	r.Observe(observed(colour("RED")), base)
	events := r.Snapshot(0, base).Events
	if len(events) != 2 {
		t.Fatalf("%d events, want 2", len(events))
	}
	if *events[0].To != "GREEN" {
		t.Fatalf("first = %q, want the later observation", *events[0].To)
	}
	if *events[1].To != "RED" {
		t.Fatalf("second = %q, want the earlier observation", *events[1].To)
	}
}

// TestSnapshotStampsTheDocument: generated_at is the caller's clock in UTC and
// RFC 3339, whatever zone it was handed in.
func TestSnapshotStampsTheDocument(t *testing.T) {
	zone := time.FixedZone("elsewhere", -5*60*60)
	now := time.Date(2026, 12, 13, 14, 5, 0, 0, zone)
	got := New(0).Snapshot(0, now)
	if got.GeneratedAt != "2026-12-13T19:05:00Z" {
		t.Fatalf("generated_at = %q, want the UTC instant", got.GeneratedAt)
	}
}

// TestObserveConvertsTheObservationToUTC: an observation in another zone is
// recorded at its UTC instant.
func TestObserveConvertsTheObservationToUTC(t *testing.T) {
	zone := time.FixedZone("elsewhere", -3*60*60)
	r := New(0)
	r.Observe(observed(colour("GREEN")), time.Date(2026, 12, 13, 16, 58, 0, 0, zone))
	events := r.Snapshot(0, base).Events
	if len(events) != 1 || events[0].ObservedAt != "2026-12-13T19:58:00Z" {
		t.Fatalf("observed_at = %+v, want the UTC instant", events)
	}
}

// TestOverallCarriesEveryDistinctReasonOnce: the overall event holds the
// reasons its verdicts published, in document order, once each.
func TestOverallCarriesEveryDistinctReasonOnce(t *testing.T) {
	r := New(0)
	r.Observe(observed(colour("YELLOW"),
		verdict("simplex", colour("GREEN"), "source_stale", "clock_skew"),
		verdict("augur", colour("YELLOW"), "source_stale"),
	), base)
	overall := r.Snapshot(0, base).Events[0]
	want := []string{"source_stale", "clock_skew"}
	if len(overall.Reasons) != len(want) {
		t.Fatalf("overall reasons = %v, want %v", overall.Reasons, want)
	}
	for i := range want {
		if overall.Reasons[i] != want[i] {
			t.Fatalf("overall reasons = %v, want %v", overall.Reasons, want)
		}
	}
}

// TestAllReasonsEmptyIsAList: a summary with no reasons gives an empty list,
// which encodes as [] rather than null.
func TestAllReasonsEmptyIsAList(t *testing.T) {
	if got := allReasons(nil); got == nil {
		t.Fatal("allReasons(nil) is nil, want an empty list")
	}
	body, err := json.Marshal(allReasons([]summary.Verdict{verdict("simplex", colour("GREEN"))}))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(body) != "[]" {
		t.Fatalf("reasons = %s, want []", body)
	}
}

// TestSameColourAndCopy: the two helpers the comparison rests on.
func TestSameColourAndCopy(t *testing.T) {
	cases := []struct {
		a, b *string
		want bool
	}{
		{nil, nil, true},
		{nil, colour("GREEN"), false},
		{colour("GREEN"), nil, false},
		{colour("GREEN"), colour("GREEN"), true},
		{colour("GREEN"), colour("RED"), false},
	}
	for _, c := range cases {
		if got := sameColour(c.a, c.b); got != c.want {
			t.Errorf("sameColour(%v, %v) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
	if copyColour(nil) != nil {
		t.Error("copyColour(nil) is not nil")
	}
	src := colour("RED")
	dup := copyColour(src)
	if dup == src {
		t.Error("copyColour returned the same pointer")
	}
	if *dup != "RED" {
		t.Errorf("copyColour = %q, want RED", *dup)
	}
}

// TestConcurrentObserveAndSnapshot: the ring is safe to read while it is
// written. Run under -race.
func TestConcurrentObserveAndSnapshot(t *testing.T) {
	r := New(16)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			cycle := []string{"GREEN", "YELLOW", "RED"}
			for n := 0; n < 32; n++ {
				r.Observe(observed(colour(cycle[n%len(cycle)]),
					verdict("simplex", colour(cycle[(n+i)%len(cycle)]))), base.Add(time.Duration(n)*time.Second))
			}
		}(i)
	}
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; n < 32; n++ {
				doc := r.Snapshot(4, base)
				if doc.Events == nil {
					t.Error("snapshot events is nil")
					return
				}
				if len(doc.Events) > 4 {
					t.Errorf("snapshot holds %d events, want at most 4", len(doc.Events))
					return
				}
			}
		}()
	}
	wg.Wait()
	if got := len(r.Snapshot(0, base).Events); got > 16 {
		t.Fatalf("%d events, want at most the ring's 16", got)
	}
}

// compileHistorySchema compiles the repository's own history schema, so a
// document this package produces is held to the same contract a consumer reads.
func compileHistorySchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	path := filepath.Join("..", "..", "schema", "vigil.history.v0.schema.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	id, ok := doc.(map[string]any)["$id"].(string)
	if !ok || id == "" {
		t.Fatalf("%s: missing $id", path)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource(id, doc); err != nil {
		t.Fatalf("%s: add resource: %v", path, err)
	}
	sch, err := c.Compile(id)
	if err != nil {
		t.Fatalf("%s: compile: %v", path, err)
	}
	return sch
}

// TestSnapshotSatisfiesTheSchema: every shape an event can take — a first
// colour, a change, a colour that went null, reasons and none — is a valid
// vigil.history/v0 document.
func TestSnapshotSatisfiesTheSchema(t *testing.T) {
	sch := compileHistorySchema(t)
	r := New(0)
	r.Observe(observed(nil, verdict("augur", nil)), base)
	r.Observe(observed(colour("GREEN"),
		verdict("simplex", colour("GREEN"), "source_stale"),
		verdict("augur", colour("GREEN")),
	), base.Add(time.Minute))
	r.Observe(observed(colour("RED"),
		verdict("simplex", colour("RED"), "source_stale", "declaration_drift"),
		verdict("augur", nil, "authority_unavailable"),
	), base.Add(2*time.Minute))
	r.Observe(observed(nil,
		verdict("simplex", nil, "authority_unavailable"),
		verdict("augur", nil, "authority_unavailable"),
	), base.Add(3*time.Minute))

	for _, limit := range []int{0, 1, 3, DefaultCap, DefaultCap + 1} {
		doc := r.Snapshot(limit, base)
		raw, err := json.Marshal(doc)
		if err != nil {
			t.Fatalf("limit %d: marshal: %v", limit, err)
		}
		var decoded any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("limit %d: re-decode: %v", limit, err)
		}
		if err := sch.Validate(decoded); err != nil {
			t.Fatalf("limit %d: %s does not satisfy vigil.history/v0: %v", limit, raw, err)
		}
	}
}

// ExampleRing shows the shape a reader sees: one event per change, newest
// first.
func ExampleRing() {
	r := New(0)
	r.Observe(observed(colour("GREEN")), base)
	r.Observe(observed(colour("RED")), base.Add(time.Minute))
	for _, e := range r.Snapshot(0, base).Events {
		from := "null"
		if e.From != nil {
			from = *e.From
		}
		fmt.Printf("%s %s -> %s\n", e.Subject, from, *e.To)
	}
	// Output:
	// overall GREEN -> RED
	// overall null -> GREEN
}

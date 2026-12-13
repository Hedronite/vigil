// Package history records the colour changes a serving Vigil observes: one
// event each time "overall" or a verdict source changes colour, kept newest
// first in a bounded in-memory ring.
//
// It is pure and stdlib-only. The clock is an argument and nothing is
// persisted, so the same observations give the same document. A colour that
// did not change adds no event: the history answers what changed, not what was
// seen, and a ring of 256 events covers a long outage without growing.
package history

import (
	"cmp"
	"slices"
	"sync"
	"time"

	"github.com/Hedronite/vigil/internal/summary"
)

// Version is the document this package produces.
const Version = "vigil.history/v0"

// DefaultCap is how many events the ring holds. The document refuses more.
const DefaultCap = 256

// Overall is the subject of the summary's own colour.
const Overall = "overall"

// Event is one colour change. From is null on the first observation of a
// subject. Reasons are the ones the subject's verdict published at that moment.
type Event struct {
	ObservedAt  string   `json:"observed_at"`
	GeneratedAt string   `json:"generated_at"`
	Subject     string   `json:"subject"`
	From        *string  `json:"from"`
	To          *string  `json:"to"`
	Reasons     []string `json:"reasons"`
}

// Document is vigil.history/v0.
type Document struct {
	APIVersion  string  `json:"apiVersion"`
	GeneratedAt string  `json:"generated_at"`
	Events      []Event `json:"events"`
}

// record is one stored event with what Snapshot orders it by: the instant it
// was observed at, the observation that recorded it, and its place in that
// observation's document order.
type record struct {
	at    time.Time
	obs   uint64
	seq   uint64
	event Event
}

// Ring is the bounded buffer of events. Its zero value is not ready: use New.
// Every method is safe for concurrent use.
type Ring struct {
	mu     sync.Mutex
	events []record
	start  int
	count  int
	obs    uint64
	seq    uint64
	last   map[string]*string
}

// New returns a ring holding at most size events. Zero or less uses DefaultCap,
// so a caller that does not choose still gets a bounded ring.
func New(size int) *Ring {
	if size <= 0 {
		size = DefaultCap
	}
	return &Ring{events: make([]record, size), last: make(map[string]*string)}
}

// Observe records the colour changes in doc as seen at observedAt. A nil
// document is ignored. The summary's own colour is compared before its
// verdicts, so one observation reads in document order.
func (r *Ring) Observe(doc *summary.Document, observedAt time.Time) {
	if doc == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	at := observedAt.UTC()
	r.compare(Overall, doc.Overall, doc, at, allReasons(doc.Verdicts))
	for i := range doc.Verdicts {
		v := &doc.Verdicts[i]
		r.compare(v.Source, v.Severity, doc, at, v.Reasons)
	}
	r.obs++
}

// compare records one subject's colour when it differs from the last one seen.
// A subject with no colour on its first observation has not changed, so it
// records nothing until it has one.
func (r *Ring) compare(subject string, to *string, doc *summary.Document, at time.Time, why []string) {
	last, seen := r.last[subject]
	if seen && sameColour(last, to) {
		return
	}
	r.last[subject] = copyColour(to)
	if !seen && to == nil {
		return
	}
	r.add(record{
		at:  at,
		obs: r.obs,
		seq: r.seq,
		event: Event{
			ObservedAt:  at.Format(time.RFC3339),
			GeneratedAt: doc.GeneratedAt,
			Subject:     subject,
			From:        copyColour(last),
			To:          copyColour(to),
			Reasons:     append([]string{}, why...),
		},
	})
	r.seq++
}

// add writes one record, overwriting the oldest once the buffer is full.
func (r *Ring) add(rec record) {
	size := len(r.events)
	if r.count < size {
		r.events[(r.start+r.count)%size] = rec
		r.count++
		return
	}
	r.events[r.start] = rec
	r.start = (r.start + 1) % size
}

// Snapshot returns the buffered events newest first, at most limit of them. A
// zero or negative limit, or one at least the buffer's length, returns every
// buffered event. now stamps the document's generated_at.
//
// Newest first means the latest observed_at leads. Events observed at the same
// instant keep the latest observation first, and within one observation they
// keep document order, so its overall event leads its verdicts.
func (r *Ring) Snapshot(limit int, now time.Time) Document {
	r.mu.Lock()
	defer r.mu.Unlock()
	recs := make([]record, 0, r.count)
	for i := 0; i < r.count; i++ {
		recs = append(recs, r.events[(r.start+i)%len(r.events)])
	}
	slices.SortStableFunc(recs, func(a, b record) int {
		if c := b.at.Compare(a.at); c != 0 {
			return c
		}
		if c := cmp.Compare(b.obs, a.obs); c != 0 {
			return c
		}
		return cmp.Compare(a.seq, b.seq)
	})
	keep := len(recs)
	if limit > 0 {
		keep = min(limit, keep)
	}
	recs = recs[:keep]
	events := make([]Event, 0, len(recs))
	for i := range recs {
		event := recs[i].event
		event.From = copyColour(event.From)
		event.To = copyColour(event.To)
		event.Reasons = append([]string{}, event.Reasons...)
		events = append(events, event)
	}
	return Document{
		APIVersion:  Version,
		GeneratedAt: now.UTC().Format(time.RFC3339),
		Events:      events,
	}
}

// allReasons is every reason the verdicts published, in document order and
// once each, so the overall event carries the facts that coloured it.
func allReasons(verdicts []summary.Verdict) []string {
	out := make([]string, 0, len(verdicts))
	for _, v := range verdicts {
		for _, reason := range v.Reasons {
			if !slices.Contains(out, reason) {
				out = append(out, reason)
			}
		}
	}
	return out
}

// sameColour reports whether two colours are the same, null included.
func sameColour(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// copyColour returns a pointer the caller cannot reach through the document it
// came from, so a later edit to one leaves the other alone.
func copyColour(colour *string) *string {
	if colour == nil {
		return nil
	}
	out := *colour
	return &out
}

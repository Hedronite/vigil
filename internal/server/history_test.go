package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/history"
	"github.com/Hedronite/vigil/internal/signals"
	"github.com/Hedronite/vigil/internal/simplexdoc"
	"github.com/Hedronite/vigil/internal/summary"
)

// historyStart is the instant the history tests observe at first.
var historyStart = time.Date(2026, 12, 13, 19, 58, 0, 0, time.UTC)

// historyRig is one listener whose summary the test drives: it sets what the
// next build says and at which instant, then calls one route. The handler is
// built once so the ring lives across requests, which is what a serving Vigil
// does.
type historyRig struct {
	t    *testing.T
	h    http.Handler
	ring *history.Ring
	doc  *summary.Document
	now  time.Time
}

func newHistoryRig(t *testing.T) *historyRig {
	t.Helper()
	rig := &historyRig{t: t, ring: history.New(0), now: historyStart}
	opts := Options{
		ReadToken:   tokenHash(t, "read"),
		SignalToken: tokenHash(t, "sig"),
		Signals:     signals.NewStore(),
		Limiter:     &signals.Limiter{},
		History:     rig.ring,
		Now:         func() time.Time { return rig.now },
		Build: func(_ context.Context, _ time.Time) (*summary.Document, error) {
			return rig.doc, nil
		},
	}
	rig.h = routes(opts)
	return rig
}

// setNext makes the next build answer with this document, stamped at now.
func (r *historyRig) setNext(now time.Time, overall *string, verdicts ...summary.Verdict) {
	r.now = now
	r.doc = &summary.Document{
		APIVersion:  summary.Version,
		GeneratedAt: now.Format(time.RFC3339),
		Overall:     overall,
		Verdicts:    verdicts,
		Hosts:       []simplexdoc.Host{{ID: "lab", Severity: "GREEN", Source: "simplex"}},
		Sources:     []summary.Source{{ID: "simplex", Kind: "simplex", State: "ok"}},
	}
}

// call sends one request with the read token unless credential says otherwise.
func (r *historyRig) call(method, path, credential string) *httptest.ResponseRecorder {
	r.t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), method, path, nil)
	if credential != "" {
		req.Header.Set("Authorization", "Bearer "+credential)
	}
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req)
	return rec
}

// get sends one authenticated GET.
func (r *historyRig) get(path string) *httptest.ResponseRecorder {
	r.t.Helper()
	return r.call(http.MethodGet, path, "read")
}

// events decodes the history document a route answered with.
func events(t *testing.T, rec *httptest.ResponseRecorder) history.Document {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("history = %d %q, want 200", rec.Code, rec.Body.String())
	}
	var doc history.Document
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("decode history: %v", err)
	}
	if doc.APIVersion != history.Version {
		t.Fatalf("apiVersion = %q, want %q", doc.APIVersion, history.Version)
	}
	return doc
}

// verdictOf builds one verdict row for the rig's documents.
func verdictOf(source string, severity *string, reasons ...string) summary.Verdict {
	at := historyStart.Format(time.RFC3339)
	return summary.Verdict{
		Source: source, State: "ok", Severity: severity,
		Reasons: append([]string{}, reasons...), ObservedAt: &at,
	}
}

// word returns a pointer to a colour word.
func word(s string) *string { return &s }

// TestEveryReadRouteObserves: each of the four document routes builds through
// the one helper, so the history records what all of them saw, in the order
// they saw it, and no route is a second path that builds without recording.
func TestEveryReadRouteObserves(t *testing.T) {
	rig := newHistoryRig(t)
	type step struct {
		path     string
		overall  *string
		simplex  *string
		augur    *string
		wantBody string
	}
	steps := []step{
		{"/v0/summary", word("GREEN"), word("GREEN"), word("GREEN"), `"overall":"GREEN"`},
		{"/v0/hosts", word("YELLOW"), word("GREEN"), word("YELLOW"), `"id":"lab"`},
		{"/v0/hosts/lab", word("RED"), word("YELLOW"), word("YELLOW"), `"severity":"GREEN"`},
		{"/v0/sources", word("GREEN"), word("GREEN"), word("GREEN"), `"id":"simplex"`},
	}
	for i, s := range steps {
		rig.setNext(historyStart.Add(time.Duration(i)*time.Minute), s.overall,
			verdictOf("simplex", s.simplex), verdictOf("augur", s.augur))
		rec := rig.get(s.path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %q, want 200", s.path, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), s.wantBody) {
			t.Fatalf("%s = %q, want it to carry %s", s.path, rec.Body.String(), s.wantBody)
		}
	}

	doc := events(t, rig.get("/v0/history"))
	// First observation: three subjects from null. Then two changes, then two,
	// then three back to GREEN.
	if len(doc.Events) != 10 {
		t.Fatalf("%d events, want 10: %+v", len(doc.Events), doc.Events)
	}
	want := []string{"overall", "simplex", "augur", "overall", "simplex", "overall", "augur", "overall", "simplex", "augur"}
	for i, e := range doc.Events {
		if e.Subject != want[i] {
			t.Errorf("event %d subject = %q, want %q (newest first, document order within an instant)", i, e.Subject, want[i])
		}
	}
	// The oldest instant is the first observation, and it opens every subject
	// from null.
	oldest := doc.Events[len(doc.Events)-1]
	if oldest.ObservedAt != historyStart.Format(time.RFC3339) {
		t.Errorf("oldest observed_at = %q, want the first instant", oldest.ObservedAt)
	}
	if oldest.From != nil {
		t.Errorf("oldest from = %q, want null", *oldest.From)
	}
	// The newest instant is the sources route, which saw GREEN again.
	newest := doc.Events[0]
	if newest.To == nil || *newest.To != "GREEN" || newest.From == nil || *newest.From != "RED" {
		t.Fatalf("newest = %v -> %v, want RED -> GREEN", newest.From, newest.To)
	}
	if newest.ObservedAt != historyStart.Add(3*time.Minute).Format(time.RFC3339) {
		t.Errorf("newest observed_at = %q, want the last instant", newest.ObservedAt)
	}
}

// TestUnchangedColourAddsNoEvent: observing the same colours twice leaves the
// history where it was.
func TestUnchangedColourAddsNoEvent(t *testing.T) {
	rig := newHistoryRig(t)
	rig.setNext(historyStart, word("GREEN"), verdictOf("simplex", word("GREEN")))
	for i := 0; i < 2; i++ {
		if rec := rig.get("/v0/summary"); rec.Code != http.StatusOK {
			t.Fatalf("summary = %d", rec.Code)
		}
		rig.now = historyStart.Add(time.Duration(i+1) * time.Minute)
	}
	doc := events(t, rig.get("/v0/history"))
	if len(doc.Events) != 2 {
		t.Fatalf("%d events, want the 2 of the first observation", len(doc.Events))
	}
}

// TestHistoryReadIsNotAnObservation: reading the history twice returns the same
// events and adds none.
func TestHistoryReadIsNotAnObservation(t *testing.T) {
	rig := newHistoryRig(t)
	rig.setNext(historyStart, word("GREEN"), verdictOf("simplex", word("GREEN")))
	rig.get("/v0/summary")
	first := events(t, rig.get("/v0/history"))
	second := events(t, rig.get("/v0/history"))
	if len(first.Events) != len(second.Events) {
		t.Fatalf("history read changed the history: %d then %d events", len(first.Events), len(second.Events))
	}
	if first.GeneratedAt == "" {
		t.Error("history has no generated_at")
	}
	for i := range first.Events {
		if first.Events[i].Subject != second.Events[i].Subject {
			t.Fatalf("event %d moved between reads", i)
		}
	}
}

// TestHistoryLimitQuery: a limit takes the newest events, an oversize one is
// clamped, and anything that is not a positive integer is bad_request.
func TestHistoryLimitQuery(t *testing.T) {
	rig := newHistoryRig(t)
	rig.setNext(historyStart, word("GREEN"), verdictOf("simplex", word("GREEN")))
	rig.get("/v0/summary")
	rig.setNext(historyStart.Add(time.Minute), word("RED"), verdictOf("simplex", word("YELLOW")))
	rig.get("/v0/summary")
	all := events(t, rig.get("/v0/history"))
	if len(all.Events) != 4 {
		t.Fatalf("%d events, want 4", len(all.Events))
	}

	for _, limit := range []string{"1", "2", "999", "256"} {
		rec := rig.get("/v0/history?limit=" + limit)
		doc := events(t, rec)
		want := len(all.Events)
		switch limit {
		case "1":
			want = 1
		case "2":
			want = 2
		}
		if len(doc.Events) != want {
			t.Errorf("limit %s: %d events, want %d", limit, len(doc.Events), want)
			continue
		}
		if doc.Events[0].Subject != all.Events[0].Subject {
			t.Errorf("limit %s: first event = %q, want the newest %q", limit, doc.Events[0].Subject, all.Events[0].Subject)
		}
	}

	for _, bad := range []string{"0", "-3", "abc", "1.5", "", "99999999999999999999999999"} {
		if bad == "" {
			continue // an empty value is the same request as no limit
		}
		rec := rig.get("/v0/history?limit=" + bad)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("limit %q: %d %q, want 400", bad, rec.Code, rec.Body.String())
			continue
		}
		if !strings.Contains(rec.Body.String(), `"code":"bad_request"`) {
			t.Errorf("limit %q: %q, want the standard bad_request body", bad, rec.Body.String())
		}
	}
	// The empty value is the absent one: the whole history, not an error.
	if rec := rig.get("/v0/history?limit="); rec.Code != http.StatusOK {
		t.Fatalf("an empty limit = %d %q, want 200", rec.Code, rec.Body.String())
	}
}

// TestHistoryLimitParsing pins the clamp and the refusal at the seam.
func TestHistoryLimitParsing(t *testing.T) {
	cases := []struct {
		raw   string
		limit int
		ok    bool
	}{
		{"", 0, true},
		{"1", 1, true},
		{"256", 256, true},
		{"257", 256, true},
		{"100000", 256, true},
		{"0", 0, false},
		{"-1", 0, false},
		{"-256", 0, false},
		{"one", 0, false},
		{"1.0", 0, false},
		{" 1", 0, false},
	}
	for _, c := range cases {
		limit, ok := historyLimit(c.raw)
		if ok != c.ok || limit != c.limit {
			t.Errorf("historyLimit(%q) = %d, %v; want %d, %v", c.raw, limit, ok, c.limit, c.ok)
		}
	}
}

// TestHistoryUnauthorizedIsTheSame401: no credential and a wrong one get the
// byte-identical 401 with no WWW-Authenticate header, exactly as /v0/summary
// does.
func TestHistoryUnauthorizedIsTheSame401(t *testing.T) {
	rig := newHistoryRig(t)
	rig.setNext(historyStart, word("GREEN"), verdictOf("simplex", word("GREEN")))
	ref := rig.call(http.MethodGet, "/v0/summary", "")
	if ref.Code != http.StatusUnauthorized || ref.Body.String() != UnauthorizedBody {
		t.Fatalf("summary baseline: %d %q", ref.Code, ref.Body.String())
	}
	if _, ok := ref.Header()["Www-Authenticate"]; ok {
		t.Fatal("the 401 carries a WWW-Authenticate header")
	}
	for _, credential := range []string{"", "wrong", "sig"} {
		got := rig.call(http.MethodGet, "/v0/history", credential)
		if got.Code != ref.Code || got.Body.String() != ref.Body.String() {
			t.Errorf("credential %q: %d %q, want the byte-identical %d %q", credential, got.Code, got.Body.String(), ref.Code, ref.Body.String())
		}
		if _, ok := got.Header()["Www-Authenticate"]; ok {
			t.Errorf("credential %q: the 401 carries a WWW-Authenticate header", credential)
		}
	}
	// An unauthenticated history read is not an observation either.
	if doc := events(t, rig.get("/v0/history")); len(doc.Events) != 0 {
		t.Fatalf("%d events after unauthenticated reads, want 0", len(doc.Events))
	}
}

// TestHistoryMethodMatchesSummary: a method that is not GET answers the same
// 405 as /v0/summary, with the same body.
func TestHistoryMethodMatchesSummary(t *testing.T) {
	rig := newHistoryRig(t)
	rig.setNext(historyStart, word("GREEN"), verdictOf("simplex", word("GREEN")))
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		want := rig.call(method, "/v0/summary", "read")
		got := rig.call(method, "/v0/history", "read")
		if got.Code != http.StatusMethodNotAllowed || got.Code != want.Code || got.Body.String() != want.Body.String() {
			t.Errorf("%s history = %d %q, want the summary's %d %q", method, got.Code, got.Body.String(), want.Code, want.Body.String())
		}
	}
}

// TestSummaryBytesAreTheDocument: the summary route still answers the document
// alone, newline-terminated, so the history wiring moved no byte.
func TestSummaryBytesAreTheDocument(t *testing.T) {
	rig := newHistoryRig(t)
	rig.setNext(historyStart, word("GREEN"), verdictOf("simplex", word("GREEN")))
	rec := rig.get("/v0/summary")
	if rec.Code != http.StatusOK {
		t.Fatalf("summary = %d", rec.Code)
	}
	want, err := json.Marshal(rig.doc)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if got := rec.Body.String(); got != string(want)+"\n" {
		t.Fatalf("summary = %q, want the document bytes %q", got, string(want)+"\n")
	}
	if rig.doc.GeneratedAt != historyStart.Format(time.RFC3339) {
		t.Fatalf("generated_at = %q, want the injected clock", rig.doc.GeneratedAt)
	}
}

// failingRig is a listener whose build fails, which each document route has to
// answer 500 for without recording an observation.
func failingRig(t *testing.T) *historyRig {
	t.Helper()
	boom := errors.New("build failed")
	ring := history.New(0)
	rig := &historyRig{t: t, ring: ring, now: historyStart}
	opts := Options{
		ReadToken:   tokenHash(t, "read"),
		SignalToken: tokenHash(t, "sig"),
		Signals:     signals.NewStore(),
		Limiter:     &signals.Limiter{},
		History:     ring,
		Now:         func() time.Time { return rig.now },
		Build: func(context.Context, time.Time) (*summary.Document, error) {
			return nil, boom
		},
	}
	rig.h = routes(opts)
	return rig
}

// TestBuildFailureIsInternalAndRecordsNothing: every document route answers the
// same 500 internal, and a failed build is not an observation.
func TestBuildFailureIsInternalAndRecordsNothing(t *testing.T) {
	rig := failingRig(t)
	for _, path := range []string{"/v0/summary", "/v0/hosts", "/v0/hosts/lab", "/v0/sources"} {
		rec := rig.get(path)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("%s = %d %q, want 500", path, rec.Code, rec.Body.String())
			continue
		}
		if !strings.Contains(rec.Body.String(), `"code":"internal"`) {
			t.Errorf("%s = %q, want the standard internal body", path, rec.Body.String())
		}
	}
	if doc := events(t, rig.get("/v0/history")); len(doc.Events) != 0 {
		t.Fatalf("%d events after failed builds, want 0", len(doc.Events))
	}
	// The history route does not build, so it answers even while builds fail.
	if rec := rig.get("/v0/history"); rec.Code != http.StatusOK {
		t.Fatalf("history = %d %q, want 200", rec.Code, rec.Body.String())
	}
}

// TestHostByIDMissingIsNotFound: the host route still answers not_found for a
// host the document does not carry, and records the observation it made.
func TestHostByIDMissingIsNotFound(t *testing.T) {
	rig := newHistoryRig(t)
	rig.setNext(historyStart, word("GREEN"), verdictOf("simplex", word("GREEN")))
	rec := rig.get("/v0/hosts/missing")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"not_found"`) {
		t.Fatalf("missing host = %d %q, want 404 not_found", rec.Code, rec.Body.String())
	}
	if doc := events(t, rig.get("/v0/history")); len(doc.Events) != 2 {
		t.Fatalf("%d events, want 2: a 404 host lookup is still an observation", len(doc.Events))
	}
}

// TestRingIsDefaultedWhenUnset: Options without a ring still answers
// /v0/history, and each route call builds a usable listener.
func TestRingIsDefaultedWhenUnset(t *testing.T) {
	opts := cubitPushOpts(t)
	opts.Build = staticDoc(t)
	handler := routes(opts)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v0/history", nil)
	req.Header.Set("Authorization", "Bearer read")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("history with no configured ring = %d %q, want 200", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"events":[]`) {
		t.Fatalf("history = %q, want an empty list before any observation", rec.Body.String())
	}
}

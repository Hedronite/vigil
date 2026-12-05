package feed

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestTheIntervalHasAFloorAndACeiling(t *testing.T) {
	if DefaultInterval != 30*time.Second || Floor != 10*time.Second || Ceiling != 10*time.Minute {
		t.Fatalf("default %v, floor %v, ceiling %v", DefaultInterval, Floor, Ceiling)
	}
	for _, tc := range []struct {
		interval time.Duration
		ok       bool
	}{
		{-time.Second, false}, {0, false}, {Floor - time.Nanosecond, false},
		{Floor, true}, {time.Minute, true}, {Ceiling, true},
		{Ceiling + time.Nanosecond, false}, {time.Hour, false}, {math.MaxInt64, false},
	} {
		opts := options(t, "http://127.0.0.1:1", newClock())
		opts.Interval = tc.interval
		_, err := Open(opts)
		if got := err == nil; got != tc.ok {
			t.Errorf("interval %v: err = %v", tc.interval, err)
		}
		if err != nil && !errors.Is(err, ErrInterval) {
			t.Errorf("interval %v: err = %v, want ErrInterval", tc.interval, err)
		}
	}
}

// step moves the clock and says whether the call fetched.
type step struct {
	after   time.Duration
	refresh bool
	fetched bool
}

func TestPollAndRefreshTimes(t *testing.T) {
	const tick = time.Nanosecond
	for _, tc := range []struct {
		name     string
		interval time.Duration
		steps    []step
	}{
		{"a poll waits for the interval", DefaultInterval, []step{
			{0, false, false},
			{DefaultInterval - tick, false, false},
			{tick, false, true},
			{DefaultInterval - tick, false, false},
			{tick, false, true},
		}},
		{"a refresh waits for the floor", DefaultInterval, []step{
			{0, true, false},
			{Floor - tick, true, false},
			{tick, true, true},
			{0, true, false},
			{Floor, true, true},
		}},
		{"a refresh restarts the interval", DefaultInterval, []step{
			{Floor, true, true},
			{DefaultInterval - tick, false, false},
			{tick, false, true},
		}},
		{"a refused call changes nothing", DefaultInterval, []step{
			{Floor - tick, true, false},
			{tick, true, true},
		}},
		{"at the floor interval", Floor, []step{
			{Floor - tick, false, false},
			{tick, false, true},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clk := newStub(t), newClock()
			opts := options(t, s.srv.URL, clk)
			opts.Interval = tc.interval
			f := open(t, opts)
			if !f.Refresh(t.Context()) {
				t.Fatal("the first call did not fetch")
			}
			runSteps(t, f, s, clk, tc.steps)
		})
	}
}

func runSteps(t *testing.T, f *Feed, s *stub, clk *clock, steps []step) {
	t.Helper()
	for i, st := range steps {
		clk.advance(st.after)
		before := len(s.requests())
		call := f.Poll
		if st.refresh {
			call = f.Refresh
		}
		if got := call(t.Context()); got != st.fetched {
			t.Errorf("step %d: fetched = %v, want %v", i, got, st.fetched)
		}
		want := 0
		if st.fetched {
			want = 2
		}
		if n := len(s.requests()) - before; n != want {
			t.Errorf("step %d: %d requests, want %d", i, n, want)
		}
	}
}

// held is a listener that keeps every request until released, and counts the
// most it held at once.
type held struct {
	entered, release chan struct{}
	now, peak, total atomic.Int32
}

func (h *held) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.total.Add(1)
	n := h.now.Add(1)
	defer h.now.Add(-1)
	if n > h.peak.Load() {
		h.peak.Store(n)
	}
	select {
	case h.entered <- struct{}{}:
	case <-r.Context().Done():
	}
	select {
	case <-h.release:
	case <-r.Context().Done():
	}
	w.WriteHeader(http.StatusServiceUnavailable)
}

// TestOneFetchIsInFlightAtATime: while one runs, neither a due poll nor a
// refresh starts another, and its two requests do not overlap. The guard
// bounds every wait, so a lock that does not hold fails here at once and not
// at the test binary's timeout.
func TestOneFetchIsInFlightAtATime(t *testing.T) {
	h := &held{entered: make(chan struct{}), release: make(chan struct{})}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	clk := newClock()
	f := open(t, options(t, srv.URL, clk))
	if f.Snapshot().Fetching {
		t.Error("fetching before any call")
	}
	guard, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	t.Cleanup(cancel)
	done := make(chan bool, 1)
	go func() { done <- f.Poll(guard) }()
	await(t, guard, h.entered, "the first request")
	clk.advance(time.Hour)
	second := make(chan bool, 1)
	go func() { second <- f.Poll(guard) || f.Refresh(guard) }()
	select {
	case ran := <-second:
		if ran {
			t.Error("a second fetch started while one was running")
		}
	case <-h.entered:
		t.Fatal("a second request reached the listener while one was in flight")
	case <-guard.Done():
		t.Fatal("the second call did not return")
	}
	if !f.Snapshot().Fetching {
		t.Error("not shown as fetching")
	}
	release(t, guard, h.release)
	await(t, guard, h.entered, "the signals request")
	release(t, guard, h.release)
	if !await(t, guard, done, "the end of the fetch") {
		t.Error("the running fetch reports it did not fetch")
	}
	if f.Snapshot().Fetching {
		t.Error("still shown as fetching")
	}
	if h.peak.Load() != 1 || h.total.Load() != 2 {
		t.Errorf("peak %d, total %d; want 1 and 2", h.peak.Load(), h.total.Load())
	}
}

// await receives from ch, or fails the test when the guard ends first.
func await[T any](t *testing.T, guard context.Context, ch <-chan T, what string) (got T) {
	t.Helper()
	select {
	case got = <-ch:
	case <-guard.Done():
		t.Fatalf("no sign of %s", what)
	}
	return got
}

func release(t *testing.T, guard context.Context, ch chan<- struct{}) {
	t.Helper()
	select {
	case ch <- struct{}{}:
	case <-guard.Done():
		t.Fatal("no request waits to be released")
	}
}

// TestStaleAtTwiceTheInterval: a success is current until it is older than
// twice the interval, for each part by its own time.
func TestStaleAtTwiceTheInterval(t *testing.T) {
	for _, interval := range []time.Duration{Floor, DefaultInterval, Ceiling} {
		s, clk := newStub(t), newClock()
		opts := options(t, s.srv.URL, clk)
		opts.Interval = interval
		f := open(t, opts)
		f.Poll(t.Context())
		clk.advance(2 * interval)
		snap := f.Snapshot()
		if snap.Summary.Stale || snap.Signals.Stale || snap.Summary.Age != 2*interval {
			t.Errorf("interval %v: at twice the interval: %+v %+v", interval, snap.Summary, snap.Signals)
		}
		clk.advance(time.Nanosecond)
		snap = f.Snapshot()
		if !snap.Summary.Stale || !snap.Signals.Stale {
			t.Errorf("interval %v: past twice the interval, not stale", interval)
		}
	}
}

// TestFailuresDoNotKeepADocumentCurrent: only a success moves its time.
func TestFailuresDoNotKeepADocumentCurrent(t *testing.T) {
	s, clk, f := polled(t)
	s.set(summaryPath, http.StatusBadGateway, "")
	for range 2 {
		clk.advance(DefaultInterval)
		f.Poll(t.Context())
	}
	if f.Snapshot().Summary.Stale {
		t.Error("stale at exactly twice the interval")
	}
	clk.advance(DefaultInterval)
	f.Poll(t.Context())
	snap := f.Snapshot()
	if !snap.Summary.Stale || snap.Signals.Stale {
		t.Errorf("summary stale %v, signals stale %v; want true, false", snap.Summary.Stale, snap.Signals.Stale)
	}
	s.set(summaryPath, http.StatusOK, maximal(t))
	clk.advance(DefaultInterval)
	f.Poll(t.Context())
	if f.Snapshot().Summary.Stale {
		t.Error("a new success is still stale")
	}
}

// TestTheDefaultClockIsTheSystemClock: with no clock injected a fetch is
// stamped with the current time.
func TestTheDefaultClockIsTheSystemClock(t *testing.T) {
	s := newStub(t)
	opts := options(t, s.srv.URL, newClock())
	opts.Now = nil
	f := open(t, opts)
	before := time.Now()
	f.Poll(t.Context())
	at := f.Snapshot().Summary.At
	if at.Before(before) || at.After(time.Now()) {
		t.Errorf("At = %v", at)
	}
}

// TestAgeTakesTheLongerOfTheTwoClocks: the monotonic clock stops while a
// machine sleeps and the wall clock can be set back, so neither alone may say
// how old an answer is.
func TestAgeTakesTheLongerOfTheTwoClocks(t *testing.T) {
	for _, tc := range []struct{ monotonic, wall, want time.Duration }{
		{time.Second, time.Hour, time.Hour},
		{time.Hour, -time.Hour, time.Hour},
		{time.Minute, time.Minute, time.Minute},
	} {
		if got := longer(tc.monotonic, tc.wall); got != tc.want {
			t.Errorf("longer(%v, %v) = %v, want %v", tc.monotonic, tc.wall, got, tc.want)
		}
	}
	then := time.Now()
	if got := since(then, then.Add(time.Minute)); got != time.Minute {
		t.Errorf("since = %v", got)
	}
}

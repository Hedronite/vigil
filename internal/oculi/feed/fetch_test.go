package feed

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/httpx"
	"github.com/Hedronite/vigil/internal/reasons"
)

func TestOnlyTheTwoRoutesAreReadAndTheTokenIsOnlyAHeader(t *testing.T) {
	s, clk, f := polled(t)
	clk.advance(DefaultInterval)
	f.Poll(t.Context())
	want := []seen{
		{http.MethodGet, "/v0/summary", "Bearer " + secret},
		{http.MethodGet, "/v0/signals", "Bearer " + secret},
	}
	got := s.requests()
	if len(got) != 4 {
		t.Fatalf("requests = %d, want 4: %+v", len(got), got)
	}
	for i, r := range got {
		if r != want[i%2] {
			t.Errorf("request %d = %+v, want %+v", i, r, want[i%2])
		}
	}
}

func TestAGoodAnswerIsHeld(t *testing.T) {
	_, clk, f := polled(t)
	snap := f.Snapshot()
	doc := snap.Summary.Value
	if doc == nil || snap.Summary.Failure != nil || !snap.Summary.At.Equal(clk.now()) {
		t.Fatalf("summary = %+v", snap.Summary)
	}
	if doc.Overall == nil || *doc.Overall != "YELLOW" || len(doc.Verdicts) != 2 || len(doc.Hosts) != 1 || len(doc.Sources) != 3 {
		t.Errorf("document = %+v", doc)
	}
	if doc.Cubit == nil || len(doc.Cubit.Hosts) != 2 || doc.Cubit.Hosts[1].Disk.Roots[0].Bytes != 4096 {
		t.Errorf("cubit = %+v", doc.Cubit)
	}
	if snap.Signals.Value == nil || len(snap.Signals.Value) != 0 || snap.Signals.Failure != nil {
		t.Errorf("signals = %+v", snap.Signals)
	}
}

// failing is each way a fetch fails, as the stub can serve it.
func failing() []struct {
	name   string
	status int
	body   string
	want   Failure
} {
	return []struct {
		name   string
		status int
		body   string
		want   Failure
	}{
		{"unauthorized", http.StatusUnauthorized, `{"error":"unauthorized"}`, Failure{reasons.HTTPStatus, 401}},
		{"server error", http.StatusInternalServerError, "", Failure{reasons.HTTPStatus, 500}},
		{"redirect", http.StatusFound, "", Failure{reasons.RedirectRefused, 302}},
		{"over the cap", http.StatusOK, strings.Repeat(" ", int(httpx.HardMaxBody)+1), Failure{Reason: reasons.BodyCap}},
		{"not JSON", http.StatusOK, "<html>sign in</html>", Failure{Reason: BadDocument}},
		{"empty", http.StatusOK, "", Failure{Reason: BadDocument}},
	}
}

// TestEveryFailureHasAReasonAndKeepsTheLastGoodAnswer covers the status, cap
// and body reasons on both routes.
func TestEveryFailureHasAReasonAndKeepsTheLastGoodAnswer(t *testing.T) {
	for _, tc := range failing() {
		for _, path := range []string{summaryPath, signalsPath} {
			t.Run(tc.name+" "+path, func(t *testing.T) {
				s, clk, f := polled(t)
				good, at := f.Snapshot().Summary.Value, clk.now()
				s.set(path, tc.status, tc.body)
				clk.advance(DefaultInterval)
				f.Poll(t.Context())
				snap := f.Snapshot()
				failed, kept := snap.Summary.Failure, snap.Signals.Failure
				if path == signalsPath {
					failed, kept = kept, failed
				}
				want := tc.want
				if path == signalsPath && want.Reason == BadDocument {
					want.Reason = SignalsDecode
				}
				if failed == nil || *failed != want {
					t.Errorf("failure = %+v, want %+v", failed, want)
				}
				if kept != nil {
					t.Errorf("the other route failed too: %+v", kept)
				}
				if path == summaryPath && (snap.Summary.Value != good || !snap.Summary.At.Equal(at) || snap.Summary.Age != DefaultInterval) {
					t.Errorf("the last good document was not kept with its time: %+v", snap.Summary)
				}
				if path == signalsPath && (snap.Signals.Value == nil || !snap.Signals.At.Equal(at)) {
					t.Errorf("the last good signals were not kept with their time: %+v", snap.Signals)
				}
			})
		}
	}
}

func TestARefusedConnectionAndATimeoutHaveReasons(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	stalled := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	t.Cleanup(stalled.Close)
	for _, tc := range []struct{ name, base, reason string }{
		{"refused", closed.URL, reasons.Unreachable},
		{"timeout", stalled.URL, reasons.Timeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := options(t, tc.base, newClock())
			opts.Timeout = 50 * time.Millisecond
			f := open(t, opts)
			f.Poll(t.Context())
			snap := f.Snapshot()
			for _, failure := range []*Failure{snap.Summary.Failure, snap.Signals.Failure} {
				if failure == nil || *failure != (Failure{Reason: tc.reason}) {
					t.Errorf("failure = %+v, want %s", failure, tc.reason)
				}
			}
			if snap.Summary.Value != nil || !snap.Summary.At.IsZero() || snap.Summary.Stale || snap.Summary.Age != 0 {
				t.Errorf("never fetched, yet summary = %+v", snap.Summary)
			}
		})
	}
}

func TestASuccessClearsTheFailure(t *testing.T) {
	s, clk, f := polled(t)
	s.set(summaryPath, http.StatusBadGateway, "")
	clk.advance(DefaultInterval)
	f.Poll(t.Context())
	s.set(summaryPath, http.StatusOK, maximal(t))
	clk.advance(DefaultInterval)
	f.Poll(t.Context())
	snap := f.Snapshot()
	if snap.Summary.Failure != nil || snap.Summary.Age != 0 || !snap.Summary.At.Equal(clk.now()) {
		t.Errorf("summary = %+v", snap.Summary)
	}
}

// TestTheSnapshotsFailureIsACopy: a caller cannot rewrite what the feed holds.
func TestTheSnapshotsFailureIsACopy(t *testing.T) {
	s, clk, f := polled(t)
	s.set(summaryPath, http.StatusBadGateway, "")
	clk.advance(DefaultInterval)
	f.Poll(t.Context())
	f.Snapshot().Summary.Failure.Reason = "changed"
	if got := f.Snapshot().Summary.Failure.Reason; got != reasons.HTTPStatus {
		t.Errorf("reason = %q", got)
	}
}

func TestFailureText(t *testing.T) {
	for want, f := range map[string]Failure{
		"http_status " + strconv.Itoa(401): {reasons.HTTPStatus, 401},
		"redirect_refused 302":             {reasons.RedirectRefused, 302},
		"timeout":                          {Reason: reasons.Timeout},
	} {
		if got := f.String(); got != want {
			t.Errorf("String() = %q, want %q", got, want)
		}
	}
}

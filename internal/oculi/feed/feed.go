package feed

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/Hedronite/vigil/internal/httpx"
	"github.com/Hedronite/vigil/internal/signals"
)

// The schedule.
const (
	// DefaultInterval is how often a poll fetches unless told otherwise.
	DefaultInterval = 30 * time.Second
	// Floor is the shortest interval, and the shortest time between the start
	// of one fetch and a refresh.
	Floor = 10 * time.Second
	// Ceiling is the longest interval. An answer is current for twice the
	// interval, so a long one would pass old data off as current.
	Ceiling = 10 * time.Minute
)

// The two routes the feed reads. It reads no other and writes none.
const (
	summaryPath = "/v0/summary"
	signalsPath = "/v0/signals"
)

// ErrInterval refuses an interval under the floor or over the ceiling.
var ErrInterval = errors.New("the interval is not between 10s and 10m")

// The reasons the feed adds to the ones in internal/reasons.
const (
	// BadDocument is a summary body that is not vigil.summary/v0.
	BadDocument = "bad_document"
	// SignalsDecode is a signal list that is refused.
	SignalsDecode = "signals_decode"
)

// Failure is why a fetch gave no answer. It carries no URL and nothing the
// server said.
type Failure struct {
	// Reason is unreachable, timeout, body_cap, redirect_refused, http_status,
	// schema_major, bad_document or signals_decode.
	Reason string
	// Status is the HTTP status where there is one, otherwise zero.
	Status int
}

// String is the reason as the screen shows it.
func (f Failure) String() string {
	if f.Status == 0 {
		return f.Reason
	}
	return f.Reason + " " + strconv.Itoa(f.Status)
}

// Options says what to read and how often.
type Options struct {
	// URLFile and TokenFile name the base URL and the read token. DefaultFiles
	// gives the usual ones. The token comes from nowhere else.
	URLFile, TokenFile string
	// Interval is the time between polls, from Floor to Ceiling.
	Interval time.Duration
	// Timeout bounds one request; zero keeps the httpx default.
	Timeout time.Duration
	// Now is the clock; nil is the system clock.
	Now func() time.Time
}

// Part is one thing the feed holds: the last good answer, how old it is, and
// why the latest attempt failed if it did.
type Part[T any] struct {
	// Value is the last good answer, the zero value before the first.
	Value T
	// At is when it arrived, zero before the first.
	At time.Time
	// Age is how long ago that was.
	Age time.Duration
	// Stale is set once Age is over twice the interval.
	Stale bool
	// Failure is why the latest fetch gave none, nil if it gave one.
	Failure *Failure
}

// Snapshot is the feed at one moment. What it points to is not to be changed.
type Snapshot struct {
	Summary Part[*Document]
	Signals Part[[]signals.Document]
	// Fetching is set while a fetch is in flight.
	Fetching bool
}

type kept[T any] struct {
	value   T
	at      time.Time
	failure *Failure
}

func (k *kept[T]) record(value T, failure *Failure, now time.Time) {
	k.failure = failure
	if failure == nil {
		k.value, k.at = value, now
	}
}

func (k *kept[T]) part(now time.Time, limit time.Duration) Part[T] {
	p := Part[T]{Value: k.value, At: k.at}
	if k.failure != nil {
		failure := *k.failure
		p.Failure = &failure
	}
	if !k.at.IsZero() {
		p.Age = since(k.at, now)
		p.Stale = p.Age > limit
	}
	return p
}

// since is how long ago then was. The monotonic clock stops while a machine
// sleeps and the wall clock can be set back, so the longer reading is taken:
// an answer is never shown younger than it is.
func since(then, now time.Time) time.Duration {
	return longer(now.Sub(then), now.Round(0).Sub(then.Round(0)))
}

func longer(monotonic, wall time.Duration) time.Duration { return max(monotonic, wall) }

// Feed reads one Vigil. It is safe for concurrent use.
type Feed struct {
	client   *httpx.HTTPClient
	token    string
	interval time.Duration
	now      func() time.Time

	mu      sync.Mutex
	started time.Time
	busy    bool
	summary kept[*Document]
	signals kept[[]signals.Document]
}

// Open checks the interval, reads the two files and builds the feed. It makes
// no request.
func Open(opts Options) (*Feed, error) {
	if opts.Interval < Floor || opts.Interval > Ceiling {
		return nil, ErrInterval
	}
	base, err := readLine(urlFileName, opts.URLFile)
	if err != nil {
		return nil, err
	}
	token, err := readLine(tokenFileName, opts.TokenFile)
	if err != nil {
		return nil, err
	}
	client, err := httpx.New(httpx.Config{Base: base, Timeout: opts.Timeout})
	if err != nil {
		return nil, &FileError{What: urlFileName, Path: opts.URLFile, Err: ErrURL}
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Feed{client: client, token: token, interval: opts.Interval, now: now}, nil
}

// Poll fetches if the interval has passed since the last fetch began, and says
// whether it did. It returns when the fetch is over.
func (f *Feed) Poll(ctx context.Context) bool { return f.fetch(ctx, f.interval) }

// Refresh is Poll with the floor in place of the interval.
func (f *Feed) Refresh(ctx context.Context) bool { return f.fetch(ctx, Floor) }

// Snapshot is what the feed holds now.
func (f *Feed) Snapshot() Snapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	now, limit := f.now(), 2*f.interval
	return Snapshot{Summary: f.summary.part(now, limit), Signals: f.signals.part(now, limit), Fetching: f.busy}
}

// fetch reads the summary and then the signals, one request at a time, unless
// a fetch is running or the last one began less than gap ago.
func (f *Feed) fetch(ctx context.Context, gap time.Duration) bool {
	if !f.begin(gap) {
		return false
	}
	defer f.end()
	doc, failure := read(ctx, f, summaryPath, decodeSummary)
	f.mu.Lock()
	f.summary.record(doc, failure, f.now())
	f.mu.Unlock()
	list, failure := read(ctx, f, signalsPath, decodeSignals)
	f.mu.Lock()
	f.signals.record(list, failure, f.now())
	f.mu.Unlock()
	return true
}

func (f *Feed) begin(gap time.Duration) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	if f.busy || (!f.started.IsZero() && since(f.started, now) < gap) {
		return false
	}
	f.busy, f.started = true, now
	return true
}

func (f *Feed) end() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.busy = false
}

// read gets one route with the token and decodes a 2xx body.
func read[T any](ctx context.Context, f *Feed, path string, decode func([]byte) (T, *Failure)) (T, *Failure) {
	var none T
	resp, err := f.client.Get(ctx, httpx.Request{Path: path, Bearer: f.token})
	if err == nil {
		err = resp.Err()
	}
	if err != nil {
		return none, failureOf(err)
	}
	return decode(resp.Body)
}

func failureOf(err error) *Failure {
	failure := &Failure{Reason: httpx.Code(err)}
	if he, ok := errors.AsType[*httpx.Error](err); ok {
		failure.Status = he.Status
	}
	return failure
}

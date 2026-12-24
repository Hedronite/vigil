// Package server is the only non-test package that may construct an HTTP listener.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Hedronite/vigil/internal/config"
	"github.com/Hedronite/vigil/internal/history"
	"github.com/Hedronite/vigil/internal/signals"
	"github.com/Hedronite/vigil/internal/summary"
)

const (
	headerTimeout   = 5 * time.Second
	readTimeout     = 15 * time.Second
	writeTimeout    = 15 * time.Second
	idleTimeout     = 60 * time.Second
	shutdownTimeout = 5 * time.Second
	maxHeader       = 8 << 10
)

// DocumentBuilder builds the current vigil.summary/v0 document.
type DocumentBuilder func(context.Context, time.Time) (*summary.Document, error)

// Options configures the listener.
type Options struct {
	Listen           string
	ReadToken        [32]byte
	SignalToken      [32]byte
	AllowNonLoopback bool
	Build            DocumentBuilder
	Signals          *signals.Store
	Limiter          *signals.Limiter
	Now              func() time.Time
	Listener         net.Listener  // tests only
	PruneEvery       time.Duration // tests only; zero uses signalPruneInterval
	TestimonyToken   [32]byte
	Testimony        *TestimonyStore
	Config           *config.Config
	State            *State
	// History is the colour-change ring /v0/history reads and every read route
	// writes. Nil gets a fresh ring of history.DefaultCap events; tests share
	// one ring across requests by setting it.
	History *history.Ring
	// CubitTokens maps a configured Cubit host slug to the hash of its own
	// testimony token. The token selects the host; a token that matches no host
	// is refused before the body is read.
	CubitTokens map[string][32]byte
	// VantageTokens maps a configured Simplex vantage slug to the hash of its
	// own testimony token. The token selects the vantage, never a path segment.
	VantageTokens map[string][32]byte
	// ShutdownTimeout is how long a shutdown may take; zero uses the default
	// five seconds. Tests shorten it.
	ShutdownTimeout time.Duration
	// OnListen, when set, runs once the listener is open and before Serve
	// starts. Tests use it to wait for readiness without polling.
	OnListen func()
	// OnPrune, when set, runs after each background signal prune. Tests use it
	// to wait for a prune tick without polling.
	OnPrune func()
	// SkewBudget is how far a pushed generated_at may lead the server clock.
	// The testimony route refuses anything later; it is the same budget
	// freshness uses.
	SkewBudget time.Duration
}

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now().UTC()
	}
	return time.Now().UTC()
}

// shutdownTimeout is the deadline a cancelled Run allows. Zero, or a negative
// value, keeps the default.
func (o Options) shutdownTimeout() time.Duration {
	if o.ShutdownTimeout > 0 {
		return o.ShutdownTimeout
	}
	return shutdownTimeout
}

func validateRunOptions(opts Options) error {
	var zeroToken [32]byte
	if opts.SignalToken == zeroToken {
		return fmt.Errorf("signal token hash is missing")
	}
	if opts.needsTestimonyToken() && opts.TestimonyToken == zeroToken {
		return fmt.Errorf("testimony token hash is missing")
	}
	if err := opts.checkVantageTokens(); err != nil {
		return err
	}
	return CheckBind(opts.Listen, opts.AllowNonLoopback)
}

// errVantageTokenHashMissing is wrapped when a configured vantage has no
// loaded token hash.
var errVantageTokenHashMissing = errors.New("vantage token hash is missing")

// checkVantageTokens refuses a listener whose pushed Simplex authority names
// vantages without a loaded token hash for each.
func (o Options) checkVantageTokens() error {
	if o.Config == nil {
		return nil
	}
	var zero [32]byte
	for _, a := range o.Config.Authorities {
		if a.ID != "simplex" || a.ViaEffective() != "push" {
			continue
		}
		for _, v := range a.Vantages {
			if o.VantageTokens[v.Slug] == zero {
				return fmt.Errorf("%w for %s", errVantageTokenHashMissing, v.Slug)
			}
		}
	}
	return nil
}

func openListener(ctx context.Context, opts Options) (net.Listener, error) {
	if opts.Listener != nil {
		return opts.Listener, nil
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", opts.Listen)
	if err != nil {
		return nil, fmt.Errorf("bind %s: %w", opts.Listen, err)
	}
	return ln, nil
}

// Run listens until ctx ends, then shuts down. A bind failure returns an error.
func Run(ctx context.Context, opts Options) error {
	if err := validateRunOptions(opts); err != nil {
		return err
	}
	ln, err := openListener(ctx, opts)
	if err != nil {
		return err
	}
	if opts.OnListen != nil {
		opts.OnListen()
	}
	srv := &http.Server{
		Handler:           routes(opts),
		ReadHeaderTimeout: headerTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeader,
	}
	if opts.Signals != nil {
		every := opts.PruneEvery
		if every == 0 {
			every = signalPruneInterval
		}
		go pruneSignalsEvery(ctx, opts.Signals, opts.now, every, opts.OnPrune)
	}
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()
	select {
	case <-ctx.Done():
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), opts.shutdownTimeout())
		defer cancel()
		return srv.Shutdown(stop)
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func routes(opts Options) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/healthz", allowGET(http.HandlerFunc(health)))
	ring := opts.History
	if ring == nil {
		ring = history.New(history.DefaultCap)
	}
	rd := &reader{build: opts.Build, ring: ring, now: opts.now}
	auth := func(fn http.HandlerFunc) http.Handler {
		return allowGET(http.HandlerFunc(withAuth(opts.ReadToken, fn)))
	}
	mux.Handle("/v0/summary", auth(rd.summaryJSON))
	mux.Handle("/v0/hosts", auth(rd.hostsJSON))
	mux.Handle("/v0/hosts/{id}", auth(rd.hostByID))
	mux.Handle("/v0/sources", auth(rd.sourcesJSON))
	mux.Handle("/v0/history", auth(rd.historyJSON))
	mux.Handle("/v0/signals", signalRoutes(opts))
	mux.Handle("/v0/testimony/{source}", testimonyRoutes(opts))
	return recoverHTTP(notFound(opts.ReadToken, mux))
}

func (o Options) needsTestimonyToken() bool {
	return anyPushAuthority(o.Config)
}

func allowGET(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeAPI(w, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// notFound is the handler every unmatched path reaches. An unknown /v0/* path
// authenticates before it is told the path is unknown, so an unauthenticated
// prober learns nothing about which routes exist and gets the same 401 as a
// known route. An authenticated caller, and every path outside /v0/, gets 404.
func notFound(readToken [32]byte, mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pattern := mux.Handler(r)
		if pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/v0/") && !tokenAuthorized(bearerToken(r.Header.Get("Authorization")), readToken) {
			unauthorized(w)
			return
		}
		writeAPI(w, http.StatusNotFound, "not_found")
	})
}

func health(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	writeBody(w, []byte(healthBody))
}

func withAuth(want [32]byte, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !tokenAuthorized(bearerToken(r.Header.Get("Authorization")), want) {
			unauthorized(w)
			return
		}
		next(w, r)
	}
}

// reader answers the read routes. Every one of them builds the summary through
// buildAndObserve, so a request is one observation of the mesh's colours and
// there is no second path that builds one.
type reader struct {
	build DocumentBuilder
	ring  *history.Ring
	now   func() time.Time
}

// buildAndObserve builds the summary at now and records its colour changes.
// All four document routes go through it with the injected clock, so the
// history and the bytes they return agree about when they were built.
func (rd *reader) buildAndObserve(ctx context.Context, now time.Time) (*summary.Document, error) {
	doc, err := rd.build(ctx, now)
	if err != nil {
		return nil, err
	}
	rd.ring.Observe(doc, now)
	return doc, nil
}

func (rd *reader) summaryJSON(w http.ResponseWriter, r *http.Request) {
	doc, err := rd.buildAndObserve(r.Context(), rd.now())
	if err != nil {
		writeAPI(w, http.StatusInternalServerError, "internal")
		return
	}
	writeJSON(w, doc)
}

func (rd *reader) hostsJSON(w http.ResponseWriter, r *http.Request) {
	doc, err := rd.buildAndObserve(r.Context(), rd.now())
	if err != nil {
		writeAPI(w, http.StatusInternalServerError, "internal")
		return
	}
	writeJSON(w, doc.Hosts)
}

func (rd *reader) hostByID(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	doc, err := rd.buildAndObserve(r.Context(), rd.now())
	if err != nil {
		writeAPI(w, http.StatusInternalServerError, "internal")
		return
	}
	for _, h := range doc.Hosts {
		if h.ID == id {
			writeJSON(w, h)
			return
		}
	}
	writeAPI(w, http.StatusNotFound, "not_found")
}

func (rd *reader) sourcesJSON(w http.ResponseWriter, r *http.Request) {
	doc, err := rd.buildAndObserve(r.Context(), rd.now())
	if err != nil {
		writeAPI(w, http.StatusInternalServerError, "internal")
		return
	}
	writeJSON(w, doc.Sources)
}

// historyJSON answers GET /v0/history. It observes nothing itself: reading the
// history is not an observation, and the ring only grows from a summary route.
func (rd *reader) historyJSON(w http.ResponseWriter, r *http.Request) {
	limit, ok := historyLimit(r.URL.Query().Get("limit"))
	if !ok {
		writeAPI(w, http.StatusBadRequest, "bad_request")
		return
	}
	writeJSON(w, rd.ring.Snapshot(limit, rd.now()))
}

// historyLimit reads the optional ?limit=N. Absent is zero, which Snapshot
// reads as every buffered event. A positive value is clamped to the ring's
// capacity; anything else, including zero and a negative number, is refused
// rather than silently answered with the whole history.
func historyLimit(raw string) (int, bool) {
	if raw == "" {
		return 0, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, false
	}
	return min(n, history.DefaultCap), true
}

func writeJSON(w http.ResponseWriter, doc any) {
	b, err := json.Marshal(doc)
	if err != nil {
		writeAPI(w, http.StatusInternalServerError, "internal")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	writeBody(w, append(b, '\n'))
}

func recoverHTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if value := recover(); value != nil {
				logPanic(r.Pattern, value)
				writeAPI(w, http.StatusInternalServerError, "internal")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// logPanic writes the one line a recovered panic leaves: the route's pattern
// and the panic's Go type. The value, the headers, the body and the query never
// reach it. The mux records the pattern on the request it dispatched.
func logPanic(pattern string, value any) {
	fmt.Fprintf(os.Stderr, "vigil: recovered panic in route %q of type %T\n", pattern, value)
}

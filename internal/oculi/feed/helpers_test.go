package feed

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// secret is built at run time, so no credential-shaped literal sits in the
// tree.
var secret = strings.Repeat("z4m", 22)

// clock is the injected clock. Only advance moves it.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *clock { return &clock{t: time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)} }

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// answer is what the stub serves on one route.
type answer struct {
	status int
	body   string
}

// seen is one request as the stub received it.
type seen struct {
	method, uri, auth string
}

// stub is a listener with the two routes the feed reads.
type stub struct {
	mu      sync.Mutex
	answers map[string]answer
	got     []seen
	srv     *httptest.Server
}

func newStub(t *testing.T) *stub {
	t.Helper()
	s := &stub{answers: map[string]answer{
		summaryPath: {http.StatusOK, maximal(t)},
		signalsPath: {http.StatusOK, "[]\n"},
	}}
	s.srv = httptest.NewServer(s)
	t.Cleanup(s.srv.Close)
	return s
}

func (s *stub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.got = append(s.got, seen{r.Method, r.URL.RequestURI(), r.Header.Get("Authorization")})
	a, known := s.answers[r.URL.Path]
	s.mu.Unlock()
	if !known {
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(a.status)
	if _, err := w.Write([]byte(a.body)); err != nil {
		return
	}
}

func (s *stub) set(path string, status int, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answers[path] = answer{status, body}
}

func (s *stub) requests() []seen {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]seen{}, s.got...)
}

func maximal(t *testing.T) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", "maximal.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// write puts content in dir/name with exactly the given mode.
func write(t *testing.T, dir, name, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

// options is a good pair of files for base, the default interval and clk.
func options(t *testing.T, base string, clk *clock) Options {
	t.Helper()
	dir := t.TempDir()
	return Options{
		URLFile:   write(t, dir, "url", base+"\n", 0o600),
		TokenFile: write(t, dir, "read.token", secret, 0o600),
		Interval:  DefaultInterval,
		Now:       clk.now,
	}
}

func open(t *testing.T, opts Options) *Feed {
	t.Helper()
	f, err := Open(opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return f
}

// polled opens a feed on a stub and fetches once.
func polled(t *testing.T) (*stub, *clock, *Feed) {
	t.Helper()
	s, clk := newStub(t), newClock()
	f := open(t, options(t, s.srv.URL, clk))
	if !f.Poll(t.Context()) {
		t.Fatal("the first poll did not fetch")
	}
	return s, clk, f
}

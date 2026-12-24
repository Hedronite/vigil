package bench_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The budgets of the measurements below.
const (
	oneShotBudget = 200 * time.Millisecond
	getP99Budget  = 50 * time.Millisecond
	requests      = 10_000
)

func perf(t *testing.T) {
	t.Helper()
	if os.Getenv("VIGIL_PERF") != "1" {
		t.Skip("set VIGIL_PERF=1 to build the binary and measure it")
	}
}

// build compiles the command with the release flags for one target.
func build(t *testing.T, goos, goarch string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "vigil")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-ldflags", "-s -w -buildid=", "-o", out, "../cmd/vigil")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch)
	if text, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build %s/%s: %v\n%s", goos, goarch, err, text)
	}
	return out
}

func hostBuild(t *testing.T) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "env", "GOOS", "GOARCH")
	text, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	target := strings.Fields(string(text))
	return build(t, target[0], target[1])
}

func quantile(sorted []time.Duration, q float64) time.Duration {
	return sorted[min(int(q*float64(len(sorted))), len(sorted)-1)]
}

func report(t *testing.T, name string, took []time.Duration) {
	t.Helper()
	slices.Sort(took)
	t.Logf("%s: n=%d min %v p50 %v p99 %v max %v", name, len(took), took[0], quantile(took, 0.50), quantile(took, 0.99), took[len(took)-1])
}

func write(t *testing.T, dir, name string, body []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// cases are the vendored documents of one producer, by case name.
func cases(t *testing.T, source, file string) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "testdata", source, "*", file))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no %s cases: %v", source, err)
	}
	return paths
}

// TestBudgetOneShot times `vigil summary` as a whole process over every
// vendored Simplex, Augur and Scry document, each with the other two held. The
// first run of the newly built binary is recorded beside the budget and not
// held to it, because a system may inspect a program the first time it starts.
func TestBudgetOneShot(t *testing.T) {
	perf(t)
	binary := hostBuild(t)
	held := map[string]string{
		"simplex": filepath.Join("..", "testdata", "simplex", "green", "document.json"),
		"augur":   filepath.Join("..", "testdata", "augur", "green-watchdog-only", "verdict.json"),
		"scry":    filepath.Join("..", "testdata", "scry", "green", "status.json"),
	}
	dir := t.TempDir()
	config := write(t, dir, "config.yaml", []byte("apiVersion: vigil.config/v0\nauthorities:\n  - id: simplex\n    path_ref: env:SIMPLEX\n"+
		"  - id: augur\n    path_ref: env:AUGUR\nsources:\n  - id: scry\n    path_ref: env:SCRY\n"))
	var took []time.Duration
	var first time.Duration
	for varied, file := range map[string]string{"simplex": "document.json", "augur": "verdict.json", "scry": "status.json"} {
		for _, path := range cases(t, varied, file) {
			env := os.Environ()
			for source, fixed := range held {
				if source == varied {
					fixed = path
				}
				absolute, err := filepath.Abs(fixed)
				if err != nil {
					t.Fatal(err)
				}
				env = append(env, strings.ToUpper(source)+"="+absolute)
			}
			for range 6 {
				cmd := exec.CommandContext(t.Context(), binary, "summary", "--config", config, "--json", "--now", "2026-11-13T18:00:30Z")
				cmd.Env = env
				start := time.Now()
				out, err := cmd.Output()
				if elapsed := time.Since(start); first == 0 {
					first = elapsed
				} else {
					took = append(took, elapsed)
				}
				if len(out) == 0 {
					t.Fatalf("%s: no document: %v", path, err)
				}
			}
		}
	}
	t.Logf("one-shot summary, cold (first run of the new binary, not budgeted): %v", first)
	report(t, "one-shot summary, warm", took)
	if worst := took[len(took)-1]; worst > oneShotBudget {
		t.Errorf("MISSED: one-shot worst %v, budget %v", worst, oneShotBudget)
	}
}

// TestBudgetBinarySize records the release binary of each target.
func TestBudgetBinarySize(t *testing.T) {
	perf(t)
	for _, target := range []string{"linux/amd64", "linux/arm64", "darwin/arm64"} {
		goos, goarch, _ := strings.Cut(target, "/")
		info, err := os.Stat(build(t, goos, goarch))
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("binary %s: %d bytes", target, info.Size())
	}
}

// server is a running `vigil serve` with every slot a producer can fill.
type server struct {
	cmd    *exec.Cmd
	stderr *bytes.Buffer
	base   string
	tokens map[string]string
	client *http.Client
	// documents are the authority and source files serve reads.
	documents []string
}

func secret(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func freeAddress(t *testing.T) string {
	t.Helper()
	var config net.ListenConfig
	ln, err := config.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return address
}

// load is what fills the store: how the authorities arrive, and whether every
// document is at its cap.
type load struct {
	name         string
	atCap, files bool
	n            int
}

// serveConfig writes the token files, the documents read by file and a config
// with both authorities and sixteen pushed Cubit hosts. The authorities are
// pushed, or read from files when the load says so.
func serveConfig(t *testing.T, dir, address string, s *server, tc load) string {
	t.Helper()
	now := time.Now().UTC().Format("2006-01-02T15:04:05Z")
	simplex, augur := "    via: push\n", "    via: push\n"
	status := repoFile(t, "testdata", "scry", "green", "status.json")
	if tc.files {
		simplexBody, augurBody := documents(t, tc.atCap, now)
		s.documents = []string{write(t, dir, "probe.json", simplexBody), write(t, dir, "verdict.json", augurBody)}
		simplex = "    path_ref: " + s.documents[0] + "\n"
		augur = "    path_ref: " + s.documents[1] + "\n"
		if tc.atCap {
			status = scryAtTheCap(t)
		}
	}
	text := "apiVersion: vigil.config/v0\nlisten: \"" + address + "\"\nauthorities:\n  - id: simplex\n" + simplex + "  - id: augur\n" + augur
	scry := write(t, dir, "scry.json", status)
	if tc.files {
		s.documents = append(s.documents, scry)
	}
	text += "sources:\n  - id: scry\n    path_ref: " + scry + "\n  - id: cubit\n    via: push\n    hosts:\n"
	token := func(name string) string {
		s.tokens[name] = secret(t)
		return write(t, dir, name+".token", []byte(s.tokens[name]))
	}
	for i := range cubitHosts {
		text += "      - slug: " + slug(i) + "\n        token_file: " + token(slug(i)) + "\n"
	}
	text += "tokens:\n  read_file: " + token("read") + "\n  signal_file: " + token("signal") + "\n"
	if !tc.files {
		text += "  testimony_file: " + token("testimony") + "\n"
	}
	return write(t, dir, "config.yaml", []byte(text))
}

func start(t *testing.T, binary string, tc load) *server {
	t.Helper()
	dir := t.TempDir()
	address := freeAddress(t)
	s := &server{stderr: &bytes.Buffer{}, base: "http://" + address, tokens: map[string]string{}, client: &http.Client{Timeout: 30 * time.Second}}
	config := serveConfig(t, dir, address, s, tc)
	s.cmd = exec.CommandContext(context.Background(), binary, "serve", "--config", config)
	s.cmd.Env = append(os.Environ(), "GOTRACEBACK=all", "VIGIL_READ_TOKEN_FILE=", "VIGIL_SIGNAL_TOKEN_FILE=", "VIGIL_TESTIMONY_TOKEN_FILE=")
	s.cmd.Stderr = s.stderr
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s.cmd.ProcessState == nil {
			if err := s.cmd.Process.Kill(); err != nil {
				t.Log(err)
			}
		}
	})
	s.ready(t)
	return s
}

// ready returns once the listener answers. The server is another process and
// signals nothing when it is up, so it is asked until it does or the deadline
// passes.
func (s *server) ready(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	again := time.NewTicker(10 * time.Millisecond)
	defer again.Stop()
	for {
		if status, _ := s.send(t, http.MethodGet, "/healthz", "", nil); status == http.StatusOK {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("the listener did not answer: %s", s.stderr)
		case <-again.C:
		}
	}
}

// send makes one request and reads the whole answer. A connection that is
// refused reports status zero.
func (s *server) send(t *testing.T, method, path, token string, body []byte) (int, int) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, s.base+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, 0
	}
	n, err := io.Copy(io.Discard, resp.Body)
	if closeErr := resp.Body.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	return resp.StatusCode, int(n)
}

// documents are the Simplex and Augur documents of a load.
func documents(t *testing.T, atCap bool, now string) ([]byte, []byte) {
	t.Helper()
	if atCap {
		return simplexAtTheCap(t, now), augurAtTheCap(t, now)
	}
	at := map[string]any{"generated_at": now}
	return edited(t, repoFile(t, "testdata", "simplex", "green", "document.json"), at),
		edited(t, repoFile(t, "testdata", "augur", "red-escalated", "verdict.json"), at)
}

// fill pushes one document into every push slot and returns the bytes pushed.
func (s *server) fill(t *testing.T, tc load) int {
	t.Helper()
	now := time.Now().UTC().Format("2006-01-02T15:04:05Z")
	scan := func(host string) []byte {
		return edited(t, repoFile(t, "testdata", "cubit", "full", "scan.json"), map[string]any{"generated_at": now, "host": host})
	}
	if tc.atCap {
		scan = func(host string) []byte { return cubitAtTheCap(t, host, now) }
	}
	total := 0
	push := func(path, token string, body []byte) {
		total += len(body)
		if status, _ := s.send(t, http.MethodPost, path, token, body); status != http.StatusAccepted {
			t.Fatalf("push %s: %d %s", path, status, s.stderr)
		}
	}
	if !tc.files {
		simplex, augur := documents(t, tc.atCap, now)
		push("/v0/testimony/simplex", s.tokens["testimony"], simplex)
		push("/v0/testimony/augur", s.tokens["testimony"], augur)
	}
	for i := range cubitHosts {
		push("/v0/testimony/cubit", s.tokens[slug(i)], scan(slug(i)))
	}
	return total
}

func (s *server) gets(t *testing.T, n int) ([]time.Duration, int) {
	t.Helper()
	took := make([]time.Duration, 0, n)
	size := 0
	for range n {
		begin := time.Now()
		status, length := s.send(t, http.MethodGet, "/v0/summary", s.tokens["read"], nil)
		took = append(took, time.Since(begin))
		if status != http.StatusOK {
			t.Fatalf("GET: %d", status)
		}
		size = length
	}
	return took, size
}

// unsettled marks every file just written and reads while serve does not
// trust what it kept: each read opens and hashes all of them. The writes
// themselves are what a producer does on its interval. A fixed read count
// keeps the measurement independent of the wall clock.
func (s *server) unsettled(t *testing.T) []time.Duration {
	t.Helper()
	now := time.Now()
	for _, path := range s.documents {
		if err := os.Chtimes(path, now, now); err != nil {
			t.Fatal(err)
		}
	}
	var took []time.Duration
	for range requests / 10 {
		one, _ := s.gets(t, 1)
		took = append(took, one...)
	}
	return took
}

// republish replaces every file with a document of other content by rename, as
// a producer does, and times the one read that has to decode them.
func (s *server) republish(t *testing.T, tc load) time.Duration {
	t.Helper()
	simplex, augur := documents(t, tc.atCap, time.Now().UTC().Add(time.Second).Format("2006-01-02T15:04:05Z"))
	status := edited(t, scryAtTheCap(t), map[string]any{"generated_at": time.Now().UTC().Format("2006-01-02T15:04:05Z")})
	for i, body := range [][]byte{simplex, augur, status} {
		next := s.documents[i] + ".next"
		if err := os.WriteFile(next, body, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(next, s.documents[i]); err != nil {
			t.Fatal(err)
		}
	}
	took, _ := s.gets(t, 1)
	return took[0]
}

// rss is the resident set of the process in KiB.
func (s *server) rss(t *testing.T) int {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "ps", "-o", "rss=", "-p", strconv.Itoa(s.cmd.Process.Pid)).Output()
	if err != nil {
		t.Fatal(err)
	}
	kib, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatal(err)
	}
	return kib
}

// goroutines ends the server with SIGQUIT and counts the goroutines in the
// dump the runtime writes. It is asked right after a response, with the one
// kept-alive connection open and idle, so both runs are counted in one state.
func (s *server) goroutines(t *testing.T) int {
	t.Helper()
	if err := s.cmd.Process.Signal(syscall.SIGQUIT); err != nil {
		t.Fatal(err)
	}
	if err := s.cmd.Wait(); err == nil {
		t.Fatal("SIGQUIT should end the process with a dump")
	}
	count := 0
	for line := range strings.SplitSeq(s.stderr.String(), "\n") {
		if strings.HasPrefix(line, "goroutine ") {
			count++
		}
	}
	return count
}

// TestBudgetServe fills every slot and reads the summary over loopback: with
// vendored documents, with every pushed document at its largest, and with the
// authorities and Scry read from files at their largest. It records latency,
// the resident set and the goroutines left after the load.
func TestBudgetServe(t *testing.T) {
	perf(t)
	binary := hostBuild(t)
	for _, tc := range []load{
		{name: "vendored documents", n: requests},
		{name: "documents at their cap", atCap: true, n: 1000},
		{name: "files at their cap", atCap: true, files: true, n: 1000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idle := start(t, binary, tc)
			idle.fill(t, tc)
			idle.gets(t, 10)
			before := idle.goroutines(t)

			loaded := start(t, binary, tc)
			pushed := loaded.fill(t, tc)
			loaded.gets(t, 10)
			took, size := loaded.gets(t, tc.n)
			if tc.files {
				during := loaded.unsettled(t)
				report(t, "GET /v0/summary while the files are unsettled", during)
				if p99 := quantile(during, 0.99); p99 > getP99Budget {
					t.Errorf("MISSED: p99 while unsettled %v, budget %v", p99, getP99Budget)
				}
				t.Logf("first read after all three files changed (decodes them): %v", loaded.republish(t, tc))
			}
			first := loaded.rss(t)
			loaded.gets(t, tc.n/10)
			steady := loaded.rss(t)
			after := loaded.goroutines(t)

			report(t, "GET /v0/summary", took)
			t.Logf("pushed %d bytes; summary %d bytes", pushed, size)
			t.Logf("resident set after %d requests %d KiB, after %d more %d KiB", tc.n, first, tc.n/10, steady)
			t.Logf("goroutines after 10 requests %d, after %d requests %d", before, tc.n, after)
			if p99 := quantile(took, 0.99); p99 > getP99Budget {
				t.Errorf("MISSED: p99 %v, budget %v", p99, getP99Budget)
			}
			if after > before {
				t.Errorf("MISSED: goroutines grew from %d to %d", before, after)
			}
		})
	}
}

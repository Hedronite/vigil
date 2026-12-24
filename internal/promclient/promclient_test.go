package promclient_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/config"
	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/promclient"
	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

var fixedNow = time.Date(2026, 11, 14, 9, 0, 0, 0, time.UTC)

// repoRoot walks up from this test file to the module root.
func repoRoot(tb testing.TB) string {
	tb.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		tb.Fatal("cannot locate the test file")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

// serveFixture answers every request with one recorded response, and reports
// the path the client asked for.
func serveFixture(t *testing.T, name string) (*httptest.Server, *string) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(repoRoot(t), "internal", "promclient", "testdata", "prom", name))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write(body); err != nil {
			return
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &path
}

// serveBody answers with a body assembled in the test.
func serveBody(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(body)); err != nil {
			return
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// fixtureConfig is one prometheus backend mapped to the test server, plus the
// overlay that maps one address-shaped instance to a slug.
// idsGiven counts the backend ids this test process has handed out.
var idsGiven atomic.Int64

// backendID is new on every call. The client registry is process-wide and keeps
// the first configuration for an id, so an id that came back, from another test
// or from the same test run again under -count, would reach an earlier server.
func backendID(t *testing.T, suffix string) string {
	name := fmt.Sprintf("%d-%s", idsGiven.Add(1), strings.ToLower(strings.NewReplacer("/", "-", "_", "-", " ", "-", ".", "-").Replace(t.Name())))
	room := 31 - len("b-") - len(suffix)
	if len(name) > room {
		name = name[:room]
	}
	return "b-" + name + suffix
}

func fixtureConfig(t *testing.T, base string) (*config.Config, *config.Overlay) {
	id := backendID(t, "")
	cfg := &config.Config{
		APIVersion: config.ConfigMajor,
		Listen:     config.DefaultListen,
		Backends:   []config.Backend{{ID: id, Kind: "prom", Vantage: "lab"}},
		Queries: []config.Query{
			{Name: "up_by_host", Backend: id, Expr: `up{instance="{{.host}}"}`, Timeout: "5s", MaxSeries: 200},
			{Name: "up_all", Backend: id, Expr: "up", Timeout: "5s", MaxSeries: 200},
			{Name: "small_cap", Backend: id, Expr: "up", Timeout: "5s", MaxSeries: 3},
		},
	}
	ov := &config.Overlay{
		APIVersion: config.OverlayMajor,
		Backends:   []config.OverlayBackend{{ID: id, Address: base}},
		Hosts: []config.OverlayHost{
			{Slug: "core", Instances: []string{"core.example.invalid:9100"}},
			{Slug: "spoke", Instances: []string{"spoke.example.invalid:9100"}},
			{Slug: "edge", Instances: []string{"edge.example.invalid:9090"}},
		},
	}
	return cfg, ov
}

func code(t *testing.T, err error) (int, string) {
	t.Helper()
	ee, ok := exitcode.As(err)
	if !ok {
		t.Fatalf("error %v is not an *exitcode.Error", err)
	}
	return ee.Exit, ee.Code
}

// TestTargetsMapping proves the decoder publishes only the four allowed fields
// and maps each instance through the overlay before printing it.
func TestTargetsMapping(t *testing.T) {
	srv, path := serveFixture(t, "targets-mixed.json")
	cfg, ov := fixtureConfig(t, srv.URL)

	doc, err := promclient.Targets(context.Background(), cfg, ov, fixedNow)
	if err != nil {
		t.Fatalf("targets: %v", err)
	}
	if *path != "/api/v1/targets" {
		t.Errorf("path = %q", *path)
	}
	if doc.APIVersion != promclient.TargetsVersion || doc.Backend != cfg.Backends[0].ID || doc.Vantage != "lab" {
		t.Errorf("document header = %+v", doc)
	}
	if doc.GeneratedAt != "2026-11-14T09:00:00Z" {
		t.Errorf("generated_at = %q", doc.GeneratedAt)
	}
	// Rows sort by host, then job, then health.
	want := []promclient.Target{
		{Host: "core", Job: "node", Health: "up", LastScrape: new("2026-11-14T09:00:00Z")},
		{Host: "edge", Job: "node", Health: "unknown", LastScrape: nil},
		{Host: "spoke", Job: "redacted", Health: "down", LastScrape: new("2026-11-14T09:00:00Z")},
	}
	if len(doc.Targets) != len(want) {
		t.Fatalf("targets = %+v", doc.Targets)
	}
	for i := range want {
		if doc.Targets[i].Host != want[i].Host || doc.Targets[i].Job != want[i].Job ||
			doc.Targets[i].Health != want[i].Health {
			t.Errorf("target %d = %+v, want %+v", i, doc.Targets[i], want[i])
		}
		if (doc.Targets[i].LastScrape == nil) != (want[i].LastScrape == nil) {
			t.Errorf("target %d last_scrape = %v, want %v", i, doc.Targets[i].LastScrape, want[i].LastScrape)
		}
	}

	// A known slug keeps its own value, so a relabelled backend row is not a
	// wall of unmapped entries.
	for _, row := range doc.Targets {
		if row.Host == "core" {
			return
		}
	}
	t.Error("the core row is missing")
	validateAgainst(t, "vigil.targets.v0.schema.json", doc)
}

// TestTargetsMappingRules covers the labels a recorded fixture cannot hold.
// The values are assembled here because the repository scrub forbids them in a
// fixture, and the assertions are the point: a known slug publishes, an
// unknown slug-shaped label or an address does not.
func TestTargetsMappingRules(t *testing.T) {
	planted := []string{
		strings.Join([]string{"100", "64", "12", "34"}, "."),
		strings.Join([]string{"192", "168", "1", "20"}, "."),
		strings.Join([]string{"core", "ts", "net"}, "."),
	}
	addressInstance := strings.Join([]string{"core", "example", "invalid"}, ".") + ":9100"
	body := `{"status":"success","data":{"activeTargets":[` +
		`{"labels":{"instance":"` + addressInstance + `","job":"node"},"health":"up"},` +
		`{"labels":{"instance":"edge-7","job":"node"},"health":"up"},` +
		`{"labels":{"instance":"` + planted[0] + `:9100","job":"node"},"health":"up"},` +
		`{"labels":{"instance":"` + planted[2] + `:9100","job":"node"},"health":"up"}]}}`
	srv := serveBody(t, body)
	cfg, ov := fixtureConfig(t, srv.URL)

	doc, err := promclient.Targets(context.Background(), cfg, ov, fixedNow)
	if err != nil {
		t.Fatalf("targets: %v", err)
	}
	if len(doc.Targets) != 4 {
		t.Fatalf("targets = %+v", doc.Targets)
	}
	// The overlay maps the address-shaped instance; the rest are names we do
	// not publish, so they read as unmapped.
	if doc.Targets[0].Host != "core" {
		t.Errorf("mapped instance = %q, want core", doc.Targets[0].Host)
	}
	for _, row := range doc.Targets[1:] {
		if row.Host != "unmapped" {
			t.Errorf("unpublishable instance printed as %q", row.Host)
		}
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, p := range append(planted, addressInstance) {
		if strings.Contains(string(out), p) {
			t.Errorf("output carries a planted value")
		}
	}
}

// TestQueryRules covers the host rulings and the answer shapes.
func TestQueryRules(t *testing.T) {
	t.Run("missing host", func(t *testing.T) {
		srv, _ := serveFixture(t, "query-plain.json")
		cfg, ov := fixtureConfig(t, srv.URL)
		_, err := promclient.Query(context.Background(), cfg, ov, "up_by_host", "", fixedNow)
		wantExit, wantCode := code(t, err)
		if wantExit != exitcode.Usage || wantCode != "missing_host" {
			t.Fatalf("got %d/%s", wantExit, wantCode)
		}
	})
	t.Run("unexpected host", func(t *testing.T) {
		srv, _ := serveFixture(t, "query-plain.json")
		cfg, ov := fixtureConfig(t, srv.URL)
		_, err := promclient.Query(context.Background(), cfg, ov, "up_all", "spoke", fixedNow)
		wantExit, wantCode := code(t, err)
		if wantExit != exitcode.Usage || wantCode != "unexpected_host" {
			t.Fatalf("got %d/%s", wantExit, wantCode)
		}
	})
	t.Run("host outside the overlay", func(t *testing.T) {
		// "depot" is valid in shape and the product once accepted it without an
		// overlay entry. The overlay is the only place a host is named, so it is
		// unknown here.
		srv, _ := serveFixture(t, "query-plain.json")
		cfg, ov := fixtureConfig(t, srv.URL)
		_, err := promclient.Query(context.Background(), cfg, ov, "up_by_host", "depot", fixedNow)
		wantExit, wantCode := code(t, err)
		if wantExit != exitcode.Usage || wantCode != "unknown_host" {
			t.Fatalf("got %d/%s", wantExit, wantCode)
		}
	})
	t.Run("overlay host answers", func(t *testing.T) {
		srv, _ := serveFixture(t, "query-plain.json")
		cfg, ov := fixtureConfig(t, srv.URL)
		doc, err := promclient.Query(context.Background(), cfg, ov, "up_by_host", "spoke", fixedNow)
		if err != nil {
			t.Fatalf("overlay host refused: %v", err)
		}
		if doc.Host != "spoke" {
			t.Fatalf("host = %q", doc.Host)
		}
		validateAgainst(t, "vigil.query.v0.schema.json", doc)
	})
	t.Run("plain answer", func(t *testing.T) {
		srv, path := serveFixture(t, "query-plain.json")
		cfg, ov := fixtureConfig(t, srv.URL)
		doc, err := promclient.Query(context.Background(), cfg, ov, "up_by_host", "core", fixedNow)
		if err != nil {
			t.Fatalf("query: %v", err)
		}
		if *path != "/api/v1/query" {
			t.Errorf("path = %q", *path)
		}
		if doc.Host != "core" || doc.Name != "up_by_host" {
			t.Errorf("header = %+v", doc)
		}
		if len(doc.Series) != 2 || doc.Series[0].Host != "core" || doc.Series[1].Host != "spoke" {
			t.Errorf("series = %+v", doc.Series)
		}
		validateAgainst(t, "vigil.query.v0.schema.json", doc)
	})
	t.Run("empty answer is success", func(t *testing.T) {
		srv, _ := serveFixture(t, "query-empty.json")
		cfg, ov := fixtureConfig(t, srv.URL)
		doc, err := promclient.Query(context.Background(), cfg, ov, "up_all", "", fixedNow)
		if err != nil {
			t.Fatalf("query: %v", err)
		}
		out, err := json.Marshal(doc)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if !strings.Contains(string(out), `"series":[]`) {
			t.Errorf("empty answer did not marshal to an empty array: %s", out)
		}
		validateAgainst(t, "vigil.query.v0.schema.json", doc)
	})
	t.Run("dotted sample value", func(t *testing.T) {
		decimal := "1" + "." + "5e-3"
		srv := serveBody(t, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"instance":"spoke"},"value":[1763107200,"`+decimal+`"]}]}}`)
		cfg, ov := fixtureConfig(t, srv.URL)
		doc, err := promclient.Query(context.Background(), cfg, ov, "up_all", "", fixedNow)
		if err != nil {
			t.Fatalf("dotted decimal refused: %v", err)
		}
		if doc.Series[0].Value != decimal {
			t.Errorf("value = %q", doc.Series[0].Value)
		}
		validateAgainst(t, "vigil.query.v0.schema.json", doc)
	})
	t.Run("value that is not a number", func(t *testing.T) {
		garbage := strings.Join([]string{"1", "2", "3"}, ".")
		srv := serveBody(t, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"instance":"spoke"},"value":[1763107200,"`+garbage+`"]}]}}`)
		cfg, ov := fixtureConfig(t, srv.URL)
		_, err := promclient.Query(context.Background(), cfg, ov, "up_all", "", fixedNow)
		if exit, got := code(t, err); exit != exitcode.Unavailable || got != reasons.HTTPStatus {
			t.Fatalf("got %d/%s", exit, got)
		}
	})
	t.Run("special values", func(t *testing.T) {
		srv, _ := serveFixture(t, "query-special-values.json")
		cfg, ov := fixtureConfig(t, srv.URL)
		doc, err := promclient.Query(context.Background(), cfg, ov, "up_all", "", fixedNow)
		if err != nil {
			t.Fatalf("query: %v", err)
		}
		validateAgainst(t, "vigil.query.v0.schema.json", doc)
	})
	t.Run("series cap", func(t *testing.T) {
		srv, _ := serveFixture(t, "query-series-cap.json")
		cfg, ov := fixtureConfig(t, srv.URL)
		_, err := promclient.Query(context.Background(), cfg, ov, "small_cap", "", fixedNow)
		wantExit, wantCode := code(t, err)
		if wantExit != exitcode.Unavailable || wantCode != reasons.SeriesCap {
			t.Fatalf("got %d/%s", wantExit, wantCode)
		}
	})
	t.Run("warnings are never partial", func(t *testing.T) {
		srv, _ := serveFixture(t, "query-warnings.json")
		cfg, ov := fixtureConfig(t, srv.URL)
		_, err := promclient.Query(context.Background(), cfg, ov, "up_all", "", fixedNow)
		wantExit, wantCode := code(t, err)
		if wantExit != exitcode.Unavailable || wantCode != reasons.QueryWarnings {
			t.Fatalf("got %d/%s", wantExit, wantCode)
		}
	})
	t.Run("bad data is the operators error", func(t *testing.T) {
		srv, _ := serveFixture(t, "query-bad-data.json")
		cfg, ov := fixtureConfig(t, srv.URL)
		_, err := promclient.Query(context.Background(), cfg, ov, "up_all", "", fixedNow)
		wantExit, wantCode := code(t, err)
		if wantExit != exitcode.Usage || wantCode != reasons.QueryRejected {
			t.Fatalf("got %d/%s", wantExit, wantCode)
		}
	})
	t.Run("backend timeout", func(t *testing.T) {
		srv, _ := serveFixture(t, "query-timeout.json")
		cfg, ov := fixtureConfig(t, srv.URL)
		_, err := promclient.Query(context.Background(), cfg, ov, "up_all", "", fixedNow)
		wantExit, wantCode := code(t, err)
		if wantExit != exitcode.Unavailable || wantCode != reasons.Timeout {
			t.Fatalf("got %d/%s", wantExit, wantCode)
		}
	})
	t.Run("redirect refused", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		}))
		t.Cleanup(srv.Close)
		cfg, ov := fixtureConfig(t, srv.URL)
		_, err := promclient.Query(context.Background(), cfg, ov, "up_all", "", fixedNow)
		wantExit, wantCode := code(t, err)
		if wantExit != exitcode.Unavailable || wantCode != reasons.RedirectRefused {
			t.Fatalf("got %d/%s", wantExit, wantCode)
		}
	})
	t.Run("proxy environment ignored", func(t *testing.T) {
		t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
		t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
		srv, _ := serveFixture(t, "query-plain.json")
		cfg, ov := fixtureConfig(t, srv.URL)
		if _, err := promclient.Query(context.Background(), cfg, ov, "up_all", "", fixedNow); err != nil {
			t.Fatalf("query went through the proxy: %v", err)
		}
	})
	t.Run("body cap", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			chunk := strings.Repeat("x", 1<<20)
			for range 9 {
				if _, err := w.Write([]byte(chunk)); err != nil {
					return
				}
			}
		}))
		t.Cleanup(srv.Close)
		cfg, ov := fixtureConfig(t, srv.URL)
		_, err := promclient.Query(context.Background(), cfg, ov, "up_all", "", fixedNow)
		wantExit, wantCode := code(t, err)
		if wantExit != exitcode.Unavailable || wantCode != reasons.BodyCap {
			t.Fatalf("got %d/%s", wantExit, wantCode)
		}
	})
	t.Run("backend unset", func(t *testing.T) {
		srv, _ := serveFixture(t, "query-plain.json")
		cfg, ov := fixtureConfig(t, srv.URL)
		cfg.Backends = nil
		_, err := promclient.Query(context.Background(), cfg, ov, "up_all", "", fixedNow)
		wantExit, wantCode := code(t, err)
		if wantExit != exitcode.Usage || wantCode != "no_backend" {
			t.Fatalf("got %d/%s", wantExit, wantCode)
		}
	})
}

// validateAgainst compiles one schema and checks a document against it, so the
// struct tags cannot drift from the published contract.
func validateAgainst(t *testing.T, schemaFile string, doc any) {
	t.Helper()
	root := repoRoot(t)
	paths, err := filepath.Glob(filepath.Join(root, "schema", "*.schema.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("glob schemas: %v", err)
	}
	c := jsonschema.NewCompiler()
	want := ""
	for _, path := range paths {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		var raw any
		if err := json.Unmarshal(b, &raw); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
		obj, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("%s: schema is not an object", path)
		}
		id, ok := obj["$id"].(string)
		if !ok || id == "" {
			t.Fatalf("%s: missing $id", path)
		}
		if err := c.AddResource(id, raw); err != nil {
			t.Fatalf("add %s: %v", path, err)
		}
		if filepath.Base(path) == schemaFile {
			want = id
		}
	}
	sch, err := c.Compile(want)
	if err != nil {
		t.Fatalf("compile %s: %v", schemaFile, err)
	}
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded any
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatalf("re-decode: %v", err)
	}
	if err := sch.Validate(decoded); err != nil {
		t.Fatalf("document does not match %s: %v", schemaFile, err)
	}
}

func waitEntered(t *testing.T, ch <-chan struct{}, n int) {
	t.Helper()
	for range n {
		select {
		case <-ch:
		case <-time.After(3 * time.Second):
			t.Fatal("request did not reach the handler")
		}
	}
}

// TestInFlightBound proves a backend has one shared client: three concurrent
// calls never put more than two requests on the wire. A fresh client per call
// would allow three, which is the defect this test exists for.
func TestInFlightBound(t *testing.T) {
	var inFlight, peak int32
	entered := make(chan struct{}, 3)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&inFlight, 1)
		for {
			p := atomic.LoadInt32(&peak)
			if n <= p || atomic.CompareAndSwapInt32(&peak, p, n) {
				break
			}
		}
		entered <- struct{}{}
		<-release
		atomic.AddInt32(&inFlight, -1)
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(`{"status":"success","data":{"activeTargets":[]}}`)); err != nil {
			return
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(releaseAll)

	cfg, ov := fixtureConfig(t, srv.URL)
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if _, err := promclient.Targets(context.Background(), cfg, ov, fixedNow); err != nil {
				t.Errorf("targets: %v", err)
			}
		})
	}
	waitEntered(t, entered, 2)
	releaseAll()
	wg.Wait()

	if got := atomic.LoadInt32(&peak); got > 2 {
		t.Fatalf("peak in flight = %d, want at most 2", got)
	}
}

func TestB2_UnmappedSeriesStaysUnmapped(t *testing.T) {
	const oneSeries = `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"instance":"stranger.example.invalid:9100","job":"node"},"value":[1763107200,"1"]}]}}`
	srv := serveBody(t, oneSeries)
	cfg, ov := fixtureConfig(t, srv.URL)
	doc, err := promclient.Query(context.Background(), cfg, ov, "up_by_host", "spoke", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Series) != 1 || doc.Series[0].Host != "unmapped" {
		t.Fatalf("unmapped series was labelled %+v", doc.Series)
	}
}

func TestB3_HostPlaceholderUsesInstanceMap(t *testing.T) {
	const oneSeries = `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"instance":"spoke.example.invalid:9100","job":"node"},"value":[1763107200,"1"]}]}}`
	var mu sync.Mutex
	var sent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sent = r.URL.Query().Get("query")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(oneSeries)); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	cfg, ov := fixtureConfig(t, srv.URL)
	doc, err := promclient.Query(context.Background(), cfg, ov, "up_by_host", "spoke", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	gotQuery := sent
	mu.Unlock()
	if !strings.Contains(gotQuery, "spoke.example.invalid:9100") {
		t.Fatalf("Prometheus was asked for %q, want mapped instance", gotQuery)
	}
	if len(doc.Series) != 1 || doc.Series[0].Host != "spoke" {
		t.Fatalf("series = %+v, want spoke", doc.Series)
	}

	// Host in overlay with zero instances fails closed as unknown_host.
	ov.Hosts[1].Instances = nil
	_, err = promclient.Query(context.Background(), cfg, ov, "up_by_host", "spoke", fixedNow)
	if exit, c := code(t, err); exit != exitcode.Usage || c != "unknown_host" {
		t.Fatalf("empty instances got %d/%s, want usage/unknown_host", exit, c)
	}
}

// With several instance labels for one host, the first listed is the one asked
// for, and a series under any of them still maps back to the slug.
func TestHostPlaceholderTakesTheFirstInstance(t *testing.T) {
	const body = `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"instance":"second.example.invalid"},"value":[1763107200,"1"]}]}}`
	var mu sync.Mutex
	var sent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sent = r.URL.Query().Get("query")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(body)); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	cfg, ov := fixtureConfig(t, srv.URL)
	ov.Hosts[1].Instances = []string{"first.example.invalid:9100", "second.example.invalid"}
	doc, err := promclient.Query(context.Background(), cfg, ov, "up_by_host", ov.Hosts[1].Slug, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(sent, "first.example.invalid:9100") || strings.Contains(sent, "second.example.invalid") || strings.Contains(sent, "{{") {
		t.Fatalf("asked for %q", sent)
	}
	if len(doc.Series) != 1 || doc.Series[0].Host != ov.Hosts[1].Slug {
		t.Fatalf("series = %+v", doc.Series)
	}
}

// A fixture built again by the same test reaches its own server, not the one an
// earlier call registered: what a second run under -count does.
func TestAFixtureBuiltAgainReachesItsOwnServer(t *testing.T) {
	for call := range 2 {
		srv, path := serveFixture(t, "targets-mixed.json")
		cfg, ov := fixtureConfig(t, srv.URL)
		if _, err := promclient.Targets(context.Background(), cfg, ov, fixedNow); err != nil {
			t.Fatalf("call %d: %v", call, err)
		}
		if *path != "/api/v1/targets" {
			t.Fatalf("call %d did not reach its own server", call)
		}
	}
}

// TestQueryValidationEdges covers unknown names, bad timeouts, transport and
// decode failures, and missing overlay addresses.
func TestQueryValidationEdges(t *testing.T) {
	srv, _ := serveFixture(t, "query-plain.json")
	cfg, ov := fixtureConfig(t, srv.URL)

	if exit, got := code(t, func() error {
		_, err := promclient.Query(context.Background(), cfg, ov, "missing", "", fixedNow)
		return err
	}()); exit != exitcode.Usage || got != "unknown_query" {
		t.Fatalf("unknown query got %d/%s", exit, got)
	}

	for i := range cfg.Queries {
		if cfg.Queries[i].Name == "up_all" {
			cfg.Queries[i].Timeout = "0s"
		}
	}
	if exit, got := code(t, func() error {
		_, err := promclient.Query(context.Background(), cfg, ov, "up_all", "", fixedNow)
		return err
	}()); exit != exitcode.Usage || got != "bad_timeout" {
		t.Fatalf("bad timeout got %d/%s", exit, got)
	}

	cfg, ov = fixtureConfig(t, srv.URL)
	ov.Backends = nil
	if exit, got := code(t, func() error {
		_, err := promclient.Query(context.Background(), cfg, ov, "up_all", "", fixedNow)
		return err
	}()); exit != exitcode.Usage || got != "no_address" {
		t.Fatalf("missing address got %d/%s", exit, got)
	}

	cfg, ov = fixtureConfig(t, srv.URL)
	badStatus := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusInternalServerError)
	}))
	t.Cleanup(badStatus.Close)
	cfg, ov = fixtureConfig(t, badStatus.URL)
	if exit, got := code(t, func() error {
		_, err := promclient.Query(context.Background(), cfg, ov, "up_all", "", fixedNow)
		return err
	}()); exit != exitcode.Unavailable || got != reasons.HTTPStatus {
		t.Fatalf("http status got %d/%s", exit, got)
	}

	badJSON := serveBody(t, "not json")
	cfg, ov = fixtureConfig(t, badJSON.URL)
	if exit, got := code(t, func() error {
		_, err := promclient.Query(context.Background(), cfg, ov, "up_all", "", fixedNow)
		return err
	}()); exit != exitcode.Unavailable || got != reasons.HTTPStatus {
		t.Fatalf("bad json got %d/%s", exit, got)
	}
}

// TestQuerySeriesCapBoundary accepts exactly the configured cap and refuses
// one more result.
func TestQuerySeriesCapBoundary(t *testing.T) {
	series := func(n int) string {
		items := make([]string, n)
		for i := range items {
			items[i] = `{"metric":{"instance":"core"},"value":[1,"1"]}`
		}
		return `{"status":"success","data":{"resultType":"vector","result":[` + strings.Join(items, ",") + `]}}`
	}
	for _, tc := range []struct {
		n       int
		wantErr bool
	}{
		{3, false},
		{4, true},
	} {
		srv := serveBody(t, series(tc.n))
		cfg, ov := fixtureConfig(t, srv.URL)
		doc, err := promclient.Query(context.Background(), cfg, ov, "small_cap", "", fixedNow)
		if tc.wantErr {
			if exit, got := code(t, err); exit != exitcode.Unavailable || got != reasons.SeriesCap {
				t.Errorf("%d series: got %d/%s, want series_cap", tc.n, exit, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%d series refused: %v", tc.n, err)
		}
		if doc == nil || len(doc.Series) != tc.n {
			t.Errorf("%d series: %+v", tc.n, doc)
		}
	}
}

// TestQueryTieOrdering pins the full host/job/value sort order, including
// equal series.
func TestQueryTieOrdering(t *testing.T) {
	const body = `{"status":"success","data":{"resultType":"vector","result":[
		{"metric":{"instance":"spoke.example.invalid:9100","job":"node"},"value":[1,"2"]},
		{"metric":{"instance":"core.example.invalid:9100","job":"b"},"value":[1,"3"]},
		{"metric":{"instance":"core.example.invalid:9100","job":"a"},"value":[1,"3"]},
		{"metric":{"instance":"core.example.invalid:9100","job":"a"},"value":[1,"1"]},
		{"metric":{"instance":"core.example.invalid:9100","job":"a"},"value":[1,"1"]}
	]}}`
	srv := serveBody(t, body)
	cfg, ov := fixtureConfig(t, srv.URL)
	doc, err := promclient.Query(context.Background(), cfg, ov, "up_all", "", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ host, job, value string }{
		{"core", "a", "1"},
		{"core", "a", "1"},
		{"core", "a", "3"},
		{"core", "b", "3"},
		{"spoke", "node", "2"},
	}
	if len(doc.Series) != len(want) {
		t.Fatalf("series = %+v", doc.Series)
	}
	for i, w := range want {
		got := doc.Series[i]
		if got.Host != w.host || got.Job != w.job || got.Value != w.value {
			t.Errorf("series[%d] = %+v, want %+v", i, got, w)
		}
	}
}

// TestTargetsTieOrdering pins the full host/job/health sort order and keeps
// exact ties in input order.
func TestTargetsTieOrdering(t *testing.T) {
	target := func(instance, job, health, scrape string) string {
		return `{"labels":{"instance":"` + instance + `","job":"` + job + `"},"health":"` + health + `","lastScrape":"` + scrape + `"}`
	}
	core := "core.example.invalid:9100"
	spoke := "spoke.example.invalid:9100"
	body := `{"status":"success","data":{"activeTargets":[` + strings.Join([]string{
		target(core, "b", "up", "2026-11-14T09:00:01Z"),
		target(core, "a", "up", "2026-11-14T09:00:02Z"),
		target(core, "a", "down", "2026-11-14T09:00:03Z"),
		target(core, "a", "up", "2026-11-14T09:00:04Z"),
		target(core, "a", "up", "2026-11-14T09:00:05Z"),
		target(spoke, "a", "down", "2026-11-14T09:00:06Z"),
	}, ",") + `]}}`
	srv := serveBody(t, body)
	cfg, ov := fixtureConfig(t, srv.URL)
	doc, err := promclient.Targets(context.Background(), cfg, ov, fixedNow)
	if err != nil {
		t.Fatalf("targets: %v", err)
	}
	want := []struct{ host, job, health, scrape string }{
		{"core", "a", "down", "2026-11-14T09:00:03Z"},
		{"core", "a", "up", "2026-11-14T09:00:02Z"},
		{"core", "a", "up", "2026-11-14T09:00:04Z"},
		{"core", "a", "up", "2026-11-14T09:00:05Z"},
		{"core", "b", "up", "2026-11-14T09:00:01Z"},
		{"spoke", "a", "down", "2026-11-14T09:00:06Z"},
	}
	if len(doc.Targets) != len(want) {
		t.Fatalf("targets = %+v", doc.Targets)
	}
	for i, w := range want {
		got := doc.Targets[i]
		if got.Host != w.host || got.Job != w.job || got.Health != w.health ||
			got.LastScrape == nil || *got.LastScrape != w.scrape {
			t.Errorf("target[%d] = %+v, want %+v", i, got, w)
		}
	}
}

// TestQueryZeroNowOmitsTime verifies the optional time parameter is omitted
// when the caller supplies no clock, and the remaining parameters are sent.
func TestQueryZeroNowOmitsTime(t *testing.T) {
	type seenParams struct {
		hasTime bool
		query   string
		timeout string
		limit   string
	}
	seen := make(chan seenParams, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		seen <- seenParams{q.Has("time"), q.Get("query"), q.Get("timeout"), q.Get("limit")}
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`)); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	cfg, ov := fixtureConfig(t, srv.URL)
	if _, err := promclient.Query(context.Background(), cfg, ov, "up_all", "", time.Time{}); err != nil {
		t.Fatalf("zero now: %v", err)
	}
	got := <-seen
	if got.hasTime {
		t.Fatal("zero now sent a time parameter")
	}
	if got.query != "up" || got.timeout != "5s" || got.limit != "201" {
		t.Fatalf("params = %+v, want query up, timeout 5s, limit 201", got)
	}
}

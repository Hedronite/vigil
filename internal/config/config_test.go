package config_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Hedronite/vigil/internal/config"
	"github.com/Hedronite/vigil/internal/exitcode"
)

func repoRoot(tb testing.TB) string {
	tb.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		tb.Fatal("cannot locate the test file")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

func writeFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

func codeOf(t *testing.T, err error) int {
	t.Helper()
	var cfgErr *config.Error
	if !errors.As(err, &cfgErr) {
		t.Fatalf("error %v is not a *config.Error", err)
	}
	return cfgErr.Code
}

// wildcardFixture names the fixtures whose defect is a wildcard listen, which
// refuses to start (5) rather than reading as a typo (3).
func wildcardFixture(name string) bool {
	switch {
	case name == "listen-wildcard.yaml", name == "listen-empty-host.yaml":
		return true
	case strings.HasPrefix(name, "listen-unspecified"):
		return true
	case strings.HasPrefix(name, "listen-mapped"):
		return true
	}
	return false
}

// TestConfigFixtures proves the loader and the schema agree on every fixture:
// a valid fixture loads, an invalid one is refused with the code the fixture's
// defect implies.
func TestConfigFixtures(t *testing.T) {
	root := repoRoot(t)
	valid, err := filepath.Glob(filepath.Join(root, "testdata", "config", "valid", "*.yaml"))
	if err != nil {
		t.Fatalf("glob valid configs: %v", err)
	}
	invalid, err := filepath.Glob(filepath.Join(root, "testdata", "config", "invalid", "*.yaml"))
	if err != nil {
		t.Fatalf("glob invalid configs: %v", err)
	}
	if len(valid) == 0 || len(invalid) == 0 {
		t.Fatalf("found %d valid and %d invalid config fixtures", len(valid), len(invalid))
	}
	for _, path := range valid {
		if _, err := config.Load(path); err != nil {
			t.Errorf("valid/%s: %v", filepath.Base(path), err)
		}
	}
	for _, path := range invalid {
		name := filepath.Base(path)
		_, err := config.Load(path)
		if err == nil {
			t.Errorf("invalid/%s: loaded, want a refusal", name)
			continue
		}
		want := exitcode.Usage
		if wildcardFixture(name) {
			want = exitcode.Startup
		}
		if got := codeOf(t, err); got != want {
			t.Errorf("invalid/%s: exit %d, want %d (%v)", name, got, want, err)
		}
	}
}

// TestOverlayFixtures does the same for the overlay.
func TestOverlayFixtures(t *testing.T) {
	root := repoRoot(t)
	for _, path := range mustGlob(t, filepath.Join(root, "testdata", "overlay", "valid", "*.yaml")) {
		if _, err := config.LoadOverlay(path); err != nil {
			t.Errorf("overlay/valid/%s: %v", filepath.Base(path), err)
		}
	}
	for _, path := range mustGlob(t, filepath.Join(root, "testdata", "overlay", "invalid", "*.yaml")) {
		if _, err := config.LoadOverlay(path); err == nil {
			t.Errorf("overlay/invalid/%s: loaded, want a refusal", filepath.Base(path))
		}
	}
}

func mustGlob(t *testing.T, pattern string) []string {
	t.Helper()
	paths, err := filepath.Glob(pattern)
	if err != nil || len(paths) == 0 {
		t.Fatalf("glob %s: %v", pattern, err)
	}
	return paths
}

const minimal = `apiVersion: vigil.config/v0
authorities:
  - id: simplex
    path_ref: /var/lib/vigil/simplex.json
`

// TestDefaults proves a config that says nothing optional still yields the
// frozen defaults.
func TestDefaults(t *testing.T) {
	dir := t.TempDir()
	c, err := config.Load(writeFile(t, dir, "c.yaml", minimal+`queries:
  - name: up_by_host
    backend: prom
    expr: 'up{job="node"}'
`+`backends:
  - id: prom
    kind: prom
`))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.Listen != config.DefaultListen {
		t.Errorf("listen = %q, want %q", c.Listen, config.DefaultListen)
	}
	q, ok := c.Query("up_by_host")
	if !ok {
		t.Fatal("query not found")
	}
	if q.Timeout != config.DefaultQueryTimeout || q.MaxSeries != config.DefaultMaxSeries {
		t.Errorf("query defaults = %q/%d, want %q/%d", q.Timeout, q.MaxSeries, config.DefaultQueryTimeout, config.DefaultMaxSeries)
	}
}

// TestRefusals covers the rules that the fixtures do not, each with the exit
// code the operator will see.
func TestRefusals(t *testing.T) {
	cases := []struct {
		name string
		body string
		want int
	}{
		{
			name: "duplicate backend id",
			body: minimal + "backends:\n  - id: prom\n    kind: prom\n  - id: prom\n    kind: grafana\n",
			want: exitcode.Usage,
		},
		{
			name: "duplicate query name",
			body: minimal + "backends:\n  - id: prom\n    kind: prom\nqueries:\n  - name: q\n    backend: prom\n    expr: up\n  - name: q\n    backend: prom\n    expr: up\n",
			want: exitcode.Usage,
		},
		{
			name: "query names an undeclared backend",
			body: minimal + "queries:\n  - name: q\n    backend: prom\n    expr: up\n",
			want: exitcode.Usage,
		},
		{
			name: "second template variable",
			body: minimal + `backends:
  - id: prom
    kind: prom
queries:
  - name: q
    backend: prom
    expr: 'rate(x[5m]){{.pod}}'
`,
			want: exitcode.Usage,
		},
		{
			name: "bare template",
			body: minimal + `backends:
  - id: prom
    kind: prom
queries:
  - name: q
    backend: prom
    expr: 'up{{host}}'
`,
			want: exitcode.Usage,
		},
		{
			name: "locator traversal",
			body: `apiVersion: vigil.config/v0
authorities:
  - id: simplex
    path_ref: /var/lib/../etc/shadow
`,
			want: exitcode.Usage,
		},
		{
			name: "locator is a URL",
			body: `apiVersion: vigil.config/v0
authorities:
  - id: simplex
    path_ref: https://example.invalid/simplex.json
`,
			want: exitcode.Usage,
		},
		{
			name: "wildcard listen",
			body: `apiVersion: vigil.config/v0
listen: "0.0.0.0:10082"
authorities:
  - id: simplex
    path_ref: env:VIGIL_SIMPLEX_PATH
`,
			want: exitcode.Startup,
		},
		{
			name: "mapped unspecified listen",
			body: `apiVersion: vigil.config/v0
listen: "[::ffff:0:0]:10082"
authorities:
  - id: simplex
    path_ref: env:VIGIL_SIMPLEX_PATH
`,
			want: exitcode.Startup,
		},
		{
			// A zero-padded address is malformed rather than unspecified: it
			// never names an interface, so it is a typo to refuse at 3.
			name: "zero-padded wildcard",
			body: `apiVersion: vigil.config/v0
listen: "00.00.00.00:10082"
authorities:
  - id: simplex
    path_ref: env:VIGIL_SIMPLEX_PATH
`,
			want: exitcode.Usage,
		},
		{
			name: "port zero",
			body: `apiVersion: vigil.config/v0
listen: "127.0.0.1:0"
authorities:
  - id: simplex
    path_ref: env:VIGIL_SIMPLEX_PATH
`,
			want: exitcode.Usage,
		},
		{
			name: "unknown key",
			body: minimal + "listen_extra: true\n",
			want: exitcode.Usage,
		},
		{
			name: "authority id outside the contract",
			body: `apiVersion: vigil.config/v0
authorities:
  - id: grafana
    path_ref: env:VIGIL_GRAFANA_PATH
`,
			want: exitcode.Usage,
		},
		{
			name: "push with path_ref",
			body: `apiVersion: vigil.config/v0
authorities:
  - id: simplex
    via: push
    path_ref: env:VIGIL_SIMPLEX_PATH
tokens:
  testimony_file: env:VIGIL_TESTIMONY_TOKEN_FILE
`,
			want: exitcode.Usage,
		},
		{
			name: "push without testimony token",
			body: `apiVersion: vigil.config/v0
authorities:
  - id: simplex
    via: push
`,
			want: exitcode.Usage,
		},
		{
			name: "unknown via",
			body: `apiVersion: vigil.config/v0
authorities:
  - id: simplex
    via: poll
    path_ref: env:VIGIL_SIMPLEX_PATH
`,
			want: exitcode.Usage,
		},
		{
			name: "duplicate authority id",
			body: `apiVersion: vigil.config/v0
authorities:
  - id: simplex
    path_ref: env:VIGIL_SIMPLEX_PATH
  - id: simplex
    path_ref: env:VIGIL_SIMPLEX_PATH
`,
			want: exitcode.Usage,
		},
		{
			name: "push authority bad stale_after",
			body: `apiVersion: vigil.config/v0
authorities:
  - id: simplex
    via: push
    stale_after: 0s
tokens:
  testimony_file: env:VIGIL_TESTIMONY_TOKEN_FILE
`,
			want: exitcode.Usage,
		},
		{
			name: "testimony locator invalid",
			body: `apiVersion: vigil.config/v0
authorities:
  - id: simplex
    via: push
tokens:
  testimony_file: https://example.invalid/t
`,
			want: exitcode.Usage,
		},
	}
	dir := t.TempDir()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.Load(writeFile(t, dir, strings.ReplaceAll(tc.name, " ", "-")+".yaml", tc.body))
			if err == nil {
				t.Fatal("loaded, want a refusal")
			}
			if got := codeOf(t, err); got != tc.want {
				t.Fatalf("exit %d, want %d (%v)", got, tc.want, err)
			}
		})
	}
}

// TestListenSpellings proves the loader rejects every wildcard spelling and
// accepts the loopback controls, matching the schema's fixtures.
func TestListenSpellings(t *testing.T) {
	dir := t.TempDir()
	body := func(listen string) string {
		return "apiVersion: vigil.config/v0\nlisten: \"" + listen + "\"\nauthorities:\n  - id: simplex\n    path_ref: env:VIGIL_SIMPLEX_PATH\n"
	}
	cases := map[string]bool{ // true = accepted
		"127.0.0.1:10082":            true,
		"[::1]:10082":                true,
		":10082":                     false,
		"0.0.0.0:10082":              false,
		"[::]:10082":                 false,
		"[0::]:10082":                false,
		"[::0]:10082":                false,
		"[0000::]:10082":             false,
		"[0:0::]:10082":              false,
		"[0:0:0:0:0:0:0:0]:10082":    false,
		"[::ffff:0.0.0.0]:10082":     false,
		"[::ffff:0:0]:10082":         false,
		"[::FFFF:0000:0000]:10082":   false,
		"[0:0:0:0:0:ffff:0:0]:10082": false,
		"[::ffff:127.0.0.1]:10082":   true,
		"localhost:10082":            false,
		"127.0.0.1:0":                false,
		"127.0.0.1:65536":            false,
	}
	i := 0
	for listen, wantOK := range cases {
		i++
		_, err := config.Load(writeFile(t, dir, "l"+string(rune('a'+i%26))+string(rune('a'+i/26))+".yaml", body(listen)))
		if wantOK && err != nil {
			t.Errorf("%s: %v", listen, err)
		}
		if !wantOK && err == nil {
			t.Errorf("%s: accepted, want a refusal", listen)
		}
	}
}

// TestOverlayRules covers the overlay rules that the fixtures do not.
func TestOverlayRules(t *testing.T) {
	cases := []struct {
		name string
		body string
		want int
	}{
		{"dot segment", `apiVersion: vigil.overlay/v0
backends:
  - id: prom
    address: http://prom.example.invalid:9090/../admin
`, exitcode.Usage},
		{"credentials", `apiVersion: vigil.overlay/v0
backends:
  - id: prom
    address: http://user:pass@prom.example.invalid:9090
`, exitcode.Usage},
		{"query string", `apiVersion: vigil.overlay/v0
backends:
  - id: prom
    address: http://prom.example.invalid:9090/?x=1
`, exitcode.Usage},
		{"duplicate slug", `apiVersion: vigil.overlay/v0
backends:
  - id: prom
    address: http://prom.example.invalid:9090
hosts:
  - slug: core
    instances: [core.example.invalid:9100]
  - slug: core
    instances: [core.example.invalid:9101]
`, exitcode.Usage},
		{"instance claimed twice", `apiVersion: vigil.overlay/v0
backends:
  - id: prom
    address: http://prom.example.invalid:9090
hosts:
  - slug: core
    instances: [core.example.invalid:9100]
  - slug: spoke
    instances: [core.example.invalid:9100]
`, exitcode.Usage},
		{"no instances", `apiVersion: vigil.overlay/v0
backends:
  - id: prom
    address: http://prom.example.invalid:9090
hosts:
  - slug: core
    instances: []
`, exitcode.Usage},
		{"instance is a path", `apiVersion: vigil.overlay/v0
backends:
  - id: prom
    address: http://prom.example.invalid:9090
hosts:
  - slug: core
    instances: ["/etc/passwd"]
`, exitcode.Usage},
	}
	dir := t.TempDir()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.LoadOverlay(writeFile(t, dir, strings.ReplaceAll(tc.name, " ", "-")+".yaml", tc.body))
			if err == nil {
				t.Fatal("loaded, want a refusal")
			}
			if got := codeOf(t, err); got != tc.want {
				t.Fatalf("exit %d, want %d (%v)", got, tc.want, err)
			}
		})
	}
}

// TestBind checks the cross-document references.
func TestBind(t *testing.T) {
	dir := t.TempDir()
	cfg, err := config.Load(writeFile(t, dir, "c.yaml", minimal+`backends:
  - id: prom
    kind: prom
    vantage: lab
queries:
  - name: q
    backend: prom
    expr: up
`))
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if b, ok := cfg.Backend("prom"); !ok || b.Vantage != "lab" {
		t.Fatalf("backend vantage = %+v", b)
	}

	good, err := config.LoadOverlay(writeFile(t, dir, "o.yaml", `apiVersion: vigil.overlay/v0
backends:
  - id: prom
    address: http://prom.example.invalid:9090
hosts:
  - slug: core
    instances: [core.example.invalid:9100]
`))
	if err != nil {
		t.Fatalf("load overlay: %v", err)
	}
	if err := good.Bind(cfg); err != nil {
		t.Fatalf("bind: %v", err)
	}
	if slug, ok := good.SlugFor("core.example.invalid:9100"); !ok || slug != "core" {
		t.Fatalf("slug = %q, %v", slug, ok)
	}
	if addr, ok := good.Address("prom"); !ok || addr != "http://prom.example.invalid:9090" {
		t.Fatalf("address = %q, %v", addr, ok)
	}

	undeclared, err := config.LoadOverlay(writeFile(t, dir, "o2.yaml", `apiVersion: vigil.overlay/v0
backends:
  - id: grafana
    address: http://grafana.example.invalid:3000
`))
	if err != nil {
		t.Fatalf("load overlay: %v", err)
	}
	if err := undeclared.Bind(cfg); err == nil {
		t.Fatal("bound an overlay naming an undeclared backend")
	}

	cfg2, err := config.Load(writeFile(t, dir, "c2.yaml", minimal+`backends:
  - id: prom
    kind: prom
  - id: grafana
    kind: grafana
queries:
  - name: q
    backend: grafana
    expr: up
`))
	if err != nil {
		t.Fatalf("load second config: %v", err)
	}
	err = good.Bind(cfg2)
	if err == nil {
		t.Fatal("bound a config whose query has no overlay address")
	}
	var ce *config.Error
	if !errors.As(err, &ce) || ce.Code != exitcode.Usage || ce.Field != "queries.q.backend" {
		t.Fatalf("missing address error = %v, want usage at queries.q.backend", err)
	}
	if !strings.Contains(fmt.Sprint(ce), "queries.q.backend") {
		t.Errorf("error text = %q, want the field path", ce)
	}
}

func TestConfigErrorFormatting(t *testing.T) {
	withoutField := &config.Error{Code: exitcode.Usage, File: "config.yaml", Msg: "bad value"}
	if got := fmt.Sprint(withoutField); got != "config.yaml: bad value" {
		t.Errorf("Error() without field = %q", got)
	}
	withField := &config.Error{Code: exitcode.Usage, File: "config.yaml", Field: "listen", Msg: "bad value"}
	if got := fmt.Sprint(withField); got != "config.yaml: listen: bad value" {
		t.Errorf("Error() with field = %q", got)
	}
}

// FuzzConfig proves the loader never panics and never returns a half-valid
// config: anything it accepts satisfies the rules again.
func FuzzConfig(f *testing.F) {
	root := repoRoot(f)
	for _, pattern := range []string{
		filepath.Join(root, "testdata", "config", "valid", "*.yaml"),
		filepath.Join(root, "testdata", "config", "invalid", "*.yaml"),
	} {
		paths, err := filepath.Glob(pattern)
		if err != nil {
			f.Fatalf("glob %s: %v", pattern, err)
		}
		for _, path := range paths {
			if b, err := os.ReadFile(path); err == nil {
				f.Add(b)
			}
		}
	}
	f.Add([]byte(minimal))
	f.Add([]byte(""))
	f.Add([]byte("apiVersion: vigil.config/v0\nlisten: \"[::]:1\"\n"))

	dir := f.TempDir()
	f.Fuzz(func(t *testing.T, data []byte) {
		path := filepath.Join(dir, "fuzz.yaml")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Skipf("write: %v", err)
		}
		c, err := config.Load(path)
		if err != nil {
			var cfgErr *config.Error
			if !errors.As(err, &cfgErr) {
				t.Fatalf("untyped error: %v", err)
			}
			if cfgErr.Code != exitcode.Usage && cfgErr.Code != exitcode.Startup {
				t.Fatalf("unexpected exit code %d", cfgErr.Code)
			}
			return
		}
		if c.APIVersion != config.ConfigMajor {
			t.Fatalf("accepted major %q", c.APIVersion)
		}
		if c.Listen == "" {
			t.Fatal("accepted a config with no listen address")
		}
		if _, err := config.Load(path); err != nil {
			t.Fatalf("accepted then refused: %v", err)
		}
	})
}

func TestConfigDeclaration(t *testing.T) {
	dir := t.TempDir()
	digest := "sha256:" + strings.Repeat("b2", 32)
	cfgBody := func(line string) string {
		return "apiVersion: vigil.config/v0\n" + line + "authorities:\n  - id: simplex\n    path_ref: env:VIGIL_SIMPLEX_PATH\n"
	}

	c, err := config.Load(writeFile(t, dir, "valid.yaml", cfgBody("declaration: "+digest+"\n")))
	if err != nil {
		t.Fatalf("valid declaration rejected: %v", err)
	}
	if c.Declaration == nil || *c.Declaration != digest {
		t.Fatalf("Declaration = %v, want %q", c.Declaration, digest)
	}

	for _, tc := range []struct {
		name, line string
	}{
		{"omitted", ""},
		{"null", "declaration: null\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := config.Load(writeFile(t, dir, tc.name+".yaml", cfgBody(tc.line)))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if c.Declaration != nil {
				t.Fatalf("Declaration = %q, want nil", *c.Declaration)
			}
		})
	}

	for _, tc := range []struct {
		name, line string
	}{
		{"empty string", "declaration: \"\"\n"},
		{"short hex", "declaration: sha256:abcd\n"},
		{"uppercase", "declaration: sha256:" + strings.Repeat("AB", 32) + "\n"},
		{"integer", "declaration: 123\n"},
	} {
		t.Run("invalid "+tc.name, func(t *testing.T) {
			_, err := config.Load(writeFile(t, dir, "bad-"+strings.ReplaceAll(tc.name, " ", "-")+".yaml", cfgBody(tc.line)))
			if err == nil {
				t.Fatal("expected rejection")
			}
			if got := codeOf(t, err); got != exitcode.Usage {
				t.Fatalf("code = %d, want %d", got, exitcode.Usage)
			}
		})
	}
}

// TestConfigValidationEdges covers the validation helpers' rejection branches
// that the fixture set does not reach.
func TestConfigValidationEdges(t *testing.T) {
	const withProm = minimal + "backends:\n  - id: prom\n    kind: prom\n"
	cases := map[string]string{
		"bad backend id":        minimal + "backends:\n  - id: 1prom\n    kind: prom\n",
		"unknown backend kind":  minimal + "backends:\n  - id: prom\n    kind: loki\n",
		"bad backend vantage":   minimal + "backends:\n  - id: prom\n    kind: prom\n    vantage: Bad\n",
		"bad query name":        withProm + "queries:\n  - name: Q\n    backend: prom\n    expr: up\n",
		"bad query timeout":     withProm + "queries:\n  - name: q\n    backend: prom\n    expr: up\n    timeout: 0s\n",
		"negative max series":   withProm + "queries:\n  - name: q\n    backend: prom\n    expr: up\n    max_series: -1\n",
		"max series over cap":   withProm + "queries:\n  - name: q\n    backend: prom\n    expr: up\n    max_series: 201\n",
		"empty query expr":      withProm + "queries:\n  - name: q\n    backend: prom\n    expr: \"\"\n",
		"multi-line query expr": withProm + "queries:\n  - name: q\n    backend: prom\n    expr: \"up\\n\"\n",
		"long query expr":       withProm + "queries:\n  - name: q\n    backend: prom\n    expr: \"" + strings.Repeat("a", 2049) + "\"\n",
	}
	dir := t.TempDir()
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := config.Load(writeFile(t, dir, strings.ReplaceAll(name, " ", "-")+".yaml", body))
			if err == nil {
				t.Fatal("loaded, want a refusal")
			}
			if got := codeOf(t, err); got != exitcode.Usage {
				t.Fatalf("exit %d, want %d (%v)", got, exitcode.Usage, err)
			}
		})
	}
}

// TestConfigValidationBoundaries accepts the exact maximum sizes the checks
// compare against.
func TestConfigValidationBoundaries(t *testing.T) {
	dir := t.TempDir()
	expr := strings.Repeat("a", 2048)
	for _, maxSeries := range []int{1, 200} {
		body := minimal + "backends:\n  - id: prom\n    kind: prom\nqueries:\n  - name: q\n    backend: prom\n    expr: \"" + expr + "\"\n    timeout: 10s\n    max_series: " + fmt.Sprint(maxSeries) + "\n"
		c, err := config.Load(writeFile(t, dir, "boundary"+fmt.Sprint(maxSeries)+".yaml", body))
		if err != nil {
			t.Fatalf("max_series %d: load boundary config: %v", maxSeries, err)
		}
		q, ok := c.Query("q")
		if !ok || len(q.Expr) != 2048 || q.Timeout != "10s" || q.MaxSeries != maxSeries {
			t.Fatalf("max_series %d: query = %+v ok=%v", maxSeries, q, ok)
		}
	}
}

// TestOverlayValidationEdges covers overlay validation and address-shape
// rejection branches.
func TestOverlayValidationEdges(t *testing.T) {
	cases := map[string]string{
		"bad backend slug": `apiVersion: vigil.overlay/v0
backends:
  - id: 1prom
    address: http://prom.example.invalid:9090
`,
		"duplicate backend id": `apiVersion: vigil.overlay/v0
backends:
  - id: prom
    address: http://a.example.invalid:9090
  - id: prom
    address: http://b.example.invalid:9090
`,
		"bad host slug": `apiVersion: vigil.overlay/v0
backends:
  - id: prom
    address: http://prom.example.invalid:9090
hosts:
  - slug: 1core
    instances: [core.example.invalid:9100]
`,
		"malformed address": `apiVersion: vigil.overlay/v0
backends:
  - id: prom
    address: "http://[::1"
`,
		"address scheme": `apiVersion: vigil.overlay/v0
backends:
  - id: prom
    address: ftp://prom.example.invalid:9090
`,
		"address no host": `apiVersion: vigil.overlay/v0
backends:
  - id: prom
    address: "http:///path"
`,
		"address fragment": `apiVersion: vigil.overlay/v0
backends:
  - id: prom
    address: "http://prom.example.invalid:9090/#frag"
`,
	}
	dir := t.TempDir()
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := config.LoadOverlay(writeFile(t, dir, strings.ReplaceAll(name, " ", "-")+".yaml", body))
			if err == nil {
				t.Fatal("loaded, want a refusal")
			}
			if got := codeOf(t, err); got != exitcode.Usage {
				t.Fatalf("exit %d, want %d (%v)", got, exitcode.Usage, err)
			}
		})
	}
}

// TestOverlayHTTPSAddressAccepted keeps both accepted schemes live.
func TestOverlayHTTPSAddressAccepted(t *testing.T) {
	dir := t.TempDir()
	_, err := config.LoadOverlay(writeFile(t, dir, "https.yaml", `apiVersion: vigil.overlay/v0
backends:
  - id: prom
    address: https://prom.example.invalid:9090
`))
	if err != nil {
		t.Fatalf("https overlay: %v", err)
	}
}

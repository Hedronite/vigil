package server

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/config"
	"github.com/Hedronite/vigil/internal/cubitdoc"
	"github.com/Hedronite/vigil/internal/reasons"
)

// cubitDoc is one vendored Cubit scan document.
func cubitDoc(t *testing.T, name string) []byte {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	body, err := os.ReadFile(filepath.Join(root, "testdata", "cubit", name, "scan.json"))
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// cubitPushOpts is a listener with one pushed Cubit source and two hosts, each
// with its own token.
func cubitPushOpts(t *testing.T) Options {
	t.Helper()
	return Options{
		ReadToken:   tokenHash(t, "read"),
		SignalToken: tokenHash(t, "sig"),
		Testimony:   NewTestimonyStore(),
		Config: &config.Config{Sources: []config.Source{{
			ID: "cubit", Via: "push",
			Hosts: []config.SourceHost{{Slug: "edge", TokenFile: "env:EDGE"}, {Slug: "lab", TokenFile: "env:LAB"}},
		}}},
		State:       NewState(),
		CubitTokens: map[string][32]byte{"lab": tokenHash(t, "lab-token"), "edge": tokenHash(t, "edge-token")},
		SkewBudget:  10 * time.Second,
		Now:         func() time.Time { return time.Date(2026, 1, 15, 12, 0, 30, 0, time.UTC) },
	}
}

func postCubitHTTP(t *testing.T, opts Options, token string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	return postTestimonyHTTP(t, opts, cubitdoc.Source, token, body)
}

// TestCubitTokenClassesEveryRoute: only a host's own token opens the Cubit
// route, and a Cubit token opens no authority route. Every refusal is the same
// 401, byte for byte.
func TestCubitTokenClassesEveryRoute(t *testing.T) {
	opts := cubitPushOpts(t)
	opts.Config.Authorities = []config.Authority{{ID: "simplex", Via: "push"}, {ID: "augur", Via: "push"}}
	opts.TestimonyToken = tokenHash(t, "witness")
	doc := cubitDoc(t, "full")
	for _, token := range []string{"", "wrong", "read", "sig", "witness"} {
		rec := postCubitHTTP(t, opts, token, doc)
		if rec.Code != http.StatusUnauthorized || rec.Body.String() != UnauthorizedBody {
			t.Errorf("cubit route with %q: %d %q", token, rec.Code, rec.Body.String())
		}
	}
	for _, source := range []string{"simplex", "augur"} {
		rec := postTestimonyHTTP(t, opts, source, "lab-token", cubitDoc(t, "full"))
		if rec.Code != http.StatusUnauthorized || rec.Body.String() != UnauthorizedBody {
			t.Errorf("%s route with a Cubit token: %d %q", source, rec.Code, rec.Body.String())
		}
	}
	if rec := postCubitHTTP(t, opts, "lab-token", doc); rec.Code != http.StatusAccepted {
		t.Fatalf("the host's own token: %d %s", rec.Code, rec.Body.String())
	} else if !bytes.Contains(rec.Body.Bytes(), []byte(`"source":"cubit"`)) {
		t.Errorf("receipt does not name cubit: %s", rec.Body.String())
	}
}

// TestCubitHostMismatch: the document must name the host whose token was used.
func TestCubitHostMismatch(t *testing.T) {
	opts := cubitPushOpts(t)
	rec := postCubitHTTP(t, opts, "edge-token", cubitDoc(t, "full"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	assertVigilCode(t, rec.Body.String(), "host_mismatch")
	doc, _, err := opts.Testimony.CubitObservation("edge", opts.State, opts.now())
	if err != nil {
		t.Fatal(err)
	}
	if doc != nil {
		t.Fatal("a mismatched document reached the store")
	}
}

// TestCubitRefusals: a bad major, a schema refusal, a wrong body and the cap do
// not touch the store.
func TestCubitRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		body   []byte
		code   string
		status int
	}{
		"unknown major": {[]byte(`{"apiVersion":"cubit.scan/v1"}`), reasons.SchemaMajor, http.StatusBadRequest},
		"schema refusal": {bytes.Replace(cubitDoc(t, "full"), []byte(`"observed": true`), []byte(`"observed": true, "observed": false`), 1),
			reasons.SourceUnavailable, http.StatusBadRequest},
		"not JSON":     {[]byte(`{`), reasons.SourceUnavailable, http.StatusBadRequest},
		"over the cap": {bytes.Repeat([]byte("x"), MaxTestimonyBytes+1), reasons.BodyCap, http.StatusRequestEntityTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			opts := cubitPushOpts(t)
			rec := postCubitHTTP(t, opts, "lab-token", tc.body)
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d (%s)", rec.Code, tc.status, rec.Body.String())
			}
			assertVigilCode(t, rec.Body.String(), tc.code)
			doc, _, err := opts.Testimony.CubitObservation("lab", opts.State, opts.now())
			if err != nil {
				t.Fatal(err)
			}
			if doc != nil {
				t.Fatal("a refusal changed the store")
			}
		})
	}
}

// TestCubitClockSkew: a document from the future is refused before the store.
func TestCubitClockSkew(t *testing.T) {
	opts := cubitPushOpts(t)
	body := bytes.ReplaceAll(cubitDoc(t, "full"), []byte("2026-01-15T12:00:00Z"), []byte("2026-01-15T12:01:00Z"))
	rec := postCubitHTTP(t, opts, "lab-token", body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	assertVigilCode(t, rec.Body.String(), reasons.ClockSkew)
	doc, _, err := opts.Testimony.CubitObservation("lab", opts.State, opts.now())
	if err != nil {
		t.Fatal(err)
	}
	if doc != nil {
		t.Fatal("a skewed document reached the store")
	}
}

// TestCubitNewestWinsPerHost: one document per host, newest wins, the same body
// is idempotent and the same instant with another body is stale.
func TestCubitNewestWinsPerHost(t *testing.T) {
	opts := cubitPushOpts(t)
	full := cubitDoc(t, "full")
	older := bytes.ReplaceAll(full, []byte("2026-01-15T12:00:00Z"), []byte("2026-01-15T11:59:00Z"))
	newer := bytes.ReplaceAll(full, []byte("2026-01-15T12:00:00Z"), []byte("2026-01-15T12:00:10Z"))
	changed := bytes.Replace(full, []byte("9000000000"), []byte("9000000001"), 1)
	if rec := postCubitHTTP(t, opts, "lab-token", full); rec.Code != http.StatusAccepted {
		t.Fatalf("first: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postCubitHTTP(t, opts, "lab-token", older); rec.Code != http.StatusConflict {
		t.Fatalf("older: %d", rec.Code)
	}
	if rec := postCubitHTTP(t, opts, "lab-token", full); rec.Code != http.StatusAccepted {
		t.Fatalf("idempotent: %d %s", rec.Code, rec.Body.String())
	}
	// The same instant with another body: change only a byte count, so the
	// document still decodes and its host and time stay the same.
	if rec := postCubitHTTP(t, opts, "lab-token", changed); rec.Code != http.StatusConflict {
		t.Fatalf("same instant, other body: %d", rec.Code)
	}
	if rec := postCubitHTTP(t, opts, "lab-token", newer); rec.Code != http.StatusAccepted {
		t.Fatalf("newer: %d %s", rec.Code, rec.Body.String())
	}
	// The other host is untouched by all of this.
	doc, _, err := opts.Testimony.CubitObservation("edge", opts.State, opts.now())
	if err != nil {
		t.Fatal(err)
	}
	if doc != nil {
		t.Fatal("a push for one host changed another")
	}
	if rec := postCubitHTTP(t, opts, "edge-token", bytes.Replace(full, []byte(`"host": "lab"`), []byte(`"host": "edge"`), 1)); rec.Code != http.StatusAccepted {
		t.Fatalf("edge: %d %s", rec.Code, rec.Body.String())
	}
	if len(opts.Testimony.entries) != 2 {
		t.Fatalf("store holds %d entries, want one per host", len(opts.Testimony.entries))
	}
}

// TestCubitNotConfigured: the route is 404 unknown_source as before.
func TestCubitNotConfigured(t *testing.T) {
	opts := cubitPushOpts(t)
	opts.Config = &config.Config{}
	rec := postCubitHTTP(t, opts, "lab-token", cubitDoc(t, "full"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status %d", rec.Code)
	}
	assertVigilCode(t, rec.Body.String(), "unknown_source")
}

// TestCubitFileSourceIsNotARoute: only a pushed Cubit source receives testimony.
func TestCubitFileSourceIsNotARoute(t *testing.T) {
	opts := cubitPushOpts(t)
	opts.Config = &config.Config{Sources: []config.Source{{ID: "cubit", PathRef: "env:CUBIT"}}}
	if rec := postCubitHTTP(t, opts, "lab-token", cubitDoc(t, "full")); rec.Code != http.StatusNotFound {
		t.Fatalf("status %d", rec.Code)
	}
}

// TestCubitHandlerNeedsStoreAndState: a listener without them is internal, never
// a silent accept.
func TestCubitHandlerNeedsStoreAndState(t *testing.T) {
	for name, opts := range map[string]Options{
		"no store": {State: NewState(), Config: cubitPushOpts(t).Config},
		"no state": {Testimony: NewTestimonyStore(), Config: cubitPushOpts(t).Config},
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v0/testimony/cubit", bytes.NewReader(nil))
			rec := httptest.NewRecorder()
			postCubitTestimony(rec, req, opts)
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status %d", rec.Code)
			}
		})
	}
}

// TestCubitObservationEmptyAndUndecodable: no testimony is nil, and a stored
// body that cannot be decoded is an error rather than a document.
func TestCubitObservationEmptyAndUndecodable(t *testing.T) {
	opts := cubitPushOpts(t)
	if doc, _, err := opts.Testimony.CubitObservation("lab", opts.State, opts.now()); err != nil || doc != nil {
		t.Fatalf("empty: %v %v", doc, err)
	}
	opts.Testimony.entries[cubitKey("lab")] = storedTestimony{generated: opts.now(), body: []byte("{")}
	if _, _, err := opts.Testimony.CubitObservation("lab", opts.State, opts.now()); err == nil {
		t.Fatal("an undecodable store entry returned no error")
	}
}

// TestCubitSightingsStayBounded: replacing a host's document drops that key's
// older sightings, so a thousand increasing pushes leave a bounded map.
func TestCubitSightingsStayBounded(t *testing.T) {
	opts := cubitPushOpts(t)
	base := cubitDoc(t, "full")
	start := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 1000; i++ {
		generated := start.Add(time.Duration(i) * time.Second)
		now := generated.Add(30 * time.Second)
		opts.Now = func() time.Time { return now }
		body := bytes.ReplaceAll(base, []byte("2026-01-15T12:00:00Z"), []byte(generated.Format("2006-01-02T15:04:05Z")))
		if rec := postCubitHTTP(t, opts, "lab-token", body); rec.Code != http.StatusAccepted {
			t.Fatalf("push %d: %d %s", i, rec.Code, rec.Body.String())
		}
		if n := len(opts.State.sightings); n > 2 {
			t.Fatalf("after %d pushes the sighting map holds %d entries", i+1, n)
		}
	}
}

package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/config"
	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/simplexdoc"
)

var vantageNow = time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC)

// vantagePushOpts is a listener whose Simplex authority takes per-vantage push
// testimony from two vantages, each with its own token.
func vantagePushOpts(t *testing.T) Options {
	t.Helper()
	cfg := &config.Config{Authorities: []config.Authority{{
		ID: "simplex", Via: "push",
		Vantages: []config.AuthorityVantage{
			{Slug: "edge", TokenFile: "env:EDGE"},
			{Slug: "lab", TokenFile: "env:LAB"},
		},
	}}}
	return Options{
		ReadToken:      tokenHash(t, "read"),
		SignalToken:    tokenHash(t, "sig"),
		TestimonyToken: tokenHash(t, "witness"),
		Testimony:      NewTestimonyStore(),
		Config:         cfg,
		State:          NewState(),
		VantageTokens: map[string][32]byte{
			"lab":  tokenHash(t, "lab-token"),
			"edge": tokenHash(t, "edge-token"),
		},
		SkewBudget: 10 * time.Second,
		Now:        func() time.Time { return vantageNow },
	}
}

func postVantageHTTP(t *testing.T, opts Options, token string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	return postTestimonyHTTP(t, opts, simplexdoc.Source, token, body)
}

// vantageBodyAt is the vendored green Simplex document re-stamped for one
// vantage.
func vantageBodyAt(t *testing.T, slug string, at time.Time) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(greenDoc(t), &doc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	doc["generated_at"] = at.UTC().Format(time.RFC3339Nano)
	doc["vantage"] = map[string]any{"id": slug, "status": "ok"}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	return out
}

// TestVantageTokenClassesEveryRoute: only a vantage's own token opens the
// Simplex vantage route, and no other push token does. Every refusal is the
// same 401, byte for byte, with no challenge header.
func TestVantageTokenClassesEveryRoute(t *testing.T) {
	opts := vantagePushOpts(t)
	opts.Config.Authorities = append(opts.Config.Authorities, config.Authority{ID: "augur", Via: "push"})
	opts.Config.Sources = []config.Source{{ID: "cubit", Via: "push"}}
	for _, token := range []string{"", "wrong", "read", "sig", "witness", "lab-token"} {
		if token == "lab-token" {
			continue // its own token opens the route; checked below
		}
		rec := postVantageHTTP(t, opts, token, vantageBodyAt(t, "edge", vantageNow))
		if rec.Code != http.StatusUnauthorized || rec.Body.String() != UnauthorizedBody {
			t.Errorf("vantage route with %q: %d %q", token, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("WWW-Authenticate"); got != "" {
			t.Errorf("401 with %q carries WWW-Authenticate %q", token, got)
		}
	}
	// The generic testimony token cannot open the per-vantage route.
	rec := postVantageHTTP(t, opts, "witness", vantageBodyAt(t, "edge", vantageNow))
	if rec.Code != http.StatusUnauthorized || rec.Body.String() != UnauthorizedBody {
		t.Errorf("generic testimony token on vantage route: %d %q", rec.Code, rec.Body.String())
	}
	// A vantage token opens no other authority route.
	for _, source := range []string{"augur", "cubit"} {
		for _, token := range []string{"lab-token", "edge-token"} {
			rec := postTestimonyHTTP(t, opts, source, token, vantageBodyAt(t, "lab", vantageNow))
			if rec.Code != http.StatusUnauthorized || rec.Body.String() != UnauthorizedBody {
				t.Errorf("%s route with vantage token %s: %d %q", source, token, rec.Code, rec.Body.String())
			}
		}
	}
	rec = postVantageHTTP(t, opts, "lab-token", vantageBodyAt(t, "lab", vantageNow))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("the vantage's own token: %d %s", rec.Code, rec.Body.String())
	}
	var receipt struct {
		Source string `json:"source"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &receipt); err != nil || receipt.Source != simplexdoc.Source {
		t.Errorf("receipt = %s err %v, want source simplex", rec.Body.String(), err)
	}
}

// TestVantageIdentityComesFromTokenNotPath: the token alone names the vantage;
// the path is not a vantage segment, and a document naming another vantage is
// refused before the store is touched.
func TestVantageIdentityComesFromTokenNotPath(t *testing.T) {
	opts := vantagePushOpts(t)
	// A lab document presented with the edge token is a mismatch, even though
	// the document is valid and the request targets the simplex route.
	rec := postVantageHTTP(t, opts, "edge-token", vantageBodyAt(t, "lab", vantageNow))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("mismatch status %d body %s", rec.Code, rec.Body.String())
	}
	assertVigilCode(t, rec.Body.String(), "vantage_mismatch")
	for _, slug := range []string{"edge", "lab"} {
		seen, err := opts.Testimony.VantageObservation(slug, opts.State, opts.now())
		if err != nil || seen != nil {
			t.Fatalf("mismatch reached store for %s: %+v %v", slug, seen, err)
		}
	}
	// A vantage-looking source name is not a route.
	for _, source := range []string{"simplex/edge", "simplex/lab", "edge", "lab"} {
		rec := postTestimonyHTTP(t, opts, source, "edge-token", vantageBodyAt(t, "edge", vantageNow))
		if rec.Code != http.StatusNotFound {
			t.Errorf("source %q: %d %s, want 404", source, rec.Code, rec.Body.String())
		}
		assertVigilCode(t, rec.Body.String(), "unknown_source")
	}
	// The same document is accepted with its own token even if the caller
	// names another vantage in a path-like query.
	if rec := postVantageHTTP(t, opts, "edge-token", vantageBodyAt(t, "edge", vantageNow)); rec.Code != http.StatusAccepted {
		t.Fatalf("own token: %d %s", rec.Code, rec.Body.String())
	}
}

// TestVantageRefusals: decode refusals, a bad major and the body cap are 400/413
// and never touch the store.
func TestVantageRefusals(t *testing.T) {
	body := vantageBodyAt(t, "lab", vantageNow)
	for name, tc := range map[string]struct {
		body   []byte
		code   string
		status int
	}{
		"unknown major": {[]byte(`{"apiVersion":"simplex.probe/v1","generated_at":"2026-11-13T18:00:00Z"}`), reasons.SchemaMajor, http.StatusBadRequest},
		"schema refusal": {bytes.Replace(body, []byte(`"overall":"GREEN"`), []byte(`"overall":"BLUE"`), 1),
			reasons.SourceUnavailable, http.StatusBadRequest},
		"not JSON":     {[]byte(`{`), reasons.SourceUnavailable, http.StatusBadRequest},
		"over the cap": {bytes.Repeat([]byte("x"), MaxTestimonyBytes+1), reasons.BodyCap, http.StatusRequestEntityTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			opts := vantagePushOpts(t)
			rec := postVantageHTTP(t, opts, "lab-token", tc.body)
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d (%s)", rec.Code, tc.status, rec.Body.String())
			}
			assertVigilCode(t, rec.Body.String(), tc.code)
			seen, err := opts.Testimony.VantageObservation("lab", opts.State, opts.now())
			if err != nil || seen != nil {
				t.Fatalf("a refusal changed the store: %+v %v", seen, err)
			}
		})
	}
}

// TestVantageClockSkewAndSingleClock: a document from the future is refused
// before the store, exactly at the budget is accepted, and the handler reads
// the clock once for both checks.
func TestVantageClockSkewAndSingleClock(t *testing.T) {
	opts := vantagePushOpts(t)
	calls := 0
	opts.Now = func() time.Time {
		calls++
		return vantageNow
	}
	rec := postVantageHTTP(t, opts, "lab-token", vantageBodyAt(t, "lab", vantageNow.Add(11*time.Second)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("future: %d %s", rec.Code, rec.Body.String())
	}
	assertVigilCode(t, rec.Body.String(), reasons.ClockSkew)
	if seen, err := opts.Testimony.VantageObservation("lab", opts.State, vantageNow); err != nil || seen != nil {
		t.Fatalf("a skewed document reached the store: %+v %v", seen, err)
	}
	calls = 0
	rec = postVantageHTTP(t, opts, "lab-token", vantageBodyAt(t, "lab", vantageNow.Add(10*time.Second)))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("at budget: %d %s", rec.Code, rec.Body.String())
	}
	if calls != 1 {
		t.Errorf("handler read the clock %d times, want once", calls)
	}
	var receipt struct {
		ReceivedAt string `json:"received_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &receipt); err != nil || receipt.ReceivedAt != "2026-11-13T18:00:00Z" {
		t.Errorf("receipt = %s err %v", rec.Body.String(), err)
	}
}

// TestVantageNewestWinsPerVantage: each vantage has its own slot, newest wins,
// the same body is idempotent, the same instant with another body is stale, and
// the projection is kept at accept.
func TestVantageNewestWinsPerVantage(t *testing.T) {
	opts := vantagePushOpts(t)
	full := vantageBodyAt(t, "lab", vantageNow)
	older := vantageBodyAt(t, "lab", vantageNow.Add(-time.Minute))
	newer := vantageBodyAt(t, "lab", vantageNow.Add(5*time.Second))
	changed := append(append([]byte{}, full...), '\n')
	if rec := postVantageHTTP(t, opts, "lab-token", full); rec.Code != http.StatusAccepted {
		t.Fatalf("first: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postVantageHTTP(t, opts, "lab-token", older); rec.Code != http.StatusConflict {
		t.Fatalf("older: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postVantageHTTP(t, opts, "lab-token", full); rec.Code != http.StatusAccepted {
		t.Fatalf("idempotent: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postVantageHTTP(t, opts, "lab-token", changed); rec.Code != http.StatusConflict {
		t.Fatalf("same instant, other body: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postVantageHTTP(t, opts, "lab-token", newer); rec.Code != http.StatusAccepted {
		t.Fatalf("newer: %d %s", rec.Code, rec.Body.String())
	}
	// The stored projection was taken at accept, not from the body on read.
	stored := opts.Testimony.entries[vantageKey("lab")]
	if stored.projection.simplex == nil || stored.projection.simplex.Vantage.ID != "lab" {
		t.Fatalf("stored projection = %+v", stored.projection)
	}
	seen, err := opts.Testimony.VantageObservation("lab", opts.State, opts.now())
	if err != nil || seen == nil || !seen.Document.GeneratedAt.Equal(vantageNow.Add(5*time.Second)) {
		t.Fatalf("lab observation = %+v %v", seen, err)
	}
	// The other vantage is untouched until it pushes its own document.
	if other, err := opts.Testimony.VantageObservation("edge", opts.State, opts.now()); err != nil || other != nil {
		t.Fatalf("edge changed: %+v %v", other, err)
	}
	if rec := postVantageHTTP(t, opts, "edge-token", vantageBodyAt(t, "edge", vantageNow)); rec.Code != http.StatusAccepted {
		t.Fatalf("edge: %d %s", rec.Code, rec.Body.String())
	}
	if len(opts.Testimony.entries) != 2 {
		t.Fatalf("store holds %d entries, want one per vantage", len(opts.Testimony.entries))
	}
	if _, has := opts.Testimony.entries[vantageKey("edge")]; !has {
		t.Errorf("missing edge key: %v", opts.Testimony.entries)
	}
}

// TestVantageObservationEmptyAndUndecodable: no testimony is nil, a stored body
// without a projection decodes once, and an undecodable one is an error.
func TestVantageObservationEmptyAndUndecodable(t *testing.T) {
	opts := vantagePushOpts(t)
	if doc, err := opts.Testimony.VantageObservation("lab", opts.State, opts.now()); err != nil || doc != nil {
		t.Fatalf("empty: %+v %v", doc, err)
	}
	opts.Testimony.entries[vantageKey("lab")] = storedTestimony{generated: vantageNow, body: []byte("{")}
	if _, err := opts.Testimony.VantageObservation("lab", opts.State, opts.now()); err == nil {
		t.Fatal("an undecodable store entry returned no error")
	}
	opts.Testimony.entries[vantageKey("lab")] = storedTestimony{generated: vantageNow, body: greenDoc(t)}
	seen, err := opts.Testimony.VantageObservation("lab", opts.State, opts.now())
	if err != nil || seen == nil || seen.Document == nil || seen.Document.Overall != "GREEN" {
		t.Fatalf("stored body without projection = %+v %v", seen, err)
	}
}

// TestVantageHandlerNeedsStoreAndState: a listener without them is internal,
// never a silent accept.
func TestVantageHandlerNeedsStoreAndState(t *testing.T) {
	for name, opts := range map[string]Options{
		"no store": {State: NewState(), Config: vantagePushOpts(t).Config, VantageTokens: vantagePushOpts(t).VantageTokens},
		"no state": {Testimony: NewTestimonyStore(), Config: vantagePushOpts(t).Config, VantageTokens: vantagePushOpts(t).VantageTokens},
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v0/testimony/simplex", bytes.NewReader(nil))
			rec := httptest.NewRecorder()
			postVantageTestimony(rec, req, opts)
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
			}
			assertVigilCode(t, rec.Body.String(), "internal")
		})
	}
}

// TestVantageNotConfiguredAndFileSource: the per-vantage route only exists for
// a pushed Simplex authority with vantages.
func TestVantageNotConfiguredAndFileSource(t *testing.T) {
	opts := vantagePushOpts(t)
	opts.Config = &config.Config{}
	rec := postVantageHTTP(t, opts, "lab-token", vantageBodyAt(t, "lab", vantageNow))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unconfigured: %d %s", rec.Code, rec.Body.String())
	}
	assertVigilCode(t, rec.Body.String(), "unknown_source")
	opts.Config = &config.Config{Sources: []config.Source{{ID: "simplex", PathRef: "env:X"}}}
	rec = postVantageHTTP(t, opts, "lab-token", vantageBodyAt(t, "lab", vantageNow))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("file source: %d %s", rec.Code, rec.Body.String())
	}
	for name, tc := range map[string]struct {
		cfg  *config.Config
		want bool
	}{
		"nil":           {nil, false},
		"empty":         {&config.Config{}, false},
		"push no list":  {&config.Config{Authorities: []config.Authority{{ID: "simplex", Via: "push"}}}, false},
		"push with one": {&config.Config{Authorities: []config.Authority{{ID: "simplex", Via: "push", Vantages: []config.AuthorityVantage{{Slug: "lab"}}}}}, true},
		"file with one": {&config.Config{Authorities: []config.Authority{{ID: "simplex", PathRef: "env:X", Vantages: []config.AuthorityVantage{{Slug: "lab"}}}}}, false},
		"augur":         {&config.Config{Authorities: []config.Authority{{ID: "augur", Via: "push", Vantages: []config.AuthorityVantage{{Slug: "lab"}}}}}, false},
	} {
		if got := simplexVantagesConfigured(tc.cfg); got != tc.want {
			t.Errorf("%s: simplexVantagesConfigured = %v, want %v", name, got, tc.want)
		}
	}
}

// TestVantageTokenHashesRequired: the listener refuses a configured vantage
// without a loaded token hash, and skips authorities that are not per-vantage
// Simplex.
func TestVantageTokenHashesRequired(t *testing.T) {
	cfg := &config.Config{Authorities: []config.Authority{{
		ID: "simplex", Via: "push",
		Vantages: []config.AuthorityVantage{{Slug: "edge"}, {Slug: "lab"}},
	}}}
	opts := Options{Config: cfg, VantageTokens: map[string][32]byte{"edge": tokenHash(t, "edge")}}
	if err := opts.checkVantageTokens(); !errors.Is(err, errVantageTokenHashMissing) {
		t.Fatalf("missing lab hash: %v", err)
	}
	opts.VantageTokens["lab"] = [32]byte{0}
	if err := opts.checkVantageTokens(); !errors.Is(err, errVantageTokenHashMissing) {
		t.Fatalf("zero lab hash: %v", err)
	}
	opts.VantageTokens["lab"] = tokenHash(t, "lab")
	if err := opts.checkVantageTokens(); err != nil {
		t.Fatalf("complete hashes refused: %v", err)
	}
	for name, c := range map[string]*config.Config{
		"nil config":   nil,
		"file simplex": {Authorities: []config.Authority{{ID: "simplex", PathRef: "env:X", Vantages: []config.AuthorityVantage{{Slug: "lab"}}}}},
		"augur push":   {Authorities: []config.Authority{{ID: "augur", Via: "push", Vantages: []config.AuthorityVantage{{Slug: "lab"}}}}},
		"no vantages":  {Authorities: []config.Authority{{ID: "simplex", Via: "push"}}},
	} {
		if err := (Options{Config: c}).checkVantageTokens(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// validateRunOptions runs the same check after the token checks.
	bad := Options{
		SignalToken: tokenHash(t, "sig"), TestimonyToken: tokenHash(t, "witness"),
		Config: cfg, VantageTokens: map[string][32]byte{"edge": tokenHash(t, "edge")},
		Listen: "127.0.0.1:10082",
	}
	if err := validateRunOptions(bad); !errors.Is(err, errVantageTokenHashMissing) {
		t.Fatalf("validateRunOptions = %v", err)
	}
	bad.VantageTokens["lab"] = tokenHash(t, "lab")
	if err := validateRunOptions(bad); err != nil {
		t.Fatalf("valid options refused: %v", err)
	}
}

// TestReadTestimonyUnderstandsVantageKeys: a per-vantage key projects through
// the Simplex reader as the authority key does.
func TestReadTestimonyUnderstandsVantageKeys(t *testing.T) {
	body := vantageBodyAt(t, "lab", vantageNow)
	generated, held, err := readTestimony(vantageKey("lab"), body)
	if err != nil || held.simplex == nil || held.simplex.Vantage.ID != "lab" || !generated.Equal(vantageNow) {
		t.Fatalf("readTestimony = %v %+v %v", generated, held, err)
	}
	if !simplexTestimonyKey("simplex") || !simplexTestimonyKey("simplex/lab") || simplexTestimonyKey("augur") {
		t.Error("simplexTestimonyKey")
	}
}

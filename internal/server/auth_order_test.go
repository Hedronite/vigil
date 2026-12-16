package server

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/Hedronite/vigil/internal/augurdoc"
	"github.com/Hedronite/vigil/internal/config"
)

// everySource is configured and unconfigured names alike: the two authorities,
// the Cubit source, a file-only source and a name no config could hold.
var everySource = []string{"simplex", "augur", "cubit", "scry", "missing", "grafana"}

// pushShapes is the listener configurations a prober may be pointed at. Each
// holds every push token, so only the configuration differs between them.
func pushShapes(t *testing.T) map[string]Options {
	t.Helper()
	shape := func(cfg *config.Config) Options {
		opts := cubitPushOpts(t)
		opts.TestimonyToken = tokenHash(t, "witness")
		opts.Config = cfg
		return opts
	}
	full := cubitPushOpts(t).Config
	full.Authorities = []config.Authority{{ID: "simplex", Via: "push"}, {ID: augurdoc.Source, Via: "push"}}
	vantageCfg := cubitPushOpts(t).Config
	vantageCfg.Authorities = []config.Authority{{
		ID: "simplex", Via: "push",
		Vantages: []config.AuthorityVantage{{Slug: "edge"}, {Slug: "lab"}},
	}}
	vantages := shape(vantageCfg)
	vantages.VantageTokens = map[string][32]byte{"lab": tokenHash(t, "lab-token"), "edge": tokenHash(t, "edge-token")}
	return map[string]Options{
		"everything pushed": shape(full),
		"only simplex":      shape(&config.Config{Authorities: []config.Authority{{ID: "simplex", Via: "push"}}}),
		"simplex vantages":  vantages,
		"only cubit":        shape(cubitPushOpts(t).Config),
		"nothing pushed":    shape(&config.Config{}),
		"no config":         shape(nil),
	}
}

func probe(opts Options, source, authorization string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v0/testimony/"+source, bytes.NewReader([]byte("{}")))
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	routes(opts).ServeHTTP(rec, req)
	return rec
}

// TestNoSourceNameLeaksWithoutAPushToken: a caller with no push token gets one
// answer, byte for byte, for every source name under every configuration.
func TestNoSourceNameLeaksWithoutAPushToken(t *testing.T) {
	want := probe(pushShapes(t)["everything pushed"], "simplex", "")
	if want.Code != http.StatusUnauthorized || want.Body.String() != UnauthorizedBody {
		t.Fatalf("baseline: %d %q", want.Code, want.Body.String())
	}
	credentials := []string{"", "Bearer ", "Bearer wrong", "Bearer read", "Bearer sig", "Basic d2l0bmVzcw==", "witness"}
	for name, opts := range pushShapes(t) {
		for _, source := range everySource {
			for _, credential := range credentials {
				got := probe(opts, source, credential)
				if got.Code != want.Code || got.Body.String() != want.Body.String() || !reflect.DeepEqual(got.Header(), want.Header()) {
					t.Errorf("%s: %s with %q: %d %q %v", name, source, credential, got.Code, got.Body.String(), got.Header())
				}
			}
		}
	}
}

// TestAPushTokenHolderIsToldUnknownSource: 404 unknown_source is answered to a
// caller holding some push token, of either kind.
func TestAPushTokenHolderIsToldUnknownSource(t *testing.T) {
	opts := pushShapes(t)["nothing pushed"]
	for _, token := range []string{"witness", "lab-token", "edge-token"} {
		for _, source := range everySource {
			rec := probe(opts, source, "Bearer "+token)
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s with %s: %d %q", source, token, rec.Code, rec.Body.String())
				continue
			}
			assertVigilCode(t, rec.Body.String(), "unknown_source")
		}
	}
}

// TestAPushTokenOnTheWrongRouteKeepsItsAnswer: a valid token on a configured
// route it does not open is the same 401 as before.
func TestAPushTokenOnTheWrongRouteKeepsItsAnswer(t *testing.T) {
	opts := pushShapes(t)["everything pushed"]
	for source, token := range map[string]string{"simplex": "lab-token", "augur": "edge-token", "cubit": "witness"} {
		rec := probe(opts, source, "Bearer "+token)
		if rec.Code != http.StatusUnauthorized || rec.Body.String() != UnauthorizedBody {
			t.Errorf("%s with %s: %d %q", source, token, rec.Code, rec.Body.String())
		}
	}
}

// getProbe is one GET at a route, with the credential as given.
func getProbe(opts Options, method, path, authorization string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), method, path, nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	routes(opts).ServeHTTP(rec, req)
	return rec
}

// TestUnknownV0PathsAuthenticateBeforeNotFound: an unknown /v0/* path answers
// the byte-identical 401 to an unauthenticated caller, because every /v0/*
// route is behind the read token; a caller holding the token is told 404.
// /healthz stays open, and a path outside /v0/ is 404 without a credential.
func TestUnknownV0PathsAuthenticateBeforeNotFound(t *testing.T) {
	opts := pushShapes(t)["everything pushed"]
	ref := getProbe(opts, http.MethodGet, "/v0/summary", "")
	if ref.Code != http.StatusUnauthorized || ref.Body.String() != UnauthorizedBody {
		t.Fatalf("baseline: %d %q", ref.Code, ref.Body.String())
	}
	unknown := []string{"/v0/nonexistent", "/v0/", "/v0/hosts/lab/extra"}
	for _, path := range unknown {
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
			got := getProbe(opts, method, path, "")
			if got.Code != ref.Code || got.Body.String() != ref.Body.String() || !reflect.DeepEqual(got.Header(), ref.Header()) {
				t.Errorf("%s %s without a credential: %d %q %v, want the baseline 401", method, path, got.Code, got.Body.String(), got.Header())
			}
		}
	}
	for _, path := range unknown {
		got := getProbe(opts, http.MethodGet, path, "Bearer read")
		if got.Code != http.StatusNotFound || !strings.Contains(got.Body.String(), `"not_found"`) {
			t.Errorf("%s with the read token: %d %q, want 404 not_found", path, got.Code, got.Body.String())
		}
	}
	if got := getProbe(opts, http.MethodGet, "/healthz", ""); got.Code != http.StatusOK {
		t.Errorf("healthz without a credential: %d", got.Code)
	}
	if got := getProbe(opts, http.MethodGet, "/nope", ""); got.Code != http.StatusNotFound || !strings.Contains(got.Body.String(), `"not_found"`) {
		t.Errorf("a path outside /v0/ without a credential: %d %q", got.Code, got.Body.String())
	}
}

// TestBearerTokenFraming: the scheme is case-insensitive and one ASCII space
// follows it. Every other spelling is no credential at all.
func TestBearerTokenFraming(t *testing.T) {
	for _, header := range []string{"Bearer tok", "bearer tok", "BEARER tok", "BeArEr tok"} {
		if got := bearerToken(header); !bytes.Equal(got, []byte("tok")) {
			t.Errorf("bearerToken(%q) = %q, want tok", header, got)
		}
	}
	for _, header := range []string{"", "Bearer", "Bearer ", "Bearer  tok", "Bearer\ttok", "Basic tok", "Bearerx tok"} {
		if got := bearerToken(header); got != nil {
			t.Errorf("bearerToken(%q) = %q, want no credential", header, got)
		}
	}
	// Space around the secret is trimmed, as before, once the framing holds.
	if got := bearerToken("Bearer tok "); !bytes.Equal(got, []byte("tok")) {
		t.Errorf("bearerToken with a trailing space = %q, want the trimmed token", got)
	}
}

// TestBearerSchemeIsCaseInsensitiveOnTheWire: a lowercase scheme opens the
// route, and every malformed framing gets the byte-identical 401.
func TestBearerSchemeIsCaseInsensitiveOnTheWire(t *testing.T) {
	opts := pushShapes(t)["everything pushed"]
	opts.Build = staticDoc(t)
	for _, header := range []string{"bearer read", "BEARER read", "BeArEr read"} {
		if got := getProbe(opts, http.MethodGet, "/v0/summary", header); got.Code != http.StatusOK {
			t.Errorf("%q: %d %q, want 200", header, got.Code, got.Body.String())
		}
	}
	ref := getProbe(opts, http.MethodGet, "/v0/summary", "")
	for _, header := range []string{"Bearer  read", "Bearer\tread", "Bearer", "Bearer ", "Basic read"} {
		got := getProbe(opts, http.MethodGet, "/v0/summary", header)
		if got.Code != ref.Code || got.Body.String() != ref.Body.String() || !reflect.DeepEqual(got.Header(), ref.Header()) {
			t.Errorf("%q: %d %q %v, want the baseline 401", header, got.Code, got.Body.String(), got.Header())
		}
	}
}

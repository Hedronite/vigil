package server

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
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
	return map[string]Options{
		"everything pushed": shape(full),
		"only simplex":      shape(&config.Config{Authorities: []config.Authority{{ID: "simplex", Via: "push"}}}),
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

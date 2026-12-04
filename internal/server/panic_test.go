package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/summary"
)

// stderrOf runs fn with os.Stderr on a pipe and returns what it wrote.
func stderrOf(t *testing.T, fn func()) string {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stderr
	os.Stderr = write
	defer func() { os.Stderr = saved }()
	fn()
	if err := write.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(read)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// TestARecoveredPanicIsLoggedWithoutItsValue: one line naming the route and the
// panic's type, and nothing the panic or the request carried.
func TestARecoveredPanicIsLoggedWithoutItsValue(t *testing.T) {
	const shaped = "vgl_0000000000000000"
	for name, tc := range map[string]struct {
		value any
		kind  string
	}{
		"string": {"token " + shaped, "string"},
		"error":  {errors.New("Authorization: Bearer " + shaped), "*errors.errorString"},
	} {
		t.Run(name, func(t *testing.T) {
			opts := Options{ReadToken: tokenHash(t, "read"), Build: func(context.Context, time.Time) (*summary.Document, error) {
				panic(tc.value)
			}}
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v0/hosts/"+shaped+"?token="+shaped, strings.NewReader(shaped))
			req.Header.Set("Authorization", "Bearer read")
			req.Header.Set("X-Planted", shaped)
			rec := httptest.NewRecorder()
			got := stderrOf(t, func() { routes(opts).ServeHTTP(rec, req) })
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status %d", rec.Code)
			}
			assertVigilCode(t, rec.Body.String(), "internal")
			want := "vigil: recovered panic in route \"/v0/hosts/{id}\" of type " + tc.kind + "\n"
			if got != want {
				t.Fatalf("stderr %q, want %q", got, want)
			}
		})
	}
}

// TestAQuietRequestLogsNothing: the line is for panics only.
func TestAQuietRequestLogsNothing(t *testing.T) {
	rec := httptest.NewRecorder()
	got := stderrOf(t, func() {
		routes(Options{}).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/healthz", nil))
	})
	if got != "" || rec.Code != http.StatusOK {
		t.Fatalf("%d %q", rec.Code, got)
	}
}

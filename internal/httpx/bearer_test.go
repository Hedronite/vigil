package httpx

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/reasons"
)

// testBearer is built at run time, so no credential-shaped literal sits in the
// tree.
var testBearer = strings.Repeat("k7q", 12)

// answerOne takes one connection, reads one request head and answers it with
// an empty 200. It sends the bytes it read.
func answerOne(ln net.Listener, head chan<- string, failed chan<- error) {
	conn, err := ln.Accept()
	if err != nil {
		failed <- err
		return
	}
	var read strings.Builder
	r := bufio.NewReader(conn)
	for {
		line, err := r.ReadString('\n')
		read.WriteString(line)
		if err != nil || line == "\r\n" {
			break
		}
	}
	_, err = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
	if err == nil {
		err = conn.Close()
	}
	if err != nil {
		failed <- err
		return
	}
	head <- read.String()
}

// wireBytes is the request one Get puts on the wire.
func wireBytes(t *testing.T, req Request) string {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := ln.Close(); err != nil {
			t.Error(err)
		}
	})
	head, failed := make(chan string, 1), make(chan error, 1)
	go answerOne(ln, head, failed)
	c, err := New(Config{Base: "http://" + ln.Addr().String()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(t.Context(), req); err != nil {
		t.Fatalf("Get: %v", err)
	}
	select {
	case got := <-head:
		return strings.Replace(got, ln.Addr().String(), "ADDR", 1)
	case err := <-failed:
		t.Fatal(err)
		return ""
	}
}

// plainRequest is what a caller with no token put on the wire before Request
// had a Bearer field, byte for byte.
const plainRequest = "GET /api/v1/query?query=up HTTP/1.1\r\n" +
	"Host: ADDR\r\n" +
	"User-Agent: vigil\r\n" +
	"Accept: application/json\r\n" +
	"Accept-Encoding: gzip\r\n" +
	"Connection: close\r\n" +
	"\r\n"

func queryRequest() Request {
	return Request{Path: "/api/v1/query", Query: map[string][]string{"query": {"up"}}}
}

// TestNoBearerLeavesTheRequestAsItWas: with Bearer unset no Authorization
// header is sent and every other byte is unchanged.
func TestNoBearerLeavesTheRequestAsItWas(t *testing.T) {
	if got := wireBytes(t, queryRequest()); got != plainRequest {
		t.Errorf("request = %q\nwant      %q", got, plainRequest)
	}
}

// TestBearerIsSentOnlyAsAHeader: the token adds one header line and appears
// nowhere else, so it is not in the URL.
func TestBearerIsSentOnlyAsAHeader(t *testing.T) {
	req := queryRequest()
	req.Bearer = testBearer
	want := strings.Replace(plainRequest, "Accept: application/json\r\n",
		"Accept: application/json\r\nAuthorization: Bearer "+testBearer+"\r\n", 1)
	got := wireBytes(t, req)
	if got != want {
		t.Errorf("request = %q\nwant      %q", got, want)
	}
	if n := strings.Count(got, testBearer); n != 1 {
		t.Errorf("the token is on the wire %d times, want once", n)
	}
}

// noToken fails if any way of printing err shows the token.
func noToken(t *testing.T, err error, token string) {
	t.Helper()
	if err == nil {
		t.Fatal("error = nil, want one to inspect")
	}
	for _, printed := range []string{err.Error(), fmt.Sprintf("%v", err), fmt.Sprintf("%+v", err), fmt.Sprintf("%#v", err)} {
		if strings.Contains(printed, token) {
			t.Errorf("an error shows the token: %q", printed)
		}
	}
}

func bearerGet(t *testing.T, h http.HandlerFunc, cfg Config, req Request) (*Response, error) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	cfg.Base = srv.URL
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return c.Get(t.Context(), req)
}

// echoing answers with the Authorization header it was given, in every place
// an answer has.
func echoing(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		w.Header().Set("Location", "/elsewhere?got="+auth)
		w.WriteHeader(status)
		if _, err := io.WriteString(w, auth); err != nil {
			return
		}
	}
}

func TestNoErrorCarriesTheBearer(t *testing.T) {
	stall := func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	req := Request{Path: "/v0/summary", Bearer: testBearer}
	for _, tc := range []struct {
		name, code string
		h          http.HandlerFunc
		cfg        Config
	}{
		{"redirect", reasons.RedirectRefused, echoing(http.StatusFound), Config{}},
		{"body cap", reasons.BodyCap, echoing(http.StatusOK), Config{MaxBody: 4}},
		{"timeout", reasons.Timeout, stall, Config{Timeout: 50 * time.Millisecond}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := bearerGet(t, tc.h, tc.cfg, req)
			mustCode(t, err, tc.code)
			noToken(t, err, testBearer)
		})
	}
	t.Run("status", func(t *testing.T) {
		resp, err := bearerGet(t, echoing(http.StatusUnauthorized), Config{}, req)
		if err != nil {
			t.Fatal(err)
		}
		mustCode(t, resp.Err(), reasons.HTTPStatus)
		noToken(t, resp.Err(), testBearer)
	})
	t.Run("refused", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		srv.Close()
		c, err := New(Config{Base: srv.URL})
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Get(t.Context(), req)
		mustCode(t, err, reasons.Unreachable)
		noToken(t, err, testBearer)
	})
	// Both refusals made before anything is sent: a path that is not allowed,
	// and a base the request cannot be built from.
	t.Run("invalid path", func(t *testing.T) {
		_, err := bearerGet(t, echoing(http.StatusOK), Config{}, Request{Path: "/v0/\u00e9", Bearer: testBearer})
		mustCode(t, err, "invalid_path")
		noToken(t, err, testBearer)
	})
	t.Run("request that cannot be built", func(t *testing.T) {
		c, err := New(Config{Base: "http://example.invalid"})
		if err != nil {
			t.Fatal(err)
		}
		c.base.Host = "not a host"
		_, err = c.Get(t.Context(), req)
		mustCode(t, err, "invalid_path")
		noToken(t, err, testBearer)
	})
	// net/http refuses a header value with a line break; what it says about it
	// is dropped like any other transport error.
	t.Run("value no header can hold", func(t *testing.T) {
		bad := testBearer + "\r\nX-Planted: 1"
		_, err := bearerGet(t, echoing(http.StatusOK), Config{}, Request{Path: "/v0/summary", Bearer: bad})
		mustCode(t, err, reasons.Unreachable)
		noToken(t, err, testBearer)
	})
}

// TestARedirectNeverTakesTheBearerAway: the other end of a redirect is never
// contacted.
func TestARedirectNeverTakesTheBearerAway(t *testing.T) {
	var landed atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { landed.Add(1) }))
	t.Cleanup(other.Close)
	_, err := bearerGet(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/landing", http.StatusTemporaryRedirect)
	}, Config{}, Request{Path: "/v0/summary", Bearer: testBearer})
	mustCode(t, err, reasons.RedirectRefused)
	if n := landed.Load(); n != 0 {
		t.Errorf("a redirect was followed %d time(s)", n)
	}
}

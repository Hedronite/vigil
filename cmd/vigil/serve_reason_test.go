package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/exitcode"
)

// A shutdown that outlives its deadline is not a bind failure: the listener
// opened and served. The request below promises a body and never sends it, so
// it is still in flight when the deadline passes.
func TestAShutdownPastItsDeadlineIsServeFailed(t *testing.T) {
	old := serveShutdownTimeout
	serveShutdownTimeout = 100 * time.Millisecond
	t.Cleanup(func() { serveShutdownTimeout = old })
	cfg, _, signalSecret := serveFixture(t)
	addr := listenFromConfig(t, cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var errs bytes.Buffer
	exited := make(chan int, 1)
	ready := expectListen(t)
	go func() {
		exited <- run(ctx, []string{"serve", "--config", cfg, "--now", pinned}, io.Discard, &errs, liveHandlers())
	}()
	waitListen(t, ready)
	held := holdARequest(t, addr, signalSecret)
	defer func() {
		if err := held.Close(); err != nil {
			t.Error(err)
		}
	}()
	cancel()
	select {
	case code := <-exited:
		got := errs.String()
		if code != exitcode.Startup || !strings.Contains(got, `"serve_failed"`) {
			t.Fatalf("exit=%d stderr=%q, want exit %d and serve_failed", code, got, exitcode.Startup)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not end")
	}
}

// holdARequest leaves a signal post open: the headers are sent, the server asks
// for the body, which shows the handler is running, and the body never comes.
func holdARequest(t *testing.T, addr, token string) net.Conn {
	t.Helper()
	var dialer net.Dialer
	conn, err := dialer.DialContext(t.Context(), "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	head := "POST /v0/signals HTTP/1.1\r\nHost: lab\r\nAuthorization: Bearer " + token +
		"\r\nContent-Type: application/json\r\nContent-Length: 64\r\nExpect: 100-continue\r\n\r\n"
	if _, err := io.WriteString(conn, head); err != nil {
		t.Fatal(err)
	}
	status, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || !strings.Contains(status, "100 Continue") {
		t.Fatalf("status %q, err %v", status, err)
	}
	return conn
}

// Only the listen operation is a bind failure. An accept that fails after the
// listener opened or a deadline is serve_failed saying serve stopped; an error
// before the listener opened, such as a refused option, says serve did not
// start. Runtime errors never carry their own text.
func TestOnlyAListenErrorIsBindFailed(t *testing.T) {
	cause := errors.New("cause")
	for name, tc := range map[string]struct {
		err  error
		code string
		why  string
	}{
		"listen":          {fmt.Errorf("bind: %w", &net.OpError{Op: "listen", Net: "tcp", Err: cause}), "bind_failed", "the listener could not bind at 127.0.0.1:10082"},
		"accept":          {&net.OpError{Op: "accept", Net: "tcp", Err: cause}, "serve_failed", "serve stopped on an error"},
		"deadline":        {context.DeadlineExceeded, "serve_failed", "serve stopped on an error"},
		"before listener": {errors.New("signal token hash is missing"), "serve_failed", "serve did not start on an error"},
		"listen in text":  {errors.New("listen tcp: refused"), "serve_failed", "serve did not start on an error"},
	} {
		got, ok := exitcode.As(serveFailure(tc.err, "127.0.0.1:10082"))
		if !ok || got.Code != tc.code || got.Exit != exitcode.Startup || got.Message != tc.why {
			t.Errorf("%s: %+v, want %s/%q at exit %d", name, got, tc.code, tc.why, exitcode.Startup)
		}
	}
}

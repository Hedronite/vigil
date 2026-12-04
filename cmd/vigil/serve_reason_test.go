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
	cfg, _, signalSecret := serveFixture(t)
	addr := listenFromConfig(t, cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var errs bytes.Buffer
	exited := make(chan int, 1)
	go func() {
		exited <- run(ctx, []string{"serve", "--config", cfg, "--now", pinned}, io.Discard, &errs, liveHandlers())
	}()
	waitListen(t, addr)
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
	case <-time.After(30 * time.Second):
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
// listener opened, a deadline and any other error are serve_failed.
func TestOnlyAListenErrorIsBindFailed(t *testing.T) {
	cause := errors.New("cause")
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"listen":         {fmt.Errorf("bind: %w", &net.OpError{Op: "listen", Net: "tcp", Err: cause}), "bind_failed"},
		"accept":         {&net.OpError{Op: "accept", Net: "tcp", Err: cause}, "serve_failed"},
		"deadline":       {context.DeadlineExceeded, "serve_failed"},
		"anything else":  {cause, "serve_failed"},
		"listen in text": {errors.New("listen tcp: refused"), "serve_failed"},
	} {
		got, ok := exitcode.As(serveFailure(tc.err, "127.0.0.1:10082"))
		if !ok || got.Code != tc.want || got.Exit != exitcode.Startup {
			t.Errorf("%s: %+v, want %s at exit %d", name, got, tc.want, exitcode.Startup)
		}
	}
}

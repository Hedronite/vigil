// Command vigil is the Go ops query surface. V1 added the backend commands:
// prom targets, prom query, grafana health and sources. V2 added simplex
// summary, which reads an authority's document. V3 adds serve, the HTTP listener.
package main

import (
	"context"
	"io"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"syscall"

	"github.com/Hedronite/vigil/internal/exitcode"
)

// Set at link time with -ldflags "-X main.version=... -X main.commit=...".
var (
	version = "v0-dev"
	commit  = ""
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := runRecovered(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// runRecovered turns a panic into exit 6 so a crash never reads as a verdict.
func runRecovered(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return runRecoveredWith(func() int { return run(ctx, args, stdout, stderr, liveHandlers()) }, stderr)
}

// runRecoveredWith runs f and, if it panics, prints one vigil.error/v0 line
// with the internal code. The panic value is dropped: it could carry an
// address.
func runRecoveredWith(f func() int, stderr io.Writer) (code int) {
	defer func() {
		if r := recover(); r != nil {
			code = writeError(stderr, exitcode.New(exitcode.Internal, "internal")).Exit
		}
	}()
	return f()
}

func versionLine() string {
	return versionText(version, commit, vcsRevision(), runtime.Version())
}

func versionText(ver, commit, revision, goVersion string) string {
	c := commit
	if c == "" {
		c = revision
	}
	if c == "" {
		c = "unknown"
	}
	return "vigil " + ver + " (commit " + c + ", " + goVersion + ")"
}

func vcsRevision() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	return revisionFrom(info)
}

func revisionFrom(info *debug.BuildInfo) string {
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" {
			return shortRevision(s.Value)
		}
	}
	return ""
}

func shortRevision(value string) string {
	if len(value) >= 13 {
		return value[:12]
	}
	return value
}

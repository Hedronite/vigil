package main

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/server"
	"github.com/Hedronite/vigil/internal/signals"
	"github.com/Hedronite/vigil/internal/summary"
)

// serveShutdownTimeout shortens the shutdown deadline for tests; zero keeps the
// server's five seconds.
var serveShutdownTimeout time.Duration

// serveOnListen, when set by tests, runs once the listener is open.
var serveOnListen func()

func runServe(ctx context.Context, inv Invocation, allowNonLoopback bool) error {
	cfg, err := loadSummaryConfig(inv)
	if err != nil {
		return err
	}
	if inv.OverlayPath != "" {
		if _, err := loadOverlay(inv.OverlayPath, cfg); err != nil {
			return err
		}
	}
	readHash, sigHash, err := loadServeTokenHashes(cfg)
	if err != nil {
		return err
	}
	testimonyHash, err := loadTestimonyTokenHash(cfg)
	if err != nil {
		return err
	}
	if err := distinctTokenHashes(readHash, sigHash, testimonyHash); err != nil {
		return err
	}
	cubitTokens, err := loadCubitTokenHashes(cfg)
	if err != nil {
		return err
	}
	if err := distinctCubitTokens(readHash, sigHash, testimonyHash, cubitTokens); err != nil {
		return err
	}
	vantageTokens, err := loadVantageTokenHashes(cfg)
	if err != nil {
		return err
	}
	if err := distinctVantageTokens(readHash, sigHash, testimonyHash, cubitTokens, vantageTokens); err != nil {
		return err
	}
	if err := server.CheckBind(cfg.Listen, allowNonLoopback); err != nil {
		return exitcode.Newf(exitcode.Startup, "non_loopback_listen", err.Error())
	}
	st := server.NewState()
	testimony := server.NewTestimonyStore()
	started := time.Now().UTC()
	clock := serveClock(inv)
	build := func(callCtx context.Context, at time.Time) (*summary.Document, error) {
		t := at.UTC()
		if !inv.Now.IsZero() {
			t = inv.Now.UTC()
		}
		return serveSummary(callCtx, cfg, st, testimony, started, t)
	}
	skew, err := duration(cfg.Freshness.SkewBudget)
	if err != nil {
		return err
	}
	ring := signals.NewStore()
	if err := server.Run(ctx, server.Options{
		Listen: cfg.Listen, ReadToken: readHash, SignalToken: sigHash,
		TestimonyToken: testimonyHash, Testimony: testimony, Config: cfg, State: st,
		CubitTokens:      cubitTokens,
		VantageTokens:    vantageTokens,
		AllowNonLoopback: allowNonLoopback, Build: build, SkewBudget: skew,
		ShutdownTimeout: serveShutdownTimeout,
		OnListen:        serveOnListen,
		Signals:         ring, Limiter: &signals.Limiter{}, Now: clock,
	}); err != nil {
		return serveFailure(err, cfg.Listen)
	}
	return nil
}

// serveFailure names why serve ended. Only a listener that could not open is
// bind_failed. An error after the listener opened, such as a shutdown that
// outlived its deadline, is serve_failed and says serve stopped; one before it,
// from validation or the bind, says serve did not start. Neither carries the
// error's own text.
func serveFailure(err error, listen string) error {
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "listen" {
		return exitcode.Newf(exitcode.Startup, "bind_failed", "the listener could not bind at "+listen)
	}
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &op) && op.Op == "accept") {
		return exitcode.Newf(exitcode.Startup, "serve_failed", "serve stopped on an error")
	}
	return exitcode.Newf(exitcode.Startup, "serve_failed", "serve did not start on an error")
}

func serveClock(inv Invocation) func() time.Time {
	return func() time.Time {
		if !inv.Now.IsZero() {
			return inv.Now.UTC()
		}
		return time.Now().UTC()
	}
}

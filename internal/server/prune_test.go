package server

import (
	"context"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Hedronite/vigil/internal/signals"
)

func TestPruneSignalsNilStoreExitsCleanly(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	pruneSignals(ctx, nil, func() time.Time { return time.Now().UTC() })
}

func TestPruneSignalsNilStoreTickNoPanic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()
		panicked := make(chan any, 1)
		go func() {
			defer func() { panicked <- recover() }()
			pruneSignalsEvery(ctx, nil, func() time.Time { return time.Now().UTC() }, 15*time.Millisecond, nil)
		}()
		<-ctx.Done()
		if p := <-panicked; p != nil {
			t.Fatalf("panic: %v", p)
		}
	})
}

func TestPruneSignalsDropsExpiredOnTick(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		frozen := time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC)
		store := signals.NewStore()
		if _, err := store.Accept(signals.PostFields{
			Source: "a", Kind: "b", Severity: "info", TTL: 60,
		}, frozen); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			pruneSignalsEvery(ctx, store, func() time.Time { return frozen.Add(61 * time.Second) }, 15*time.Millisecond, nil)
			close(done)
		}()
		synctest.Sleep(16 * time.Millisecond)
		if store.LiveSlotCount() != 0 {
			t.Fatal("signal still live after prune ticks")
		}
		cancel()
		<-done
	})
}

func TestRunWithoutSignalsStoreStillBinds(t *testing.T) {
	addr := loopbackAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ready := make(chan struct{})
	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(ctx, Options{
			Listen: addr, ReadToken: tokenHash(t, "r"), SignalToken: tokenHash(t, "s"),
			Build: staticDoc(t), Limiter: &signals.Limiter{},
			OnListen: func() { close(ready) },
		})
	}()
	waitReady(t, ready)

	dialer := &net.Dialer{Timeout: 50 * time.Millisecond}
	c, err := dialer.DialContext(t.Context(), "tcp", addr)
	if err != nil {
		t.Fatalf("listener did not accept: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("Run: %v", err)
	}
}

func TestRunPrunesExpiredWhenSignalsPresent(t *testing.T) {
	frozen := time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC)
	store := signals.NewStore()
	if _, err := store.Accept(signals.PostFields{
		Source: "a", Kind: "b", Severity: "info", TTL: 60,
	}, frozen); err != nil {
		t.Fatal(err)
	}
	if store.LiveSlotCount() != 1 {
		t.Fatal("signal was not accepted")
	}
	nowFn := func() time.Time { return frozen.Add(61 * time.Second) }

	addr := loopbackAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ready := make(chan struct{})
	pruned := make(chan struct{})
	errCh := make(chan error, 1)
	var once sync.Once
	go func() {
		errCh <- Run(ctx, Options{
			Listen: addr, ReadToken: tokenHash(t, "r"), SignalToken: tokenHash(t, "s"),
			Build: staticDoc(t), Signals: store, Limiter: &signals.Limiter{},
			Now: nowFn, PruneEvery: 15 * time.Millisecond,
			OnListen: func() { close(ready) },
			OnPrune:  func() { once.Do(func() { close(pruned) }) },
		})
	}()
	waitReady(t, ready)
	waitReady(t, pruned)
	if store.LiveSlotCount() != 0 {
		t.Fatal("Run did not prune expired signal")
	}
	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("Run: %v", err)
	}
}

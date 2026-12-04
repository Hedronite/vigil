package server

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"

	"github.com/Hedronite/vigil/internal/augurdoc"
	"github.com/Hedronite/vigil/internal/cubitdoc"
)

// pushing posts body under ctx in the background and hands over the reply once
// it is written.
func pushing(ctx context.Context, opts Options, source, token string, body []byte) <-chan *httptest.ResponseRecorder {
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v0/testimony/"+source, bytes.NewReader(body))
		req.SetPathValue("source", source)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		testimonyRoutes(opts).ServeHTTP(rec, req)
		done <- rec
	}()
	return done
}

// takeEverySlot leaves no push able to be decoded.
func takeEverySlot(store *TestimonyStore) {
	for range maxDecodes {
		store.decodes <- struct{}{}
	}
}

type pushRoute struct {
	source, token string
	opts          func(*testing.T) Options
	body          func(*testing.T) []byte
}

func pushRoutes() []pushRoute {
	return []pushRoute{
		{
			source: augurdoc.Source, token: "witness",
			opts: func(t *testing.T) Options { return augurPushOpts(t, "witness") },
			body: func(t *testing.T) []byte { return augurDoc(t, "red-escalated") },
		},
		{
			source: cubitdoc.Source, token: "lab-token",
			opts: cubitPushOpts,
			body: func(t *testing.T) []byte { return cubitDoc(t, "full") },
		},
	}
}

// TestAPushWaitsForADecodeSlot: with every slot taken a push is not decoded;
// it is accepted once one is free, and gives its slot back.
func TestAPushWaitsForADecodeSlot(t *testing.T) {
	for _, route := range pushRoutes() {
		t.Run(route.source, func(t *testing.T) {
			body := route.body(t)
			synctest.Test(t, func(t *testing.T) {
				opts := route.opts(t)
				takeEverySlot(opts.Testimony)
				done := pushing(t.Context(), opts, route.source, route.token, body)
				synctest.Wait()
				select {
				case rec := <-done:
					t.Fatalf("answered %d while every slot was taken", rec.Code)
				default:
				}
				<-opts.Testimony.decodes
				if rec := <-done; rec.Code != http.StatusAccepted {
					t.Fatalf("%d %s", rec.Code, rec.Body)
				}
				if n := len(opts.Testimony.decodes); n != maxDecodes-1 {
					t.Fatalf("%d slots held, want %d", n, maxDecodes-1)
				}
			})
		})
	}
}

// TestAPushThatGivesUpWaitingIsNotStored: the wait ends with the request.
func TestAPushThatGivesUpWaitingIsNotStored(t *testing.T) {
	for _, route := range pushRoutes() {
		t.Run(route.source, func(t *testing.T) {
			body := route.body(t)
			synctest.Test(t, func(t *testing.T) {
				opts := route.opts(t)
				takeEverySlot(opts.Testimony)
				ctx, cancel := context.WithCancel(t.Context())
				done := pushing(ctx, opts, route.source, route.token, body)
				synctest.Wait()
				cancel()
				if rec := <-done; rec.Code != http.StatusInternalServerError {
					t.Fatalf("%d %s", rec.Code, rec.Body)
				}
				if n := len(opts.Testimony.entries); n != 0 {
					t.Fatalf("%d documents stored", n)
				}
				if n := len(opts.Testimony.decodes); n != maxDecodes {
					t.Fatalf("%d slots held, want %d", n, maxDecodes)
				}
			})
		})
	}
}

// TestARefusedPushGivesItsSlotBack: more refused bodies than there are slots
// leave every slot free.
func TestARefusedPushGivesItsSlotBack(t *testing.T) {
	for _, route := range pushRoutes() {
		t.Run(route.source, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				opts := route.opts(t)
				for range maxDecodes + 1 {
					if rec := <-pushing(t.Context(), opts, route.source, route.token, []byte(`{}`)); rec.Code != http.StatusBadRequest {
						t.Fatalf("%d %s", rec.Code, rec.Body)
					}
				}
				if n := len(opts.Testimony.decodes); n != 0 {
					t.Fatalf("%d slots held", n)
				}
			})
		})
	}
}

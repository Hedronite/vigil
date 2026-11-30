package server

import (
	"strings"
	"testing"

	"github.com/Hedronite/vigil/internal/augurdoc"
	"github.com/Hedronite/vigil/internal/simplexdoc"
)

func FuzzTestimonyBody(f *testing.F) {
	f.Add([]byte(`{"apiVersion":"simplex.probe/v0","generated_at":"2026-11-13T18:00:00Z","overall":"GREEN","vantage":{"id":"x","status":"ok"},"hosts":[]}`))
	f.Add([]byte(`{"apiVersion":"augur.verdict/v0","generated_at":"2026-01-15T12:00:00Z","time_source":"wall","overall":"GREEN","policy_sha256":"` +
		strings.Repeat("a", 64) + `","reasons":[],"watchdog":{"seen":true,"last_seen":null},"sources":[],"alerts":[]}`))
	f.Fuzz(func(t *testing.T, body []byte) {
		if len(body) > 1<<20 {
			t.Skip()
		}
		for _, source := range []string{simplexdoc.Source, augurdoc.Source, "cubit", ""} {
			_, code, status := DecodeTestimonyBody(source, body)
			if code != "" && status == 0 {
				t.Fatalf("%s: code %q without a status", source, code)
			}
			if code == "" && status != 0 {
				t.Fatalf("%s: accepted with status %d", source, status)
			}
		}
	})
}

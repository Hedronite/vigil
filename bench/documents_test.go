package bench_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Hedronite/vigil/internal/cubitdoc"
)

const capBytes = 4 << 20

func repoFile(tb testing.TB, path ...string) []byte {
	tb.Helper()
	body, err := os.ReadFile(filepath.Join(append([]string{".."}, path...)...))
	if err != nil {
		tb.Fatal(err)
	}
	return body
}

// edited is a vendored document with some top-level members replaced.
func edited(tb testing.TB, body []byte, members map[string]any) []byte {
	tb.Helper()
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		tb.Fatal(err)
	}
	for name, value := range members {
		doc[name] = value
	}
	out, err := json.Marshal(doc)
	if err != nil {
		tb.Fatal(err)
	}
	return out
}

// filled repeats item(i), comma separated, up to size bytes.
func filled(size int, item func(i int) string) json.RawMessage {
	var b strings.Builder
	b.WriteByte('[')
	for i := 0; ; i++ {
		next := item(i)
		if b.Len()+len(next)+2 > size {
			break
		}
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(next)
	}
	b.WriteByte(']')
	return json.RawMessage(b.String())
}

// room is what a list may take once the rest of the document is there.
const room = capBytes - 4096

// augurAtTheCap is a valid verdict that is almost all alerts.
func augurAtTheCap(tb testing.TB, generated string) []byte {
	tb.Helper()
	alert := `{"name":"a","host":"lab","severity":"YELLOW","source_severity":null,"expected":false,"status":"active",` +
		`"starts_at":"2026-01-15T12:00:00Z","replicas":["a"],"rule_id":null,"reasons":["rule_matched"]}`
	return edited(tb, repoFile(tb, "testdata", "augur", "green-watchdog-only", "verdict.json"), map[string]any{
		"generated_at": generated, "alerts": filled(room, func(int) string { return alert }),
	})
}

// simplexAtTheCap is a valid probe document that is almost all hosts.
func simplexAtTheCap(tb testing.TB, generated string) []byte {
	tb.Helper()
	return edited(tb, repoFile(tb, "testdata", "simplex", "green", "document.json"), map[string]any{
		"generated_at": generated,
		"hosts": filled(room, func(i int) string {
			return `{"id":"h` + strconv.FormatInt(int64(i), 36) + `","severity":"GREEN","reasons":[]}`
		}),
		"checks": []any{},
	})
}

// scryAtTheCap is a valid status that is almost all node items, which the
// reader skips.
func scryAtTheCap(tb testing.TB) []byte {
	tb.Helper()
	return edited(tb, repoFile(tb, "testdata", "scry", "green", "status.json"), map[string]any{
		"nodes": map[string]any{"total": 1, "ready": 1, "items": filled(room, func(int) string { return `{"name":"node","ready":true}` })},
	})
}

// cubitAtTheCap is the largest scan the reader's caps admit: every root, each
// with every workspace.
func cubitAtTheCap(tb testing.TB, host, generated string) []byte {
	tb.Helper()
	var roots []any
	for r := range cubitdoc.MaxRoots {
		names := make([]any, cubitdoc.MaxWorkspaces)
		for w := range names {
			name := strconv.Itoa(w)
			names[w] = map[string]any{"name": name + strings.Repeat("a", 24-len(name)), "bytes": w}
		}
		roots = append(roots, map[string]any{
			"alias": "r" + strconv.Itoa(r), "mode": "workspace-root", "bytes": 1, "success": true, "partial": false,
			"workspaces": names, "caches": []any{},
		})
	}
	return edited(tb, repoFile(tb, "testdata", "cubit", "full", "scan.json"), map[string]any{
		"host": host, "generated_at": generated, "roots": roots,
	})
}

// slug names the i-th Cubit host.
func slug(i int) string { return "build-" + strconv.Itoa(i) }

// cubitHosts is the most hosts a pushed source may configure.
const cubitHosts = 16

package schematest_test

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Hedronite/vigil/internal/cubitdoc"
	"github.com/Hedronite/vigil/internal/scrydoc"
)

// repeated is a list of n copies of one item.
func repeated(item any, n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = clone(item)
	}
	return out
}

// TestSummaryCapsAreTheDecodersCaps: each list the summary schema bounds holds
// at the bound and is refused one past it, and the bound is the one Vigil's own
// reader or config enforces. A planted document over any of them fails at that
// list.
func TestSummaryCapsAreTheDecodersCaps(t *testing.T) {
	sch := compileSchema(t, filepath.Join(repoRoot(t), "schema", "vigil.summary.v0.schema.json"))
	host := map[string]any{"host": "lab", "observed": false}
	root := map[string]any{
		"alias": "a", "mode": "sccache", "bytes": 0, "success": true, "partial": false,
		"top": []any{}, "caches": []any{},
	}
	cache := map[string]any{"kind": "sccache", "bytes": 0}
	top := map[string]any{"name": "app", "bytes": 0}
	// 16 is the most hosts a pushed Cubit source may configure; seven is the
	// number of cache kinds, each of which appears once.
	for _, tc := range []struct {
		name, at, path string
		item           any
		limit          int
	}{
		{"cubit hosts", "/cubit/hosts", "cubit/hosts", host, 16},
		{"cubit roots", "/cubit/hosts/0/disk/roots", "cubit/hosts/0/disk/roots", root, cubitdoc.MaxRoots},
		{"cubit caches", "/cubit/hosts/0/disk/roots/0/caches", "cubit/hosts/0/disk/roots/0/caches", cache, 7},
		{"cubit top", "/cubit/hosts/0/disk/roots/0/top", "cubit/hosts/0/disk/roots/0/top", top, cubitdoc.TopEntries},
		{"scry reasons", "/scry/reasons", "scry/reasons", "internal", scrydoc.MaxReasons},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := cubitBlockBase(t)
			apply(t, base, edit{"scry", map[string]any{"observed": true, "reasons": []any{}}})
			at := clone(base)
			apply(t, at, edit{tc.path, repeated(tc.item, tc.limit)})
			if err := sch.Validate(at); err != nil {
				t.Fatalf("%d is refused: %v", tc.limit, err)
			}
			over := clone(base)
			apply(t, over, edit{tc.path, repeated(tc.item, tc.limit+1)})
			checkVerdict(t, sch, over, tc.at)
		})
	}
}

// TestSummaryWorkspaceNamesArePerSegment: a workspace name is refused when any
// segment is shaped like an IPv4 address or ends in the tailnet suffix, and a
// near miss of either stays valid.
func TestSummaryWorkspaceNamesArePerSegment(t *testing.T) {
	sch := compileSchema(t, filepath.Join(repoRoot(t), "schema", "vigil.summary.v0.schema.json"))
	const path = "cubit/hosts/0/disk/roots/1/top/0/name"
	tailnet := "host.example" + "." + "ts" + "." + "net"
	refused := []string{
		"192.0.2.5/build", "build/192.0.2.7/debug", "build/192.0.2.9", "192.0.2.999/build",
		tailnet + "/build", "libs/" + tailnet + "/out", "build/" + tailnet,
	}
	for i, name := range refused {
		t.Run("refused "+strconv.Itoa(i), func(t *testing.T) {
			doc := cubitBlockBase(t)
			apply(t, doc, edit{path, name})
			checkVerdict(t, sch, doc, "/"+path)
		})
	}
	kept := []string{
		"v1.2.3/build", "192.0.2.1000/build", "build/192.0.2.5.6", "1.2.3/build", "libs/ts.net",
		"host.example" + "." + "ts" + "." + "network/build", "build/x" + "." + "ts" + "." + "net-ci",
		strings.Repeat("a", 64),
	}
	for _, name := range kept {
		doc := cubitBlockBase(t)
		apply(t, doc, edit{path, name})
		if err := sch.Validate(doc); err != nil {
			t.Errorf("%s is refused: %v", name, err)
		}
	}
}

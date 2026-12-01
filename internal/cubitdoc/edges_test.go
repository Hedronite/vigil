package cubitdoc_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Hedronite/vigil/internal/cubitdoc"
	"github.com/Hedronite/vigil/internal/reasons"
)

// fullWith is the full vendored document with one member edited.
func fullWith(t *testing.T, edit func(map[string]any)) []byte {
	t.Helper()
	doc := bodyOf(t, "full")
	edit(doc)
	return encode(t, doc)
}

// mustRoot is root index of a document the test built, checked rather than
// asserted, so a broken fixture fails with a message and not a panic.
func mustRoot(t *testing.T, doc map[string]any, index int) map[string]any {
	t.Helper()
	roots, ok := doc["roots"].([]any)
	if !ok || index >= len(roots) {
		t.Fatalf("no root %d", index)
	}
	root, ok := roots[index].(map[string]any)
	if !ok {
		t.Fatalf("root %d is not an object", index)
	}
	return root
}

func rootOf(t *testing.T, doc map[string]any, index int) map[string]any {
	t.Helper()
	return mustRoot(t, doc, index)
}

func itemsOf(t *testing.T, doc map[string]any, root int, member string) []any {
	t.Helper()
	items, ok := rootOf(t, doc, root)[member].([]any)
	if !ok {
		t.Fatalf("root %d has no %s list", root, member)
	}
	return items
}

func itemOf(t *testing.T, doc map[string]any, root int, member string, index int) map[string]any {
	t.Helper()
	item, ok := itemsOf(t, doc, root, member)[index].(map[string]any)
	if !ok {
		t.Fatalf("%s[%d] of root %d is not an object", member, index, root)
	}
	return item
}

// blockRoot is the projected root with this alias.
func blockRoot(t *testing.T, host cubitdoc.Host, alias string) cubitdoc.BlockRoot {
	t.Helper()
	if host.Disk == nil {
		t.Fatalf("no disk on %+v", host)
	}
	for _, root := range host.Disk.Roots {
		if root.Alias == alias {
			return root
		}
	}
	t.Fatalf("no root %q in %+v", alias, host.Disk.Roots)
	return cubitdoc.BlockRoot{}
}

// TestOptionalHeaderMembers: valid_for and declaration are optional, may be
// null where the contract says so, and are held to their shapes when present.
func TestOptionalHeaderMembers(t *testing.T) {
	accepted := map[string]func(map[string]any){
		"both absent":      func(doc map[string]any) { delete(doc, "valid_for"); delete(doc, "declaration") },
		"declaration null": func(doc map[string]any) { doc["declaration"] = nil },
		"least valid_for":  func(doc map[string]any) { doc["valid_for"] = 1 },
		"digest":           func(doc map[string]any) { doc["declaration"] = "sha256:" + strings.Repeat("a", 64) },
	}
	for name, edit := range accepted {
		t.Run(name, func(t *testing.T) {
			if _, err := cubitdoc.Decode(fullWith(t, edit)); err != nil {
				t.Fatalf("refused: %v", err)
			}
		})
	}
	refused := map[string]func(map[string]any){
		"valid_for zero":     func(doc map[string]any) { doc["valid_for"] = 0 },
		"valid_for fraction": func(doc map[string]any) { doc["valid_for"] = 1.5 },
		"valid_for text":     func(doc map[string]any) { doc["valid_for"] = "60s" },
		"valid_for null":     func(doc map[string]any) { doc["valid_for"] = nil },
		"declaration number": func(doc map[string]any) { doc["declaration"] = 5 },
		"declaration digest": func(doc map[string]any) { doc["declaration"] = "sha256:zz" },
	}
	for name, edit := range refused {
		t.Run(name, func(t *testing.T) {
			gone := decodeCode(t, fullWith(t, edit))
			if gone != reasons.SourceUnavailable {
				t.Errorf("detail code %q", gone)
			}
		})
	}
}

// TestZeroByteMembersAreAccepted: zero is a measured value, not a missing one,
// and a zero-length count is at the boundary rather than below it.
func TestZeroByteMembersAreAccepted(t *testing.T) {
	body := fullWith(t, func(doc map[string]any) {
		rootOf(t, doc, 1)["workspaces"] = []any{map[string]any{"name": "empty", "bytes": 0}}
	})
	if _, err := cubitdoc.Decode(body); err != nil {
		t.Fatalf("a zero-byte workspace was refused: %v", err)
	}
	body = fullWith(t, func(doc map[string]any) {
		rootOf(t, doc, 0)["caches"] = []any{map[string]any{"kind": "git-db", "bytes": 0}}
	})
	if _, err := cubitdoc.Decode(body); err != nil {
		t.Fatalf("a zero-byte cache was refused: %v", err)
	}
}

// TestWorkspaceLabelEdges: the label is at most 64 bytes, and a dot segment, an
// upper case or a space is refused.
func TestWorkspaceLabelEdges(t *testing.T) {
	longest := strings.Repeat("a", 64)
	body := fullWith(t, func(doc map[string]any) {
		rootOf(t, doc, 1)["workspaces"] = []any{map[string]any{"name": longest, "bytes": 1}}
	})
	doc, err := cubitdoc.Decode(body)
	if err != nil {
		t.Fatalf("a 64-byte label was refused: %v", err)
	}
	if top := blockRoot(t, cubitdoc.Project(doc), "checkout").Top; len(top) != 1 || top[0].Name != longest {
		t.Errorf("the 64-byte label did not reach the block: %+v", top)
	}
	for _, name := range []string{strings.Repeat("a", 65), "UPPER", "libs/./x", "../x", "with space"} {
		body := fullWith(t, func(doc map[string]any) {
			rootOf(t, doc, 1)["workspaces"] = []any{map[string]any{"name": name, "bytes": 1}}
		})
		if code := decodeCode(t, body); code != reasons.SourceUnavailable {
			t.Errorf("%q: detail code %q, want a refusal", name, code)
		}
	}
}

// TestTopEdges: five workspaces need no cut, seven become five, and a tie at
// the cut is broken by name so the fifth entry is not arbitrary.
func TestTopEdges(t *testing.T) {
	exactlyFive := []any{
		map[string]any{"name": "z", "bytes": 6},
		map[string]any{"name": "a", "bytes": 10},
		map[string]any{"name": "b", "bytes": 9},
		map[string]any{"name": "c", "bytes": 8},
		map[string]any{"name": "d", "bytes": 7},
	}
	tie := append(append([]any{}, exactlyFive...), map[string]any{"name": "e", "bytes": 6})
	for name, c := range map[string]struct {
		items []any
		want  []string
	}{
		"exactly five":   {exactlyFive, []string{"a", "b", "c", "d", "z"}},
		"tie at the cut": {tie, []string{"a", "b", "c", "d", "e"}},
	} {
		t.Run(name, func(t *testing.T) {
			body := fullWith(t, func(doc map[string]any) { rootOf(t, doc, 1)["workspaces"] = c.items })
			doc, err := cubitdoc.Decode(body)
			if err != nil {
				t.Fatal(err)
			}
			top := blockRoot(t, cubitdoc.Project(doc), "checkout").Top
			if len(top) != len(c.want) {
				t.Fatalf("top = %+v, want %v", top, c.want)
			}
			for i, want := range c.want {
				if top[i].Name != want {
					t.Errorf("top[%d] = %q, want %q", i, top[i].Name, want)
				}
			}
		})
	}
}

// TestCachesAreSorted: the document's cache order is not trusted.
func TestCachesAreSorted(t *testing.T) {
	body := fullWith(t, func(doc map[string]any) {
		rootOf(t, doc, 0)["caches"] = []any{
			map[string]any{"kind": "sccache", "bytes": 3},
			map[string]any{"kind": "git-db", "bytes": 2},
			map[string]any{"kind": "cargo-bin", "bytes": 1},
		}
	})
	doc, err := cubitdoc.Decode(body)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, cache := range cubitdoc.Project(doc).Disk.Roots[0].Caches {
		got = append(got, cache.Kind)
	}
	want := []string{"cargo-bin", "git-db", "sccache"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("caches = %v, want %v", got, want)
		}
	}
}

// TestEqualRootAliasesKeepDocumentOrder: thirteen roots that share an alias keep
// the order the document gave them, which only a stable sort does.
func TestEqualRootAliasesKeepDocumentOrder(t *testing.T) {
	roots := make([]any, 0, 13)
	for i := 0; i < 13; i++ {
		roots = append(roots, map[string]any{
			"alias": "same", "mode": "sccache", "bytes": 13 - i,
			"success": true, "partial": false,
			"workspaces": []any{}, "caches": []any{},
		})
	}
	body := fullWith(t, func(doc map[string]any) { doc["roots"] = roots })
	decoded, err := cubitdoc.Decode(body)
	if err != nil {
		t.Fatal(err)
	}
	projected := cubitdoc.Project(decoded).Disk.Roots
	if len(projected) != 13 {
		t.Fatalf("roots = %d", len(projected))
	}
	for i := range projected {
		if projected[i].Bytes != int64(13-i) {
			t.Fatalf("root %d bytes %d, want document order", i, projected[i].Bytes)
		}
	}
}

// TestQuadShapedNamesAreDropped: the schema refuses a quad-shaped name that is
// not a real address, and the projection drops the same names so a block always
// validates.
func TestQuadShapedNamesAreDropped(t *testing.T) {
	body := fullWith(t, func(doc map[string]any) {
		rootOf(t, doc, 1)["workspaces"] = []any{
			map[string]any{"name": "010.1.2.3", "bytes": 9},
			map[string]any{"name": "999.1.1.1", "bytes": 8},
			map[string]any{"name": "keep", "bytes": 7},
		}
	})
	doc, err := cubitdoc.Decode(body)
	if err != nil {
		t.Fatal(err)
	}
	host := cubitdoc.Project(doc)
	top := blockRoot(t, host, "checkout").Top
	if len(top) != 1 || top[0].Name != "keep" {
		t.Errorf("top = %+v, want only keep", top)
	}
	validateHost(t, host)
}

// TestProjectDropsEverySchemaRefusedName: the projection repeats the schema's
// name rules, so a document built past the decoder still cannot carry one. The
// names are the schema's two not patterns and its label pattern; a valid name
// beside them is kept.
func TestProjectDropsEverySchemaRefusedName(t *testing.T) {
	names := []string{
		"192.0.2.7", "build" + "." + "ts" + "." + "net", "010.1.2.3", "999.1.1.1", "Bad Name", "keep",
	}
	workspaces := make([]cubitdoc.Workspace, 0, len(names))
	for i, name := range names {
		workspaces = append(workspaces, cubitdoc.Workspace{Name: name, Bytes: int64(i + 1)})
	}
	host := cubitdoc.Project(&cubitdoc.Document{
		Host: "lab", Observed: true, GeneratedAtText: "2026-01-15T12:00:00Z",
		Roots: []cubitdoc.Root{{Alias: "p", Mode: "sccache", Workspaces: workspaces}},
	})
	top := host.Disk.Roots[0].Top
	if len(top) != 1 || top[0].Name != "keep" {
		t.Errorf("top = %+v, want only keep", top)
	}
	validateHost(t, host)
}

// TestMemberRefusals: every member Vigil reads is held to the contract.
func TestMemberRefusals(t *testing.T) {
	cases := map[string]func(map[string]any){
		"workspace negative": func(doc map[string]any) { itemOf(t, doc, 1, "workspaces", 0)["bytes"] = -1 },
		"workspace text":     func(doc map[string]any) { itemOf(t, doc, 1, "workspaces", 0)["bytes"] = "5" },
		"workspace nameless": func(doc map[string]any) { delete(itemOf(t, doc, 1, "workspaces", 0), "name") },
		"caches negative":    func(doc map[string]any) { itemOf(t, doc, 0, "caches", 0)["bytes"] = -1 },
		"cache kind":         func(doc map[string]any) { itemOf(t, doc, 0, "caches", 0)["kind"] = "other" },
		"cache nameless":     func(doc map[string]any) { delete(itemOf(t, doc, 0, "caches", 0), "kind") },
		"mode":               func(doc map[string]any) { rootOf(t, doc, 0)["mode"] = "other" },
		"alias upper case":   func(doc map[string]any) { rootOf(t, doc, 0)["alias"] = "Upper" },
		"alias too long":     func(doc map[string]any) { rootOf(t, doc, 0)["alias"] = strings.Repeat("a", 33) },
		"partial no success": func(doc map[string]any) {
			rootOf(t, doc, 1)["success"] = false
			rootOf(t, doc, 1)["partial"] = true
		},
		"success missing":    func(doc map[string]any) { delete(rootOf(t, doc, 0), "success") },
		"workspaces missing": func(doc map[string]any) { delete(rootOf(t, doc, 1), "workspaces") },
		"caches missing":     func(doc map[string]any) { delete(rootOf(t, doc, 0), "caches") },
		"stamp with offset":  func(doc map[string]any) { doc["generated_at"] = "2026-01-15T12:00:00+01:00" },
		"stamp with ten fraction digits": func(doc map[string]any) {
			doc["generated_at"] = "2026-01-15T12:00:00.1234567890Z"
		},
		"host leading digit": func(doc map[string]any) { doc["host"] = "9lab" },
		"host too long":      func(doc map[string]any) { doc["host"] = strings.Repeat("a", 33) },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			if code := decodeCode(t, fullWith(t, edit)); code != reasons.SourceUnavailable {
				t.Errorf("detail code %q, want a refusal", code)
			}
		})
	}
}

// TestEmptyRootsAreAllowed: the contract does not require a root, and a document
// with none projects an empty disk when it observed, none when it did not.
func TestEmptyRootsAreAllowed(t *testing.T) {
	for _, observed := range []bool{false, true} {
		body := fullWith(t, func(doc map[string]any) {
			doc["roots"] = []any{}
			doc["observed"] = observed
		})
		doc, err := cubitdoc.Decode(body)
		if err != nil {
			t.Fatalf("observed %v: %v", observed, err)
		}
		host := cubitdoc.Project(doc)
		if (host.Disk != nil) != observed {
			t.Errorf("observed %v: disk %v", observed, host.Disk)
		}
	}
}

// TestStampFractionIsKept: the block reproduces the published timestamp, not a
// reformatted one.
func TestStampFractionIsKept(t *testing.T) {
	body := fullWith(t, func(doc map[string]any) { doc["generated_at"] = "2026-01-15T12:00:00.125Z" })
	doc, err := cubitdoc.Decode(body)
	if err != nil {
		t.Fatal(err)
	}
	if got := cubitdoc.Project(doc).GeneratedAt; got != "2026-01-15T12:00:00.125Z" {
		t.Errorf("generated_at = %q", got)
	}
}

// TestProjectedJSONIsClosed: a projected entry has exactly the contract's
// members.
func TestProjectedJSONIsClosed(t *testing.T) {
	doc, err := cubitdoc.Decode(caseFile(t, "full", "scan.json"))
	if err != nil {
		t.Fatal(err)
	}
	var entry map[string]any
	if err := json.Unmarshal(encodeBlock(t, cubitdoc.Project(doc)), &entry); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"valid_for", "declaration", "caps", "severity", "path"} {
		if _, present := entry[key]; present {
			t.Errorf("the block carries %q", key)
		}
	}
}

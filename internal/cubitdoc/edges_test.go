package cubitdoc_test

import (
	"encoding/json"
	"strconv"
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

// TestEqualRootAliasesKeepDocumentOrder: the projection is stable, so roots
// that share an alias keep the order the document gave them. Two aliases are
// interleaved so that the sort has to move every group: with one alias an
// unstable sort leaves the input as it found it. Decode refuses duplicate
// aliases; this calls Project directly, as a consumer of an already-decoded
// document would.
func TestEqualRootAliasesKeepDocumentOrder(t *testing.T) {
	const pairs = 40
	roots := make([]cubitdoc.Root, 0, 2*pairs)
	for i := range pairs {
		for _, alias := range []string{"second", "first"} {
			roots = append(roots, cubitdoc.Root{Alias: alias, Mode: "sccache", Bytes: int64(i), Success: true})
		}
	}
	host := cubitdoc.Project(&cubitdoc.Document{Host: "lab", Observed: true, GeneratedAtText: "2026-01-15T12:00:00Z", Roots: roots})
	projected := host.Disk.Roots
	if len(projected) != 2*pairs {
		t.Fatalf("roots = %d", len(projected))
	}
	for i := range projected {
		if projected[i].Bytes != int64(i%pairs) {
			t.Fatalf("root %d (%s) bytes %d, want document order", i, projected[i].Alias, projected[i].Bytes)
		}
	}
}

// TestDuplicateRootAliasesAreRefused: one alias names one root.
func TestDuplicateRootAliasesAreRefused(t *testing.T) {
	body := fullWith(t, func(doc map[string]any) {
		rootOf(t, doc, 1)["alias"] = rootOf(t, doc, 0)["alias"]
	})
	if code := decodeCode(t, body); code != reasons.SourceUnavailable {
		t.Errorf("detail code %q, want a refusal", code)
	}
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

// TestDecodeCaps: roots, workspaces and cache kinds are bounded, so a host token
// holder cannot make the block echo megabytes per host.
func TestDecodeCaps(t *testing.T) {
	root := func(alias string) map[string]any {
		return map[string]any{"alias": alias, "mode": "sccache", "bytes": 1, "success": true, "partial": false,
			"workspaces": []any{}, "caches": []any{}}
	}
	roots := func(n int) []any {
		out := make([]any, 0, n)
		for i := 0; i < n; i++ {
			out = append(out, root("r"+strconv.Itoa(i)))
		}
		return out
	}
	check := func(t *testing.T, roots []any, workspaces []any, caches []any, wantOK bool) {
		t.Helper()
		body := fullWith(t, func(doc map[string]any) {
			doc["roots"] = roots
			if workspaces != nil {
				rootOf(t, doc, 0)["workspaces"] = workspaces
			}
			if caches != nil {
				rootOf(t, doc, 0)["caches"] = caches
			}
		})
		_, err := cubitdoc.Decode(body)
		if wantOK && err != nil {
			t.Fatalf("refused at the cap: %v", err)
		}
		if !wantOK && err == nil {
			t.Fatal("accepted over the cap")
		}
	}
	check(t, roots(cubitdoc.MaxRoots), nil, nil, true)
	check(t, roots(cubitdoc.MaxRoots+1), nil, nil, false)
	check(t, roots(1), manyWorkspaces(cubitdoc.MaxWorkspaces), nil, true)
	check(t, roots(1), manyWorkspaces(cubitdoc.MaxWorkspaces+1), nil, false)
	check(t, roots(1), nil, []any{
		map[string]any{"kind": "git-db", "bytes": 1}, map[string]any{"kind": "git-db", "bytes": 2},
	}, false)
}

func manyWorkspaces(n int) []any {
	out := make([]any, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, map[string]any{"name": "w" + strconv.Itoa(i), "bytes": 1})
	}
	return out
}

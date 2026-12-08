package cubitdoc_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Hedronite/vigil/internal/cubitdoc"
	"github.com/Hedronite/vigil/internal/reasons"
)

// rootDir is the module root, for the vendored pairs and schema.
func rootDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate the test file")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

// caseNames is every vendored Cubit oracle case.
var caseNames = []string{
	"b1-caches", "b1-resources", "caches", "failed-root", "full", "partial", "top-cut", "unobserved",
	"workspace-dropped", "workspace-segment",
}

func caseFile(t *testing.T, name, file string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(rootDir(t), "testdata", "cubit", name, file))
	if err != nil {
		t.Fatalf("read %s/%s: %v", name, file, err)
	}
	return body
}

// bodyOf is the vendored scan document as a JSON object, so a case can edit one
// member and encode a complete document again.
func bodyOf(t *testing.T, name string) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(caseFile(t, name, "scan.json"), &doc); err != nil {
		t.Fatalf("%s/scan.json: %v", name, err)
	}
	return doc
}

func encode(t *testing.T, doc any) []byte {
	t.Helper()
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func encodeBlock(t *testing.T, host cubitdoc.Host) []byte {
	t.Helper()
	body, err := json.MarshalIndent(host, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(body, '\n')
}

// TestVendoredPairsDecodeAndProject: every scan document decodes, and its block
// is reproduced byte for byte.
func TestVendoredPairsDecodeAndProject(t *testing.T) {
	for _, name := range caseNames {
		t.Run(name, func(t *testing.T) {
			doc, err := cubitdoc.Decode(caseFile(t, name, "scan.json"))
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			got := encodeBlock(t, cubitdoc.Project(doc))
			want := caseFile(t, name, "block.json")
			if !bytes.Equal(got, want) {
				t.Errorf("the block differs from the oracle:\n--- got\n%s--- want\n%s", got, want)
			}
			if doc.Host == "" || doc.GeneratedAt.Location().String() != "UTC" {
				t.Errorf("host %q generated_at %v", doc.Host, doc.GeneratedAt)
			}
		})
	}
}

// TestDuplicateMemberIsRefused: the member names match once each. A second
// observed, even with the same value, is a refusal rather than a last-one-wins.
func TestDuplicateMemberIsRefused(t *testing.T) {
	plain := string(caseFile(t, "full", "scan.json"))
	dup := bytes.Replace([]byte(plain), []byte(`"observed": true,`), []byte(`"observed": true, "observed": false,`), 1)
	if code := decodeRefusal(t, dup); code != reasons.SourceUnavailable {
		t.Errorf("detail code %q, want source_unavailable", code)
	}
}

// TestNoCaseFolding: OBSERVED is a different member. It is ignored, so the
// exact observed decides, and no reader folds the two together.
func TestNoCaseFolding(t *testing.T) {
	doc := bodyOf(t, "full")
	doc["OBSERVED"] = false
	decoded, err := cubitdoc.Decode(encode(t, doc))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !decoded.Observed {
		t.Error("the exact observed member was not the one read")
	}
	if host := cubitdoc.Project(decoded); host.Disk == nil {
		t.Error("a folded OBSERVED replaced observed")
	}
}

// TestUnknownMembersAndCapsNeverReachTheBlock: a path planted in an unknown
// member and in a cap is ignored, not echoed.
func TestUnknownMembersAndCapsNeverReachTheBlock(t *testing.T) {
	doc := bodyOf(t, "full")
	doc["future"] = map[string]any{"path": "/Users/example/secret"}
	caps, ok := doc["caps"].(map[string]any)
	if !ok {
		t.Fatal("the full document has no caps object")
	}
	caps["path"] = "/home/example/secret"
	decoded, err := cubitdoc.Decode(encode(t, doc))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	out := string(encodeBlock(t, cubitdoc.Project(decoded)))
	for _, hidden := range []string{"/Users/", "/home/", "secret"} {
		if bytes.Contains([]byte(out), []byte(hidden)) {
			t.Errorf("the block carries %q:\n%s", hidden, out)
		}
	}
}

// TestTopIsFiveOfSeven: seven workspaces become the five biggest, ties by name.
func TestTopIsFiveOfSeven(t *testing.T) {
	doc := bodyOf(t, "top-cut")
	mustRoot(t, doc, 0)["workspaces"] = []any{
		map[string]any{"name": "a", "bytes": 70},
		map[string]any{"name": "b", "bytes": 60},
		map[string]any{"name": "c", "bytes": 50},
		map[string]any{"name": "d", "bytes": 40},
		map[string]any{"name": "z", "bytes": 30},
		map[string]any{"name": "y", "bytes": 30},
		map[string]any{"name": "x", "bytes": 10},
	}
	decoded, err := cubitdoc.Decode(encode(t, doc))
	if err != nil {
		t.Fatal(err)
	}
	top := cubitdoc.Project(decoded).Disk.Roots[0].Top
	want := []string{"a", "b", "c", "d", "y"}
	if len(top) != len(want) {
		t.Fatalf("top = %+v, want %v", top, want)
	}
	for i, name := range want {
		if top[i].Name != name {
			t.Errorf("top[%d] = %q, want %q", i, top[i].Name, name)
		}
	}
}

// TestAddressesAndTailnetNamesAreDropped: both are legal labels to Cubit and
// neither leaves it.
func TestAddressesAndTailnetNamesAreDropped(t *testing.T) {
	doc, err := cubitdoc.Decode(caseFile(t, "workspace-dropped", "scan.json"))
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, entry := range cubitdoc.Project(doc).Disk.Roots[0].Top {
		names = append(names, entry.Name)
	}
	if len(names) != 2 || names[0] != "app-cli" || names[1] != "libs/core" {
		t.Errorf("top names = %v, want app-cli and libs/core", names)
	}
}

// TestUnobservedForms: an accepted document that observed nothing keeps the
// flag and its time; a host with no testimony has neither disk nor time.
func TestUnobservedForms(t *testing.T) {
	doc, err := cubitdoc.Decode(caseFile(t, "unobserved", "scan.json"))
	if err != nil {
		t.Fatal(err)
	}
	host := cubitdoc.Project(doc)
	if host.Observed || host.Disk != nil || host.GeneratedAt == "" {
		t.Errorf("unobserved host = %+v", host)
	}
	if got, want := string(encode(t, cubitdoc.Unobserved("lab"))), `{"host":"lab","observed":false}`; got != want {
		t.Errorf("Unobserved = %s, want %s", got, want)
	}
}

// TestRefusals is the table of documents this build cannot use, and the detail
// code each one gets.
func TestRefusals(t *testing.T) {
	base := func(edit func(map[string]any)) []byte {
		doc := bodyOf(t, "full")
		edit(doc)
		return encode(t, doc)
	}
	host := func(v any) func(map[string]any) { return func(d map[string]any) { d["host"] = v } }
	byteEdit := func(root int, v any) func(map[string]any) {
		return func(d map[string]any) { mustRoot(t, d, root)["bytes"] = v }
	}
	cases := map[string][]byte{
		"bad host slug":    base(host("Build_Example")),
		"host absent":      base(func(d map[string]any) { delete(d, "host") }),
		"negative bytes":   base(byteEdit(1, -1)),
		"fractional bytes": base(byteEdit(1, 1.5)),
		"exponent bytes":   base(byteEdit(1, json.RawMessage(`1e9`))),
		"huge bytes":       base(byteEdit(1, json.RawMessage(`99999999999999999999`))),
		"observed absent":  base(func(d map[string]any) { delete(d, "observed") }),
		"roots absent":     base(func(d map[string]any) { delete(d, "roots") }),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if code := decodeRefusal(t, body); code != reasons.SourceUnavailable {
				t.Errorf("detail code %q, want source_unavailable", code)
			}
		})
	}
}

// TestDecodeCapsAreTheContract: the route's caps are these exact numbers.
func TestDecodeCapsAreTheContract(t *testing.T) {
	if cubitdoc.MaxRoots != 64 {
		t.Fatalf("MaxRoots = %d, want 64", cubitdoc.MaxRoots)
	}
	if cubitdoc.MaxWorkspaces != 1024 {
		t.Fatalf("MaxWorkspaces = %d, want 1024", cubitdoc.MaxWorkspaces)
	}
}

// TestMaxBytes: the route's cap is the contract's 4 MiB.
func TestMaxBytes(t *testing.T) {
	if cubitdoc.MaxBytes != 4<<20 {
		t.Fatalf("MaxBytes = %d, want 4 MiB", cubitdoc.MaxBytes)
	}
}

// TestTrailingDataAndBadEncoding: the whole body must be one JSON document.
func TestTrailingDataAndBadEncoding(t *testing.T) {
	valid := caseFile(t, "full", "scan.json")
	for name, body := range map[string][]byte{
		"trailing data": append(append([]byte{}, valid...), []byte("{}")...),
		"invalid utf-8 in an unknown member": bytes.Replace(valid,
			[]byte(`"apiVersion": "cubit.scan/v0",`),
			[]byte(`"apiVersion": "cubit.scan/v0","note":"`+string([]byte{0xff})+`",`), 1),
		"not an object": []byte(`[]`),
		"empty":         nil,
	} {
		t.Run(name, func(t *testing.T) {
			if code := decodeRefusal(t, body); code != reasons.SourceUnavailable {
				t.Errorf("detail code %q, want source_unavailable", code)
			}
		})
	}
}

// TestSchemaMajor: another major is told apart from every other refusal.
func TestSchemaMajor(t *testing.T) {
	for _, version := range []string{"cubit.scan/v1", "cubit.scan/v0x"} {
		body := bodyOf(t, "full")
		body["apiVersion"] = version
		if code := decodeRefusal(t, encode(t, body)); code != reasons.SchemaMajor {
			t.Errorf("%s: detail code %q, want schema_major", version, code)
		}
	}
	body := bodyOf(t, "full")
	body["apiVersion"] = "not-a-document"
	if code := decodeRefusal(t, encode(t, body)); code != reasons.SourceUnavailable {
		t.Errorf("malformed apiVersion: %q", code)
	}
}

// TestCapsAreNotRead: every process cap and per-root cap is ignored, so a scan
// that raised one is still a valid testimony.
func TestCapsAreNotRead(t *testing.T) {
	doc := bodyOf(t, "full")
	doc["caps"] = map[string]any{"max_workers": 99, "depth_guard": 0}
	mustRoot(t, doc, 0)["caps"] = map[string]any{"max_files": 1, "max_duration_seconds": 0.1}
	if _, err := cubitdoc.Decode(encode(t, doc)); err != nil {
		t.Errorf("a document with odd caps was refused: %v", err)
	}
}

// decodeRefusal is the only way a case may fail: an *UnavailableError, no
// document, a detail code from the two the contract allows, and a message that
// names the code and carries the cause.
func decodeRefusal(t *testing.T, body []byte) string {
	t.Helper()
	doc, err := cubitdoc.Decode(body)
	if err == nil {
		t.Fatalf("decoded, want a refusal: %+v", doc)
	}
	if doc != nil {
		t.Fatalf("a refusal returned a document: %+v", doc)
	}
	var gone *cubitdoc.UnavailableError
	if !errors.As(err, &gone) {
		t.Fatalf("%T, want *UnavailableError", err)
	}
	if gone.DetailCode != reasons.SourceUnavailable && gone.DetailCode != reasons.SchemaMajor {
		t.Fatalf("detail code %q", gone.DetailCode)
	}
	if gone.Cause == nil || len(gone.Error()) == 0 {
		t.Fatalf("a refusal carries no cause or no message: %v", gone)
	}
	return gone.DetailCode
}

// decodeCode is the detail code of a refusal.
func decodeCode(t *testing.T, body []byte) string { return decodeRefusal(t, body) }

package cubitdoc_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Hedronite/vigil/internal/cubitdoc"
	"github.com/Hedronite/vigil/internal/reasons"
)

// hostValidator compiles the summary's cubit host item once. Every projection
// must satisfy it.
var hostValidator = sync.OnceValues(func() (*jsonschema.Schema, error) {
	body, err := os.ReadFile(filepath.Join(rootDirPath(), "schema", "vigil.summary.v0.schema.json"))
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	id, ok := doc["$id"].(string)
	if !ok || id == "" {
		return nil, errors.New("the summary schema has no $id")
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource(id, doc); err != nil {
		return nil, err
	}
	// The summary's augur property is a $ref to the vendored block schema, and
	// the compiler resolves it eagerly: register the copy so nothing is
	// fetched.
	block, err := os.ReadFile(filepath.Join(rootDirPath(), "schema", "augur.vigil-block.v0.schema.json"))
	if err != nil {
		return nil, err
	}
	var blockDoc map[string]any
	if err := json.Unmarshal(block, &blockDoc); err != nil {
		return nil, err
	}
	blockID, ok := blockDoc["$id"].(string)
	if !ok || blockID == "" {
		return nil, errors.New("the block schema has no $id")
	}
	if err := c.AddResource(blockID, blockDoc); err != nil {
		return nil, err
	}
	return c.Compile(id + "#/$defs/cubit_host")
})

// rootDirPath is the module root; the fuzz targets run outside a *testing.T.
func rootDirPath() string {
	dir, err := os.Getwd()
	if err != nil {
		panic("cannot locate the test directory")
	}
	return filepath.Clean(filepath.Join(dir, "..", ".."))
}

// workspaceShape and quadShape mirror the schema's name rules, so the allowed
// set is not built from the block under test.
var (
	workspaceShape = regexp.MustCompile(`^[a-z0-9._-]+(/[a-z0-9._-]+)*$`)
	quadShape      = regexp.MustCompile(`^([0-9]{1,3}\.){3}[0-9]{1,3}$`)
)

// validateHost holds a projected host entry to the summary's cubit host item.
func validateHost(t *testing.T, host cubitdoc.Host) {
	t.Helper()
	sch, err := hostValidator()
	if err != nil {
		t.Fatalf("compile the cubit host item: %v", err)
	}
	body, err := json.Marshal(host)
	if err != nil {
		t.Fatalf("encode the host entry: %v", err)
	}
	var doc any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("decode the host entry: %v", err)
	}
	if err := sch.Validate(doc); err != nil {
		t.Fatalf("the host entry does not satisfy the summary's cubit host item: %v\n%s", err, body)
	}
}

// addCubitSeeds gives both targets the vendored documents, their prefixes, and
// the shapes a reader has to refuse.
func addCubitSeeds(f *testing.F) {
	for _, name := range caseNames {
		body := caseFileF(f, name)
		f.Add(body)
		f.Add(body[:len(body)/2])
	}
	for _, seed := range []string{
		``, `null`, `[]`, `{}`,
		`{"apiVersion":"cubit.scan/v0"}`,
		`{"apiVersion":"cubit.scan/v1"}`,
		`{"apiVersion":"cubit.scan/v0","apiVersion":"cubit.scan/v0"}`,
		`{"apiVersion":"cubit.scan/v0","observed":true,"host":"lab","generated_at":"2026-01-15T12:00:00Z","roots":[]}`,
		`{"apiVersion":"cubit.scan/v0","observed":true,"host":"lab","generated_at":"2026-01-15T12:00:00.1234567890Z","roots":[]}`,
		"{\"apiVersion\":\"cubit.scan/v0\",\"note\":\"\xff\"}",
		`{"apiVersion":"cubit.scan/v0","observed":true,"host":"lab","generated_at":"2026-01-15T12:00:00Z","roots":[{"alias":"p","mode":"sccache","bytes":1,"success":true,"partial":false,"workspaces":[{"name":"010.1.2.3","bytes":1}],"caches":[]}]}`,
		`{"apiVersion":"cubit.scan/v0","observed":false,"host":"lab","generated_at":"2026-01-15T12:00:00Z","roots":[]}`,
		`{"apiVersion":"cubit.scan/v0","observed":true,"host":"lab","generated_at":"2026-01-15T12:00:00Z","roots":[{"alias":"p","mode":"sccache","bytes":1e3,"success":true,"partial":false,"workspaces":[],"caches":[]}]}`,
		`{"apiVersion":"cubit.scan/v0","observed":true,"host":"lab","generated_at":"2026-01-15T12:00:00Z","roots":[{"alias":"p","mode":"sccache","bytes":7,"success":true,"partial":false,"workspaces":[{"name":"010.1.2.3","bytes":1},{"name":"999.1.1.1","bytes":1}],"caches":[]}]}`,
		"{\"apiVersion\":\"cubit.scan/v0\",\"host\":\"\xff\"}",
		`{"apiVersion":"cubit.scan/v0","observed":true,"host":"lab","generated_at":"2026-01-15T12:00:00Z","roots":[{"alias":"p","mode":"workspace-root","bytes":9,"success":true,"partial":false,"workspaces":[{"name":"192.0.2.5/build","bytes":3},{"name":"build/192.0.2.9","bytes":2},{"name":"v1.2.3/build","bytes":1}],"caches":[]}]}`,
	} {
		f.Add([]byte(seed))
	}
}

// caseFileF reads a vendored case without a *testing.T.
func caseFileF(f *testing.F, name string) []byte {
	body, err := os.ReadFile(filepath.Join(rootDirPath(), "testdata", "cubit", name, "scan.json"))
	if err != nil {
		f.Fatalf("read %s: %v", name, err)
	}
	return body
}

// FuzzDecodeCubitDoc: whatever the bytes, the answer is a refusal with one of
// two codes or a document that keeps every promise.
func FuzzDecodeCubitDoc(f *testing.F) {
	addCubitSeeds(f)
	f.Fuzz(func(t *testing.T, body []byte) {
		doc, err := cubitdoc.Decode(body)
		if err != nil {
			var gone *cubitdoc.UnavailableError
			if doc != nil || !errors.As(err, &gone) {
				t.Fatalf("doc %v with error %v, want no document and an *UnavailableError", doc, err)
			}
			if gone.DetailCode != reasons.SourceUnavailable && gone.DetailCode != reasons.SchemaMajor {
				t.Fatalf("detail code %q", gone.DetailCode)
			}
			return
		}
		checkCubitPromises(t, doc)
	})
}

// checkCubitPromises holds an accepted document to what the decoder claims.
func checkCubitPromises(t *testing.T, doc *cubitdoc.Document) {
	t.Helper()
	if doc.Host == "" || doc.GeneratedAt.Location() != time.UTC || doc.GeneratedAtText == "" {
		t.Fatalf("accepted host %q generated_at %v", doc.Host, doc.GeneratedAt)
	}
	if doc.Roots == nil {
		t.Fatal("accepted a document whose roots are null")
	}
	for i := range doc.Roots {
		checkRootPromises(t, &doc.Roots[i])
	}
	if doc.ValidFor != nil && *doc.ValidFor < 1 {
		t.Fatalf("accepted valid_for %d", *doc.ValidFor)
	}
}

// checkRootPromises holds one accepted root to the decoder's promises.
func checkRootPromises(t *testing.T, root *cubitdoc.Root) {
	t.Helper()
	if root.Alias == "" || root.Mode == "" || root.Bytes < 0 || root.Workspaces == nil || root.Caches == nil {
		t.Fatalf("accepted root %+v", root)
	}
	if root.Partial && !root.Success {
		t.Fatalf("accepted partial %v with success %v", root.Partial, root.Success)
	}
}

// FuzzCubitProject: for any document the decoder accepts, the projection always
// satisfies the summary's cubit host item, carries a disk exactly when the
// document observed, carries no string from the input except the host, the
// time, a root alias, a mode, a cache kind and a pattern-valid workspace name,
// and no name with a segment shaped like an address or ending in the tailnet
// suffix.
func FuzzCubitProject(f *testing.F) {
	addCubitSeeds(f)
	f.Fuzz(func(t *testing.T, body []byte) {
		doc, err := cubitdoc.Decode(body)
		if err != nil {
			return
		}
		host := cubitdoc.Project(doc)
		validateHost(t, host)
		if host.Observed != doc.Observed || (host.Disk != nil) != doc.Observed {
			t.Fatalf("observed %v with disk %v", host.Observed, host.Disk)
		}
		noForeignStrings(t, body, host, doc)
		noAddressSegment(t, host)
	})
}

// noAddressSegment holds every name in the block to the per-segment rule.
func noAddressSegment(t *testing.T, host cubitdoc.Host) {
	t.Helper()
	if host.Disk == nil {
		return
	}
	for _, root := range host.Disk.Roots {
		for _, top := range root.Top {
			for _, segment := range strings.Split(top.Name, "/") {
				if quadShape.MatchString(segment) || strings.HasSuffix(segment, tailnetSuffix) {
					t.Fatalf("%q reached the block with the segment %q", top.Name, segment)
				}
			}
		}
	}
}

// noForeignStrings compares the block's strings with the input document's: a
// string that reaches the block must be one of the categories the contract
// allows, never an unknown member, a cap, a skip count or a dropped name.
func noForeignStrings(t *testing.T, body []byte, host cubitdoc.Host, doc *cubitdoc.Document) {
	t.Helper()
	encoded, err := json.Marshal(host)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	present := stringsOf(t, encoded)
	var input any
	if err := json.Unmarshal(body, &input); err != nil {
		return // the decoder accepted it; a second reader should too
	}
	allowed := allowedStrings(doc)
	for _, s := range jsonStrings(input) {
		if present[s] && !allowed[s] {
			t.Fatalf("%q reached the block, and it is not the host, the time, an alias, a mode, a kind or a name: %s", s, encoded)
		}
	}
}

// allowedStrings is every string the block may carry, built from the document
// and not from the block under test.
func allowedStrings(doc *cubitdoc.Document) map[string]bool {
	allowed := map[string]bool{doc.Host: true, doc.GeneratedAtText: true}
	for i := range doc.Roots {
		root := &doc.Roots[i]
		allowed[root.Alias] = true
		allowed[root.Mode] = true
		for _, workspace := range root.Workspaces {
			if exportableF(workspace.Name) {
				allowed[workspace.Name] = true
			}
		}
		for _, cache := range root.Caches {
			allowed[cache.Kind] = true
		}
	}
	return allowed
}

// stringsOf is the set of string values in a JSON document.
func stringsOf(t *testing.T, body []byte) map[string]bool {
	t.Helper()
	var doc any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	out := map[string]bool{}
	for _, s := range jsonStrings(doc) {
		out[s] = true
	}
	return out
}

// exportableF mirrors the projection's export rule, so the allowed set is built
// from the document and not from the block under test.
func exportableF(name string) bool {
	if len(name) == 0 || len(name) > 64 || !workspaceShape.MatchString(name) {
		return false
	}
	for _, segment := range strings.Split(name, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	for _, segment := range strings.Split(name, "/") {
		if quadShape.MatchString(segment) || strings.HasSuffix(segment, tailnetSuffix) {
			return false
		}
	}
	return true
}

const tailnetSuffix = ".ts" + ".net"

// jsonStrings is every string value in a decoded JSON document. Object keys
// are not values: a key names a member, and the contract's keys are fixed.
func jsonStrings(v any) []string {
	var out []string
	switch node := v.(type) {
	case map[string]any:
		for _, value := range node {
			out = append(out, jsonStrings(value)...)
		}
	case []any:
		for _, value := range node {
			out = append(out, jsonStrings(value)...)
		}
	case string:
		out = append(out, node)
	}
	return out
}

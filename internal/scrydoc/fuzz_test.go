package scrydoc_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/scrydoc"
)

// rootDir is the module root, for the vendored summary schema.
func rootDir() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		panic("cannot locate the test file")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

// blockValidator compiles the summary's scry property once. Every projection
// must satisfy it.
var blockValidator = sync.OnceValues(func() (*jsonschema.Schema, error) {
	body, err := os.ReadFile(filepath.Join(rootDir(), "schema", "vigil.summary.v0.schema.json"))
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
	// The summary's augur property is a $ref to the block schema, and the
	// compiler resolves it eagerly: register the vendored copy so nothing is
	// fetched.
	block, err := os.ReadFile(filepath.Join(rootDir(), "schema", "augur.vigil-block.v0.schema.json"))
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
	return c.Compile(id + "#/$defs/scry")
})

// validateBlock holds a projected block to the summary's scry property.
func validateBlock(t *testing.T, block any) {
	t.Helper()
	sch, err := blockValidator()
	if err != nil {
		t.Fatalf("compile the scry property: %v", err)
	}
	body, err := json.Marshal(block)
	if err != nil {
		t.Fatalf("encode the block: %v", err)
	}
	var doc any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("decode the block: %v", err)
	}
	if err := sch.Validate(doc); err != nil {
		t.Fatalf("the block does not satisfy the summary's scry property: %v\n%s", err, body)
	}
}

// addSeeds gives both targets the vendored documents, their prefixes, and the
// shapes a reader has to refuse.
func addSeeds(f *testing.F) {
	for _, name := range caseNames(f) {
		body := vendored(f, name)
		f.Add(body)
		f.Add(body[:len(body)/2])
	}
	for _, seed := range []string{
		``, `null`, `[]`, `{}`,
		`{"schema":"scry.status/v0"}`,
		`{"schema":"scry.status/v1"}`,
		`{"schema":"scry.status/v0","schema":"scry.status/v0"}`,
		`{"schema":"scry.status/v0","observed":true,"severity":"GREEN"}`,
		`{"schema":"scry.status/v0","observed":false,"severity":"GREEN"}`,
		`{"schema":"scry.status/v0","cluster":{"alias":"9"},"observed":true}`,
		"{\"schema\":\"\xff\"}",
	} {
		f.Add([]byte(seed))
	}
}

// FuzzDecodeScryDoc: whatever the bytes, the answer is a refusal with one of
// two codes or a document that keeps every promise.
func FuzzDecodeScryDoc(f *testing.F) {
	addSeeds(f)
	f.Fuzz(func(t *testing.T, body []byte) {
		doc, err := scrydoc.Decode(body)
		if err != nil {
			var gone *scrydoc.UnavailableError
			if doc != nil || !errors.As(err, &gone) {
				t.Fatalf("doc %v with error %v, want no document and an *UnavailableError", doc, err)
			}
			if gone.DetailCode != reasons.SourceUnavailable && gone.DetailCode != reasons.SchemaMajor {
				t.Fatalf("detail code %q", gone.DetailCode)
			}
			return
		}
		checkPromises(t, doc)
	})
}

// checkPromises holds an accepted document to what the decoder claims.
func checkPromises(t *testing.T, doc *scrydoc.Document) {
	t.Helper()
	// The contract's pattern admits any four-digit year, including 0001, so the
	// decoder accepts it and the row ages it out. The invariant is the shape,
	// not the year.
	if doc.GeneratedAt.Location() != time.UTC {
		t.Fatalf("accepted generated_at %v", doc.GeneratedAt)
	}
	if doc.Cluster == "" {
		t.Fatal("accepted a document with no cluster alias")
	}
	if doc.Observed != (doc.Severity != nil) {
		t.Fatalf("accepted observed %v with severity %v", doc.Observed, doc.Severity)
	}
	if doc.ValidFor != nil && *doc.ValidFor < 1 {
		t.Fatalf("accepted valid_for %d", *doc.ValidFor)
	}
	if doc.Reasons == nil {
		t.Fatal("accepted a document whose reasons are null")
	}
	if doc.Nodes != nil && (doc.Nodes.Total < 0 || doc.Nodes.Ready < 0) {
		t.Fatalf("accepted nodes %+v", doc.Nodes)
	}
}

// FuzzScryProject: for any document the decoder accepts, the block always
// satisfies the summary's scry property, counts are present exactly when Scry
// observed, and no string but the alias, the time, the colour and the reasons
// ever reaches it.
func FuzzScryProject(f *testing.F) {
	addSeeds(f)
	f.Fuzz(func(t *testing.T, body []byte) {
		doc, err := scrydoc.Decode(body)
		if err != nil {
			return
		}
		block := scrydoc.Project(doc)
		validateBlock(t, block)
		if block.Observed != doc.Observed {
			t.Fatalf("block observed = %v", block.Observed)
		}
		if doc.Observed != (block.Counts != nil) {
			t.Fatalf("counts are present exactly when observed: observed %v counts %+v", doc.Observed, block.Counts)
		}
		if block.ClusterAlias != doc.Cluster {
			t.Fatalf("alias = %q, want %q", block.ClusterAlias, doc.Cluster)
		}

		// The only strings the block may carry are the alias, the time, the
		// colour and the reasons. Every other string the document holds — a
		// node name, a server version, a check name — must be absent, so the
		// comparison is against the input, never against the block alone.
		allowed := map[string]bool{block.ClusterAlias: true, block.GeneratedAt: true}
		if block.Severity != nil {
			allowed[*block.Severity] = true
		}
		for _, code := range block.Reasons {
			allowed[code] = true
		}
		encoded, err := json.Marshal(block)
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		var out any
		if err := json.Unmarshal(encoded, &out); err != nil {
			t.Fatalf("decode the block: %v", err)
		}
		in := map[string]bool{}
		for _, s := range jsonStrings(out) {
			in[s] = true
		}
		var input any
		if err := json.Unmarshal(body, &input); err != nil {
			t.Fatalf("decode the input: %v", err)
		}
		for _, s := range jsonStrings(input) {
			if allowed[s] {
				continue
			}
			if in[s] {
				t.Fatalf("%q reached the block, and it is not the alias, the time, the colour or a reason: %s", s, encoded)
			}
		}
	})
}

// jsonStrings is every string value in a decoded JSON document.
func jsonStrings(v any) []string {
	var out []string
	switch node := v.(type) {
	case string:
		out = append(out, node)
	case map[string]any:
		for _, item := range node {
			out = append(out, jsonStrings(item)...)
		}
	case []any:
		for _, item := range node {
			out = append(out, jsonStrings(item)...)
		}
	}
	return out
}

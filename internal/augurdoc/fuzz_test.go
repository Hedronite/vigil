package augurdoc_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Hedronite/vigil/internal/augurdoc"
	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/reasons"
)

// rootDir is the module root, for the vendored block schema.
func rootDir() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		panic("cannot locate the test file")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

// blockValidator compiles the vendored block schema once. Every projection must
// satisfy it.
var blockValidator = sync.OnceValues(func() (*jsonschema.Schema, error) {
	body, err := os.ReadFile(filepath.Join(rootDir(), "schema", "augur.vigil-block.v0.schema.json"))
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	id, ok := doc["$id"].(string)
	if !ok || id == "" {
		return nil, errors.New("the block schema has no $id")
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource(id, doc); err != nil {
		return nil, err
	}
	return c.Compile(id)
})

// validateBlock holds a projected block to the vendored block schema.
func validateBlock(t *testing.T, block augurdoc.Block) {
	t.Helper()
	sch, err := blockValidator()
	if err != nil {
		t.Fatalf("compile the block schema: %v", err)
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
		t.Fatalf("the block does not satisfy augur.vigil-block/v0: %v\n%s", err, body)
	}
}

// addSeeds gives both targets the vendored verdicts, their prefixes, and the
// shapes a reader has to refuse.
func addSeeds(f *testing.F) {
	for _, name := range caseNames(f) {
		body := vendored(f, name)
		f.Add(body)
		f.Add(body[:len(body)/2])
	}
	for _, seed := range []string{
		``, `null`, `[]`, `{}`,
		`{"apiVersion":"augur.verdict/v0"}`,
		`{"apiVersion":"augur.verdict/v1"}`,
		`{"apiVersion":"augur.verdict/v0","apiVersion":"augur.verdict/v0"}`,
		`{"apiVersion":"augur.verdict/v0","observed":false,"overall":"GREEN"}`,
		`{"apiVersion":"augur.verdict/v0","alerts":[null]}`,
		"{\"apiVersion\":\"\xff\"}",
	} {
		f.Add([]byte(seed))
	}
}

// FuzzDecodeAugurDoc: whatever the bytes, the answer is a refusal with one of
// two codes or a document that keeps every promise.
func FuzzDecodeAugurDoc(f *testing.F) {
	addSeeds(f)
	f.Fuzz(func(t *testing.T, body []byte) {
		doc, err := augurdoc.Decode(body)
		if err != nil {
			var gone *augurdoc.UnavailableError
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

// checkPromises holds an accepted document to what the decoder claims: UTC
// instants, the contract's vocabularies, and no null where a list belongs.
func checkPromises(t *testing.T, doc *augurdoc.Document) {
	t.Helper()
	if doc.GeneratedAt.IsZero() || doc.GeneratedAt.Location() != time.UTC {
		t.Fatalf("accepted generated_at %v", doc.GeneratedAt)
	}
	if !slices.Contains(exitcode.Severities, doc.Overall) {
		t.Fatalf("accepted overall %q", doc.Overall)
	}
	if len(doc.PolicySHA256) != 64 {
		t.Fatalf("accepted policy_sha256 %q", doc.PolicySHA256)
	}
	if doc.ValidFor != nil && *doc.ValidFor < 1 {
		t.Fatalf("accepted valid_for %d", *doc.ValidFor)
	}
	if doc.Reasons == nil || doc.Alerts == nil || doc.Sources == nil {
		t.Fatal("accepted a document whose lists are null")
	}
	for _, source := range doc.Sources {
		if source.ID == "" || source.Count < 0 {
			t.Fatalf("accepted source %+v", source)
		}
	}
	for _, alert := range doc.Alerts {
		if alert.StartsAt.IsZero() || alert.StartsAt.Location() != time.UTC {
			t.Fatalf("accepted starts_at %v", alert.StartsAt)
		}
		if !slices.Contains(exitcode.Severities, alert.Severity) {
			t.Fatalf("accepted alert severity %q", alert.Severity)
		}
		if alert.Status != "active" && alert.Status != "suppressed" {
			t.Fatalf("accepted alert status %q", alert.Status)
		}
	}
}

// FuzzAugurProject: for any document the decoder accepts, the partition always
// holds, the alert list never exceeds the cap, omitted names what the cap left
// behind, and the block always satisfies its schema.
func FuzzAugurProject(f *testing.F) {
	addSeeds(f)
	f.Fuzz(func(t *testing.T, body []byte) {
		doc, err := augurdoc.Decode(body)
		if err != nil {
			return
		}
		entry, block := augurdoc.Project(doc, false)
		if entry.Source != augurdoc.Source || entry.Severity != doc.Overall {
			t.Fatalf("entry = %+v for overall %q", entry, doc.Overall)
		}
		counts := block.Counts
		raising := counts.Raising.Red + counts.Raising.Yellow
		if raising+counts.Expected+counts.Suppressed != counts.Total {
			t.Fatalf("the partition does not hold: %+v", counts)
		}
		if counts.Total != len(doc.Alerts) {
			t.Fatalf("total = %d, the document has %d alerts", counts.Total, len(doc.Alerts))
		}
		if len(block.Alerts) > augurdoc.MaxAlerts {
			t.Fatalf("%d alerts, over the cap", len(block.Alerts))
		}
		if block.Omitted != raising-len(block.Alerts) {
			t.Fatalf("omitted = %d, want %d", block.Omitted, raising-len(block.Alerts))
		}
		validateBlock(t, block)
	})
}

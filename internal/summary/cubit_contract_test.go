package summary_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/summary"
)

// summarySchema compiles vigil.summary/v0 with the vendored Augur block it
// references.
func summarySchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	load := func(name string) (string, any) {
		body, err := os.ReadFile(filepath.Join(root, "schema", name))
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := json.Unmarshal(body, &doc); err != nil {
			t.Fatal(err)
		}
		id, ok := doc["$id"].(string)
		if !ok || id == "" {
			t.Fatalf("%s has no $id", name)
		}
		return id, doc
	}
	id, doc := load("vigil.summary.v0.schema.json")
	blockID, block := load("augur.vigil-block.v0.schema.json")
	c := jsonschema.NewCompiler()
	if err := c.AddResource(blockID, block); err != nil {
		t.Fatal(err)
	}
	if err := c.AddResource(id, doc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile(id)
	if err != nil {
		t.Fatal(err)
	}
	return sch
}

// TestTwentySixCharacterHostDriftValidates: the longest accepted host still
// gives a subject slug that fits, so a drifted summary validates whole.
func TestTwentySixCharacterHostDriftValidates(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	host := "a" + strings.Repeat("b", 25)
	digestA, digestB := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64)
	authority := summary.Authority{ID: "simplex", StaleAfter: 120 * time.Second, Document: &summary.AuthorityDocument{
		Severity: "GREEN", Reasons: []string{}, GeneratedAt: now.Add(-time.Minute), ReceivedAt: now.Add(-time.Minute),
		Declaration: &digestA,
	}}
	rows := []summary.Source{
		{ID: "cubit", Kind: "cubit", Host: host, State: reasons.StateOK, Declaration: &digestB},
		{ID: "cubit", Kind: "cubit", Host: "edge", State: reasons.StateOK},
	}
	doc := summary.Combine(summary.Input{Authorities: []summary.Authority{authority}, Sources: rows, Declaration: &digestA, SkewBudget: 10 * time.Second}, now)
	if doc.DeclarationDrift == nil {
		t.Fatal("no drift block")
	}
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if err := summarySchema(t).Validate(inst); err != nil {
		t.Fatalf("the drifted summary does not validate: %v\n%s", err, body)
	}
	named := false
	for _, group := range doc.DeclarationDrift.ByDeclaration {
		for _, subject := range group.Subjects {
			if subject == "cubit-"+host {
				named = true
				if len(subject) > 32 {
					t.Fatalf("subject %q is over a slug", subject)
				}
			}
		}
	}
	if !named {
		t.Error("the drifting host is not named")
	}
	if len(doc.DeclarationDrift.Undeclared) != 1 || doc.DeclarationDrift.Undeclared[0] != "cubit-edge" {
		t.Errorf("undeclared = %v, want cubit-edge", doc.DeclarationDrift.Undeclared)
	}
}

package schematest_test

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// vantageEntries builds n well-formed config vantage entries.
func vantageEntries(n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = map[string]any{
			"slug":       "v" + string(rune('a'+i)),
			"token_file": "/etc/vigil/vantage-token-" + string(rune('a'+i)),
		}
	}
	return out
}

// TestVantageConfigShape: vantages exist only on a pushed simplex authority,
// one to sixteen, each with a slug and a token locator; path_ref stays refused.
func TestVantageConfigShape(t *testing.T) {
	root := repoRoot(t)
	sch := compileSchema(t, filepath.Join(root, "schema", "vigil.config.v0.schema.json"))
	base, ok := loadYAMLFixture(t, filepath.Join(root, "testdata", "config", "valid", "minimal.yaml")).(map[string]any)
	if !ok {
		t.Fatal("the minimal config fixture is not an object")
	}
	authority := func(authorities ...any) any {
		doc := clone(base)
		apply(t, doc, edit{"authorities", authorities})
		apply(t, doc, edit{"tokens", map[string]any{"testimony_file": "env:VIGIL_TESTIMONY_TOKEN_FILE"}})
		return doc
	}
	one := map[string]any{"slug": "lab", "token_file": "env:VIGIL_VANTAGE_LAB_TOKEN"}
	at32 := "a" + strings.Repeat("b", 31)
	at33 := "a" + strings.Repeat("b", 32)
	cases := []struct {
		name string
		doc  any
		ok   bool
	}{
		{"one vantage", authority(map[string]any{"id": "simplex", "via": "push", "vantages": []any{one}}), true},
		{"two vantages", authority(map[string]any{"id": "simplex", "via": "push", "vantages": vantageEntries(2)}), true},
		{"sixteen vantages", authority(map[string]any{"id": "simplex", "via": "push", "vantages": vantageEntries(16)}), true},
		{"env token file", authority(map[string]any{"id": "simplex", "via": "push", "vantages": []any{map[string]any{"slug": "lab", "token_file": "env:VIGIL_LAB"}}}), true},
		{"slug at 32 characters", authority(map[string]any{"id": "simplex", "via": "push", "vantages": []any{map[string]any{"slug": at32, "token_file": "/etc/vigil/tok"}}}), true},
		{"no vantages on file authority", authority(map[string]any{"id": "simplex", "path_ref": "env:VIGIL_SIMPLEX_PATH"}), true},
		{"pushed without vantages", authority(map[string]any{"id": "simplex", "via": "push"}), true},
		{"vantages on a file authority", authority(map[string]any{"id": "simplex", "path_ref": "env:VIGIL_SIMPLEX_PATH", "vantages": []any{one}}), false},
		{"vantages on an explicit file authority", authority(map[string]any{"id": "simplex", "via": "file", "path_ref": "env:VIGIL_SIMPLEX_PATH", "vantages": []any{one}}), false},
		{"vantages on augur", authority(map[string]any{"id": "augur", "via": "push", "vantages": []any{one}}), false},
		{"empty vantages", authority(map[string]any{"id": "simplex", "via": "push", "vantages": []any{}}), false},
		{"seventeen vantages", authority(map[string]any{"id": "simplex", "via": "push", "vantages": vantageEntries(17)}), false},
		{"slug at 33 characters", authority(map[string]any{"id": "simplex", "via": "push", "vantages": []any{map[string]any{"slug": at33, "token_file": "/etc/vigil/tok"}}}), false},
		{"slug digit first", authority(map[string]any{"id": "simplex", "via": "push", "vantages": []any{map[string]any{"slug": "9lab", "token_file": "/etc/vigil/tok"}}}), false},
		{"slug with underscore", authority(map[string]any{"id": "simplex", "via": "push", "vantages": []any{map[string]any{"slug": "a_b", "token_file": "/etc/vigil/tok"}}}), false},
		{"slug uppercase", authority(map[string]any{"id": "simplex", "via": "push", "vantages": []any{map[string]any{"slug": "Lab", "token_file": "/etc/vigil/tok"}}}), false},
		{"vantage without token_file", authority(map[string]any{"id": "simplex", "via": "push", "vantages": []any{map[string]any{"slug": "lab"}}}), false},
		{"vantage without slug", authority(map[string]any{"id": "simplex", "via": "push", "vantages": []any{map[string]any{"token_file": "/etc/vigil/tok"}}}), false},
		{"token_file relative", authority(map[string]any{"id": "simplex", "via": "push", "vantages": []any{map[string]any{"slug": "lab", "token_file": "lab.token"}}}), false},
		{"token_file traversal", authority(map[string]any{"id": "simplex", "via": "push", "vantages": []any{map[string]any{"slug": "lab", "token_file": "/etc/../lab.token"}}}), false},
		{"vantage with an extra member", authority(map[string]any{"id": "simplex", "via": "push", "vantages": []any{map[string]any{"slug": "lab", "token_file": "/etc/vigil/tok", "extra": true}}}), false},
		{"duplicate identical vantages", authority(map[string]any{"id": "simplex", "via": "push", "vantages": []any{one, one}}), false},
		{"pushed with path_ref and vantages", authority(map[string]any{"id": "simplex", "via": "push", "path_ref": "/etc/vigil/simplex.json", "vantages": []any{one}}), false},
		{"unknown authority key beside vantages", authority(map[string]any{"id": "simplex", "via": "push", "vantages": []any{one}, "path": "/x"}), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := sch.Validate(tc.doc)
			if tc.ok && err != nil {
				t.Errorf("rejected, want it to validate: %v", err)
			}
			if !tc.ok && err == nil {
				t.Error("validated, want a rejection")
			}
		})
	}
}

// TestVantageConfigFixturesFailForTheirOwnRule: each invalid vantage fixture is
// refused at the path its name says and nowhere else.
func TestVantageConfigFixturesFailForTheirOwnRule(t *testing.T) {
	root := repoRoot(t)
	sch := compileSchema(t, filepath.Join(root, "schema", "vigil.config.v0.schema.json"))
	cases := map[string]string{
		"vantage-17.yaml":        "/authorities/0/vantages",
		"vantage-augur.yaml":     "/authorities/0/vantages",
		"vantage-bad-slug.yaml":  "/authorities/0/vantages/0/slug",
		"vantage-duplicate.yaml": "/authorities/0/vantages",
		"vantage-empty.yaml":     "/authorities/0/vantages",
		"vantage-file.yaml":      "/authorities/0/vantages",
		"vantage-locator.yaml":   "/authorities/0/vantages/0/token_file",
	}
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(root, "testdata", "config", "invalid", name)
			err := sch.Validate(loadYAMLFixture(t, path))
			if err == nil {
				t.Fatal("validated, want a refusal")
			}
			var verr *jsonschema.ValidationError
			if !errors.As(err, &verr) {
				t.Fatalf("%T, want *jsonschema.ValidationError", err)
			}
			if got := failurePaths(verr); !slices.Equal(slices.Compact(got), []string{want}) {
				t.Fatalf("refused at %q, want only %s: %v", got, want, err)
			}
		})
	}
}

// matrixFinding returns a well-formed finding at base for the finding cases.
func matrixFinding(kind string) []any {
	return []any{map[string]any{"kind": kind, "host": "core"}}
}

// TestMatrixBlockRefusals: matrix{} is closed at every level, all its members
// are required, findings use the closed vocabulary and no apiVersion member is
// accepted.
func TestMatrixBlockRefusals(t *testing.T) {
	const base = "summary/multi-vantage/document.json"
	runMutants(t, summarySchema, base, []mutant{
		{name: "valid matrix", edits: nil},
		{name: "valid finding partition", edits: []edit{{"matrix/findings", matrixFinding("partition")}}},
		{name: "valid finding quorum_short", edits: []edit{{"matrix/findings", matrixFinding("quorum_short")}}},
		{name: "valid finding fabric_split", edits: []edit{{"matrix/findings", matrixFinding("fabric_split")}}},
		{name: "valid finding self_partitioned", at: "",
			edits: []edit{{"matrix/findings", []any{map[string]any{"kind": "self_partitioned", "vantage": "edge"}}}}},
		{name: "matrix with an apiVersion", at: "/matrix",
			edits: []edit{{"matrix/apiVersion", "simplex.matrix/v0"}}},
		{name: "matrix with an extra member", at: "/matrix",
			edits: []edit{{"matrix/extra", true}}},
		{name: "matrix is null", at: "/matrix",
			edits: []edit{{"matrix", nil}}},
		{name: "wrong reducer", at: "/matrix/reducer",
			edits: []edit{{"matrix/reducer", "simplex.matrix/v1"}}},
		{name: "empty reducer_version", at: "/matrix/reducer_version",
			edits: []edit{{"matrix/reducer_version", ""}}},
		{name: "quorum zero", at: "/matrix/quorum",
			edits: []edit{{"matrix/quorum", 0}}},
		{name: "quorum fraction", at: "/matrix/quorum",
			edits: []edit{{"matrix/quorum", 1.5}}},
		{name: "vantages repeated", at: "/matrix/vantages",
			edits: []edit{{"matrix/vantages", []any{"edge", "edge"}}}},
		{name: "vantage not a slug", at: "/matrix/vantages/0",
			edits: []edit{{"matrix/vantages", []any{"9edge", "lab"}}}},
		{name: "host not a slug", at: "/matrix/hosts/0/host",
			edits: []edit{{"matrix/hosts/0/host", "9core"}}},
		{name: "host status outside enum", at: "/matrix/hosts/0/status",
			edits: []edit{{"matrix/hosts/0/status", "sideways"}}},
		{name: "host up negative", at: "/matrix/hosts/0/up",
			edits: []edit{{"matrix/hosts/0/up", -1}}},
		{name: "host with an extra member", at: "/matrix/hosts/0",
			edits: []edit{{"matrix/hosts/0/extra", true}}},
		{name: "host fabrics not an array", at: "/matrix/hosts/0/fabrics",
			edits: []edit{{"matrix/hosts/0/fabrics", "mesh"}}},
		{name: "fabric with an extra member", at: "/matrix/hosts/0/fabrics/0",
			edits: []edit{{"matrix/hosts/0/fabrics/0/extra", true}}},
		{name: "fabric status outside enum", at: "/matrix/hosts/0/fabrics/0/status",
			edits: []edit{{"matrix/hosts/0/fabrics/0/status", "sideways"}}},
		{name: "fabric pattern dot", at: "/matrix/hosts/0/fabrics/0/fabric",
			edits: []edit{{"matrix/hosts/0/fabrics/0/fabric", "mesh.one"}}},
		{name: "fabric unknown negative", at: "/matrix/hosts/0/fabrics/0/unknown",
			edits: []edit{{"matrix/hosts/0/fabrics/0/unknown", -1}}},
		{name: "finding unknown kind", at: "/matrix/findings/0/kind",
			edits: []edit{{"matrix/findings", matrixFinding("other")}}},
		{name: "finding with an extra member", at: "/matrix/findings/0",
			edits: []edit{{"matrix/findings", []any{map[string]any{"kind": "partition", "extra": true}}}}},
		{name: "finding host not a slug", at: "/matrix/findings/0/host",
			edits: []edit{{"matrix/findings", []any{map[string]any{"kind": "partition", "host": "9core"}}}}},
		{name: "finding vantage not a slug", at: "/matrix/findings/0/vantage",
			edits: []edit{{"matrix/findings", []any{map[string]any{"kind": "self_partitioned", "vantage": "9edge"}}}}},
	})
	for _, key := range []string{"reducer", "reducer_version", "quorum", "vantages", "hosts", "findings"} {
		runMutants(t, summarySchema, base, []mutant{{
			name: "matrix without " + key, at: "/matrix",
			edits: []edit{{"matrix/" + key, absent{}}},
		}})
	}
	for _, key := range []string{"host", "status", "up", "down", "unknown", "fabrics"} {
		runMutants(t, summarySchema, base, []mutant{{
			name: "matrix host without " + key, at: "/matrix/hosts/0",
			edits: []edit{{"matrix/hosts/0/" + key, absent{}}},
		}})
	}
	for _, key := range []string{"fabric", "status", "up", "down", "unknown"} {
		runMutants(t, summarySchema, base, []mutant{{
			name: "matrix fabric without " + key, at: "/matrix/hosts/0/fabrics/0",
			edits: []edit{{"matrix/hosts/0/fabrics/0/" + key, absent{}}},
		}})
	}
	runMutants(t, summarySchema, base, []mutant{{
		name: "finding without kind", at: "/matrix/findings/0",
		edits: []edit{{"matrix/findings", []any{map[string]any{"host": "core"}}}},
	}})
}

package schematest_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// This file pins the Cubit contract the summary and config schemas carry:
// the vendored cubit.scan/v0 and its seven oracle pairs, the closed cubit{}
// block, and the push form of a cubit source. util helpers live beside the
// other schema tests.

const cubitSchema = "cubit.scan.v0.schema.json"

// TestVendoredCubitDigests: every file the Cubit SOURCE lists has the sha256 it
// records, so an edit to a copy fails here without a network.
// scripts/check-vendor.sh compares the same files with upstream and pins the
// exact file set.
func TestVendoredCubitDigests(t *testing.T) {
	root := repoRoot(t)
	source, err := os.ReadFile(filepath.Join(root, "testdata", "cubit", "SOURCE"))
	if err != nil {
		t.Fatalf("read SOURCE: %v", err)
	}
	listed := 0
	for _, line := range strings.Split(string(source), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 4 || fields[0] != "-" {
			continue
		}
		listed++
		local, want := fields[1], fields[2]
		got, err := digestOf(filepath.Join(root, filepath.FromSlash(local)))
		if err != nil {
			t.Errorf("%s: %v", local, err)
			continue
		}
		if got != want {
			t.Errorf("%s has sha256 %s, SOURCE records %s", local, got, want)
		}
	}
	if listed != 15 {
		t.Fatalf("SOURCE lists %d files, want the scan schema and fourteen case files", listed)
	}
}

// TestVendoredCubitCases: every scan document is a valid cubit.scan/v0, and
// every block is a valid cubit{} host entry inside a summary. The pair is the
// oracle; this proves the summary schema accepts what Cubit promises.
func TestVendoredCubitCases(t *testing.T) {
	root := repoRoot(t)
	scanSch := compileSchema(t, filepath.Join(root, "schema", cubitSchema))
	summarySch := compileSchema(t, filepath.Join(root, "schema", "vigil.summary.v0.schema.json"))
	for _, path := range mustGlob(t, filepath.Join(root, "testdata", "cubit", "*", "scan.json")) {
		dir := filepath.Dir(path)
		name := filepath.Base(dir)
		if err := scanSch.Validate(loadJSON(t, path)); err != nil {
			t.Errorf("cubit/%s/scan.json does not satisfy cubit.scan/v0: %v", name, err)
		}
		doc := cubitSummary(loadJSON(t, filepath.Join(dir, "block.json")))
		if err := summarySch.Validate(doc); err != nil {
			t.Errorf("cubit/%s/block.json is not a cubit{} host entry: %v", name, err)
		}
	}
}

// cubitSummary wraps one host entry in a minimal summary.
func cubitSummary(entry any) map[string]any {
	return map[string]any{
		"apiVersion":   "vigil.summary/v0",
		"generated_at": "2026-01-15T12:00:00Z",
		"overall":      nil,
		"verdicts": []any{map[string]any{
			"source": "simplex", "state": reasons.StateOK, "severity": "GREEN",
			"reasons": []any{}, "observed_at": "2026-01-15T12:00:00Z",
		}},
		"hosts":   []any{},
		"sources": []any{},
		"cubit":   map[string]any{"hosts": []any{entry}},
	}
}

// cubitBlockBase is simplex-green with the full vendored block: roots[0] is the
// cargo home and roots[1] the workspace root, so the cases can edit either.
func cubitBlockBase(t *testing.T) any {
	t.Helper()
	root := repoRoot(t)
	doc := loadJSON(t, filepath.Join(root, "testdata", "summary", "simplex-green", "document.json"))
	entry, ok := loadJSON(t, filepath.Join(root, "testdata", "cubit", "full", "block.json")).(map[string]any)
	if !ok {
		t.Fatal("the full block fixture is not an object")
	}
	apply(t, doc, edit{"cubit", map[string]any{"hosts": []any{entry}}})
	return doc
}

// TestCubitBlockRefusals: the block is closed. An extra member anywhere, more
// than five top entries, a bad alias or a missing disk is refused at the place
// the case names, so a case cannot pass for another reason.
func TestCubitBlockRefusals(t *testing.T) {
	root := repoRoot(t)
	sch := compileSchema(t, filepath.Join(root, "schema", "vigil.summary.v0.schema.json"))
	base := cubitBlockBase(t)
	if err := sch.Validate(clone(base)); err != nil {
		t.Fatalf("the base summary with the full block does not validate: %v", err)
	}
	six := make([]any, 6)
	for i := range six {
		six[i] = map[string]any{"name": "w" + strings.Repeat("x", i), "bytes": i}
	}
	cases := []mutant{
		{name: "host with an extra member", at: "/cubit/hosts/0",
			edits: []edit{{"cubit/hosts/0/severity", "GREEN"}}},
		{name: "six top entries", at: "/cubit/hosts/0/disk/roots/1/top",
			edits: []edit{{"cubit/hosts/0/disk/roots/1/top", six}}},
		{name: "observed without disk", at: "/cubit/hosts/0",
			edits: []edit{{"cubit/hosts/0/disk", absent{}}}},
		{name: "unobserved with disk", at: "/cubit/hosts/0/disk",
			edits: []edit{{"cubit/hosts/0/observed", false}}},
		{name: "root with an extra member", at: "/cubit/hosts/0/disk/roots/0",
			edits: []edit{{"cubit/hosts/0/disk/roots/0/error", "root_missing"}}},
		{name: "alias that is not Cubit's", at: "/cubit/hosts/0/disk/roots/0/alias",
			edits: []edit{{"cubit/hosts/0/disk/roots/0/alias", "Bad_Alias"}}},
		{name: "top name with a path", at: "/cubit/hosts/0/disk/roots/1/top/0/name",
			edits: []edit{{"cubit/hosts/0/disk/roots/1/top/0/name", "/srv/x"}}},
		{name: "top name is an address", at: "/cubit/hosts/0/disk/roots/1/top/0/name",
			edits: []edit{{"cubit/hosts/0/disk/roots/1/top/0/name", "192.0.2.7"}}},
		{name: "top name is a tailnet name", at: "/cubit/hosts/0/disk/roots/1/top/0/name",
			edits: []edit{{"cubit/hosts/0/disk/roots/1/top/0/name", "build" + "." + "ts" + "." + "net"}}},
		{name: "top name is a dot", at: "/cubit/hosts/0/disk/roots/1/top/0/name",
			edits: []edit{{"cubit/hosts/0/disk/roots/1/top/0/name", "."}}},
		{name: "top name is a dot segment", at: "/cubit/hosts/0/disk/roots/1/top/0/name",
			edits: []edit{{"cubit/hosts/0/disk/roots/1/top/0/name", ".."}}},
		{name: "top item with an extra member", at: "/cubit/hosts/0/disk/roots/1/top/0",
			edits: []edit{{"cubit/hosts/0/disk/roots/1/top/0/extra", true}}},
		{name: "mode outside the enum", at: "/cubit/hosts/0/disk/roots/1/mode",
			edits: []edit{{"cubit/hosts/0/disk/roots/1/mode", "other"}}},
		{name: "disk with an extra member", at: "/cubit/hosts/0/disk",
			edits: []edit{{"cubit/hosts/0/disk/extra", true}}},
		{name: "unknown cache kind", at: "/cubit/hosts/0/disk/roots/0/caches/0/kind",
			edits: []edit{{"cubit/hosts/0/disk/roots/0/caches/0/kind", "other"}}},
		{name: "hosts missing", at: "/cubit",
			edits: []edit{{"cubit/hosts", absent{}}}},
		{name: "host not a slug", at: "/cubit/hosts/0/host",
			edits: []edit{{"cubit/hosts/0/host", "9lab"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := clone(base)
			for _, e := range tc.edits {
				apply(t, doc, e)
			}
			checkVerdict(t, sch, doc, tc.at)
		})
	}
}

// TestCubitSourceNeedsAHost: a source row of kind cubit names its host, and
// every other kind may omit it, so the hostless rows of earlier versions stay
// valid.
func TestCubitSourceNeedsAHost(t *testing.T) {
	root := repoRoot(t)
	sch := compileSchema(t, filepath.Join(root, "schema", "vigil.summary.v0.schema.json"))
	base := loadJSON(t, filepath.Join(root, "testdata", "summary", "simplex-green", "document.json"))
	row := func(kind string, host any) any {
		m := map[string]any{"id": "lab", "kind": kind, "state": reasons.StateOK, "observed_at": "2026-01-15T12:00:00Z"}
		if host != nil {
			m["host"] = host
		}
		return m
	}
	cases := []mutant{
		{name: "cubit with a host", at: "", edits: []edit{{"sources", []any{row("cubit", "lab")}}}},
		{name: "cubit without a host", at: "/sources/0", edits: []edit{{"sources", []any{row("cubit", nil)}}}},
		{name: "cubit bad host", at: "/sources/0/host", edits: []edit{{"sources", []any{row("cubit", "a.b")}}}},
		{name: "scry without a host", at: "", edits: []edit{{"sources", []any{row("scry", nil)}}}},
		{name: "prom with a host", at: "", edits: []edit{{"sources", []any{row("prom", "lab")}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := clone(base)
			for _, e := range tc.edits {
				apply(t, doc, e)
			}
			checkVerdict(t, sch, doc, tc.at)
		})
	}
}

// cubitHosts builds n well-formed host entries for the config cases.
func cubitHosts(n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = map[string]any{"slug": "lab" + strings.Repeat("x", i), "token_file": "/etc/vigil/cubit.token"}
	}
	return out
}

// TestCubitConfigShape: scry stays a file source; cubit takes either a file or
// a push source with one to sixteen hosts, and the push form forbids path_ref.
func TestCubitConfigShape(t *testing.T) {
	root := repoRoot(t)
	sch := compileSchema(t, filepath.Join(root, "schema", "vigil.config.v0.schema.json"))
	base, ok := loadYAMLFixture(t, filepath.Join(root, "testdata", "config", "valid", "minimal.yaml")).(map[string]any)
	if !ok {
		t.Fatal("the minimal config fixture is not an object")
	}
	withSources := func(sources []any) any {
		doc := clone(base)
		apply(t, doc, edit{"sources", sources})
		return doc
	}
	one := map[string]any{"id": "cubit", "via": "push", "hosts": cubitHosts(1)}
	cases := []struct {
		name string
		doc  any
		ok   bool
	}{
		{"scry from a file", withSources([]any{map[string]any{"id": "scry", "path_ref": "/var/lib/vigil/scry.json"}}), true},
		{"cubit from a file", withSources([]any{map[string]any{"id": "cubit", "path_ref": "env:VIGIL_CUBIT"}}), true},
		{"cubit via file", withSources([]any{map[string]any{"id": "cubit", "via": "file", "path_ref": "env:VIGIL_CUBIT"}}), true},
		{"cubit pushed", withSources([]any{one}), true},
		{"cubit pushed, sixteen hosts", withSources([]any{map[string]any{"id": "cubit", "via": "push", "hosts": cubitHosts(16)}}), true},
		{"cubit pushed, env token file", withSources([]any{map[string]any{"id": "cubit", "via": "push", "hosts": []any{map[string]any{"slug": "lab", "token_file": "env:VIGIL_CUBIT_TOKEN"}}}}), true},
		{"scry pushed", withSources([]any{map[string]any{"id": "scry", "via": "push", "path_ref": "/var/lib/vigil/scry.json"}}), false},
		{"scry with hosts", withSources([]any{map[string]any{"id": "scry", "path_ref": "/var/lib/vigil/scry.json", "hosts": cubitHosts(1)}}), false},
		{"cubit pushed with path_ref", withSources([]any{map[string]any{"id": "cubit", "via": "push", "path_ref": "/var/lib/vigil/cubit.json", "hosts": cubitHosts(1)}}), false},
		{"cubit pushed without hosts", withSources([]any{map[string]any{"id": "cubit", "via": "push"}}), false},
		{"cubit pushed with no hosts", withSources([]any{map[string]any{"id": "cubit", "via": "push", "hosts": []any{}}}), false},
		{"cubit pushed, seventeen hosts", withSources([]any{map[string]any{"id": "cubit", "via": "push", "hosts": cubitHosts(17)}}), false},
		{"cubit file with hosts", withSources([]any{map[string]any{"id": "cubit", "path_ref": "env:VIGIL_CUBIT", "hosts": cubitHosts(1)}}), false},
		{"cubit file without path_ref", withSources([]any{map[string]any{"id": "cubit"}}), false},
		{"host without token_file", withSources([]any{map[string]any{"id": "cubit", "via": "push", "hosts": []any{map[string]any{"slug": "lab"}}}}), false},
		{"host token_file relative", withSources([]any{map[string]any{"id": "cubit", "via": "push", "hosts": []any{map[string]any{"slug": "lab", "token_file": "cubit.token"}}}}), false},
		{"host slug with a dot", withSources([]any{map[string]any{"id": "cubit", "via": "push", "hosts": []any{map[string]any{"slug": "a.b", "token_file": "/etc/vigil/cubit.token"}}}}), false},
		{"host with an extra member", withSources([]any{map[string]any{"id": "cubit", "via": "push", "hosts": []any{map[string]any{"slug": "lab", "token_file": "/etc/vigil/cubit.token", "extra": true}}}}), false},
		{"host at 26 characters", withSources([]any{map[string]any{"id": "cubit", "via": "push", "hosts": []any{map[string]any{"slug": "a" + strings.Repeat("b", 25), "token_file": "/etc/vigil/cubit.token"}}}}), true},
		{"host at 27 characters", withSources([]any{map[string]any{"id": "cubit", "via": "push", "hosts": []any{map[string]any{"slug": "a" + strings.Repeat("b", 26), "token_file": "/etc/vigil/cubit.token"}}}}), false},
		{"unknown source key", withSources([]any{map[string]any{"id": "cubit", "via": "push", "hosts": cubitHosts(1), "path": "/x"}}), false},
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

// TestCubitConfigFixturesFailForTheirOwnRule: each invalid Cubit config fixture
// is refused at the path its name says and nowhere else, so it cannot also be
// refused for a missing token block.
func TestCubitConfigFixturesFailForTheirOwnRule(t *testing.T) {
	root := repoRoot(t)
	sch := compileSchema(t, filepath.Join(root, "schema", "vigil.config.v0.schema.json"))
	cases := map[string]string{
		"cubit-host-too-long.yaml": "/sources/0/hosts/0/slug",
		"cubit-stale-after.yaml":   "/sources/0/stale_after",
		"cubit-file-hosts.yaml":    "/sources/0/hosts",
		"cubit-push-17-hosts.yaml": "/sources/0/hosts",
		"cubit-push-no-hosts.yaml": "/sources/0/hosts",
		"cubit-push-path-ref.yaml": "/sources/0/path_ref",
		"scry-push.yaml":           "/sources/0/via",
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

// failurePaths are the instance paths of the refusals that have no cause of
// their own, which are the rules that actually failed, sorted.
func failurePaths(err *jsonschema.ValidationError) []string {
	if len(err.Causes) == 0 {
		return []string{"/" + strings.Join(err.InstanceLocation, "/")}
	}
	var paths []string
	for _, cause := range err.Causes {
		paths = append(paths, failurePaths(cause)...)
	}
	slices.Sort(paths)
	return paths
}

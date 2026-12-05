package main

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

const module = "github.com/Hedronite/vigil"

// deps lists what go list says a package links, one line each.
func deps(t *testing.T, pkg string, format ...string) []string {
	t.Helper()
	args := append(append([]string{"list", "-deps"}, format...), pkg)
	out, err := exec.CommandContext(t.Context(), "go", args...).Output()
	if err != nil {
		t.Fatalf("go %v: %v", args, err)
	}
	return strings.Split(strings.TrimSpace(string(out)), "\n")
}

func terminalLibrary(path string) bool {
	return strings.HasPrefix(path, "charm.land/") || strings.HasPrefix(path, "github.com/charmbracelet/")
}

// TestTheServerBinaryLinksNoTerminalLibrary: cmd/vigil, and the feed, link no
// Charm module. The check on cmd/oculi shows the test can see one.
func TestTheServerBinaryLinksNoTerminalLibrary(t *testing.T) {
	for _, pkg := range []string{module + "/cmd/vigil", module + "/internal/oculi/feed"} {
		list := deps(t, pkg)
		if len(list) < 50 || !slices.Contains(list, pkg) {
			t.Fatalf("%s: a list of %d", pkg, len(list))
		}
		if i := slices.IndexFunc(list, terminalLibrary); i >= 0 {
			t.Errorf("%s links %s", pkg, list[i])
		}
	}
	if !slices.ContainsFunc(deps(t, module+"/cmd/oculi"), terminalLibrary) {
		t.Error("cmd/oculi lists no Charm package, so this test cannot see one")
	}
}

// TestEveryModuleOculiAddsIsPinnedOnTheVersionsPage: each module that oculi
// links and vigil does not has its exact version in docs/versions.md.
func TestEveryModuleOculiAddsIsPinnedOnTheVersionsPage(t *testing.T) {
	const format = `-f={{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}{{end}}{{end}}`
	vigil := deps(t, module+"/cmd/vigil", format)
	page, err := os.ReadFile("../../docs/versions.md")
	if err != nil {
		t.Fatal(err)
	}
	added := 0
	oculi := deps(t, module+"/cmd/oculi", format)
	slices.Sort(oculi)
	for _, line := range slices.Compact(oculi) {
		path, version, found := strings.Cut(line, " ")
		if !found || slices.Contains(vigil, line) {
			continue
		}
		added++
		if row := "| `" + path + "` | `" + version + "` |"; !strings.Contains(string(page), row) {
			t.Errorf("docs/versions.md has no row %q", row)
		}
	}
	if added < 10 {
		t.Errorf("only %d modules found", added)
	}
}

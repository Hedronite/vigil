package main

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const module = "github.com/Hedronite/vigil"

// targets are the ones a release is built for. A file with a build constraint
// can import something on one and not another.
var targets = [][2]string{{"linux", "amd64"}, {"linux", "arm64"}, {"darwin", "arm64"}}

// deps lists what go list says a package links for one target, one line each.
func deps(t *testing.T, target [2]string, pkg string, format ...string) []string {
	t.Helper()
	args := append(append([]string{"list", "-deps"}, format...), pkg)
	cmd := exec.CommandContext(t.Context(), "go", args...)
	cmd.Env = append(os.Environ(), "GOOS="+target[0], "GOARCH="+target[1], "CGO_ENABLED=0")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v: go %v: %v", target, args, err)
	}
	return strings.Split(strings.TrimSpace(string(out)), "\n")
}

// vigilModules are the modules cmd/vigil links besides this one. What oculi
// adds is derived against them, so they are pinned: whatever vigil took up
// would otherwise just drop out of the derived set.
var vigilModules = []string{"github.com/Hedronite/simplex", "github.com/spf13/cobra", "github.com/spf13/pflag", "go.yaml.in/yaml/v3"}

// modules lists the modules a package links, this one aside, as "path version".
func modules(t *testing.T, target [2]string, pkg string) []string {
	t.Helper()
	const format = `-f={{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}{{end}}{{end}}`
	out := slices.DeleteFunc(deps(t, target, pkg, format), func(line string) bool { return line == "" })
	slices.Sort(out)
	return slices.Compact(out)
}

func pathsOf(list []string) []string {
	out := make([]string, len(list))
	for i, line := range list {
		out[i], _, _ = strings.Cut(line, " ")
	}
	return out
}

// added are the modules oculi links and vigil does not, on any release target.
func added(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, target := range targets {
		vigil := modules(t, target, module+"/cmd/vigil")
		for _, line := range modules(t, target, module+"/cmd/oculi") {
			if !slices.Contains(vigil, line) {
				out = append(out, line)
			}
		}
	}
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) < 10 || !slices.ContainsFunc(out, func(line string) bool { return strings.HasPrefix(line, "charm.land/bubbletea/") }) {
		t.Fatalf("the modules oculi adds: %v", out)
	}
	return out
}

// TestTheServerBinaryLinksNothingOculiAdds: on every release target cmd/vigil
// links its four modules and no other, the feed links nothing beyond them,
// and neither links the screen. The check on cmd/oculi shows the test can see
// the screen.
func TestTheServerBinaryLinksNothingOculiAdds(t *testing.T) {
	screen := module + "/internal/oculi/ui"
	for _, target := range targets {
		if got := pathsOf(modules(t, target, module+"/cmd/vigil")); !slices.Equal(got, vigilModules) {
			t.Errorf("%v: cmd/vigil links %v, want %v", target, got, vigilModules)
		}
		for _, path := range pathsOf(modules(t, target, module+"/internal/oculi/feed")) {
			if !slices.Contains(vigilModules, path) {
				t.Errorf("%v: the feed links %s", target, path)
			}
		}
		for _, pkg := range []string{module + "/cmd/vigil", module + "/internal/oculi/feed"} {
			list := deps(t, target, pkg)
			if len(list) < 50 || !slices.Contains(list, pkg) || slices.Contains(list, screen) {
				t.Errorf("%v: %s: a list of %d, screen %v", target, pkg, len(list), slices.Contains(list, screen))
			}
		}
		if !slices.Contains(deps(t, target, module+"/cmd/oculi"), screen) {
			t.Errorf("%v: cmd/oculi does not list the screen, so this test cannot see it", target)
		}
	}
}

// TestEveryModuleOculiAddsIsPinnedOnTheVersionsPage: each has its exact version
// in docs/versions.md.
func TestEveryModuleOculiAddsIsPinnedOnTheVersionsPage(t *testing.T) {
	page, err := os.ReadFile("../../docs/versions.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range added(t) {
		path, version, _ := strings.Cut(line, " ")
		if row := "| `" + path + "` | `" + version + "` |"; !strings.Contains(string(page), row) {
			t.Errorf("docs/versions.md has no row %q", row)
		}
	}
}

// TestEveryModuleOculiAddsIsFencedByDepguard: the lint rule that keeps the
// terminal libraries inside oculi denies each of them.
func TestEveryModuleOculiAddsIsFencedByDepguard(t *testing.T) {
	raw, err := os.ReadFile("../../.golangci.yml")
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Linters struct {
			Settings struct {
				Depguard struct {
					Rules map[string]struct {
						Deny []struct {
							Pkg string `yaml:"pkg"`
						} `yaml:"deny"`
					} `yaml:"rules"`
				} `yaml:"depguard"`
			} `yaml:"settings"`
		} `yaml:"linters"`
	}
	if err := yaml.Unmarshal(raw, &config); err != nil {
		t.Fatal(err)
	}
	deny := config.Linters.Settings.Depguard.Rules["terminal"].Deny
	for _, path := range pathsOf(added(t)) {
		fenced := false
		for _, entry := range deny {
			fenced = fenced || (entry.Pkg != "" && strings.HasPrefix(path+"/", entry.Pkg))
		}
		if !fenced {
			t.Errorf("the terminal rule does not deny %s", path)
		}
	}
}

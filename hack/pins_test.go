// Package hack_test holds the release rules that no Go package owns: the pins
// the versions page lists and the shape of the release workflows.
package hack_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func read(t *testing.T, path ...string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(append([]string{".."}, path...)...))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func workflows(t *testing.T) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", ".github", "workflows", "*.yml"))
	if err != nil || len(paths) < 3 {
		t.Fatalf("workflows: %v %v", paths, err)
	}
	names := make([]string, len(paths))
	for i, path := range paths {
		names[i] = filepath.Base(path)
	}
	return names
}

var (
	usesLine = regexp.MustCompile(`(?m)^\s*(?:- )?uses:\s*(.*)$`)
	pinned   = regexp.MustCompile(`^([\w.-]+/[\w./-]+)@([0-9a-f]{40}) # (v\d+\.\d+\.\d+)$`)
)

// TestEveryActionIsPinnedAndListed: each uses: is a full commit SHA with its
// release in a comment, and the versions page lists that exact pin.
func TestEveryActionIsPinnedAndListed(t *testing.T) {
	page := read(t, "docs", "versions.md")
	found := 0
	for _, name := range workflows(t) {
		for _, match := range usesLine.FindAllStringSubmatch(read(t, ".github", "workflows", name), -1) {
			found++
			pin := pinned.FindStringSubmatch(strings.TrimSpace(match[1]))
			if pin == nil {
				t.Errorf("%s: %q is not a SHA pin with its release", name, match[1])
				continue
			}
			row := "| `" + pin[1] + "` | " + pin[3] + " | `" + pin[2] + "` |"
			if !strings.Contains(page, row) {
				t.Errorf("%s: docs/versions.md has no row %q", name, row)
			}
		}
	}
	if found < 8 {
		t.Fatalf("only %d uses: lines found", found)
	}
}

// TestTheToolPinsMatch: the Go release and the tool versions the page lists are
// the ones go.mod and CI use.
func TestTheToolPinsMatch(t *testing.T) {
	page := read(t, "docs", "versions.md")
	module, ci := read(t, "go.mod"), read(t, ".github", "workflows", "ci.yml")
	for what, pattern := range map[string]string{
		"Go floor":      `(?m)^go (\S+)$`,
		"Go toolchain":  `(?m)^toolchain go(\S+)$`,
		"simplex":       `github\.com/Hedronite/simplex (v\S+)`,
		"cobra":         `github\.com/spf13/cobra (v\S+)`,
		"jsonschema":    `github\.com/santhosh-tekuri/jsonschema/v6 (v\S+)`,
		"yaml":          `go\.yaml\.in/yaml/v3 (v\S+)`,
		"golangci-lint": `GOLANGCI_LINT_VERSION: (v\S+)`,
		"govulncheck":   `GOVULNCHECK_VERSION: (v\S+)`,
	} {
		match := regexp.MustCompile(pattern).FindStringSubmatch(module + "\n" + ci)
		if match == nil {
			t.Fatalf("%s: not found", what)
		}
		if !strings.Contains(page, "`"+match[1]+"`") {
			t.Errorf("docs/versions.md does not list %s %s", what, match[1])
		}
	}
}

type workflow struct {
	On          map[string]any    `yaml:"on"`
	Permissions map[string]string `yaml:"permissions"`
	Jobs        map[string]struct {
		Needs       any               `yaml:"needs"`
		If          string            `yaml:"if"`
		Permissions map[string]string `yaml:"permissions"`
		Steps       []struct {
			Uses string         `yaml:"uses"`
			Run  string         `yaml:"run"`
			With map[string]any `yaml:"with"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

func parsed(t *testing.T, name string) workflow {
	t.Helper()
	var out workflow
	if err := yaml.Unmarshal([]byte(read(t, ".github", "workflows", name)), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestReleaseRunsOnlyForAVersionTagOnMain: one trigger, a v* tag push; read
// access by default; the publishing job alone may write, after the tests, once
// it has seen the tagged commit on main.
func TestReleaseRunsOnlyForAVersionTagOnMain(t *testing.T) {
	release := parsed(t, "release.yml")
	push, ok := release.On["push"].(map[string]any)
	if !ok || len(release.On) != 1 || len(push) != 1 {
		t.Fatalf("triggers: %v", release.On)
	}
	if tags, ok := push["tags"].([]any); !ok || len(tags) != 1 || tags[0] != "v*" {
		t.Fatalf("tags: %v", push["tags"])
	}
	readOnly := map[string]string{"contents": "read"}
	if len(release.Jobs) != 2 || !sameMap(release.Permissions, readOnly) || !sameMap(release.Jobs["test"].Permissions, readOnly) {
		t.Fatalf("default permissions: %v", release.Permissions)
	}
	publish := release.Jobs["release"]
	if publish.Needs != "test" || !sameMap(publish.Permissions, map[string]string{"contents": "write", "id-token": "write", "attestations": "write"}) {
		t.Fatalf("release job: needs %v permissions %v", publish.Needs, publish.Permissions)
	}
	for name, job := range release.Jobs {
		if job.If != "startsWith(github.ref, 'refs/tags/v')" {
			t.Errorf("%s runs if %q", name, job.If)
		}
	}
	var script []string
	for _, step := range publish.Steps {
		script = append(script, step.Uses+step.Run)
	}
	order := []string{
		`test "$(git rev-parse HEAD)" = "$(git rev-parse "refs/tags/${TAG}^{commit}")"`,
		"git merge-base --is-ancestor HEAD origin/main", "bash hack/release.sh", "bash hack/release-notes.sh",
		"actions/attest-build-provenance@", "gh release create",
	}
	at := make([]int, len(order))
	for i, want := range order {
		at[i] = slices.IndexFunc(script, func(step string) bool { return strings.Contains(step, want) })
		if at[i] < 0 {
			t.Fatalf("the release job has no step with %q", want)
		}
	}
	if !slices.IsSorted(at) {
		t.Errorf("release steps out of order: %v", at)
	}
	if strings.Contains(strings.Join(script, "\n"), "--draft") {
		t.Error("the release is a draft")
	}
	// The provenance is of the archives a user downloads.
	attested := publish.Steps[at[slices.Index(order, "actions/attest-build-provenance@")]].With
	if len(attested) != 1 || attested["subject-path"] != "dist/*.tar.gz" {
		t.Errorf("the attestation is of %v", attested)
	}
}

func sameMap(got, want map[string]string) bool {
	if len(got) != len(want) {
		return false
	}
	for key, value := range want {
		if got[key] != value {
			return false
		}
	}
	return true
}

// TestReproducibleBuildsTheCommitUnderReview: the job checks out the head
// commit and not the merge ref, builds twice and compares.
func TestReproducibleBuildsTheCommitUnderReview(t *testing.T) {
	job, ok := parsed(t, "ci.yml").Jobs["reproducible"]
	if !ok || len(job.Steps) < 3 {
		t.Fatal("ci.yml has no reproducible job")
	}
	if got := job.Steps[0].With["ref"]; got != "${{ github.event.pull_request.head.sha || github.sha }}" {
		t.Errorf("checks out %v", got)
	}
	var script string
	for _, step := range job.Steps {
		script += step.Run
	}
	for _, want := range []string{"git worktree add --detach", "diff -u", "bash hack/release-notes.sh"} {
		if !strings.Contains(script, want) {
			t.Errorf("the job does not run %q", want)
		}
	}
	if strings.Count(script, "bash hack/release.sh") != 2 {
		t.Error("the job does not build twice")
	}
	// Both commands, on every target, are reported, present and searched.
	for _, want := range []string{
		`-eq 12`, "for name in vigil oculi; do", "for target in linux_amd64 linux_arm64 darwin_arm64; do",
		`"${name} v0.0.0-ci (commit ${commit}, ${toolchain})"`, `test -f "$bin"`, `grep -a -q -F "$path" "$bin"`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("the job does not check %q", want)
		}
	}
}

// TestTheReleaseBuildFlags: the flags and targets are the ones the pack names,
// and nothing but the standard library builds the archives.
func TestTheReleaseBuildFlags(t *testing.T) {
	script := read(t, "hack", "release.sh")
	for _, want := range []string{
		`-ldflags="-s -w -buildid= -X main.version=${tag}"`, "-trimpath", "CGO_ENABLED=0",
		`targets=("linux/amd64" "linux/arm64" "darwin/arm64")`, `commands=("vigil" "oculi")`,
		`name="${cmd}_${ver}_${os}_${arch}"`, `-o "dist/${name}" "./cmd/${cmd}"`,
		`"${cmd}=dist/${name}" "LICENSE=LICENSE" "README.md=README.md"`,
		// Each archive marks its own command executable.
		`-exec "$cmd"`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("release.sh lacks %q", want)
		}
	}
}

// TestTheDownloadPagesVerifyOneArchiveOrAll: SHA256SUMS also lists the bare
// binaries, which are not published, so the README and the release notes show
// the form that checks what was downloaded beside the form that checks one.
func TestTheDownloadPagesVerifyOneArchiveOrAll(t *testing.T) {
	notes := exec.CommandContext(t.Context(), "bash", "hack/release-notes.sh", "v0.1.0")
	notes.Dir = ".."
	printed, err := notes.Output()
	if err != nil {
		t.Fatal(err)
	}
	for name, page := range map[string]string{"README.md": read(t, "README.md"), "the release notes": string(printed)} {
		for _, want := range []string{
			"sha256sum -c --ignore-missing SHA256SUMS", "shasum -a 256 -c --ignore-missing SHA256SUMS",
			"| sha256sum -c -", "| shasum -a 256 -c -",
		} {
			if !strings.Contains(page, want) {
				t.Errorf("%s does not show %q", name, want)
			}
		}
	}
}

// tableRows returns the body rows of the Markdown table under header, cells
// trimmed, with the separator row dropped.
func tableRows(t *testing.T, page, header string) [][]string {
	t.Helper()
	in, out := false, [][]string{}
	for line := range strings.SplitSeq(page, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") {
			if in {
				break
			}
			in = trimmed == header
			continue
		}
		if !in || !strings.HasPrefix(trimmed, "|") {
			continue
		}
		cells := strings.Split(trimmed, "|")
		if len(cells) < 3 {
			continue
		}
		cells = cells[1 : len(cells)-1]
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if strings.HasPrefix(cells[0], "---") {
			continue
		}
		out = append(out, cells)
	}
	return out
}

func backticked(s string) string { return strings.Trim(strings.TrimSpace(s), "`") }

type modRequirement struct {
	version  string
	indirect bool
}

// goModRequirements reads every require line, direct and indirect.
func goModRequirements(t *testing.T) map[string]modRequirement {
	t.Helper()
	reqs := map[string]modRequirement{}
	in := false
	for line := range strings.SplitSeq(read(t, "go.mod"), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "require (":
			in = true
			continue
		case in && trimmed == ")":
			in = false
			continue
		}
		if !in {
			continue
		}
		indirect := strings.HasSuffix(trimmed, "// indirect")
		fields := strings.Fields(strings.TrimSpace(strings.TrimSuffix(trimmed, "// indirect")))
		if len(fields) >= 2 {
			reqs[fields[0]] = modRequirement{version: fields[1], indirect: indirect}
		}
	}
	return reqs
}

// TestTheGoTopsProtocolRowMatches: the versions page names the protocol
// go-tops.yaml declares, so a kit bump that moves one and not the other fails.
func TestTheGoTopsProtocolRowMatches(t *testing.T) {
	var cfg struct {
		Protocol string `yaml:"protocol"`
	}
	if err := yaml.Unmarshal([]byte(read(t, "go-tops.yaml")), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Protocol == "" {
		t.Fatal("go-tops.yaml declares no protocol")
	}
	row := "| Go-TOPS | protocol `" + cfg.Protocol + "` | `go-tops.yaml`, `go-tops.lock`, `tools/go.mod` |"
	if !strings.Contains(read(t, "docs", "versions.md"), row) {
		t.Errorf("docs/versions.md has no row %q", row)
	}
}

// TestTheOculiModuleRowsMatchGoMod: every row of the oculi module table names a
// module in go.mod, at the version go.mod pins, marked direct or indirect as
// go.mod marks it.
func TestTheOculiModuleRowsMatchGoMod(t *testing.T) {
	reqs := goModRequirements(t)
	found := 0
	for _, cells := range tableRows(t, read(t, "docs", "versions.md"), "## Modules of `oculi`") {
		if len(cells) != 3 || cells[0] == "Module" {
			continue
		}
		path, version, where := backticked(cells[0]), backticked(cells[1]), cells[2]
		req, ok := reqs[path]
		if !ok {
			t.Errorf("docs/versions.md lists %s, which go.mod does not require", path)
			continue
		}
		found++
		if req.version != version {
			t.Errorf("%s: the page pins %s, go.mod pins %s", path, version, req.version)
		}
		want := "`go.mod`, direct"
		if req.indirect {
			want = "`go.mod`, indirect"
		}
		if where != want {
			t.Errorf("%s: the page says %q, go.mod says %q", path, where, want)
		}
	}
	if found < 15 {
		t.Fatalf("the page lists %d modules, want the oculi set", found)
	}
}

// TestTheActionsUsedInCellsNameEveryWorkflow: each pin's Used in cell names
// exactly the workflows that use that module at that commit.
func TestTheActionsUsedInCellsNameEveryWorkflow(t *testing.T) {
	used := map[string]map[string]bool{}
	for _, name := range workflows(t) {
		for _, match := range usesLine.FindAllStringSubmatch(read(t, ".github", "workflows", name), -1) {
			pin := pinned.FindStringSubmatch(strings.TrimSpace(match[1]))
			if pin == nil {
				continue
			}
			key := pin[1] + "@" + pin[2]
			if used[key] == nil {
				used[key] = map[string]bool{}
			}
			used[key][name] = true
		}
	}
	want := map[string][]string{}
	for key, names := range used {
		list := make([]string, 0, len(names))
		for name := range names {
			list = append(list, name)
		}
		slices.Sort(list)
		want[key] = list
	}

	found := 0
	for _, cells := range tableRows(t, read(t, "docs", "versions.md"), "## Actions") {
		if len(cells) != 4 || cells[0] == "Action" {
			continue
		}
		key := backticked(cells[0]) + "@" + backticked(cells[2])
		names, ok := want[key]
		if !ok {
			t.Errorf("docs/versions.md names %s, which no workflow uses", key)
			continue
		}
		found++
		var got []string
		for name := range strings.SplitSeq(cells[3], ",") {
			if name = backticked(name); name != "" {
				got = append(got, name)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, names) {
			t.Errorf("%s is used in %v, the page says %v", key, names, got)
		}
	}
	if found != len(want) {
		t.Errorf("the page names %d pins, the workflows use %d", found, len(want))
	}
}

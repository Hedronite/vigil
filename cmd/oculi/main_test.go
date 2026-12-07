package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/Hedronite/vigil/internal/oculi/feed"
	"github.com/Hedronite/vigil/internal/oculi/ui"
	"github.com/Hedronite/vigil/internal/reasons"
)

var token = strings.Repeat("r4t", 16)

const fixtures = "../../testdata/summary"

// served is a listener that gives one summary answer and an empty ring.
func served(t *testing.T, status int, summary []byte) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body := summary
		if r.URL.Path == "/v0/signals" {
			body = []byte("[]\n")
		} else {
			w.WriteHeader(status)
		}
		if _, err := w.Write(body); err != nil {
			return
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func document(t *testing.T, name string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(fixtures, name, "document.json"))
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// filesFor writes a url and a token file and gives the flags that name them.
func filesFor(t *testing.T, dir, base, secret string) []string {
	t.Helper()
	urlFile, tokenFile := filepath.Join(dir, "url"), filepath.Join(dir, "read.token")
	for path, content := range map[string]string{urlFile: base, tokenFile: secret} {
		if err := os.WriteFile(path, []byte(content+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return []string{"--url-file", urlFile, "--token-file", tokenFile}
}

// result is one run of the command.
type result struct {
	code           int
	stdout, stderr string
	unset          []string
	screens        []tea.Model
}

type setup struct {
	terminal bool
	env      map[string]string
	screen   func(tea.Model) error
	unset    func(string) error
}

func command(t *testing.T, s setup, args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	var res result
	h := host{
		stdout: &out, stderr: &errOut, terminal: s.terminal,
		getenv: func(name string) string { return s.env[name] },
		unset: func(name string) error {
			res.unset = append(res.unset, name)
			if s.unset != nil {
				return s.unset(name)
			}
			return nil
		},
		screen: func(m tea.Model) error {
			res.screens = append(res.screens, m)
			if s.screen != nil {
				return s.screen(m)
			}
			return nil
		},
	}
	res.code = run(t.Context(), args, h)
	res.stdout, res.stderr = out.String(), errOut.String()
	if strings.Contains(res.stdout+res.stderr, token) {
		t.Errorf("the token was printed: %q %q", res.stdout, res.stderr)
	}
	return res
}

func once(t *testing.T, base string, extra ...string) result {
	t.Helper()
	args := append(filesFor(t, t.TempDir(), base, token), "--once")
	return command(t, setup{}, append(args, extra...)...)
}

// TestOnceExitsAsVigilSummaryDoes: for every summary fixture the code is the
// one recorded for vigil summary.
func TestOnceExitsAsVigilSummaryDoes(t *testing.T) {
	names, err := os.ReadDir(fixtures)
	if err != nil || len(names) < 15 {
		t.Fatalf("fixtures: %d %v", len(names), err)
	}
	codes := map[int]bool{}
	for _, entry := range names {
		name := entry.Name()
		raw, err := os.ReadFile(filepath.Join(fixtures, name, "expected_exit"))
		if err != nil {
			t.Fatal(err)
		}
		want, err := strconv.Atoi(strings.TrimSpace(string(raw)))
		if err != nil {
			t.Fatal(err)
		}
		codes[want] = true
		res := once(t, served(t, http.StatusOK, document(t, name)))
		if res.code != want || res.stderr != "" {
			t.Errorf("%s: exit %d, want %d (%q)", name, res.code, want, res.stderr)
		}
		if !strings.HasPrefix(res.stdout, "OCULI  overall: ") || !strings.Contains(res.stdout, "\nSIGNALS\n    no signals\n") {
			t.Errorf("%s: frame:\n%s", name, res.stdout)
		}
	}
	if len(codes) != 4 {
		t.Errorf("the fixtures give codes %v, want 0, 1, 2 and 4", codes)
	}
}

// TestOnceDrawsEveryRowAtFullLength: no screen size cuts the one-shot frame.
func TestOnceDrawsEveryRowAtFullLength(t *testing.T) {
	res := once(t, served(t, http.StatusOK, document(t, "simplex-green")))
	for _, bad := range []string{"…", "showing", "q quit", "> ", "\x1b"} {
		if strings.Contains(res.stdout, bad) {
			t.Errorf("the one-shot frame holds %q:\n%s", bad, res.stdout)
		}
	}
	for _, want := range []string{"VERDICTS (1)", "HOSTS (3)", "expected_dark tcp_connect_refused tcp_connect_ok\n", "fetched "} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("no %q in:\n%s", want, res.stdout)
		}
	}
}

// TestOnceFailures: a fetch with no summary prints one line on stderr, nothing
// on stdout, and exits with the code for why.
func TestOnceFailures(t *testing.T) {
	good := document(t, "simplex-green")
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	for _, tc := range []struct {
		name, base, why string
		code            int
	}{
		{"refused", closed.URL, "unreachable", 4},
		{"server error", served(t, http.StatusInternalServerError, nil), "http_status 500", 4},
		{"redirect", served(t, http.StatusFound, nil), "redirect_refused 302", 4},
		{"not a summary", served(t, http.StatusOK, []byte("<html>")), "bad_document", 6},
		{"another major", served(t, http.StatusOK, bytes.Replace(good, []byte("summary/v0"), []byte("summary/v1"), 1)), "schema_major", 6},
	} {
		res := once(t, tc.base)
		if res.code != tc.code || res.stdout != "" || res.stderr != "oculi: summary fetch failed: "+tc.why+"\n" {
			t.Errorf("%s: %d %q %q", tc.name, res.code, res.stdout, res.stderr)
		}
	}
	args := append(filesFor(t, t.TempDir(), served(t, http.StatusOK, good), "another-secret"), "--once")
	if res := command(t, setup{}, args...); res.code != 3 || res.stdout != "" || res.stderr != "oculi: summary fetch failed: http_status 401\n" {
		t.Errorf("refused token: %d %q %q", res.code, res.stdout, res.stderr)
	}
}

func TestExitCodes(t *testing.T) {
	for want, f := range map[int]feed.Failure{
		3: {Reason: reasons.HTTPStatus, Status: 401},
		4: {Reason: reasons.Timeout},
		6: {Reason: feed.BadDocument},
	} {
		if got := failureCode(f); got != want {
			t.Errorf("failureCode(%v) = %d, want %d", f, got, want)
		}
	}
	for _, f := range []feed.Failure{{Reason: reasons.HTTPStatus, Status: 403}, {Reason: reasons.BodyCap}, {Reason: reasons.Unreachable}} {
		if got := failureCode(f); got != 4 {
			t.Errorf("failureCode(%v) = %d, want 4", f, got)
		}
	}
	unknown := "BLUE"
	if got := verdict(&feed.Document{Overall: &unknown}); got != 6 {
		t.Errorf("unknown colour = %d", got)
	}
	if got := verdict(&feed.Document{}); got != 4 {
		t.Errorf("no colour = %d", got)
	}
}

// noColor is each way NO_COLOR can stand, and whether a terminal then has
// colour: only a value that is not empty turns it off.
var noColor = map[string]struct {
	env    map[string]string
	colour bool
}{
	"unset":     {nil, true},
	"empty":     {map[string]string{"NO_COLOR": ""}, true},
	"1":         {map[string]string{"NO_COLOR": "1"}, false},
	"0":         {map[string]string{"NO_COLOR": "0"}, false},
	"yes":       {map[string]string{"NO_COLOR": "yes"}, false},
	"false":     {map[string]string{"NO_COLOR": "false"}, false},
	"a space":   {map[string]string{"NO_COLOR": " "}, false},
	"elsewhere": {map[string]string{"COLOR": "0"}, true},
}

// TestOnceIsColouredOnlyForATerminalWithoutNOCOLOR covers both sides of
// NO_COLOR, on a terminal and on a pipe.
func TestOnceIsColouredOnlyForATerminalWithoutNOCOLOR(t *testing.T) {
	base := served(t, http.StatusOK, document(t, "simplex-green"))
	args := append(filesFor(t, t.TempDir(), base, token), "--once")
	for name, tc := range noColor {
		for _, terminal := range []bool{true, false} {
			res := command(t, setup{terminal: terminal, env: tc.env}, args...)
			want := tc.colour && terminal
			if got := strings.Contains(res.stdout, "\x1b["); got != want || res.code != 0 {
				t.Errorf("%s, terminal %v: colour %v, exit %d", name, terminal, got, res.code)
			}
		}
	}
}

// paintedScreen runs the program's first fetch, against nothing, and says
// whether the line about its failure is coloured.
func paintedScreen(t *testing.T, m tea.Model) bool {
	t.Helper()
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	batch, ok := m.Init()().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatalf("Init = %T", batch)
	}
	m, _ = m.Update(batch[0]())
	content := m.View().Content
	if !strings.Contains(content, "fetch failed: ") {
		t.Fatalf("no failure on screen:\n%s", content)
	}
	return strings.Contains(content, "\x1b[")
}

// TestTheScreenFollowsNOCOLORAsOnceDoes: the full-screen program is given the
// same answer.
func TestTheScreenFollowsNOCOLORAsOnceDoes(t *testing.T) {
	args := filesFor(t, t.TempDir(), "http://127.0.0.1:1", token)
	for name, tc := range noColor {
		var painted bool
		res := command(t, setup{terminal: true, env: tc.env, screen: func(m tea.Model) error {
			painted = paintedScreen(t, m)
			return nil
		}}, args...)
		if res.code != 0 || painted != tc.colour {
			t.Errorf("%s: colour %v, exit %d", name, painted, res.code)
		}
	}
}

func TestTheIntervalRange(t *testing.T) {
	base := served(t, http.StatusOK, document(t, "simplex-green"))
	for _, fine := range []string{"10s", "10m"} {
		if res := once(t, base, "--interval", fine); res.code != 0 {
			t.Errorf("%s: %d %q", fine, res.code, res.stderr)
		}
	}
	for _, out := range []string{"9999ms", "0", "-1s", "10m1ms", "1h", "2562047h"} {
		res := once(t, base, "--interval", out)
		if res.code != 3 || res.stdout != "" || res.stderr != "oculi: the interval is not between 10s and 10m\n" {
			t.Errorf("%s: %d %q %q", out, res.code, res.stdout, res.stderr)
		}
		// The screen is refused the same way, before it starts.
		args := append(filesFor(t, t.TempDir(), base, token), "--interval", out)
		if res := command(t, setup{terminal: true}, args...); res.code != 3 || len(res.screens) != 0 {
			t.Errorf("%s without --once: %d, %d screens", out, res.code, len(res.screens))
		}
	}
}

// TestArgumentsAreRefusedWithoutBeingRepeated: a token typed on the command
// line is not echoed back.
func TestArgumentsAreRefusedWithoutBeingRepeated(t *testing.T) {
	for _, args := range [][]string{
		{"--token=" + token}, {token}, {"--interval", token}, {"--once", token},
		{"--url-file"}, {"version", token}, {"-" + token},
	} {
		res := command(t, setup{terminal: true}, args...)
		if res.code != 3 || res.stdout != "" || res.stderr != "oculi: bad arguments; see oculi --help\n" || len(res.screens) != 0 {
			t.Errorf("%d arguments: %d %q %q", len(args), res.code, res.stdout, res.stderr)
		}
	}
}

func TestFileRefusalsAreUsageErrors(t *testing.T) {
	dir := t.TempDir()
	args := filesFor(t, dir, "http://127.0.0.1:1", token)
	if err := os.Chmod(filepath.Join(dir, "read.token"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := command(t, setup{}, append(args, "--once")...)
	if res.code != 3 || res.stdout != "" || !strings.Contains(res.stderr, "token file") || !strings.Contains(res.stderr, "mode is not 0600") {
		t.Errorf("%d %q %q", res.code, res.stdout, res.stderr)
	}
}

// TestAMissingFileIsNamedByItsFlag: a token typed as a path is not repeated.
func TestAMissingFileIsNamedByItsFlag(t *testing.T) {
	args := filesFor(t, t.TempDir(), "http://127.0.0.1:1", token)
	for _, flag := range []string{"--token-file", "--url-file"} {
		res := command(t, setup{}, append(args, flag, "/no/such/"+token, "--once")...)
		if res.code != 3 || res.stdout != "" || !strings.Contains(res.stderr, "cannot be opened") || !strings.Contains(res.stderr, flag+", default ") {
			t.Errorf("%s: %d %q", flag, res.code, res.stderr)
		}
	}
}

// TestOnceWritesFormatCharactersOut: the frame an agent captures carries the
// code of each one and not the character, and the exit code is the document's.
func TestOnceWritesFormatCharactersOut(t *testing.T) {
	rlo, zwsp, zwj := string(rune(0x202E)), string(rune(0x200B)), string(rune(0x200D))
	bom, shy := string(rune(0xFEFF)), string(rune(0x00AD))
	var doc map[string]any
	if err := json.Unmarshal(document(t, "simplex-green"), &doc); err != nil {
		t.Fatal(err)
	}
	hosts, ok := doc["hosts"].([]any)
	if !ok || len(hosts) == 0 {
		t.Fatalf("hosts: %v", doc["hosts"])
	}
	host, ok := hosts[0].(map[string]any)
	if !ok {
		t.Fatalf("host: %v", hosts[0])
	}
	host["id"], host["reasons"] = "ed"+rlo+"ge", []any{"tcp" + zwsp + "ok", "dns" + bom + "co" + shy + "op", "sig" + zwj + "nal"}
	summaryBody, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	ring, err := json.Marshal([]any{map[string]any{
		"apiVersion": "vigil.signal/v0", "source": "deploy", "kind": "step", "severity": "info", "note": "a plain note",
	}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := summaryBody
		if r.URL.Path == "/v0/signals" {
			body = ring
		}
		if _, err := w.Write(body); err != nil {
			return
		}
	}))
	t.Cleanup(srv.Close)
	res := once(t, srv.URL)
	if res.code != 0 || res.stderr != "" {
		t.Fatalf("%d %q", res.code, res.stderr)
	}
	for _, want := range []string{"ed<U+202E>ge", "tcp<U+200B>ok", "dns<U+FEFF>co<U+00AD>op", "sig<U+200D>nal"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("no %q in:\n%s", want, res.stdout)
		}
	}
	for _, raw := range []string{rlo, zwsp, zwj, bom, shy} {
		if strings.Contains(res.stdout, raw) {
			t.Errorf("%+q reaches the output", raw)
		}
	}
}

func TestHelp(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"-h"}, {"--once", "--help"}} {
		res := command(t, setup{}, args...)
		if res.code != 0 || res.stderr != "" || res.stdout != usageText+"\n" {
			t.Errorf("%v: %d %q", args, res.code, res.stderr)
		}
	}
}

func TestVersion(t *testing.T) {
	// A test binary carries no revision; a built one carries twelve digits.
	line := regexp.MustCompile(`^oculi v0-dev \(commit (unknown|[0-9a-f]{12}), go[0-9.]+[^)]*\)\n$`)
	if res := command(t, setup{}, "version"); res.code != 0 || !line.MatchString(res.stdout) {
		t.Errorf("%d %q", res.code, res.stdout)
	}
	saved, savedCommit := version, commit
	t.Cleanup(func() { version, commit = saved, savedCommit })
	version, commit = "v9.9.9", "0123456789ab"
	if res := command(t, setup{}, "version"); !strings.HasPrefix(res.stdout, "oculi v9.9.9 (commit 0123456789ab, go") {
		t.Errorf("%q", res.stdout)
	}
}

// home is a home directory that holds the two files.
func home(t *testing.T, base string) string {
	t.Helper()
	dir := t.TempDir()
	config := filepath.Join(dir, ".config", "vigil")
	if err := os.MkdirAll(config, 0o700); err != nil {
		t.Fatal(err)
	}
	filesFor(t, config, base, token)
	return dir
}

// tree is every path under dir with its size and time of change.
func tree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out = append(out, path+" "+strconv.FormatInt(info.Size(), 10)+" "+info.ModTime().String())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestTheDefaultFilesAndNothingWritten: with no flags the files under the home
// directory are read, either may be named alone, and no file changes.
func TestTheDefaultFilesAndNothingWritten(t *testing.T) {
	base := served(t, http.StatusOK, document(t, "simplex-green"))
	dir := home(t, base)
	t.Setenv("HOME", dir)
	t.Chdir(dir)
	before := tree(t, dir)
	config := filepath.Join(dir, ".config", "vigil")
	for _, args := range [][]string{
		{"--once"},
		{"--once", "--url-file", filepath.Join(config, "url")},
		{"--once", "--token-file", filepath.Join(config, "read.token")},
	} {
		if res := command(t, setup{}, args...); res.code != 0 {
			t.Errorf("%v: %d %q", args, res.code, res.stderr)
		}
	}
	if after := tree(t, dir); !slices.Equal(before, after) {
		t.Errorf("files changed:\n%v\n%v", before, after)
	}
	t.Setenv("HOME", "")
	if res := command(t, setup{}, "--once"); res.code != 3 || !strings.Contains(res.stderr, "no home directory") {
		t.Errorf("no home: %d %q", res.code, res.stderr)
	}
	named := append(filesFor(t, t.TempDir(), base, token), "--once")
	if res := command(t, setup{}, named...); res.code != 0 {
		t.Errorf("both named needs no home: %d %q", res.code, res.stderr)
	}
}

// TestTheScreen: without --once the program runs on a terminal, after the two
// variables that make the terminal library write files are cleared.
func TestTheScreen(t *testing.T) {
	args := filesFor(t, t.TempDir(), "http://127.0.0.1:1", token)
	res := command(t, setup{terminal: true}, args...)
	if res.code != 0 || len(res.screens) != 1 || res.stdout != "" || res.stderr != "" {
		t.Fatalf("%d %d %q", res.code, len(res.screens), res.stderr)
	}
	if _, ok := res.screens[0].(ui.Model); !ok {
		t.Errorf("screen = %T", res.screens[0])
	}
	if !slices.Equal(res.unset, []string{"TEA_TRACE", "TEA_DEBUG", "UV_DEBUG"}) {
		t.Errorf("cleared %v", res.unset)
	}
	for name, tc := range map[string]struct {
		setup setup
		code  int
		why   string
	}{
		"not a terminal":  {setup{}, 3, "stdout is not a terminal; use --once"},
		"it fails":        {setup{terminal: true, screen: func(tea.Model) error { return errors.New("no") }}, 6, "the screen could not run"},
		"it panics":       {setup{terminal: true, screen: func(tea.Model) error { panic(token) }}, 6, "internal error"},
		"cannot be clear": {setup{terminal: true, unset: func(string) error { return errors.New("no") }}, 6, "cannot clear TEA_TRACE"},
	} {
		res := command(t, tc.setup, args...)
		if res.code != tc.code || res.stderr != "oculi: "+tc.why+"\n" {
			t.Errorf("%s: %d %q", name, res.code, res.stderr)
		}
	}
}

type broken struct{}

func (broken) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

// TestAnOutputThatCannotBeWrittenIsNoVerdict: a failed write never leaves a
// verdict code behind.
func TestAnOutputThatCannotBeWrittenIsNoVerdict(t *testing.T) {
	var errOut bytes.Buffer
	h := host{stdout: broken{}, stderr: &errOut}
	if code := run(context.Background(), []string{"version"}, h); code != 6 || errOut.String() != "oculi: cannot write the output\n" {
		t.Errorf("%d %q", code, errOut.String())
	}
	h.stderr = broken{}
	if code := run(context.Background(), []string{"--nope"}, h); code != 6 {
		t.Errorf("stderr broken: %d", code)
	}
}

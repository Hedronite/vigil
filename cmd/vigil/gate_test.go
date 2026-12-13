package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/gate"
)

const (
	// gateRead is the secret a live gate reads from its token file: long enough
	// for the token rules, and built from parts so no tracked line holds a
	// literal secret.
	gateRead = "gate" + "-read-token-of-at-least-32-bytes"
	// gateMarker is in every value a gate must never print.
	gateMarker = "leakmarker"
)

var gateSchema = "vigil.gate.v0.schema.json"

// gateDoc runs `vigil gate --json` through the binary's handlers and holds
// stdout to vigil.gate/v0.
func gateDoc(t *testing.T, args ...string) (int, gate.Document, string) {
	t.Helper()
	code, out, errs := live(t, append([]string{"gate", "--json"}, args...)...)
	if out == "" {
		return code, gate.Document{}, errs
	}
	if strings.Count(out, "\n") != 1 {
		t.Fatalf("stdout is not one document: %q (stderr %q)", out, errs)
	}
	var raw any
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		t.Fatalf("stdout is not JSON: %v (%q)", err, out)
	}
	if err := loadSchema(t, gateSchema).Validate(raw); err != nil {
		t.Fatalf("stdout is not vigil.gate/v0: %v\n%s", err, out)
	}
	var doc gate.Document
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return code, doc, errs
}

// saved is a fixture document's path.
func saved(t *testing.T, summaryName string) string {
	t.Helper()
	return filepath.Join("..", "..", "testdata", "summary", summaryName, "document.json")
}

// writeGateFile writes one file into a fresh directory.
func writeGateFile(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

// TestGateUsageErrors: an argument the gate cannot act on exits 3 before any
// document is read, and the refusal repeats nothing that was typed.
func TestGateUsageErrors(t *testing.T) {
	cases := [][]string{
		{"gate"},
		{"gate", "--needs", "host:core"},
		{"gate", "--from-summary", "x", "--needs", "host:core", "--max-severity", "red"},
		{"gate", "--from-summary", "x", "--needs", "core"},
		{"gate", "--from-summary", "x", "--needs", "host:Core"},
		{"gate", "--from-summary", "x", "--needs", "machine:core"},
		{"gate", "--from-summary", "x", "--needs", ""},
		{"gate", "--needs", "host:core", "--url-file", "u"},
		{"gate", "--needs", "host:core", "--token-file", "t"},
		{"gate", "--needs", "host:core", "--url-file", "u", "--from-summary", "s"},
		{"gate", "--needs", "host:core", "--config", "c", "--from-summary", "s"},
		{"gate", "--needs", "host:core", "--overlay", "o"},
		{"gate", "--needs", "host:core", "--from-summary", "s", "--json=maybe"},
		{"gate", "--needs", "http://" + gateMarker + ".example.invalid/x", "--from-summary", "s"},
		{"gate", "--needs", "host:core", "--max-severity=", "--from-summary", "s"},
		{"gate", "--from-summary", "s", "extra"},
	}
	for _, args := range cases {
		var got *GateInvocation
		h := liveHandlers()
		h.Gate = func(_ context.Context, inv GateInvocation) error {
			got = &inv
			return nil
		}
		code, out, errs := call(t, h, args...)
		label := strings.Join(args, " ")
		if code != exitcode.Usage || out != "" {
			t.Errorf("%q: exit=%d stdout=%q", label, code, out)
		}
		if got != nil {
			t.Errorf("%q: the handler ran", label)
		}
		if got := oneErrorLine(t, label, errs); got != "usage" {
			t.Errorf("%q: code = %q, want usage", label, got)
		}
		if strings.Contains(errs, gateMarker) || strings.Contains(errs, "http") {
			t.Errorf("%q: stderr repeats the value: %s", label, errs)
		}
	}
}

// TestGateFlagsReachTheHandler: the parsed subjects, the ceiling, freshness and
// the one source are what the handler is given.
func TestGateFlagsReachTheHandler(t *testing.T) {
	var got GateInvocation
	h := liveHandlers()
	h.Gate = func(_ context.Context, inv GateInvocation) error {
		inv.Stdout = nil
		got = inv
		return nil
	}
	code, out, errs := call(t, h, "gate", "--needs", "host:core,source:scry", "--needs", "cluster:depot",
		"--max-severity", "yellow", "--require-fresh=false", "--from-summary", "/saved.json",
		"--now", "2026-12-13T20:00:00Z", "--json")
	if code != 0 || out != "" || errs != "" {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, out, errs)
	}
	want := GateInvocation{
		Needs: []gate.Subject{
			{Kind: gate.KindHost, ID: "core"},
			{Kind: gate.KindSource, ID: "scry"},
			{Kind: gate.KindCluster, ID: "depot"},
		},
		MaxSeverity: "yellow", RequireFresh: false, FromSummary: "/saved.json",
		JSON: true, Now: time.Date(2026, 12, 13, 20, 0, 0, 0, time.UTC),
	}
	if len(got.Needs) != len(want.Needs) {
		t.Fatalf("needs = %v", got.Needs)
	}
	for i := range want.Needs {
		if got.Needs[i] != want.Needs[i] {
			t.Errorf("need %d = %v, want %v", i, got.Needs[i], want.Needs[i])
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("invocation = %+v, want %+v", got, want)
	}
}

// TestGateSummaryModes: the reader dispatch answers the mode each flag pair
// names, so a lone URL file is a live read that fails on the file rather than a
// local run.
func TestGateSummaryModes(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent")
	if _, err := gateSummary(context.Background(), GateInvocation{URLFile: missing}); err == nil {
		t.Fatal("a lone url file read a summary")
	} else if coded, ok := exitcode.As(err); !ok || coded.Exit != exitcode.Unavailable || coded.Code != "url_unreadable" {
		t.Fatalf("err = %v, want exit 4 url_unreadable", err)
	}
	if _, err := gateSummary(context.Background(), GateInvocation{TokenFile: missing}); err == nil {
		t.Fatal("a lone token file read a summary")
	} else if coded, ok := exitcode.As(err); !ok || coded.Exit != exitcode.Unavailable || coded.Code != "url_unreadable" {
		// The URL file is read first, so a lone token file names the file that
		// is missing rather than a credential it never got to.
		t.Fatalf("err = %v, want exit 4 url_unreadable", err)
	}
}

// TestGateZeroHandlers: a table without a gate body is an internal failure, not
// a pass.
func TestGateZeroHandlers(t *testing.T) {
	code, out, errs := call(t, Handlers{}, "gate", "--needs", "host:core", "--from-summary", "s")
	if code != exitcode.Internal || out != "" {
		t.Fatalf("exit=%d stdout=%q", code, out)
	}
	if got := oneErrorLine(t, "zero handlers", errs); got != "internal" {
		t.Errorf("code = %q", got)
	}
}

// TestGateFromSavedSummary: the exit code is the gate's answer and the document
// is printed either way.
func TestGateFromSavedSummary(t *testing.T) {
	cases := []struct {
		name   string
		args   []string
		code   int
		pass   bool
		state  string
		colour string
		reason string
	}{
		{
			name: "a green cluster passes", code: exitcode.Green, pass: true, state: gate.StateOK, colour: "GREEN",
		},
		{
			name: "a red cluster fails", code: exitcode.Red, state: gate.StateOK, colour: "RED",
		},
		{
			name: "a stale cluster fails a fresh request", code: exitcode.Red, state: gate.StateStale, colour: "GREEN",
		},
		{
			name: "a stale cluster passes when freshness is not required", code: exitcode.Green, pass: true, state: gate.StateOK, colour: "GREEN",
		},
		{
			name: "a missing host fails", code: exitcode.Red, state: gate.StateMissing, reason: gate.ReasonSubjectMissing,
		},
		{
			name: "an unavailable authority fails", code: exitcode.Red, state: gate.StateUnavailable,
		},
	}
	documents := []string{"scry-green", "scry-red", "scry-stale", "scry-stale", "simplex-green", "augur-unavailable"}
	needs := []string{"cluster:lab-one", "cluster:lab-one", "cluster:lab-one", "cluster:lab-one", "host:annex", "authority:augur"}
	extra := [][]string{nil, {"--max-severity", "yellow"}, nil, {"--require-fresh=false"}, nil, {"--max-severity", "yellow"}}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"--needs", needs[i], "--from-summary", saved(t, documents[i])}
			args = append(args, extra[i]...)
			args = append(args, "--now", "2026-12-13T20:00:00Z")
			code, doc, errs := gateDoc(t, args...)
			if code != tc.code || errs != "" {
				t.Fatalf("exit=%d stderr=%q", code, errs)
			}
			if doc.Pass != tc.pass {
				t.Errorf("pass = %v, want %v", doc.Pass, tc.pass)
			}
			if doc.GeneratedAt != "2026-12-13T20:00:00Z" {
				t.Errorf("generated_at = %q", doc.GeneratedAt)
			}
			if len(doc.Clauses) != 1 {
				t.Fatalf("clauses = %d", len(doc.Clauses))
			}
			clause := doc.Clauses[0]
			if clause.State != tc.state {
				t.Errorf("state = %q, want %q", clause.State, tc.state)
			}
			if tc.colour != "" {
				if clause.Severity == nil || *clause.Severity != tc.colour {
					t.Errorf("severity = %v, want %q", clause.Severity, tc.colour)
				}
			}
			if tc.reason != "" && !strings.Contains(strings.Join(clause.Reasons, ","), tc.reason) {
				t.Errorf("reasons = %v, want %q", clause.Reasons, tc.reason)
			}
			if doc.Pass != clause.Pass {
				t.Errorf("document pass = %v, clause pass = %v", doc.Pass, clause.Pass)
			}
		})
	}
}

// TestGateTableIsTheDocument: without --json the same answer is a table whose
// header is the document's own fields.
func TestGateTableIsTheDocument(t *testing.T) {
	code, out, errs := live(t, "gate", "--needs", "cluster:lab-one,source:scry",
		"--from-summary", saved(t, "scry-green"), "--now", "2026-12-13T20:00:00Z")
	if code != exitcode.Green || errs != "" {
		t.Fatalf("exit=%d stderr=%q", code, errs)
	}
	for _, want := range []string{"PASS", "OVERALL", "MAX_SEVERITY", "GENERATED_AT", "SUBJECT", "STATE", "cluster:lab-one", "source:scry"} {
		if !strings.Contains(out, want) {
			t.Errorf("table lacks %q:\n%s", want, out)
		}
	}
}

// TestGateSavedSummaryRefusals: a saved document that cannot be read, or is not
// vigil.summary/v0, exits 4 and names no path.
func TestGateSavedSummaryRefusals(t *testing.T) {
	const marker = "private-" + gateMarker
	dir := filepath.Join(t.TempDir(), marker)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := func() []byte {
		raw, err := os.ReadFile(saved(t, "simplex-green"))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}()
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(filepath.Join(dir, "target.json"), link); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "fifo.json")
	fifoOK := syscall.Mkfifo(fifo, 0o600) == nil
	big := filepath.Join(dir, "big.json")
	if err := os.WriteFile(big, bytes.Repeat([]byte(" "), (4<<20)+1), 0o600); err != nil {
		t.Fatal(err)
	}
	atCap := filepath.Join(dir, "cap.json")
	if err := os.WriteFile(atCap, bytes.Repeat([]byte(" "), 4<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		path string
		code string
	}{
		{"a directory", dir, "summary_unreadable"},
		{"a symlink", link, "summary_unreadable"},
		{"a named pipe", fifo, "summary_unreadable"},
		{"over the cap", big, "summary_unreadable"},
		{"at the cap, and not a document", atCap, "invalid_summary"},
		{"a missing file", filepath.Join(dir, "absent.json"), "summary_unreadable"},
		{"unknown member", writeGateFile(t, "unknown.json", `{"apiVersion":"vigil.summary/v0","generated_at":"2026-11-13T18:00:00Z","overall":"GREEN","verdicts":[],"hosts":[],"sources":[],"collector":"x"}`), "invalid_summary"},
		{"another apiVersion", writeGateFile(t, "major.json", strings.Replace(string(body), `"vigil.summary/v0"`, `"vigil.summary/v1"`, 1)), "invalid_summary"},
		{"not a document", writeGateFile(t, "empty.json", ""), "invalid_summary"},
		{"two values", writeGateFile(t, "two.json", string(body)+"\n{}\n"), "invalid_summary"},
		{"a repeated member", writeGateFile(t, "repeated.json", strings.Replace(string(body), `"overall": "GREEN",`, `"overall": "GREEN", "overall": "RED",`, 1)), "invalid_summary"},
		{"a saved summary that holds a URL is not echoed", writeGateFile(t, "url.json", `{"from":"http://`+gateMarker+`.example.invalid/x"}`), "invalid_summary"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "a named pipe" && !fifoOK {
				t.Skip("mkfifo is not available")
			}
			code, out, errs := live(t, "gate", "--needs", "host:edge", "--from-summary", tc.path)
			if code != exitcode.Unavailable || out != "" {
				t.Fatalf("exit=%d stdout=%q stderr=%q", code, out, errs)
			}
			if got := oneErrorLine(t, tc.name, errs); got != tc.code {
				t.Errorf("code = %q, want %q", got, tc.code)
			}
			if strings.Contains(errs, marker) || strings.Contains(errs, gateMarker) {
				t.Errorf("stderr names the value: %s", errs)
			}
		})
	}
}

// gateServer answers /v0/summary with one body and status, and records the
// Authorization header it was given.
func gateServer(t *testing.T, status int, body []byte) (*httptest.Server, *string) {
	t.Helper()
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		if r.URL.Path != "/v0/summary" || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if _, err := w.Write(body); err != nil {
			t.Errorf("write: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &auth
}

// urlAndToken writes the two files a live gate reads.
func urlAndToken(t *testing.T, base, token string) (string, string) {
	t.Helper()
	return writeGateFile(t, "url", base+"\n"), writeGateFile(t, "read.token", token+"\n")
}

// TestGateLive: a live Vigil is read once through internal/httpx, and its
// answer decides the gate. Neither the URL nor the token is printed.
func TestGateLive(t *testing.T) {
	green := func() []byte {
		raw, err := os.ReadFile(saved(t, "simplex-green"))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}()
	red := func() []byte {
		raw, err := os.ReadFile(saved(t, "simplex-yellow-augur-red"))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}()
	cases := []struct {
		name   string
		status int
		body   []byte
		needs  string
		code   int
		fail   string
	}{
		{"a passing answer", http.StatusOK, green, "host:edge", exitcode.Green, ""},
		{"a failing answer", http.StatusOK, red, "authority:augur", exitcode.Red, ""},
		{"a missing subject", http.StatusOK, green, "host:annex", exitcode.Red, ""},
		{"an unauthorised answer", http.StatusUnauthorized, []byte(`{"error":"unauthorized"}`), "host:edge", exitcode.Startup, "unauthorized"},
		{"a forbidden answer", http.StatusForbidden, []byte(`{"error":"unauthorized"}`), "host:edge", exitcode.Startup, "unauthorized"},
		{"a failing backend", http.StatusInternalServerError, []byte(`{}`), "host:edge", exitcode.Unavailable, "http_status"},
		{"an answer that is not a summary", http.StatusOK, []byte(`{"apiVersion":"vigil.summary/v1"}`), "host:edge", exitcode.Unavailable, "invalid_summary"},
		{"an answer with a member the schema does not name", http.StatusOK, []byte(`{"apiVersion":"vigil.summary/v0","generated_at":"2026-11-13T18:00:00Z","overall":null,"verdicts":[],"hosts":[],"sources":[],"extra":1}`), "host:edge", exitcode.Unavailable, "invalid_summary"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, auth := gateServer(t, tc.status, tc.body)
			urlFile, tokenFile := urlAndToken(t, srv.URL, gateRead)
			code, out, errs := live(t, "gate", "--json", "--needs", tc.needs, "--url-file", urlFile, "--token-file", tokenFile)
			if tc.fail != "" {
				if code != tc.code || out != "" {
					t.Fatalf("exit=%d, want %d", code, tc.code)
				}
				if got := oneErrorLine(t, tc.name, errs); got != tc.fail {
					t.Errorf("code = %q, want %q", got, tc.fail)
				}
				for _, leak := range []string{srv.URL, gateRead, "127.0.0.1"} {
					if strings.Contains(errs, leak) {
						t.Errorf("stderr leaks %q: %s", leak, errs)
					}
				}
				return
			}
			if code != tc.code || errs != "" {
				t.Fatalf("exit=%d stderr=%q", code, errs)
			}
			if *auth != "Bearer "+gateRead {
				t.Errorf("Authorization = %q", *auth)
			}
			for _, leak := range []string{srv.URL, gateRead, "127.0.0.1"} {
				if strings.Contains(errs, leak) {
					t.Errorf("stderr leaks %q", leak)
				}
			}
		})
	}
}

// TestGateLiveUnreachable: a Vigil that is not listening exits 4 and says so
// without naming the address.
func TestGateLiveUnreachable(t *testing.T) {
	srv, _ := gateServer(t, http.StatusOK, []byte(`{}`))
	base := srv.URL
	srv.Close()
	urlFile, tokenFile := urlAndToken(t, base, gateRead)
	code, out, errs := live(t, "gate", "--json", "--needs", "host:edge", "--url-file", urlFile, "--token-file", tokenFile)
	if code != exitcode.Unavailable || out != "" {
		t.Fatalf("exit=%d stdout=%q", code, out)
	}
	if got := oneErrorLine(t, "unreachable", errs); got != "unreachable" {
		t.Errorf("code = %q, want unreachable", got)
	}
	if strings.Contains(errs, base) || strings.Contains(errs, gateRead) {
		t.Errorf("stderr leaks the address or the token: %s", errs)
	}
}

// TestGateLiveFileRefusals: the two files a live gate reads are held to their
// rules, and a refusal never prints the URL or the token.
func TestGateLiveFileRefusals(t *testing.T) {
	srv, _ := gateServer(t, http.StatusOK, []byte(`{}`))
	token := writeGateFile(t, "read.token", strings.Repeat("a", 32)+"\n")
	loose := filepath.Join(t.TempDir(), "loose.token")
	if err := os.WriteFile(loose, []byte(strings.Repeat("a", 32)), 0o644); err != nil {
		t.Fatal(err)
	}
	short := writeGateFile(t, "short.token", "abc\n")
	symlink := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(writeGateFile(t, "url", srv.URL), symlink); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		url   string
		token string
		code  int
		want  string
	}{
		{"a missing url file", filepath.Join(t.TempDir(), "absent"), token, exitcode.Unavailable, "url_unreadable"},
		{"an empty url file", writeGateFile(t, "empty", " \n"), token, exitcode.Unavailable, "url_unreadable"},
		{"a symlinked url file", symlink, token, exitcode.Unavailable, "url_unreadable"},
		{"a url file that is not http", writeGateFile(t, "ftp", "ftp://"+gateMarker+".example.invalid\n"), token, exitcode.Unavailable, "invalid_url"},
		{"a url file with a path that is a URL", writeGateFile(t, "userinfo", strings.Replace(srv.URL, "http://", "http://user@"+gateMarker+"@", 1)), token, exitcode.Unavailable, "invalid_url"},
		{"a missing token file", writeGateFile(t, "url", srv.URL), filepath.Join(t.TempDir(), "absent"), exitcode.Startup, "token_refused"},
		{"a loose token file", writeGateFile(t, "url", srv.URL), loose, exitcode.Startup, "token_refused"},
		{"a short token", writeGateFile(t, "url", srv.URL), short, exitcode.Startup, "token_refused"},
		{"a url file at the cap", writeGateFile(t, "long", strings.Repeat("a", 4<<10)), token, exitcode.Unavailable, "invalid_url"},
		{"a url file over the cap", writeGateFile(t, "longer", strings.Repeat("a", (4<<10)+1)), token, exitcode.Unavailable, "url_unreadable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, out, errs := live(t, "gate", "--json", "--needs", "host:edge", "--url-file", tc.url, "--token-file", tc.token)
			if code != tc.code || out != "" {
				t.Fatalf("exit=%d stdout=%q stderr=%q", code, out, errs)
			}
			if got := oneErrorLine(t, tc.name, errs); got != tc.want {
				t.Errorf("code = %q, want %q", got, tc.want)
			}
			for _, leak := range []string{srv.URL, gateMarker} {
				if strings.Contains(errs, leak) {
					t.Errorf("stderr leaks %q: %s", leak, errs)
				}
			}
		})
	}
}

// TestGateFromConfig: with --config the gate builds the summary exactly as
// `vigil summary` does.
func TestGateFromConfig(t *testing.T) {
	publish(t, vendoredDoc(t, "green"), generated)
	cfg := writeText(t, "config.yaml", summaryConfig)
	code, doc, errs := gateDoc(t, "--needs", "host:edge,authority:simplex", "--config", cfg, "--now", pinned)
	if code != exitcode.Green || errs != "" {
		t.Fatalf("exit=%d stderr=%q", code, errs)
	}
	if !doc.Pass || len(doc.Clauses) != 2 {
		t.Fatalf("document = %+v", doc)
	}
	if doc.Overall == nil || *doc.Overall != exitcode.SeverityGreen {
		t.Errorf("overall = %v", doc.Overall)
	}

	// A config the loader refuses is a usage error, as it is for every other
	// command that reads one.
	code, out, errs := live(t, "gate", "--needs", "host:edge", "--config", writeText(t, "bad.yaml", "apiVersion: vigil.config/v1\n"))
	if code != exitcode.Usage || out != "" {
		t.Fatalf("exit=%d stdout=%q", code, out)
	}
	if got := oneErrorLine(t, "bad config", errs); got != "config_invalid" {
		t.Errorf("code = %q", got)
	}
}

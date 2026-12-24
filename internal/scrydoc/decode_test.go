package scrydoc_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/scrydoc"
)

// absent deletes a key instead of setting it.
type absent struct{}

// edit sets the value at a "/"-separated path, or removes it when the value is
// absent. A step that is a number indexes an array.
type edit struct {
	path  string
	value any
}

func applyPath(tb testing.TB, doc any, e edit) {
	tb.Helper()
	steps := strings.Split(e.path, "/")
	cur := doc
	for _, step := range steps[:len(steps)-1] {
		switch node := cur.(type) {
		case map[string]any:
			next, ok := node[step]
			if !ok {
				tb.Fatalf("%s: no member %q", e.path, step)
			}
			cur = next
		case []any:
			i, err := strconv.Atoi(step)
			if err != nil || i >= len(node) {
				tb.Fatalf("%s: no element %q", e.path, step)
			}
			cur = node[i]
		default:
			tb.Fatalf("%s: nothing at %q", e.path, step)
		}
	}
	m, ok := cur.(map[string]any)
	if !ok {
		tb.Fatalf("%s: the parent is not an object", e.path)
	}
	last := steps[len(steps)-1]
	if _, drop := e.value.(absent); drop {
		delete(m, last)
		return
	}
	m[last] = e.value
}

// mutated is the base status document with the edits applied, as bytes.
func mutated(tb testing.TB, edits ...edit) []byte {
	tb.Helper()
	var doc any
	if err := json.Unmarshal(readFile(tb, filepath.Join(casesDir(tb), "green", "status.json")), &doc); err != nil {
		tb.Fatalf("decode the base: %v", err)
	}
	for _, e := range edits {
		applyPath(tb, doc, e)
	}
	body, err := json.Marshal(doc)
	if err != nil {
		tb.Fatalf("encode: %v", err)
	}
	return body
}

// withMember appends one more member to a complete document, so a duplicate or
// a case variant is tested on a document that is otherwise valid.
func withMember(tb testing.TB, body []byte, member, value string) []byte {
	tb.Helper()
	out := strings.TrimRight(string(body), "\n")
	if len(out) < 2 || out[len(out)-1] != '}' {
		tb.Fatalf("the base is not an object: %q", out)
	}
	return []byte(out[:len(out)-1] + `,"` + member + `":` + value + "}")
}

// wantUnavailable checks that err is the structured refusal with this code.
func wantUnavailable(t *testing.T, err error, code string) {
	t.Helper()
	var gone *scrydoc.UnavailableError
	if !errors.As(err, &gone) {
		t.Fatalf("error = %v, want an *UnavailableError", err)
	}
	if gone.DetailCode != code {
		t.Errorf("detail code = %q, want %q (%v)", gone.DetailCode, code, err)
	}
	if gone.Cause == nil || len(gone.Error()) == 0 {
		t.Errorf("refusal %q carries no message or cause: %v", gone.DetailCode, gone.Cause)
	}
}

// TestDecodeVendoredCases: every vendored document decodes, and the members
// Vigil reads are the ones the document carries.
func TestDecodeVendoredCases(t *testing.T) {
	for _, name := range caseNames(t) {
		doc := decodeCase(t, name)
		if doc.GeneratedAt.IsZero() {
			t.Errorf("%s: generated_at is zero", name)
		}
		if doc.Cluster == "" {
			t.Errorf("%s: no cluster alias", name)
		}
		if !doc.Observed && doc.Severity != nil {
			t.Errorf("%s: unobserved with a severity", name)
		}
		if doc.Observed && doc.Severity == nil {
			t.Errorf("%s: observed with no severity", name)
		}
		if doc.Reasons == nil {
			t.Errorf("%s: reasons is nil and would be written as null", name)
		}
	}
}

// TestDecodeCountsAndHeader: the counts and the testimony header are read as
// published, an absent member as nil.
func TestDecodeCountsAndHeader(t *testing.T) {
	green := decodeCase(t, "green")
	if green.Nodes == nil || green.Nodes.Total != 2 || green.Nodes.Ready != 2 {
		t.Errorf("green nodes = %+v, want 2 of 2", green.Nodes)
	}
	if green.Readyz == nil || !*green.Readyz {
		t.Errorf("green readyz = %v, want true", green.Readyz)
	}
	if green.ValidFor == nil || *green.ValidFor != 120 {
		t.Errorf("green valid_for = %v, want 120", green.ValidFor)
	}
	if green.Declaration != nil {
		t.Errorf("green declaration = %v, want nil for a published null", green.Declaration)
	}

	dark := decodeCase(t, "expected-dark")
	if dark.Nodes != nil || dark.Readyz != nil {
		t.Errorf("expected-dark nodes/readyz = %+v %v, want neither", dark.Nodes, dark.Readyz)
	}
	if len(dark.Reasons) != 1 || dark.Reasons[0] != "expected_dark" {
		t.Errorf("expected-dark reasons = %v", dark.Reasons)
	}

	auth := decodeCase(t, "unobserved-auth")
	if auth.Observed || auth.Severity != nil || auth.Nodes != nil {
		t.Errorf("unobserved-auth = %+v", auth)
	}
	if len(auth.Reasons) != 1 || auth.Reasons[0] != "auth_rejected" {
		t.Errorf("unobserved-auth reasons = %v", auth.Reasons)
	}
}

// TestDecodeRefusals: an unknown major is schema_major; everything the vendored
// schema refuses about the members Vigil reads, and every document that is not
// JSON at all, is source_unavailable.
func TestDecodeRefusals(t *testing.T) {
	cases := map[string]struct {
		body []byte
		code string
	}{}
	add := func(name string, code string, edits ...edit) {
		cases[name] = struct {
			body []byte
			code string
		}{mutated(t, edits...), code}
	}
	const unavailable = reasons.SourceUnavailable
	add("an unknown major", reasons.SchemaMajor, edit{"schema", "scry.status/v1"})
	add("a newer minor of the major", reasons.SchemaMajor, edit{"schema", "scry.status/v0rc1"})
	add("no schema", unavailable, edit{"schema", absent{}})
	add("a malformed schema", unavailable, edit{"schema", "scry.status"})
	add("no generated_at", unavailable, edit{"generated_at", absent{}})
	add("a fractional generated_at", unavailable, edit{"generated_at", "2026-11-13T20:00:00.5Z"})
	add("an offset generated_at", unavailable, edit{"generated_at", "2026-11-13T20:00:00+01:00"})
	add("an impossible generated_at", unavailable, edit{"generated_at", "2026-13-45T99:99:99Z"})
	add("no observed", unavailable, edit{"observed", absent{}})
	add("a null observed", unavailable, edit{"observed", nil})
	add("no severity while observed", unavailable, edit{"severity", absent{}})
	add("an unknown severity", unavailable, edit{"severity", "OK"})
	add("a severity while unobserved", unavailable, edit{"observed", false}, edit{"severity", "GREEN"})
	add("no cluster", unavailable, edit{"cluster", absent{}})
	add("no cluster.alias", unavailable, edit{"cluster/alias", absent{}})
	add("an upper-case alias", unavailable, edit{"cluster/alias", "Lab"})
	add("an alias with a dot", unavailable, edit{"cluster/alias", "lab.one"})
	add("an alias with a leading hyphen", unavailable, edit{"cluster/alias", "-lab"})
	add("no reasons", unavailable, edit{"reasons", absent{}})
	add("an unknown reason", unavailable, edit{"reasons", []any{"made_up"}})
	add("a badly shaped reason", unavailable, edit{"reasons", []any{"Not Snake"}})
	add("a negative node count", unavailable, edit{"nodes/total", -1})
	add("a negative ready count", unavailable, edit{"nodes/ready", -1})
	add("a null nodes", unavailable, edit{"nodes", nil})
	add("a null readyz", unavailable, edit{"readyz", nil})
	add("more ready than total", unavailable, edit{"nodes/total", 1}, edit{"nodes/ready", 2})
	add("no nodes.ready", unavailable, edit{"nodes/ready", absent{}})
	add("no readyz.ok", unavailable, edit{"readyz/ok", absent{}})
	add("a zero valid_for", unavailable, edit{"valid_for", 0})
	add("a fractional valid_for", unavailable, edit{"valid_for", 1.5})
	add("a short declaration", unavailable, edit{"declaration", "sha256:zz"})
	// The duplicate repeats the base's own value, so only a reader that refuses
	// a repeated name can catch it: one that kept the last would read a sound
	// document.
	cases["a duplicate observed"] = struct {
		body []byte
		code string
	}{withMember(t, mutated(t), "observed", "true"), unavailable}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			doc, err := scrydoc.Decode(tc.body)
			if doc != nil {
				t.Errorf("a document came back: %+v", doc)
			}
			wantUnavailable(t, err, tc.code)
		})
	}

	for name, body := range map[string]string{
		"empty":           ``,
		"not JSON":        `{`,
		"a null document": `null`,
		"an array":        `[]`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := scrydoc.Decode([]byte(body))
			wantUnavailable(t, err, reasons.SourceUnavailable)
		})
	}
}

// TestDecodeCaseAndDuplicates: member names match exactly and once, held on a
// complete document so a refusal is the duplicate and not a missing field. A
// member that is not ours is ignored, never read as the member it resembles.
func TestDecodeCaseAndDuplicates(t *testing.T) {
	base := mutated(t, edit{"observed", false}, edit{"severity", absent{}})
	doc, err := scrydoc.Decode(base)
	if err != nil || doc.Observed {
		t.Fatalf("the base does not decode: %v", err)
	}
	if _, err := scrydoc.Decode(withMember(t, base, "observed", "false")); err == nil {
		t.Error("a duplicate observed was accepted")
	} else {
		wantUnavailable(t, err, reasons.SourceUnavailable)
	}

	got, err := scrydoc.Decode(withMember(t, base, "OBSERVED", "true"))
	if err != nil {
		t.Fatalf("a member that is not ours was refused: %v", err)
	}
	if got.Observed {
		t.Error("OBSERVED was read as observed")
	}
}

// TestDecodeAcceptsWhatTheContractAllows: the optional members may be left out
// or null, and a member Vigil does not read is ignored.
func TestDecodeAcceptsWhatTheContractAllows(t *testing.T) {
	cases := map[string][]byte{
		"a null declaration": mutated(t, edit{"declaration", nil}),
		"no declaration":     mutated(t, edit{"declaration", absent{}}),
		"a valid declaration": mutated(t,
			edit{"declaration", "sha256:" + strings.Repeat("a", 64)}),
		"no valid_for":                mutated(t, edit{"valid_for", absent{}}),
		"valid_for 1":                 mutated(t, edit{"valid_for", 1}),
		"ready equal to total":        mutated(t, edit{"nodes/total", 2}, edit{"nodes/ready", 2}),
		"no nodes or readyz":          mutated(t, edit{"nodes", absent{}}, edit{"readyz", absent{}}),
		"an unknown top-level member": mutated(t, edit{"wait", map[string]any{"outcome": "ready", "polls": 1, "elapsed_ms": 5}}),
		"an unknown cluster member":   mutated(t, edit{"cluster/region", "west"}),
		"an unknown node member":      mutated(t, edit{"nodes/items/0/zone", "a"}),
		"an error while observed":     mutated(t, edit{"error", map[string]any{"code": "internal", "message": "x"}}),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			doc, err := scrydoc.Decode(body)
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if doc == nil {
				t.Fatal("no document came back")
			}
		})
	}
}

// TestNoNodeOrServerStringReachesTheBlock: the members Vigil does not read are
// ignored where they stand, so nothing a node or a server says can be echoed.
func TestNoNodeOrServerStringReachesTheBlock(t *testing.T) {
	// Each marker is written into a member Vigil does not read, so the check
	// can only fail if one of them reaches the block.
	leaks := []string{
		"zz-server-version", "zz-node-name", "zz-node-reason", "zz-check-name",
		"zz-check-message", "zz-error-message", "zz-unknown-member", "zz-apiserver",
	}
	body := mutated(t,
		edit{"server/version", leaks[0]},
		edit{"nodes/items/0/name", leaks[1]},
		edit{"nodes/items/0/reason", leaks[2]},
		edit{"readyz/checks/0/name", leaks[3]},
		edit{"readyz/checks/0/message", leaks[4]},
		edit{"error", map[string]any{"code": "internal", "message": leaks[5]}},
		edit{"invented", leaks[6]},
		edit{"apiserver/result", "unknown"},
		edit{"apiserver/livez", leaks[7]},
	)
	doc, err := scrydoc.Decode(body)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	out := canonical(t, scrydoc.Project(doc))
	for _, leak := range leaks {
		if bytes.Contains(out, []byte(leak)) {
			t.Errorf("%q reached the block: %s", leak, out)
		}
	}
}

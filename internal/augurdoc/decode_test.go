package augurdoc_test

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/augurdoc"
	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/reasons"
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

// mutated is the base verdict with the edits applied, as bytes.
func mutated(tb testing.TB, edits ...edit) []byte {
	tb.Helper()
	var doc any
	if err := json.Unmarshal(readFile(tb, filepath.Join(casesDir(tb), "two-replicas-split", "verdict.json")), &doc); err != nil {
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
	var gone *augurdoc.UnavailableError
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

// TestDecodeVendoredCases: every vendored verdict decodes, and the fields Vigil
// takes are the ones the document carries.
func TestDecodeVendoredCases(t *testing.T) {
	for _, name := range caseNames(t) {
		doc := decodeCase(t, name)
		if doc.GeneratedAt.IsZero() || doc.GeneratedAt.Location() != time.UTC {
			t.Errorf("%s: generated_at = %v, want a UTC instant", name, doc.GeneratedAt)
		}
		if !slices.Contains(exitcode.Severities, doc.Overall) {
			t.Errorf("%s: overall = %q", name, doc.Overall)
		}
		if doc.Reasons == nil || doc.Alerts == nil || doc.Sources == nil {
			t.Errorf("%s: a list is nil and would be written as null", name)
		}
		if len(doc.PolicySHA256) != 64 {
			t.Errorf("%s: policy_sha256 = %q", name, doc.PolicySHA256)
		}
	}
}

// TestDecodeTarget: the optional alert target is read as published, and absent
// is empty.
func TestDecodeTarget(t *testing.T) {
	multi := decodeCase(t, "multi-target")
	if len(multi.Alerts) != 3 {
		t.Fatalf("multi-target: %d alerts, want three", len(multi.Alerts))
	}
	if multi.Alerts[0].Target != "/Volumes/Image" || multi.Alerts[1].Target != "/Volumes/Media" {
		t.Errorf("multi-target: targets %q/%q", multi.Alerts[0].Target, multi.Alerts[1].Target)
	}
	if multi.Alerts[2].Target != "" {
		t.Errorf("multi-target: the heartbeat carries target %q", multi.Alerts[2].Target)
	}
	unmapped := decodeCase(t, "unmapped-target")
	if len(unmapped.Alerts) == 0 || unmapped.Alerts[0].Target != "unmapped" {
		t.Errorf("unmapped-target: alerts %+v", unmapped.Alerts)
	}
}

// TestDecodeTargetSpaces: a target is trimmed and holds no run of two spaces.
// The decoder refuses a leading, trailing or repeated space.
func TestDecodeTargetSpaces(t *testing.T) {
	for _, value := range []string{" lead", "trail ", "double  space"} {
		t.Run(strconv.Quote(value), func(t *testing.T) {
			_, err := augurdoc.Decode(mutated(t, edit{"alerts/0/target", value}))
			wantUnavailable(t, err, reasons.SourceUnavailable)
		})
	}
}

// TestDecodeHeader: the testimony header is read as published, absent as nil.
func TestDecodeHeader(t *testing.T) {
	blind := decodeCase(t, "blind-unreachable")
	if blind.Observed == nil || *blind.Observed {
		t.Errorf("blind-unreachable: observed = %v, want false", blind.Observed)
	}
	if blind.ValidFor == nil || *blind.ValidFor != 60 {
		t.Errorf("blind-unreachable: valid_for = %v, want 60", blind.ValidFor)
	}
	if blind.Declaration != nil {
		t.Errorf("blind-unreachable: declaration = %v, want nil for a published null", blind.Declaration)
	}
	if blind.Watchdog.Seen || blind.Watchdog.LastSeen != nil {
		t.Errorf("blind-unreachable: watchdog = %+v, want unseen", blind.Watchdog)
	}
	if len(blind.Sources) != 1 || blind.Sources[0].ID != "alertmanager" ||
		blind.Sources[0].State != "unreachable" || blind.Sources[0].LastOK == nil || blind.Sources[0].Count != 0 {
		t.Errorf("blind-unreachable: sources = %+v", blind.Sources)
	}
	if len(blind.Alerts) != 0 {
		t.Errorf("blind-unreachable: %d alerts, want none", len(blind.Alerts))
	}

	green := decodeCase(t, "green-watchdog-only")
	if green.Observed == nil || !*green.Observed {
		t.Errorf("green-watchdog-only: observed = %v, want true", green.Observed)
	}
	if !green.Watchdog.Seen || green.Watchdog.LastSeen == nil {
		t.Errorf("green-watchdog-only: watchdog = %+v, want seen", green.Watchdog)
	}
	if len(green.Alerts) != 1 {
		t.Fatalf("green-watchdog-only: %d alerts, want one", len(green.Alerts))
	}
	alert := green.Alerts[0]
	if alert.Name != "Watchdog" || alert.Severity != exitcode.SeverityGreen || !alert.Expected || alert.Status != "active" {
		t.Errorf("green-watchdog-only: alert = %+v", alert)
	}
	if len(alert.Reasons) != 1 || alert.Reasons[0] != "heartbeat" || alert.RuleID != nil {
		t.Errorf("green-watchdog-only: reasons = %v, rule_id = %v", alert.Reasons, alert.RuleID)
	}
}

// TestDecodeRefusals: an unknown major is schema_major; everything the vendored
// schema refuses, and every document that is not JSON at all, is
// source_unavailable.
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
	add("an unknown major", reasons.SchemaMajor, edit{"apiVersion", "augur.verdict/v1"})
	add("a newer minor of the major", reasons.SchemaMajor, edit{"apiVersion", "augur.verdict/v0rc1"})
	add("no apiVersion", unavailable, edit{"apiVersion", absent{}})
	add("a malformed apiVersion", unavailable, edit{"apiVersion", "augur.verdict"})
	add("no overall", unavailable, edit{"overall", absent{}})
	add("an unknown overall", unavailable, edit{"overall", "BLUE"})
	add("a null overall", unavailable, edit{"overall", nil})
	add("a target that is null", unavailable, edit{"alerts/0/target", nil})
	add("a target that is a number", unavailable, edit{"alerts/0/target", 7})
	add("a target that is an object", unavailable, edit{"alerts/0/target", map[string]any{"x": "y"}})
	add("a target with a character outside the bound", unavailable, edit{"alerts/0/target", "vol?1"})
	add("a target longer than the bound", unavailable, edit{"alerts/0/target", strings.Repeat("a", 65)})
	add("an offset generated_at", unavailable, edit{"generated_at", "2026-01-15T12:00:00+01:00"})
	add("a date-only generated_at", unavailable, edit{"generated_at", "2026-01-15"})
	add("no generated_at", unavailable, edit{"generated_at", absent{}})
	add("an unknown time_source", unavailable, edit{"time_source", "clock"})
	add("no time_source", unavailable, edit{"time_source", absent{}})
	add("a short policy_sha256", unavailable, edit{"policy_sha256", "abc"})
	add("an upper-case policy_sha256", unavailable, edit{"policy_sha256", strings.Repeat("A", 64)})
	add("no policy_sha256", unavailable, edit{"policy_sha256", absent{}})
	add("an unknown reason code", unavailable, edit{"reasons", []any{"not_a_code"}})
	add("a repeated reason code", unavailable, edit{"reasons", []any{"heartbeat", "heartbeat"}})
	add("no reasons", unavailable, edit{"reasons", absent{}})
	add("no watchdog", unavailable, edit{"watchdog", absent{}})
	add("no watchdog.seen", unavailable, edit{"watchdog/seen", absent{}})
	add("no watchdog.last_seen", unavailable, edit{"watchdog/last_seen", absent{}})
	add("a null watchdog.deadman_since", unavailable, edit{"watchdog/deadman_since", nil})
	add("an offset watchdog.deadman_since", unavailable, edit{"watchdog/deadman_since", "2026-01-15T12:00:00+01:00"})
	add("no sources", unavailable, edit{"sources", absent{}})
	add("an empty source id", unavailable, edit{"sources/0/id", ""})
	add("an unknown source state", unavailable, edit{"sources/0/state", "down"})
	add("a negative alert_count", unavailable, edit{"sources/0/alert_count", -1})
	add("no sources[0].last_ok", unavailable, edit{"sources/0/last_ok", absent{}})
	add("no alerts", unavailable, edit{"alerts", absent{}})
	add("an alert name that is not an identifier", unavailable, edit{"alerts/0/name", "9bad"})
	add("no alert name", unavailable, edit{"alerts/0/name", absent{}})
	add("an upper-case alert host", unavailable, edit{"alerts/0/host", "Core"})
	add("an unknown alert severity", unavailable, edit{"alerts/0/severity", "BLUE"})
	add("no alert source_severity", unavailable, edit{"alerts/0/source_severity", absent{}})
	add("a long alert source_severity", unavailable, edit{"alerts/0/source_severity", "Critical"})
	add("no alert expected", unavailable, edit{"alerts/0/expected", absent{}})
	add("an unknown alert status", unavailable, edit{"alerts/0/status", "firing"})
	add("no alert starts_at", unavailable, edit{"alerts/0/starts_at", absent{}})
	add("a date-only alert starts_at", unavailable, edit{"alerts/0/starts_at", "2026-01-15"})
	add("no alert replicas", unavailable, edit{"alerts/0/replicas", absent{}})
	add("a replica that is not a slug", unavailable, edit{"alerts/0/replicas", []any{"R1"}})
	add("a repeated replica", unavailable, edit{"alerts/0/replicas", []any{"r1", "r1"}})
	add("no alert rule_id", unavailable, edit{"alerts/0/rule_id", absent{}})
	add("a rule_id that is not a rule id", unavailable, edit{"alerts/0/rule_id", "Node-Exporter"})
	add("no alert reasons", unavailable, edit{"alerts/0/reasons", absent{}})
	add("an unknown alert reason", unavailable, edit{"alerts/0/reasons", []any{"not_a_code"}})
	add("a null observed", unavailable, edit{"observed", nil})
	add("an observed that is not a boolean", unavailable, edit{"observed", "yes"})
	add("a zero valid_for", unavailable, edit{"valid_for", 0})
	add("a fractional valid_for", unavailable, edit{"valid_for", 1.5})
	add("a short declaration", unavailable, edit{"declaration", "sha256:zz"})
	add("a declaration that is not a string", unavailable, edit{"declaration", 5})
	add("an impossible generated_at", unavailable, edit{"generated_at", "2026-13-45T99:99:99Z"})
	add("an impossible alert starts_at", unavailable, edit{"alerts/0/starts_at", "2026-02-30T00:00:00Z"})
	add("a last_seen that is not a string", unavailable, edit{"watchdog/last_seen", 5})
	add("a last_ok that is not a string", unavailable, edit{"sources/0/last_ok", 5})
	add("a deadman_since that is not a string", unavailable, edit{"watchdog/deadman_since", 5})

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			doc, err := augurdoc.Decode(tc.body)
			if doc != nil {
				t.Errorf("a document came back: %+v", doc)
			}
			wantUnavailable(t, err, tc.code)
		})
	}

	for name, body := range map[string]string{
		"empty":              ``,
		"not JSON":           `{`,
		"a null document":    `null`,
		"an array":           `[]`,
		"a duplicate member": string(withMember(t, mutated(t), "overall", `"GREEN"`)),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := augurdoc.Decode([]byte(body))
			wantUnavailable(t, err, reasons.SourceUnavailable)
		})
	}
}

// TestDecodeCaseAndDuplicates: member names match exactly and once, held on a
// complete document so a refusal is the duplicate and not a missing field. A
// member that is not ours is ignored, never read as the member it resembles.
func TestDecodeCaseAndDuplicates(t *testing.T) {
	base := mutated(t, edit{"overall", "RED"})
	doc, err := augurdoc.Decode(base)
	if err != nil || doc.Overall != "RED" {
		t.Fatalf("the base does not decode: %v", err)
	}

	if _, err := augurdoc.Decode(withMember(t, base, "overall", `"GREEN"`)); err == nil {
		t.Error("a duplicate overall was accepted")
	} else {
		wantUnavailable(t, err, reasons.SourceUnavailable)
	}

	got, err := augurdoc.Decode(withMember(t, base, "OVERALL", `"GREEN"`))
	if err != nil {
		t.Fatalf("a member that is not ours was refused: %v", err)
	}
	if got.Overall != "RED" {
		t.Errorf("overall = %q, want RED: an unknown member was read as ours", got.Overall)
	}
}

// TestDecodeAcceptsWhatTheContractAllows: the optional members may be left out
// or null, and a member the contract does not name is ignored. v0 changes
// additively, so refusing an unknown member would break a document that is
// still v0.
func TestDecodeAcceptsWhatTheContractAllows(t *testing.T) {
	cases := map[string][]byte{
		"a null declaration": mutated(t, edit{"declaration", nil}),
		"no declaration":     mutated(t, edit{"declaration", absent{}}),
		"a valid declaration": mutated(t,
			edit{"declaration", "sha256:" + strings.Repeat("a", 64)}),
		"no observed":                 mutated(t, edit{"observed", absent{}}),
		"observed false":              mutated(t, edit{"observed", false}),
		"no valid_for":                mutated(t, edit{"valid_for", absent{}}),
		"valid_for 1":                 mutated(t, edit{"valid_for", 1}),
		"no sources list":             mutated(t, edit{"sources", []any{}}),
		"no alerts list":              mutated(t, edit{"alerts", []any{}}),
		"an unknown top-level member": mutated(t, edit{"confidence", 0.9}),
		"an unknown watchdog member":  mutated(t, edit{"watchdog/reason", "late"}),
		"an unknown source member":    mutated(t, edit{"sources/0/url", "http://example.invalid"}),
		"an unknown alert member":     mutated(t, edit{"alerts/0/labels", map[string]any{"job": "node"}}),
		"a deadman_since":             mutated(t, edit{"watchdog/deadman_since", "2026-01-15T11:59:00Z"}),
		"a source last_ok":            mutated(t, edit{"sources/0/last_ok", "2026-01-15T11:00:00Z"}),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			doc, err := augurdoc.Decode(body)
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if doc == nil {
				t.Fatal("no document came back")
			}
		})
	}

	doc, err := augurdoc.Decode(mutated(t, edit{"declaration", "sha256:" + strings.Repeat("a", 64)}))
	if err != nil || doc.Declaration == nil {
		t.Fatalf("declaration = %v, %v; want the published digest", doc, err)
	}
	if got := decodeCase(t, "blind-unreachable"); got.ValidFor == nil || *got.ValidFor != 60 {
		t.Errorf("valid_for = %v, want 60", got.ValidFor)
	}
}

// TestDecodeIgnoresOrderAndSpacing: the same members in another order, with
// whitespace, decode the same document.
func TestDecodeIgnoresOrderAndSpacing(t *testing.T) {
	body := mutated(t)
	var compact any
	if err := json.Unmarshal(body, &compact); err != nil {
		t.Fatalf("decode: %v", err)
	}
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetIndent("   ", "\t")
	if err := enc.Encode(compact); err != nil {
		t.Fatalf("encode: %v", err)
	}
	reordered, err := augurdoc.Decode([]byte(buf.String()))
	if err != nil {
		t.Fatalf("refused: %v", err)
	}
	plain, err := augurdoc.Decode(body)
	if err != nil {
		t.Fatalf("refused: %v", err)
	}
	if !plain.GeneratedAt.Equal(reordered.GeneratedAt) || plain.Overall != reordered.Overall ||
		len(plain.Alerts) != len(reordered.Alerts) {
		t.Errorf("the two encodings decode differently: %+v %+v", plain, reordered)
	}
}

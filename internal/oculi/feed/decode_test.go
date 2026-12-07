package feed

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/signals"
)

const root = "../../.."

func readJSON(t *testing.T, path string) any {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return v
}

// summarySchema compiles the published schema with the block schema it refers
// to.
func summarySchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	c := jsonschema.NewCompiler()
	var want string
	for _, name := range []string{"vigil.summary.v0.schema.json", "augur.vigil-block.v0.schema.json"} {
		doc := readJSON(t, filepath.Join(root, "schema", name))
		id := fmt.Sprint(object(t, doc)["$id"])
		if err := c.AddResource(id, doc); err != nil {
			t.Fatal(err)
		}
		if want == "" {
			want = id
		}
	}
	sch, err := c.Compile(want)
	if err != nil {
		t.Fatal(err)
	}
	return sch
}

// object and array assert the shape of a decoded JSON value.
func object(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%v is not an object", v)
	}
	return m
}

func array(t *testing.T, v any) []any {
	t.Helper()
	a, ok := v.([]any)
	if !ok {
		t.Fatalf("%v is not an array", v)
	}
	return a
}

func maximalDocument(t *testing.T) map[string]any {
	t.Helper()
	return object(t, readJSON(t, filepath.Join("testdata", "maximal.json")))
}

func encode(t *testing.T, v any) []byte {
	t.Helper()
	body, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// objects lists every object in v, v included.
func objects(v any) []map[string]any {
	var out []map[string]any
	switch x := v.(type) {
	case map[string]any:
		out = append(out, x)
		for _, name := range slices.Sorted(maps.Keys(x)) {
			out = append(out, objects(x[name])...)
		}
	case []any:
		for _, item := range x {
			out = append(out, objects(item)...)
		}
	}
	return out
}

func TestEveryFixtureDocumentDecodes(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join(root, "testdata", "summary", "*", "document.json"))
	if err != nil || len(paths) < 15 {
		t.Fatalf("fixtures: %d, %v", len(paths), err)
	}
	for _, path := range paths {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, failure := decodeSummary(body); failure != nil {
			t.Errorf("%s: %v", path, failure)
		}
	}
}

// TestTheTypesHoldEveryPropertyOfTheSchema: the maximal document is valid,
// uses every property name the two schemas declare, and decodes with unknown
// fields refused, so no property lacks a field.
func TestTheTypesHoldEveryPropertyOfTheSchema(t *testing.T) {
	doc := readJSON(t, filepath.Join("testdata", "maximal.json"))
	if err := summarySchema(t).Validate(doc); err != nil {
		t.Fatalf("maximal.json is not valid: %v", err)
	}
	used := map[string]bool{}
	for _, object := range objects(doc) {
		for name := range object {
			used[name] = true
		}
	}
	for _, name := range []string{"vigil.summary.v0.schema.json", "augur.vigil-block.v0.schema.json"} {
		for _, object := range objects(readJSON(t, filepath.Join(root, "schema", name))) {
			properties, ok := object["properties"].(map[string]any)
			if !ok {
				continue
			}
			for property := range properties {
				if !used[property] {
					t.Errorf("%s: maximal.json never uses %q", name, property)
				}
			}
		}
	}
	if _, failure := decodeSummary(encode(t, doc)); failure != nil {
		t.Errorf("decode: %v", failure)
	}
}

// TestAnUnknownFieldIsRefusedInEveryObject plants one member in each object of
// the document in turn. The schema refuses each one and so does the feed.
func TestAnUnknownFieldIsRefusedInEveryObject(t *testing.T) {
	doc := readJSON(t, filepath.Join("testdata", "maximal.json"))
	sch := summarySchema(t)
	all := objects(doc)
	if len(all) < 20 {
		t.Fatalf("only %d objects", len(all))
	}
	for i, object := range all {
		for _, planted := range []string{"planted", "APIVersion"} {
			object[planted] = 1
			if sch.Validate(doc) == nil {
				t.Errorf("object %d: the schema accepts %q", i, planted)
			}
			if _, failure := decodeSummary(encode(t, doc)); failure == nil || failure.Reason != BadDocument {
				t.Errorf("object %d: %q gave %v, want %s", i, planted, failure, BadDocument)
			}
			delete(object, planted)
		}
	}
}

// edit decodes the maximal document after one change.
func edit(t *testing.T, change func(doc map[string]any)) *Failure {
	t.Helper()
	doc := maximalDocument(t)
	change(doc)
	_, failure := decodeSummary(encode(t, doc))
	return failure
}

func first(t *testing.T, doc map[string]any, list string) map[string]any {
	t.Helper()
	return object(t, array(t, doc[list])[0])
}

func cubitHost(t *testing.T, doc map[string]any, i int) map[string]any {
	t.Helper()
	return object(t, array(t, object(t, doc["cubit"])["hosts"])[i])
}

func augurAlert(t *testing.T, doc map[string]any, i int) map[string]any {
	t.Helper()
	return object(t, array(t, object(t, doc["augur"])["alerts"])[i])
}

func TestAnotherAPIVersionIsASchemaMajor(t *testing.T) {
	for name, change := range map[string]func(map[string]any){
		"next major":                 func(d map[string]any) { d["apiVersion"] = "vigil.summary/v1" },
		"next major with new fields": func(d map[string]any) { d["apiVersion"], d["new"] = "vigil.summary/v1", 1 },
		"another document":           func(d map[string]any) { d["apiVersion"] = "vigil.health/v0" },
		"absent":                     func(d map[string]any) { delete(d, "apiVersion") },
		"not a string":               func(d map[string]any) { d["apiVersion"] = 0 },
	} {
		if failure := edit(t, change); failure == nil || failure.Reason != reasons.SchemaMajor {
			t.Errorf("%s: %v, want %s", name, failure, reasons.SchemaMajor)
		}
	}
}

// TestWhatTheSchemaRefusesAndTheScreenWouldReadAsAnAnswer: each change is
// refused by the schema and by the feed.
func TestWhatTheSchemaRefusesAndTheScreenWouldReadAsAnAnswer(t *testing.T) {
	changes := map[string]func(map[string]any){
		"no generated_at":      func(d map[string]any) { delete(d, "generated_at") },
		"generated_at no time": func(d map[string]any) { d["generated_at"] = "today" },
		"no overall":           func(d map[string]any) { delete(d, "overall") },
		"unknown overall":      func(d map[string]any) { d["overall"] = "BLUE" },
		"no verdicts":          func(d map[string]any) { delete(d, "verdicts") },
		"empty verdicts":       func(d map[string]any) { d["verdicts"] = []any{} },
		"null verdicts":        func(d map[string]any) { d["verdicts"] = nil },
		"no hosts":             func(d map[string]any) { delete(d, "hosts") },
		"null hosts":           func(d map[string]any) { d["hosts"] = nil },
		"no sources":           func(d map[string]any) { delete(d, "sources") },
		"null sources":         func(d map[string]any) { d["sources"] = nil },
		"verdict state":        func(d map[string]any) { first(t, d, "verdicts")["state"] = "fine" },
		"verdict severity":     func(d map[string]any) { first(t, d, "verdicts")["severity"] = "BLUE" },
		"ok with no severity":  func(d map[string]any) { first(t, d, "verdicts")["severity"] = nil },
		"unavailable with one": func(d map[string]any) { first(t, d, "verdicts")["state"] = "unavailable" },
		"host severity":        func(d map[string]any) { first(t, d, "hosts")["severity"] = "BLUE" },
		"null host":            func(d map[string]any) { d["hosts"] = []any{nil} },
		"source state":         func(d map[string]any) { first(t, d, "sources")["state"] = "fine" },
		"observed with no disk": func(d map[string]any) {
			delete(cubitHost(t, d, 1), "disk")
		},
		"unobserved with a disk":   func(d map[string]any) { cubitHost(t, d, 0)["disk"] = cubitHost(t, d, 1)["disk"] },
		"a number where text goes": func(d map[string]any) { first(t, d, "hosts")["id"] = 7 },
	}
	sch := summarySchema(t)
	for name, change := range changes {
		if failure := edit(t, change); failure == nil || failure.Reason != BadDocument {
			t.Errorf("%s: %v, want %s", name, failure, BadDocument)
		}
		doc := maximalDocument(t)
		change(doc)
		if sch.Validate(doc) == nil {
			t.Errorf("%s: the schema accepts it", name)
		}
	}
}

// TestTargetSpacesNeverReachTheScreen: the alert panel shows a target beside
// the name, so a leading, trailing or repeated space is refused.
func TestTargetSpacesNeverReachTheScreen(t *testing.T) {
	for _, value := range []string{" lead", "trail ", "double  space"} {
		t.Run(fmt.Sprintf("%q", value), func(t *testing.T) {
			failure := edit(t, func(d map[string]any) { augurAlert(t, d, 0)["target"] = value })
			if failure == nil || failure.Reason != BadDocument {
				t.Errorf("%q: %v, want %s", value, failure, BadDocument)
			}
		})
	}
}

// TestControlCharactersNeverReachTheScreen: no string the feed holds can carry
// a terminal sequence.
func TestControlCharactersNeverReachTheScreen(t *testing.T) {
	for _, bad := range []string{"\x1b[2J", "a\x07", "a\nb", "a\u007f", "a\u0085", "a\u009b", "a" + string(rune(0x2028)), "a" + string(rune(0x2029))} {
		if failure := edit(t, func(d map[string]any) { first(t, d, "hosts")["id"] = bad }); failure == nil || failure.Reason != BadDocument {
			t.Errorf("summary %q: %v", bad, failure)
		}
		list := []any{map[string]any{"apiVersion": "vigil.signal/v0", "source": "deploy", "kind": "k", "severity": "info", "note": bad}}
		if _, failure := decodeSignals(encode(t, list)); failure == nil || failure.Reason != SignalsDecode {
			t.Errorf("signal %q: %v", bad, failure)
		}
	}
	if failure := edit(t, func(d map[string]any) { first(t, d, "hosts")["id"] = "café ~" }); failure != nil {
		t.Errorf("printable text refused: %v", failure)
	}
}

// eachString calls visit for every string value under v, with a way to put
// another in its place.
func eachString(v any, visit func(old string, set func(string))) {
	switch x := v.(type) {
	case map[string]any:
		for _, name := range slices.Sorted(maps.Keys(x)) {
			if old, ok := x[name].(string); ok {
				visit(old, func(s string) { x[name] = s })
				continue
			}
			eachString(x[name], visit)
		}
	case []any:
		for i, item := range x {
			if old, ok := item.(string); ok {
				visit(old, func(s string) { x[i] = s })
				continue
			}
			eachString(item, visit)
		}
	}
}

// formats are every character of the three ranges of invisible marks and
// direction controls, then the byte order mark, a soft hyphen, a word joiner,
// an Arabic number sign and a language tag.
func formats() []rune {
	var out []rune
	for _, span := range [][2]rune{{0x200B, 0x200F}, {0x202A, 0x202E}, {0x2066, 0x2069}} {
		for r := span[0]; r <= span[1]; r++ {
			out = append(out, r)
		}
	}
	return append(out, 0xFEFF, 0x00AD, 0x2060, 0x0600, 0xE0001)
}

func signalWithNote(t *testing.T, note string) []byte {
	t.Helper()
	return encode(t, []any{map[string]any{
		"apiVersion": "vigil.signal/v0", "source": "deploy", "kind": "k", "severity": "info", "note": note,
	}})
}

// TestFormatCharactersAreReadInASummary: a summary may carry every format
// character and the screen writes each out. A signal note refuses them all, so
// its list is refused rather than shown raw.
func TestFormatCharactersAreReadInASummary(t *testing.T) {
	if len(formats()) != 19 {
		t.Fatalf("%d characters listed", len(formats()))
	}
	for _, r := range formats() {
		sent := "ed" + string(r) + "ge"
		doc := maximalDocument(t)
		first(t, doc, "hosts")["id"] = sent
		if read, failure := decodeSummary(encode(t, doc)); failure != nil || read.Hosts[0].ID != sent {
			t.Errorf("summary %U: %v", r, failure)
		}
		if _, failure := decodeSignals(signalWithNote(t, sent)); failure == nil || failure.Reason != SignalsDecode {
			t.Errorf("signal %U: %v, want %s", r, failure, SignalsDecode)
		}
	}
}

// TestNoStringOfTheSummaryMayHoldAControlCharacter puts one beside every
// string of the document in turn, drawn or not.
func TestNoStringOfTheSummaryMayHoldAControlCharacter(t *testing.T) {
	doc := maximalDocument(t)
	planted := 0
	eachString(doc, func(old string, set func(string)) {
		set(old + string(rune(0x9B)))
		if _, failure := decodeSummary(encode(t, doc)); failure == nil || failure.Reason != BadDocument {
			t.Errorf("in place of %q: %v", old, failure)
		}
		set(old)
		planted++
	})
	if planted < 60 {
		t.Errorf("only %d strings", planted)
	}
	if _, failure := decodeSummary(encode(t, doc)); failure != nil {
		t.Errorf("restored: %v", failure)
	}
}

func TestBodiesThatAreNotOneDocumentAreRefused(t *testing.T) {
	doc := maximal(t)
	for name, body := range map[string]string{
		"two documents":   doc + doc,
		"trailing text":   doc + "x",
		"a repeated name": strings.Replace(doc, "{", `{"overall":"GREEN",`, 1),
		"an array":        "[]",
		"null":            "null",
		"truncated":       doc[:len(doc)/2],
		"bad UTF-8":       strings.Replace(doc, `"edge"`, "\"ed\xffge\"", 1),
	} {
		if _, failure := decodeSummary([]byte(body)); failure == nil || failure.Reason != BadDocument {
			t.Errorf("%s: %v, want %s", name, failure, BadDocument)
		}
	}
}

func signal(id, created string) string {
	return `{"apiVersion":"vigil.signal/v0","id":"` + strings.Repeat(id, 32) + `","source":"deploy","kind":"deploy.start","severity":"info","created_at":"` + created + `","ttl":300}`
}

func listOf(elements ...string) []byte { return []byte("[" + strings.Join(elements, ",") + "]") }

func fixture(t *testing.T, path ...string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(path...))
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// initials is each signal's id, cut to its first digit.
func initials(list []signals.Document) string {
	var b strings.Builder
	for _, s := range list {
		b.WriteString(s.ID[:1])
	}
	return b.String()
}

func TestSignalsAreNewestFirst(t *testing.T) {
	list, failure := decodeSignals(listOf(
		signal("b", "2026-01-15T11:00:02Z"),
		signal("a", "2026-01-15T11:00:01Z"),
		signal("d", "2026-01-15T11:00:03Z"),
		signal("e", "2026-01-15T11:00:03Z"),
		signal("c", "2026-01-15T11:00:02.5Z"),
		`{"apiVersion":"vigil.signal/v0","id":"`+strings.Repeat("f", 32)+`","source":"deploy","kind":"k","severity":"info"}`,
	))
	if failure != nil {
		t.Fatal(failure)
	}
	// Within one second the later element of the ring comes first; one that
	// does not say when comes last.
	if got := initials(list); got != "edcbaf" {
		t.Errorf("order = %q", got)
	}
}

// TestTheRingBoundCapsTheList: the server's ring is whole at its bound and the
// list is refused, never cut, one past it.
func TestTheRingBoundCapsTheList(t *testing.T) {
	elements := make([]string, 0, signals.Capacity+1)
	for range signals.Capacity + 1 {
		elements = append(elements, signal("a", "2026-01-15T11:00:00Z"))
	}
	list, failure := decodeSignals(listOf(elements[:signals.Capacity]...))
	if failure != nil || len(list) != signals.Capacity || signals.Capacity != 256 {
		t.Fatalf("at the bound: %d, %v", len(list), failure)
	}
	list, failure = decodeSignals(listOf(elements...))
	if failure == nil || failure.Reason != SignalsDecode || list != nil {
		t.Errorf("past the bound: %d, %v", len(list), failure)
	}
}

// TestSignalFixtures: the repository's valid signals are accepted as list
// elements, and each invalid one refuses a list that is otherwise good.
func TestSignalFixtures(t *testing.T) {
	good := signal("a", "2026-01-15T11:00:00Z")
	for dir, want := range map[string]struct {
		n       int
		refused bool
	}{"valid": {2, false}, "invalid": {10, true}} {
		paths, err := filepath.Glob(filepath.Join(root, "testdata", "signal", dir, "*.json"))
		if err != nil || len(paths) < want.n {
			t.Fatalf("%s fixtures: %d, %v", dir, len(paths), err)
		}
		for _, path := range paths {
			list, failure := decodeSignals(listOf(good, string(fixture(t, path))))
			if want.refused && (list != nil || failure == nil || failure.Reason != SignalsDecode) {
				t.Errorf("%s: %d held, %v", path, len(list), failure)
			}
			if !want.refused && (failure != nil || len(list) != 2) {
				t.Errorf("%s: %d held, %v", path, len(list), failure)
			}
		}
	}
}

func TestSignalListRefusals(t *testing.T) {
	good := signal("a", "2026-01-15T11:00:01Z")
	with := func(old, replacement string) []byte {
		return listOf(good, strings.Replace(good, old, replacement, 1))
	}
	for name, body := range map[string][]byte{
		"unknown field":       with("{", `{"planted":1,`),
		"another major":       with("signal/v0", "signal/v1"),
		"no apiVersion":       with(`"apiVersion":"vigil.signal/v0",`, ""),
		"no source":           with(`"source":"deploy",`, ""),
		"source shape":        with(`"deploy"`, `"De ploy"`),
		"no kind":             with(`"kind":"deploy.start",`, ""),
		"kind shape":          with("deploy.start", "-start"),
		"severity":            with(`"info"`, `"RED"`),
		"id one short":        with(strings.Repeat("a", 32), strings.Repeat("a", 31)),
		"id empty":            with(strings.Repeat("a", 32), ""),
		"created_at":          with("2026-01-15T11:00:01Z", "yesterday"),
		"created_at offset":   with("2026-01-15T11:00:01Z", "2026-01-15T11:00:01+00:00"),
		"ttl one low":         with("300", "59"),
		"ttl one high":        with("300", "3601"),
		"ttl zero":            with("300", "0"),
		"ttl text":            with("300", `"300"`),
		"note one long":       with("{", `{"note":"`+strings.Repeat("n", signals.MaxNoteBytes+1)+`",`),
		"a repeated name":     with("{", `{"ttl":300,`),
		"null element":        listOf(good, "null"),
		"null":                []byte("null"),
		"an object":           []byte("{}"),
		"empty":               []byte(""),
		"truncated":           listOf(good)[:20],
		"data after the list": append(listOf(good), 'x'),
	} {
		if list, failure := decodeSignals(body); list != nil || failure == nil || failure.Reason != SignalsDecode {
			t.Errorf("%s: %d held, %v", name, len(list), failure)
		}
	}
	for name, body := range map[string][]byte{
		"a notice":      with(`"info"`, `"notice"`),
		"ttl at floor":  with("300", "60"),
		"ttl at top":    with("300", "3600"),
		"note at bound": with("{", `{"note":"`+strings.Repeat("n", signals.MaxNoteBytes)+`",`),
	} {
		if list, failure := decodeSignals(body); failure != nil || len(list) != 2 {
			t.Errorf("%s: %d held, %v", name, len(list), failure)
		}
	}
}

// TestTheListFixtures: the two list fixtures hold what the server writes, an
// empty ring and a ring with entries in the order it stores them. The second is
// indented, and says the same once compacted.
func TestTheListFixtures(t *testing.T) {
	empty, failure := decodeSignals(fixture(t, "testdata", "signals-empty.json"))
	if failure != nil || empty == nil || len(empty) != 0 {
		t.Errorf("empty ring: %v, %v", empty, failure)
	}
	body := fixture(t, "testdata", "signals.json")
	var docs []signals.Document
	if err := json.Unmarshal(body, &docs); err != nil {
		t.Fatal(err)
	}
	written, err := signals.MarshalList(docs)
	if err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, body); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSuffix(string(written), "\n"); got != compact.String() {
		t.Errorf("signals.json is not what the server writes:\n%s\n%s", got, compact.String())
	}
	list, failure := decodeSignals(body)
	if failure != nil || initials(list) != "4321" {
		t.Fatalf("order %q, %v", initials(list), failure)
	}
	if list[0].Severity != "notice" || list[0].Note != "rolling back" || list[1].Note != "" || list[3].TTL != 3600 {
		t.Errorf("list = %+v", list)
	}
}

// TestARefusedListKeepsTheLastGoodOne: the signals keep their last good list,
// with its age and the reason, and the summary is not touched.
func TestARefusedListKeepsTheLastGoodOne(t *testing.T) {
	s, clk := newStub(t), newClock()
	s.set(signalsPath, http.StatusOK, string(fixture(t, "testdata", "signals.json")))
	f := open(t, options(t, s.srv.URL, clk))
	f.Poll(t.Context())
	at := clk.now()
	s.set(signalsPath, http.StatusOK, string(listOf(signal("a", "2026-01-15T11:00:00Z"), "{}")))
	clk.advance(DefaultInterval)
	f.Poll(t.Context())
	snap := f.Snapshot()
	got := snap.Signals
	if got.Failure == nil || got.Failure.Reason != SignalsDecode {
		t.Errorf("failure = %v", got.Failure)
	}
	if initials(got.Value) != "4321" || !got.At.Equal(at) || got.Age != DefaultInterval {
		t.Errorf("held %q from %v, age %v", initials(got.Value), got.At, got.Age)
	}
	if snap.Summary.Failure != nil || snap.Summary.Age != 0 || snap.Summary.Value == nil || *snap.Summary.Value.Overall != "YELLOW" {
		t.Errorf("summary = %+v", snap.Summary)
	}
}

// TestTheServersSignalListDecodes reads what the server's own store and
// marshaller write.
func TestTheServersSignalListDecodes(t *testing.T) {
	store := signals.NewStore()
	if _, err := store.Accept(signals.PostFields{Source: "deploy", Kind: "deploy.start", Severity: "notice", Note: "café <b>"}, newClock().now()); err != nil {
		t.Fatal(err)
	}
	body, err := signals.MarshalList(store.Live(newClock().now()))
	if err != nil {
		t.Fatal(err)
	}
	list, failure := decodeSignals(body)
	if failure != nil || len(list) != 1 || list[0].Note != "café <b>" || list[0].TTL != 300 {
		t.Errorf("signals = %+v, %v", list, failure)
	}
}

package render_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Hedronite/vigil/internal/gate"
	"github.com/Hedronite/vigil/internal/render"
)

// str is a pointer to a copy, for the nullable fields of a document.
//
//go:fix inline
func str(word string) *string { return new(word) }

// gateDoc is one passing and one failing clause: the two answers a table must
// tell apart at a glance.
func gateDoc() *gate.Document {
	return &gate.Document{
		APIVersion:  gate.Version,
		GeneratedAt: "2026-12-13T20:00:00Z",
		Pass:        false,
		Overall:     new("YELLOW"),
		MaxSeverity: gate.MaxGreen,
		Clauses: []gate.Clause{
			{
				Subject: "host:core", State: gate.StateOK, Severity: new("GREEN"),
				Fresh: true, Pass: true, Reasons: []string{},
			},
			{
				Subject: "authority:augur", State: gate.StateStale, Severity: new("YELLOW"),
				Fresh: false, Pass: false, Reasons: []string{"source_stale"},
			},
		},
	}
}

// TestGateTable: the table is the document, cell for cell. A null severity is a
// dash, and no list prints as null.
func TestGateTable(t *testing.T) {
	var out bytes.Buffer
	if err := render.Gate(&out, gateDoc()); err != nil {
		t.Fatalf("render: %v", err)
	}
	want := "PASS          false\n" +
		"OVERALL       YELLOW\n" +
		"MAX_SEVERITY  green\n" +
		"GENERATED_AT  2026-12-13T20:00:00Z\n" +
		"\n" +
		"SUBJECT          STATE  SEVERITY  FRESH  PASS   REASONS\n" +
		"host:core        ok     GREEN     true   true   -\n" +
		"authority:augur  stale  YELLOW    false  false  source_stale\n"
	if got := out.String(); got != want {
		t.Errorf("table =\n%s\nwant\n%s", got, want)
	}
}

// TestGateTableNullColour: a summary with no colour and a clause with none are
// both a dash, never an invented word.
func TestGateTableNullColour(t *testing.T) {
	doc := gateDoc()
	doc.Overall = nil
	doc.Clauses = []gate.Clause{{
		Subject: "source:scry", State: gate.StateMissing, Severity: nil,
		Fresh: false, Pass: false, Reasons: []string{gate.ReasonSubjectMissing},
	}}
	var out bytes.Buffer
	if err := render.Gate(&out, doc); err != nil {
		t.Fatalf("render: %v", err)
	}
	for _, want := range []string{"OVERALL       -", "source:scry", "missing", "subject_missing"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("table lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "null") {
		t.Errorf("table prints a null:\n%s", out.String())
	}
}

// TestGateReportsWriteErrors: a table that was cut short is an error.
func TestGateReportsWriteErrors(t *testing.T) {
	doc := gateDoc()
	var counted countingWriter
	if err := render.Gate(&counted, doc); err != nil {
		t.Fatalf("render: %v", err)
	}
	for allowed := 0; allowed < counted.writes; allowed++ {
		if err := render.Gate(&failAfter{left: allowed}, doc); err == nil {
			t.Errorf("failing after %d of %d writes was not reported", allowed, counted.writes)
		}
	}
}

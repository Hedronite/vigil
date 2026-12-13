package render

import (
	"io"
	"strconv"

	"github.com/Hedronite/vigil/internal/gate"
)

// Gate renders vigil.gate/v0 as a header block and the clause table. The header
// says whether the gate passed, the summary's own colour, the ceiling that was
// asked for and the document's time. A clause row shows the subject, its state,
// its colour, whether it is current, the answer and the codes behind it.
func Gate(w io.Writer, d *gate.Document) error {
	if err := pairs(w, [][2]string{
		{"PASS", strconv.FormatBool(d.Pass)},
		{"OVERALL", cell(d.Overall)},
		{"MAX_SEVERITY", d.MaxSeverity},
		{"GENERATED_AT", d.GeneratedAt},
	}); err != nil {
		return err
	}
	type c = gate.Clause
	return columns(w, d.Clauses, []column[c]{
		{head: "SUBJECT", value: func(r c) string { return r.Subject }},
		{head: "STATE", value: func(r c) string { return r.State }},
		{head: "SEVERITY", value: func(r c) string { return cell(r.Severity) }},
		{head: "FRESH", value: func(r c) string { return strconv.FormatBool(r.Fresh) }},
		{head: "PASS", value: func(r c) string { return strconv.FormatBool(r.Pass) }},
		{head: "REASONS", value: func(r c) string { return list(r.Reasons) }},
	})
}

// Package summary combines what the authorities published into one
// vigil.summary/v0 document.
//
// It is pure: the clock is an argument and nothing is read, so the same input
// at the same instant gives the same document. It takes each authority's colour
// as published and applies only the caps of docs/semantics.md. It never derives
// a colour from a host, a check, a backend or an informational source.
package summary

import (
	"cmp"
	"encoding/json"
	"runtime/debug"
	"slices"
	"time"

	"github.com/Hedronite/simplex/matrix"

	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/simplexdoc"
)

// Version is the document this package produces.
const Version = "vigil.summary/v0"

// Input is everything a summary is built from. Durations come from the config.
type Input struct {
	// Authorities are the configured ones, in config order. The document needs
	// at least one.
	Authorities []Authority
	// Sources are the rows that are not authorities: backends and informational
	// sources. A scry or cubit row in state ok is also a witness for drift.
	Sources []Source
	// SkewBudget is how far generated_at and received_at may differ.
	SkewBudget time.Duration
	// Declaration is Vigil's own, the reference for drift, or nil.
	Declaration *string
	// VigilDeclChangedAt is when that declaration last changed, or nil when the
	// caller has no memory of it, which opens no grace window.
	VigilDeclChangedAt *time.Time
	// DeclarationGrace is how long after a change drift is only listed.
	DeclarationGrace time.Duration
	// Augur, Cubit and Scry are the data blocks, carried as given. Nothing in
	// them is read.
	Augur, Cubit, Scry json.RawMessage
}

// Document is vigil.summary/v0.
type Document struct {
	APIVersion       string              `json:"apiVersion"`
	GeneratedAt      string              `json:"generated_at"`
	Overall          *string             `json:"overall"`
	Verdicts         []Verdict           `json:"verdicts"`
	Vantage          *simplexdoc.Vantage `json:"vantage,omitempty"`
	Hosts            []simplexdoc.Host   `json:"hosts"`
	Sources          []Source            `json:"sources"`
	Augur            json.RawMessage     `json:"augur,omitempty"`
	Cubit            json.RawMessage     `json:"cubit,omitempty"`
	Scry             json.RawMessage     `json:"scry,omitempty"`
	Matrix           json.RawMessage     `json:"matrix,omitempty"`
	Declaration      *string             `json:"declaration"`
	DeclarationDrift *Drift              `json:"declaration_drift"`
}

// Verdict is one authority's entry. Severity is what it published, or nil when
// it could not be read.
type Verdict struct {
	Source      string   `json:"source"`
	State       string   `json:"state"`
	Severity    *string  `json:"severity"`
	Reasons     []string `json:"reasons"`
	ObservedAt  *string  `json:"observed_at"`
	ReceivedAt  *string  `json:"received_at,omitempty"`
	ValidFor    *int     `json:"valid_for,omitempty"`
	Declaration *string  `json:"declaration,omitempty"`
}

// Source is one row of sources[], where a source's status lives.
type Source struct {
	ID          string  `json:"id"`
	Kind        string  `json:"kind"`
	Host        string  `json:"host,omitempty"` // the Cubit host this row belongs to
	State       string  `json:"state"`
	ObservedAt  *string `json:"observed_at"`
	LastOK      *string `json:"last_ok"`
	DetailCode  *string `json:"detail_code,omitempty"`
	Vantage     string  `json:"vantage,omitempty"`
	ReceivedAt  *string `json:"received_at,omitempty"`
	ValidFor    *int    `json:"valid_for,omitempty"`
	Declaration *string `json:"declaration,omitempty"`
}

// Combine builds the document as of now.
func Combine(in Input, now time.Time) *Document {
	doc := &Document{
		APIVersion:  Version,
		GeneratedAt: stamp(now),
		Verdicts:    make([]Verdict, 0, len(in.Authorities)),
		Hosts:       []simplexdoc.Host{},
		Sources:     make([]Source, 0, len(in.Authorities)+len(in.Sources)),
		Augur:       in.Augur,
		Cubit:       in.Cubit,
		Scry:        in.Scry,
		Declaration: in.Declaration,
	}
	var matrixRows []matrix.Row
	for _, a := range in.Authorities {
		if len(a.Vantages) > 0 {
			verdict, rows, hostRows, hosts := judgeVantages(a, in.SkewBudget, now)
			doc.Verdicts = append(doc.Verdicts, verdict)
			doc.Sources = append(doc.Sources, rows...)
			matrixRows = append(matrixRows, hostRows...)
			doc.placeVantage(a, verdict)
			doc.placeVantages(hosts)
			continue
		}
		verdict, row := judge(a, in.SkewBudget, now)
		doc.Verdicts = append(doc.Verdicts, verdict)
		doc.Sources = append(doc.Sources, row)
		doc.place(a, verdict)
	}
	for _, row := range in.Sources {
		doc.Sources = append(doc.Sources, held(row))
	}
	drift, colouring := compare(in, now, witnesses(doc.Verdicts, doc.Sources))
	doc.DeclarationDrift = drift
	for i := range doc.Verdicts {
		if slices.Contains(colouring, doc.Verdicts[i].Source) {
			doc.Verdicts[i].Reasons = append(doc.Verdicts[i].Reasons, reasons.DeclarationDrift)
		}
	}
	doc.Overall = overall(doc.Verdicts, len(colouring) > 0)
	doc.Matrix = buildMatrix(matrixRows)
	return doc
}

// place carries the vantage and the hosts, which come from Simplex alone and
// only when its document was read.
func (d *Document) place(a Authority, verdict Verdict) {
	if a.ID != simplexdoc.Source || verdict.State == reasons.StateUnavailable {
		return
	}
	if a.Document.Vantage != nil {
		vantage := *a.Document.Vantage
		d.Vantage = &vantage
	}
	for _, h := range a.Document.Hosts {
		h.Reasons = append([]string{}, h.Reasons...)
		d.Hosts = append(d.Hosts, h)
	}
}

// placeVantages carries the merged hosts of a multi-vantage Simplex authority.
func (d *Document) placeVantages(hosts []simplexdoc.Host) {
	d.Hosts = hosts
}

// placeVantage carries the top-level vantage when a per-vantage Simplex
// authority has exactly one readable vantage. More than one has no single
// vantage to name.
func (d *Document) placeVantage(a Authority, verdict Verdict) {
	if len(a.Vantages) != 1 || verdict.State == reasons.StateUnavailable {
		return
	}
	v := a.Vantages[0]
	if v.Document != nil && v.Document.Vantage != nil {
		vantage := *v.Document.Vantage
		d.Vantage = &vantage
	}
}

// simplexModule is the module whose matrix reducer is stamped into matrix{}.
const simplexModule = "github.com/Hedronite/simplex"

// readBuildInfo is replaced in tests so the fallback path can be driven.
var readBuildInfo = debug.ReadBuildInfo

// matrixBlock is the optional matrix{} block: matrix.Reduce's mesh under the
// summary's reducer names, without Simplex's apiVersion member.
type matrixBlock struct {
	Reducer        string           `json:"reducer"`
	ReducerVersion string           `json:"reducer_version"`
	Quorum         int              `json:"quorum"`
	Vantages       []string         `json:"vantages"`
	Hosts          []matrix.Host    `json:"hosts"`
	Findings       []matrix.Finding `json:"findings"`
}

// buildMatrix reduces the fresh vantages' rows and emits the block only when at
// least two vantages are present. Single-vantage summaries stay unchanged.
func buildMatrix(rows []matrix.Row) json.RawMessage {
	mesh := matrix.Reduce(rows, matrix.Policy{})
	if len(mesh.Vantages) < 2 {
		return nil
	}
	block := matrixBlock{
		Reducer:        matrix.APIVersion,
		ReducerVersion: reducerVersion(),
		Quorum:         mesh.Quorum,
		Vantages:       mesh.Vantages,
		Hosts:          mesh.Hosts,
		Findings:       mesh.Findings,
	}
	body, err := json.Marshal(block)
	if err != nil {
		return nil
	}
	return body
}

// reducerVersion is the version of the Simplex module whose matrix reducer
// produced the block, from the build's module list, or unknown when it is not
// recorded.
func reducerVersion() string {
	info, ok := readBuildInfo()
	if !ok || info == nil {
		return "unknown"
	}
	for _, dep := range info.Deps {
		if dep.Path == simplexModule {
			if dep.Replace != nil {
				return versionOrUnknown(dep.Replace.Version)
			}
			return versionOrUnknown(dep.Version)
		}
	}
	return versionOrUnknown(info.Main.Version)
}

func versionOrUnknown(version string) string {
	if version == "" || version == "(devel)" {
		return "unknown"
	}
	return version
}

// judgeVantages judges each configured vantage on its own, merges their hosts,
// and returns the matrix rows of the fresh vantages. One verdict stands for the
// authority: the worst published severity, stale when any vantage is stale or
// missing, unavailable only when none is readable.
func judgeVantages(a Authority, skewBudget time.Duration, now time.Time) (Verdict, []Source, []matrix.Row, []simplexdoc.Host) {
	ordered := append([]Vantage{}, a.Vantages...)
	slices.SortFunc(ordered, func(x, y Vantage) int { return cmp.Compare(x.Slug, y.Slug) })
	verdicts := make([]Verdict, 0, len(ordered))
	rows := make([]Source, 0, len(ordered))
	freshRows := make([]matrix.Row, 0)
	merged := map[string]simplexdoc.Host{}
	for _, v := range ordered {
		local := Authority{ID: a.ID, StaleAfter: vantageStaleAfter(v, a.StaleAfter), Document: v.Document, DetailCode: v.DetailCode}
		verdict, row := judge(local, skewBudget, now)
		row.Vantage = v.Slug
		verdicts = append(verdicts, verdict)
		rows = append(rows, row)
		if !local.Document.usable() {
			continue
		}
		mergeVantageHosts(merged, local.Document.Hosts)
		if row.State == reasons.StateOK {
			freshRows = append(freshRows, vantageRows(v.Slug, local.Document.Hosts)...)
		}
	}
	return aggregateVerdict(a.ID, verdicts), rows, freshRows, sortedHosts(merged)
}

func vantageStaleAfter(v Vantage, fallback time.Duration) time.Duration {
	if v.StaleAfter > 0 {
		return v.StaleAfter
	}
	return fallback
}

// vantageRows turns one fresh vantage's host verdicts into matrix rows. Up is
// GREEN, down is RED and anything else is unknown; the reducer defaults the
// empty fabric to mesh.
func vantageRows(slug string, hosts []simplexdoc.Host) []matrix.Row {
	rows := make([]matrix.Row, 0, len(hosts))
	for _, h := range hosts {
		rows = append(rows, matrix.Row{Vantage: slug, Host: h.ID, Result: vantageResult(h.Severity)})
	}
	return rows
}

func vantageResult(severity string) string {
	switch severity {
	case exitcode.SeverityGreen:
		return matrix.ResultUp
	case exitcode.SeverityRed:
		return matrix.ResultDown
	default:
		return matrix.ResultUnknown
	}
}

// aggregateVerdict is the one verdict for a multi-vantage authority. Its
// severity is the worst published one; the document that supplied it supplies
// the observed, received and header fields. Reasons are deduplicated in
// vantage order, with source_unavailable for a missing vantage.
func aggregateVerdict(source string, verdicts []Verdict) Verdict {
	out := Verdict{Source: source, State: reasons.StateOK, Reasons: []string{}}
	worst := -1
	readable := false
	for _, v := range verdicts {
		if v.Severity == nil {
			out.State = reasons.StateStale
			addReason(&out.Reasons, reasons.SourceUnavailable)
			continue
		}
		readable = true
		if rank := severityRank[*v.Severity]; rank > worst {
			worst = rank
			out.Severity = clonePtr(v.Severity)
			out.ObservedAt = clonePtr(v.ObservedAt)
			out.ReceivedAt = clonePtr(v.ReceivedAt)
			out.ValidFor = clonePtr(v.ValidFor)
			out.Declaration = clonePtr(v.Declaration)
		}
		for _, reason := range v.Reasons {
			addReason(&out.Reasons, reason)
		}
		if v.State != reasons.StateOK {
			out.State = reasons.StateStale
		}
	}
	if !readable {
		return Verdict{Source: source, State: reasons.StateUnavailable, Reasons: []string{reasons.AuthorityUnavailable}}
	}
	return out
}

func addReason(list *[]string, code string) {
	if !slices.Contains(*list, code) {
		*list = append(*list, code)
	}
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// mergeVantageHosts folds one readable document's hosts into the merged map:
// the worst severity wins and reasons are unioned in first-seen order.
func mergeVantageHosts(merged map[string]simplexdoc.Host, hosts []simplexdoc.Host) {
	for _, h := range hosts {
		cur, seen := merged[h.ID]
		if !seen {
			cur = simplexdoc.Host{ID: h.ID, Severity: h.Severity, Reasons: []string{}, Source: simplexdoc.Source}
		}
		if !seen || worseSeverity[[2]string{h.Severity, cur.Severity}] {
			cur.Severity = h.Severity
		}
		for _, reason := range h.Reasons {
			if !slices.Contains(cur.Reasons, reason) {
				cur.Reasons = append(cur.Reasons, reason)
			}
		}
		merged[h.ID] = cur
	}
}

// worseSeverity says whether the first severity outranks the second. Pairs it
// does not name, equal severities included, are false.
var worseSeverity = map[[2]string]bool{
	{exitcode.SeverityYellow, exitcode.SeverityGreen}: true,
	{exitcode.SeverityRed, exitcode.SeverityGreen}:    true,
	{exitcode.SeverityRed, exitcode.SeverityYellow}:   true,
}

func sortedHosts(merged map[string]simplexdoc.Host) []simplexdoc.Host {
	out := make([]simplexdoc.Host, 0, len(merged))
	for _, h := range merged {
		out = append(out, h)
	}
	slices.SortFunc(out, func(a, b simplexdoc.Host) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// held holds a row handed in to the schema's rule: an ok row names no detail
// code and an unavailable one always does.
func held(row Source) Source {
	switch row.State {
	case reasons.StateOK:
		row.DetailCode = nil
	case reasons.StateUnavailable:
		if row.DetailCode == nil || *row.DetailCode == "" {
			code := reasons.SourceUnavailable
			row.DetailCode = &code
		}
	}
	return row
}

var severityRank = map[string]int{
	exitcode.SeverityGreen:  0,
	exitcode.SeverityYellow: 1,
	exitcode.SeverityRed:    2,
}

// overall is the worst readable verdict after the caps: a stale one counts as
// at least YELLOW, and so does the whole while an authority is missing or has
// drifted past the grace window. With nothing readable there is no colour.
func overall(verdicts []Verdict, drifted bool) *string {
	floor := severityRank[exitcode.SeverityYellow]
	worst, capped := -1, drifted
	for _, v := range verdicts {
		if v.Severity == nil {
			capped = true
			continue
		}
		rank := severityRank[*v.Severity]
		if v.State == reasons.StateStale {
			rank = max(rank, floor)
		}
		worst = max(worst, rank)
	}
	if worst < 0 {
		return nil
	}
	if capped {
		worst = max(worst, floor)
	}
	colour := exitcode.Severities[worst]
	return &colour
}

// ExitCode is the verdict code of a document: 0, 1 or 2 for its colour and 4
// when there is none. A value that is not a severity is an internal error, never
// a verdict.
func ExitCode(doc *Document) int {
	if doc.Overall == nil {
		return exitcode.Unavailable
	}
	code, known := exitcode.FromSeverity(*doc.Overall)
	if !known {
		return exitcode.Internal
	}
	return code
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

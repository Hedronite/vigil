// Package gate decides whether the subjects a caller needs are fit and fresh.
//
// It is pure and stdlib-only: the summary is an argument and the clock is an
// argument, so the same summary at the same instant gives the same document.
// It reads what the summary already says and derives nothing of its own: a
// subject the summary does not name is "missing" and fails; a subject whose
// colour is worse than the gate's ceiling, or whose source is stale while
// freshness is required, fails with the reason that coloured it. The gate never
// edits the summary and never contacts anything.
package gate

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/scrydoc"
	"github.com/Hedronite/vigil/internal/simplexdoc"
	"github.com/Hedronite/vigil/internal/summary"
)

// Version is the document this package produces.
const Version = "vigil.gate/v0"

// The subject kinds a --needs value names.
const (
	KindHost      = "host"
	KindCluster   = "cluster"
	KindAuthority = "authority"
	KindSource    = "source"
)

// Kinds lists the subject kinds the gate reads.
var Kinds = []string{KindHost, KindCluster, KindAuthority, KindSource}

// The states a clause reports: whether the subject was found, and whether what
// the summary says about it is current.
const (
	StateOK          = "ok"
	StateMissing     = "missing"
	StateStale       = "stale"
	StateUnavailable = "unavailable"
	StateUnobserved  = "unobserved"
)

// States lists the clause states the document admits.
var States = []string{StateOK, StateMissing, StateStale, StateUnavailable, StateUnobserved}

// The colour ceilings --max-severity may name, worst accepted.
const (
	MaxGreen  = "green"
	MaxYellow = "yellow"
)

// MaxSeverities lists the ceilings the document admits.
var MaxSeverities = []string{MaxGreen, MaxYellow}

// ReasonSubjectMissing is the gate's own code for a subject the summary does
// not name. Every other code a clause carries is the summary's own.
const ReasonSubjectMissing = "subject_missing"

// Bounds the schema carries too.
const (
	// MaxClauses is the most subjects one gate may ask about.
	MaxClauses = 64
	// MaxReasons is the most reason codes one clause may carry.
	MaxReasons = 64
)

// A subject's name is a slug, and a cluster's is a Scry alias, which may start
// with a digit. The shapes are the ones the summary schema pins.
var (
	slugPattern  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	aliasPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
)

// The text a refused spec gets. A spec holds whatever the caller typed, a URL
// included, so none of it is repeated: every message is fixed.
var (
	errNoSubject   = errors.New("a subject is required")
	errSpecShape   = errors.New("a subject is kind:name, where kind is host, cluster, authority or source")
	errSpecName    = errors.New("a subject's name is a lower-case slug of at most 32 characters")
	errTooMany     = fmt.Errorf("at most %d subjects are accepted", MaxClauses)
	errMaxSeverity = errors.New("--max-severity is green or yellow")
)

// Subject is one kind:name pair a caller needs.
type Subject struct {
	// Kind is host, cluster, authority or source.
	Kind string
	// ID is the slug or alias the summary is asked about.
	ID string
}

// String renders a subject the way --needs spells it.
func (s Subject) String() string { return s.Kind + ":" + s.ID }

// Request is what a caller needs: the subjects, the worst colour accepted and
// whether a stale source fails.
type Request struct {
	// Needs are the subjects, in the order they are answered.
	Needs []Subject
	// MaxSeverity is green or yellow; anything else is read as green.
	MaxSeverity string
	// RequireFresh fails a subject whose source is not current.
	RequireFresh bool
}

// Clause is one subject's answer.
type Clause struct {
	// Subject is kind:name, as it was asked for.
	Subject string `json:"subject"`
	// State is ok, missing, stale, unavailable or unobserved.
	State string `json:"state"`
	// Severity is the subject's own colour, or null when it publishes none.
	Severity *string `json:"severity"`
	// Fresh says whether what the summary says about it is current.
	Fresh bool `json:"fresh"`
	// Pass says whether the subject may be used.
	Pass bool `json:"pass"`
	// Reasons say why the clause reads as it does, each code at most once.
	Reasons []string `json:"reasons"`
}

// Document is vigil.gate/v0.
type Document struct {
	APIVersion  string   `json:"apiVersion"`
	GeneratedAt string   `json:"generated_at"`
	Pass        bool     `json:"pass"`
	Overall     *string  `json:"overall"`
	MaxSeverity string   `json:"max_severity"`
	Clauses     []Clause `json:"clauses"`
}

// ParseNeeds reads the --needs values: each holds one kind:name spec, and a
// value may hold several separated by commas. An empty value and a spec that is
// not the shape are refused. A subject named twice is answered once, in the
// order it was named first, and more than MaxClauses subjects are refused
// because the document cannot carry them.
func ParseNeeds(raw []string) ([]Subject, error) {
	out := make([]Subject, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, value := range raw {
		for spec := range strings.SplitSeq(value, ",") {
			need, err := parseSubject(spec)
			if err != nil {
				return nil, err
			}
			if seen[need.String()] {
				continue
			}
			if len(out) == MaxClauses {
				return nil, errTooMany
			}
			seen[need.String()] = true
			out = append(out, need)
		}
	}
	if len(out) == 0 {
		return nil, errNoSubject
	}
	return out, nil
}

// parseSubject holds one spec to its kind and its name.
func parseSubject(spec string) (Subject, error) {
	name := strings.TrimSpace(spec)
	if name == "" {
		return Subject{}, errNoSubject
	}
	kind, id, shaped := strings.Cut(name, ":")
	if !shaped {
		return Subject{}, errSpecShape
	}
	switch kind {
	case KindHost, KindAuthority, KindSource:
		if !slugPattern.MatchString(id) {
			return Subject{}, errSpecName
		}
	case KindCluster:
		if !aliasPattern.MatchString(id) {
			return Subject{}, errSpecName
		}
	default:
		return Subject{}, errSpecShape
	}
	return Subject{Kind: kind, ID: id}, nil
}

// ParseMaxSeverity holds a --max-severity value to the two names the document
// admits.
func ParseMaxSeverity(raw string) (string, error) {
	if slices.Contains(MaxSeverities, raw) {
		return raw, nil
	}
	return "", errMaxSeverity
}

// Evaluate builds the gate document for doc as of now. It passes only when it
// was asked about at least one subject and every clause passes.
func Evaluate(doc *summary.Document, req Request, now time.Time) Document {
	out := Document{
		APIVersion:  Version,
		GeneratedAt: now.UTC().Format(time.RFC3339Nano),
		Overall:     summaryColour(doc),
		MaxSeverity: ceiling(req.MaxSeverity),
		Clauses:     make([]Clause, 0, len(req.Needs)),
	}
	out.Pass = len(req.Needs) > 0
	for _, need := range req.Needs {
		clause := evaluate(doc, need, req)
		if !clause.Pass {
			out.Pass = false
		}
		out.Clauses = append(out.Clauses, clause)
	}
	return out
}

// evaluate answers one subject. A kind the parser never makes is missing, so a
// caller cannot get a pass by naming one.
func evaluate(doc *summary.Document, need Subject, req Request) Clause {
	switch need.Kind {
	case KindHost:
		return hostClause(doc, need.ID, req)
	case KindCluster:
		return clusterClause(doc, need.ID, req)
	case KindAuthority:
		return authorityClause(doc, need.ID, req)
	case KindSource:
		return sourceClause(doc, need.ID, req)
	}
	return missing(need)
}

// hostClause answers host:<slug> from hosts[]. A host is published by the
// Simplex authority, so its freshness is that authority's.
func hostClause(doc *summary.Document, id string, req Request) Clause {
	need := Subject{Kind: KindHost, ID: id}
	host := findHost(doc, id)
	if host == nil {
		return missing(need)
	}
	clause := found(need, colour(host.Severity), host.Reasons)
	clause.Fresh = simplexFresh(doc)
	if !clause.Fresh && req.RequireFresh {
		clause.fail(StateStale, reasons.SourceStale)
	}
	if !withinMax(clause.Severity, ceiling(req.MaxSeverity)) {
		clause.Pass = false
	}
	return clause
}

// authorityClause answers authority:<id> from verdicts[] and the source row of
// the same id. Both must be there: a verdict with no row, or a row with no
// verdict, is not an authority the summary attests.
func authorityClause(doc *summary.Document, id string, req Request) Clause {
	need := Subject{Kind: KindAuthority, ID: id}
	verdict, row := findVerdict(doc, id), findRow(doc, id)
	if verdict == nil || row == nil {
		return missing(need)
	}
	clause := found(need, keepColour(verdict.Severity), verdict.Reasons)
	switch worstState(verdict.State, row.State) {
	case reasons.StateOK:
	case reasons.StateStale:
		clause.Fresh = false
		if req.RequireFresh {
			clause.fail(StateStale, reasons.SourceStale)
		}
	default:
		clause.Fresh = false
		clause.fail(StateUnavailable, codeOr(row.DetailCode, reasons.SourceUnavailable))
	}
	if !withinMax(clause.Severity, ceiling(req.MaxSeverity)) {
		clause.Pass = false
	}
	return clause
}

// sourceClause answers source:<id> from every source row of that id: a Cubit
// source has one row per host, and the subject passes only when each row does.
// The row says whether the source is current; it carries no colour of its own,
// so a source that is also an authority is held to that authority's colour.
func sourceClause(doc *summary.Document, id string, req Request) Clause {
	need := Subject{Kind: KindSource, ID: id}
	rows := findRows(doc, id)
	if len(rows) == 0 {
		return missing(need)
	}
	clause := found(need, nil, nil)
	for _, row := range rows {
		applyRow(&clause, row, req)
	}
	if verdict := findVerdict(doc, id); verdict != nil {
		clause.Severity = keepColour(verdict.Severity)
		if !withinMax(clause.Severity, ceiling(req.MaxSeverity)) {
			clause.Pass = false
		}
	}
	return clause
}

// clusterClause answers cluster:<alias> from the scry block and its source row.
// Scry is not an authority: the cluster's colour is its projection's and its
// state is the row's.
func clusterClause(doc *summary.Document, alias string, req Request) Clause {
	need := Subject{Kind: KindCluster, ID: alias}
	block, seen := scryProjection(doc)
	if !seen || block.ClusterAlias != alias {
		return missing(need)
	}
	if !block.Observed {
		why := codes(block.Reasons)
		if len(why) == 0 {
			why = []string{reasons.SourceUnavailable}
		}
		return Clause{Subject: need.String(), State: StateUnobserved, Severity: nil, Fresh: false, Pass: false, Reasons: why}
	}
	clause := found(need, keepColour(block.Severity), block.Reasons)
	if row := findRow(doc, scrydoc.Source); row == nil {
		clause.Fresh, clause.Pass = false, false
		clause.State = StateUnavailable
		clause.Reasons = addCodes(clause.Reasons, []string{reasons.SourceUnavailable})
	} else {
		applyRow(&clause, *row, req)
	}
	if !withinMax(clause.Severity, ceiling(req.MaxSeverity)) {
		clause.Pass = false
	}
	return clause
}

// applyRow folds one source row into a clause: its state when it blocks, its
// freshness, and the code it published.
func applyRow(clause *Clause, row summary.Source, req Request) {
	state, fresh, ok, why := rowAnswer(row, req)
	clause.Fresh = clause.Fresh && fresh
	if !ok {
		clause.State, clause.Pass = state, false
	}
	clause.Reasons = addCodes(clause.Reasons, why)
}

// rowAnswer is what one source row says: its state, whether it is current, and
// whether that state passes the gate. A stale row fails only while freshness is
// required.
func rowAnswer(row summary.Source, req Request) (state string, fresh, ok bool, why []string) {
	switch row.State {
	case reasons.StateOK:
		return StateOK, true, true, codes(nil)
	case reasons.StateStale:
		return StateStale, false, !req.RequireFresh, []string{codeOr(row.DetailCode, reasons.SourceStale)}
	}
	return StateUnavailable, false, false, []string{codeOr(row.DetailCode, reasons.SourceUnavailable)}
}

// missing is the answer for a subject the summary does not name.
func missing(need Subject) Clause {
	return Clause{
		Subject: need.String(), State: StateMissing, Severity: nil, Fresh: false, Pass: false,
		Reasons: []string{ReasonSubjectMissing},
	}
}

// found is the answer for a subject the summary names: it is fresh and passes
// until a fact of the summary says otherwise.
func found(need Subject, severity *string, why []string) Clause {
	return Clause{Subject: need.String(), State: StateOK, Severity: severity, Fresh: true, Pass: true, Reasons: codes(why)}
}

// fail records a state that blocks a clause, and one more reason for it.
func (c *Clause) fail(state, code string) {
	c.State, c.Pass = state, false
	c.Reasons = addCodes(c.Reasons, []string{code})
}

// addCodes appends the codes that are not there yet, in order, and the empty
// code that asks for no addition.
func addCodes(to, more []string) []string {
	for _, code := range more {
		if code != "" && !slices.Contains(to, code) {
			to = append(to, code)
		}
	}
	return to
}

// codes returns the codes as a list, an empty one when there are none, so the
// document always carries a list rather than a null.
func codes(why []string) []string { return append([]string{}, why...) }

// codeOr is a row's own detail code, or the fallback when it published none.
func codeOr(code *string, fallback string) string {
	if code == nil || *code == "" {
		return fallback
	}
	return *code
}

// ceiling is the value the document carries: yellow when the caller asked for
// it, and green otherwise, which is the default.
func ceiling(max string) string {
	if max == MaxYellow {
		return MaxYellow
	}
	return MaxGreen
}

// withinMax says whether a colour is at or under the gate's ceiling. A null
// severity is never within it: nothing was published to compare.
func withinMax(severity *string, max string) bool {
	if severity == nil {
		return false
	}
	if *severity == exitcode.SeverityGreen {
		return true
	}
	return *severity == exitcode.SeverityYellow && max == MaxYellow
}

// colour returns a severity word as a clause carries it, or null when the word
// is not one the document admits, so a summary outside the vocabulary cannot
// break the document.
func colour(word string) *string {
	if !slices.Contains(exitcode.Severities, word) {
		return nil
	}
	out := word
	return &out
}

// keepColour is colour for a nullable word: null stays null.
func keepColour(severity *string) *string {
	if severity == nil {
		return nil
	}
	return colour(*severity)
}

// summaryColour is the summary's own overall, kept when the document admits the
// word it carries.
func summaryColour(doc *summary.Document) *string {
	if doc == nil {
		return nil
	}
	return keepColour(doc.Overall)
}

// worstState is the less healthy of two states, so a verdict and its row that
// disagree are answered by the one that blocks.
func worstState(a, b string) string {
	if stateRank(b) > stateRank(a) {
		return b
	}
	return a
}

// stateRank orders the states from working to blocked. A state outside the
// vocabulary is read as blocked, so an unknown word never reads as health.
func stateRank(state string) int {
	switch state {
	case reasons.StateOK:
		return 0
	case reasons.StateStale:
		return 1
	}
	return 2
}

// findHost is the host hosts[] names, or nil.
func findHost(doc *summary.Document, id string) *simplexdoc.Host {
	if doc == nil {
		return nil
	}
	for i := range doc.Hosts {
		if doc.Hosts[i].ID == id {
			return &doc.Hosts[i]
		}
	}
	return nil
}

// findVerdict is the verdict verdicts[] names, or nil.
func findVerdict(doc *summary.Document, id string) *summary.Verdict {
	if doc == nil {
		return nil
	}
	for i := range doc.Verdicts {
		if doc.Verdicts[i].Source == id {
			return &doc.Verdicts[i]
		}
	}
	return nil
}

// findRows is every source row of that id, in document order.
func findRows(doc *summary.Document, id string) []summary.Source {
	if doc == nil {
		return nil
	}
	out := make([]summary.Source, 0, 1)
	for _, row := range doc.Sources {
		if row.ID == id {
			out = append(out, row)
		}
	}
	return out
}

// findRow is the first source row of that id, or nil.
func findRow(doc *summary.Document, id string) *summary.Source {
	rows := findRows(doc, id)
	if len(rows) == 0 {
		return nil
	}
	return &rows[0]
}

// scryProjection decodes the summary's scry block. A document with no block, or
// one whose block does not read, names no cluster.
func scryProjection(doc *summary.Document) (scrydoc.Block, bool) {
	var block scrydoc.Block
	if doc == nil || len(doc.Scry) == 0 {
		return block, false
	}
	if err := json.Unmarshal(doc.Scry, &block); err != nil {
		return block, false
	}
	return block, true
}

// simplexFresh says whether the Simplex authority that publishes hosts[] is
// current: its verdict and its row must both read ok.
func simplexFresh(doc *summary.Document) bool {
	verdict := findVerdict(doc, simplexdoc.Source)
	if verdict == nil {
		return false
	}
	state := verdict.State
	if row := findRow(doc, simplexdoc.Source); row != nil {
		state = worstState(state, row.State)
	}
	return state == reasons.StateOK
}

package feed

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/Hedronite/vigil/internal/augurdoc"
	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/jsonbound"
	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/scrydoc"
	"github.com/Hedronite/vigil/internal/signals"
	"github.com/Hedronite/vigil/internal/simplexdoc"
	"github.com/Hedronite/vigil/internal/summary"
)

const signalVersion = "vigil.signal/v0"

// Document is vigil.summary/v0 as Oculi reads it. Every block is typed, so a
// member the schema does not name is refused wherever it sits.
type Document struct {
	APIVersion       string              `json:"apiVersion"`
	GeneratedAt      string              `json:"generated_at"`
	Overall          *string             `json:"overall"`
	Verdicts         []summary.Verdict   `json:"verdicts"`
	Vantage          *simplexdoc.Vantage `json:"vantage"`
	Hosts            []simplexdoc.Host   `json:"hosts"`
	Sources          []summary.Source    `json:"sources"`
	Augur            *augurdoc.Block     `json:"augur"`
	Cubit            *summary.CubitHosts `json:"cubit"`
	Scry             *scrydoc.Block      `json:"scry"`
	Matrix           *Matrix             `json:"matrix"`
	Declaration      *string             `json:"declaration"`
	DeclarationDrift *summary.Drift      `json:"declaration_drift"`
}

// Matrix is the optional multi-vantage reduction block, data only.
type Matrix struct {
	Reducer        string          `json:"reducer"`
	ReducerVersion string          `json:"reducer_version"`
	Quorum         int             `json:"quorum"`
	Vantages       []string        `json:"vantages"`
	Hosts          []MatrixHost    `json:"hosts"`
	Findings       []MatrixFinding `json:"findings"`
}

// MatrixHost is one host's quorum reduction across the fresh vantages.
type MatrixHost struct {
	Host    string         `json:"host"`
	Status  string         `json:"status"`
	Up      int            `json:"up"`
	Down    int            `json:"down"`
	Unknown int            `json:"unknown"`
	Fabrics []MatrixFabric `json:"fabrics"`
}

// MatrixFabric is one fabric's status on a host.
type MatrixFabric struct {
	Fabric  string `json:"fabric"`
	Status  string `json:"status"`
	Up      int    `json:"up"`
	Down    int    `json:"down"`
	Unknown int    `json:"unknown"`
}

// MatrixFinding is one reducer finding.
type MatrixFinding struct {
	Kind    string `json:"kind"`
	Host    string `json:"host"`
	Vantage string `json:"vantage"`
}

// required are the members the schema requires of a summary.
var required = []string{"generated_at", "overall", "verdicts", "hosts", "sources"}

func bad() *Failure { return &Failure{Reason: BadDocument} }

func otherMajor() *Failure { return &Failure{Reason: reasons.SchemaMajor} }

// decodeSummary reads one summary. Another apiVersion is schema_major whatever
// else the document holds; anything else that is not the document is
// bad_document.
func decodeSummary(body []byte) (*Document, *Failure) {
	if !oneCleanValue(body) {
		return nil, bad()
	}
	var top map[string]jsontext.Value
	if err := json.Unmarshal(body, &top, jsonbound.Option()); err != nil || top == nil {
		return nil, bad()
	}
	if string(top["apiVersion"]) != `"`+summary.Version+`"` {
		return nil, otherMajor()
	}
	if slices.ContainsFunc(required, func(name string) bool { return top[name] == nil }) {
		return nil, bad()
	}
	doc := new(Document)
	if err := strict(body, doc); err != nil || !doc.sound() {
		return nil, bad()
	}
	return doc, nil
}

func strict(body []byte, out any) error {
	return json.Unmarshal(body, out, jsonbound.Option(), json.RejectUnknownMembers(true))
}

// oneCleanValue wants exactly one JSON value, no repeated member name, and no
// string that holds a character unprintable refuses: every string here can
// reach a terminal.
func oneCleanValue(body []byte) bool {
	if jsonbound.Check(body) != nil {
		return false
	}
	dec := jsontext.NewDecoder(bytes.NewReader(body), jsonbound.Option())
	for {
		token, err := dec.ReadToken()
		if err != nil {
			return errors.Is(err, io.EOF)
		}
		if token.Kind() == jsontext.KindString && strings.IndexFunc(token.String(), unprintable) >= 0 {
			return false
		}
	}
}

// unprintable is a control character or a line or paragraph separator, which
// could carry an escape sequence or break the layout. Format characters are
// read: the screen writes them out where it shows them.
func unprintable(r rune) bool { return unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp) }

// sound holds the document to the schema where a wrong value would be shown as
// an answer: the colours, the states, the lists that must be there, and a disk
// exactly where a host was observed.
func (d *Document) sound() bool {
	if _, err := time.Parse(time.RFC3339Nano, d.GeneratedAt); err != nil {
		return false
	}
	return colourOrNone(d.Overall) && d.listed() && d.augurSound() && d.cubitSound()
}

// augurSound holds an alert's optional target to the block's bound. The screen
// renders it beside the name, so a value outside the bound is not a summary.
func (d *Document) augurSound() bool {
	if d.Augur == nil {
		return true
	}
	for _, alert := range d.Augur.Alerts {
		if alert.Target != "" && !targetSound(alert.Target) {
			return false
		}
	}
	return true
}

// targetSound reports whether a target is the block's shape: within the bound,
// with no leading, trailing or repeated space. The screen shows it as it is.
func targetSound(s string) bool {
	return targetLabel.MatchString(s) &&
		!strings.HasPrefix(s, " ") && !strings.HasSuffix(s, " ") && !strings.Contains(s, "  ")
}

func (d *Document) listed() bool {
	if len(d.Verdicts) == 0 || d.Hosts == nil || d.Sources == nil {
		return false
	}
	return !slices.ContainsFunc(d.Verdicts, unsoundVerdict) &&
		!slices.ContainsFunc(d.Hosts, func(h simplexdoc.Host) bool { return !colour(h.Severity) }) &&
		!slices.ContainsFunc(d.Sources, func(s summary.Source) bool { return !slices.Contains(reasons.States, s.State) })
}

// unsoundVerdict: an unavailable authority has no severity and any other has
// one.
func unsoundVerdict(v summary.Verdict) bool {
	if !slices.Contains(reasons.States, v.State) || !colourOrNone(v.Severity) {
		return true
	}
	return (v.State == reasons.StateUnavailable) != (v.Severity == nil)
}

func (d *Document) cubitSound() bool {
	if d.Cubit == nil {
		return true
	}
	for _, h := range d.Cubit.Hosts {
		if h.Observed != (h.Disk != nil) {
			return false
		}
	}
	return true
}

func colour(s string) bool { return slices.Contains(exitcode.Severities, s) }

func colourOrNone(s *string) bool { return s == nil || colour(*s) }

// wireSignal is one element of the signal list. The optional members are
// pointers, so one that is absent is told from one that holds zero.
type wireSignal struct {
	APIVersion string  `json:"apiVersion"`
	ID         *string `json:"id"`
	Source     string  `json:"source"`
	Kind       string  `json:"kind"`
	Severity   string  `json:"severity"`
	CreatedAt  *string `json:"created_at"`
	TTL        *int    `json:"ttl"`
	Note       *string `json:"note"`
}

var (
	signalID    = regexp.MustCompile(`^[0-9a-f]{32}$`)
	signalLabel = regexp.MustCompile(`^[a-z][a-z0-9_.\-]{0,63}$`)
	targetLabel = regexp.MustCompile(`^[A-Za-z0-9/._ -]{1,64}$`)
)

// The bounds vigil.signal/v0 puts on ttl, in seconds.
const minTTL, maxTTL = 60, 3600

var errSignal = errors.New("not a signal list")

// decodeSignals reads the list /v0/signals answers with, newest first. It is
// all or nothing: one element that is not a vigil.signal/v0, or one element
// more than the server's ring holds, refuses the whole list.
func decodeSignals(body []byte) ([]signals.Document, *Failure) {
	refused := &Failure{Reason: SignalsDecode}
	if !oneCleanValue(body) {
		return nil, refused
	}
	dec := jsontext.NewDecoder(bytes.NewReader(body), jsonbound.Option(), json.RejectUnknownMembers(true))
	list, err := jsonbound.Each(dec, checkSignal)
	if err != nil {
		return nil, refused
	}
	// The ring is written forwards, so within one second the later element is
	// the newer one.
	slices.Reverse(list)
	slices.SortStableFunc(list, func(a, b signals.Document) int { return created(b).Compare(created(a)) })
	return list, nil
}

// checkSignal holds one element to the schema and stops the list at the first
// element past the ring.
func checkSignal(i int, w *wireSignal) (signals.Document, error) {
	if i >= signals.Capacity || !w.named() || !w.optionalSound() {
		return signals.Document{}, errSignal
	}
	return signals.Document{
		APIVersion: w.APIVersion, ID: deref(w.ID), Source: w.Source, Kind: w.Kind,
		Severity: w.Severity, CreatedAt: deref(w.CreatedAt), TTL: deref(w.TTL), Note: deref(w.Note),
	}, nil
}

// named checks the members the schema requires.
func (w *wireSignal) named() bool {
	return w.APIVersion == signalVersion && signalLabel.MatchString(w.Source) &&
		signalLabel.MatchString(w.Kind) && (w.Severity == "info" || w.Severity == "notice")
}

func (w *wireSignal) optionalSound() bool {
	if w.ID != nil && !signalID.MatchString(*w.ID) {
		return false
	}
	if w.CreatedAt != nil && !utcTime(*w.CreatedAt) {
		return false
	}
	if w.TTL != nil && (*w.TTL < minTTL || *w.TTL > maxTTL) {
		return false
	}
	return w.Note == nil || signals.NoteOK(*w.Note)
}

// utcTime says whether s is an RFC 3339 time written in UTC with a Z.
func utcTime(s string) bool {
	_, err := time.Parse(time.RFC3339Nano, s)
	return err == nil && strings.HasSuffix(s, "Z")
}

// created is when a signal was accepted, or the zero time when it does not
// say, which sorts it last.
func created(s signals.Document) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s.CreatedAt)
	if err != nil {
		return time.Time{}
	}
	return t
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

package gate

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/scrydoc"
	"github.com/Hedronite/vigil/internal/simplexdoc"
	"github.com/Hedronite/vigil/internal/summary"
)

// pinned is the clock every expectation is rendered at.
var pinned = time.Date(2026, 12, 13, 20, 0, 0, 0, time.UTC)

// str is a pointer to a copy, for the nullable fields of an expectation.
//
//go:fix inline
func str(word string) *string { return new(word) }

// fixtureDoc loads one of the repository's vigil.summary/v0 goldens.
func fixtureDoc(t *testing.T, name string) *summary.Document {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "..", "testdata", "summary", name, "document.json"))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	doc := new(summary.Document)
	if err := json.Unmarshal(body, doc); err != nil {
		t.Fatalf("decode %s: %v", name, err)
	}
	return doc
}

// greenDoc is a summary that passes every subject: one readable Simplex
// authority, one host, one Scry row and one observed cluster.
func greenDoc() *summary.Document {
	return &summary.Document{
		APIVersion:  summary.Version,
		GeneratedAt: "2026-12-13T19:59:00Z",
		Overall:     new(exitcode.SeverityGreen),
		Verdicts: []summary.Verdict{{
			Source: simplexdoc.Source, State: reasons.StateOK, Severity: new(exitcode.SeverityGreen), Reasons: []string{},
		}},
		Hosts: []simplexdoc.Host{{ID: "core", Severity: exitcode.SeverityGreen, Reasons: []string{}, Source: simplexdoc.Source}},
		Sources: []summary.Source{
			{ID: simplexdoc.Source, Kind: simplexdoc.Source, State: reasons.StateOK},
			{ID: scrydoc.Source, Kind: scrydoc.Source, State: reasons.StateOK},
		},
		Scry: json.RawMessage(`{"observed":true,"cluster_alias":"depot","severity":"GREEN","reasons":[],"counts":{"nodes_total":1,"nodes_ready":1,"readyz_pass":1,"readyz_fail":0}}`),
	}
}

// needs is a shorthand for a request about the named subjects.
func needs(req Request, specs ...string) Request {
	parsed, err := ParseNeeds(specs)
	if err != nil {
		panic(err)
	}
	req.Needs = parsed
	return req
}

func TestParseNeeds(t *testing.T) {
	long := "a" + strings.Repeat("b", 31)
	tooLong := long + "c"
	many := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = "host:core" + strings.Repeat("x", i/26) + string(rune('a'+i%26))
		}
		return out
	}
	cases := []struct {
		name string
		in   []string
		want []Subject
		err  error
	}{
		{"one", []string{"host:core"}, []Subject{{KindHost, "core"}}, nil},
		{"repeatable", []string{"host:core", "source:scry"}, []Subject{{KindHost, "core"}, {KindSource, "scry"}}, nil},
		{"comma separated", []string{"host:core,source:scry"}, []Subject{{KindHost, "core"}, {KindSource, "scry"}}, nil},
		{"space around", []string{" host:core , source:scry "}, []Subject{{KindHost, "core"}, {KindSource, "scry"}}, nil},
		{"cluster alias", []string{"cluster:depot"}, []Subject{{KindCluster, "depot"}}, nil},
		{"cluster may start with a digit", []string{"cluster:9lab"}, []Subject{{KindCluster, "9lab"}}, nil},
		{"authority", []string{"authority:augur"}, []Subject{{KindAuthority, "augur"}}, nil},
		{"a name at the bound", []string{"host:" + long}, []Subject{{KindHost, long}}, nil},
		{"repeated once", []string{"host:core,host:core"}, []Subject{{KindHost, "core"}}, nil},
		{"repeated across values keeps the first order", []string{"host:core,host:spoke", "host:core"}, []Subject{{KindHost, "core"}, {KindHost, "spoke"}}, nil},
		{"at the clause cap", many(MaxClauses), nil, nil},
		{"one over the clause cap", many(MaxClauses + 1), nil, errTooMany},
		{"empty value", []string{""}, nil, errNoSubject},
		{"blank value", []string{"   "}, nil, errNoSubject},
		{"no values", nil, nil, errNoSubject},
		{"no colon", []string{"host"}, nil, errSpecShape},
		{"unknown kind", []string{"machine:core"}, nil, errSpecShape},
		{"upper-case kind", []string{"HOST:core"}, nil, errSpecShape},
		{"empty name", []string{"host:"}, nil, errSpecName},
		{"upper-case name", []string{"host:Core"}, nil, errSpecName},
		{"host may not start with a digit", []string{"host:9core"}, nil, errSpecName},
		{"no leading hyphen", []string{"host:-core"}, nil, errSpecName},
		{"a name one over the bound", []string{"host:" + tooLong}, nil, errSpecName},
		{"no dots", []string{"host:core.example"}, nil, errSpecName},
		{"one colon", []string{"host:co:re"}, nil, errSpecName},
		{"a cluster alias with an underscore", []string{"cluster:de_pot"}, nil, errSpecName},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseNeeds(tc.in)
			if tc.err != nil {
				if !errors.Is(err, tc.err) {
					t.Fatalf("err = %v, want %v", err, tc.err)
				}
				if got != nil {
					t.Fatalf("subjects = %v with an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if tc.want == nil {
				if len(got) != MaxClauses {
					t.Fatalf("%d subjects, want %d", len(got), MaxClauses)
				}
				return
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("subjects = %v, want %v", got, tc.want)
			}
		})
	}
}

// mentions reports whether an error's text carries a word. The text is searched
// with a pattern rather than a substring match on purpose: a refusal is judged
// for what it does not say, never for what it says.
func mentions(err error, word string) bool {
	return regexp.MustCompile(regexp.QuoteMeta(word)).MatchString(err.Error())
}

// TestParseNeedsNeverEchoesTheValue: a spec can hold a URL, and a refusal is
// fixed text, so nothing typed reaches the error.
func TestParseNeedsNeverEchoesTheValue(t *testing.T) {
	const marker = "leakmarker"
	for _, spec := range []string{
		"http://" + marker + ".example.invalid/v0/summary",
		"host:http://" + marker + ".example.invalid",
		marker,
		"secret:" + marker,
	} {
		_, err := ParseNeeds([]string{spec})
		if err == nil {
			t.Fatalf("%q was accepted", spec)
		}
		for _, word := range []string{marker, "http"} {
			if mentions(err, word) {
				t.Errorf("the refusal repeats %q: %q", word, err)
			}
		}
	}
}

func TestParseMaxSeverity(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
		ok   bool
	}{
		{MaxGreen, MaxGreen, true},
		{MaxYellow, MaxYellow, true},
		{"", "", false},
		{"red", "", false},
		{"GREEN", "", false},
		{"yellow ", "", false},
	} {
		got, err := ParseMaxSeverity(tc.in)
		if tc.ok != (err == nil) || got != tc.want {
			t.Errorf("ParseMaxSeverity(%q) = %q, %v", tc.in, got, err)
		}
	}
}

// TestEvaluateWithoutNeedsIsNotAPass: a gate asked about nothing attests
// nothing, so it fails rather than reading as health.
func TestEvaluateWithoutNeedsIsNotAPass(t *testing.T) {
	doc := Evaluate(greenDoc(), Request{MaxSeverity: MaxGreen, RequireFresh: true}, pinned)
	if doc.Pass {
		t.Error("a gate with no subjects passed")
	}
	if len(doc.Clauses) != 0 {
		t.Errorf("clauses = %d, want none", len(doc.Clauses))
	}
	if doc.GeneratedAt != "2026-12-13T20:00:00Z" {
		t.Errorf("generated_at = %q", doc.GeneratedAt)
	}
	if doc.MaxSeverity != MaxGreen {
		t.Errorf("max_severity = %q", doc.MaxSeverity)
	}
}

func TestEvaluateDocumentFields(t *testing.T) {
	doc := greenDoc()
	doc.Overall = new("PURPLE")
	got := Evaluate(doc, needs(Request{MaxSeverity: "nonsense", RequireFresh: true}, "host:core", "source:scry", "host:core"), pinned)
	if got.Overall != nil {
		t.Errorf("overall = %v, want null for a word outside the vocabulary", *got.Overall)
	}
	if got.MaxSeverity != MaxGreen {
		t.Errorf("max_severity = %q, want green", got.MaxSeverity)
	}
	if len(got.Clauses) != 2 {
		t.Fatalf("clauses = %d, want 2", len(got.Clauses))
	}
	if got.Clauses[0].Subject != "host:core" || got.Clauses[1].Subject != "source:scry" {
		t.Errorf("subjects = %q, %q", got.Clauses[0].Subject, got.Clauses[1].Subject)
	}
	for _, clause := range got.Clauses {
		if clause.Reasons == nil {
			t.Errorf("%s: reasons is null", clause.Subject)
		}
	}
	if !got.Pass {
		t.Errorf("pass = false, want true: %+v", got.Clauses)
	}
}

func TestEvaluateNullDocument(t *testing.T) {
	got := Evaluate(nil, needs(Request{MaxSeverity: MaxGreen, RequireFresh: true}, "host:core", "cluster:depot", "authority:augur", "source:scry"), pinned)
	if got.Pass {
		t.Error("a null summary passed")
	}
	if got.Overall != nil {
		t.Errorf("overall = %v, want null", got.Overall)
	}
	for _, clause := range got.Clauses {
		if clause.State != StateMissing || clause.Pass || clause.Fresh || clause.Severity != nil {
			t.Errorf("%s: %+v, want missing and failing", clause.Subject, clause)
		}
		if !slices.Equal(clause.Reasons, []string{ReasonSubjectMissing}) {
			t.Errorf("%s: reasons = %v", clause.Subject, clause.Reasons)
		}
	}
}

// TestEvaluateUnknownKind: the parser never makes one, so a caller cannot pass
// by naming a kind no subject has.
func TestEvaluateUnknownKind(t *testing.T) {
	got := Evaluate(greenDoc(), Request{Needs: []Subject{{Kind: "machine", ID: "core"}}, MaxSeverity: MaxGreen}, pinned)
	if len(got.Clauses) != 1 || got.Clauses[0].State != StateMissing {
		t.Fatalf("clauses = %+v", got.Clauses)
	}
}

func TestHostClause(t *testing.T) {
	stale := func() *summary.Document {
		doc := greenDoc()
		doc.Verdicts[0].State = reasons.StateStale
		doc.Sources[0].State = reasons.StateStale
		doc.Sources[0].DetailCode = new(reasons.SourceStale)
		return doc
	}
	cases := []struct {
		name  string
		doc   *summary.Document
		req   Request
		want  Clause
		check func(*testing.T, Clause)
	}{
		{
			name: "green host passes",
			doc:  greenDoc(),
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "host:core", State: StateOK, Severity: new(exitcode.SeverityGreen), Fresh: true, Pass: true, Reasons: []string{}},
		},
		{
			name: "yellow host under green fails",
			doc: func() *summary.Document {
				doc := greenDoc()
				doc.Hosts[0].Severity = exitcode.SeverityYellow
				doc.Hosts[0].Reasons = []string{"prom_up"}
				return doc
			}(),
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "host:core", State: StateOK, Severity: new(exitcode.SeverityYellow), Fresh: true, Pass: false, Reasons: []string{"prom_up"}},
		},
		{
			name: "yellow host under yellow passes",
			doc: func() *summary.Document {
				doc := greenDoc()
				doc.Hosts[0].Severity = exitcode.SeverityYellow
				return doc
			}(),
			req:  Request{MaxSeverity: MaxYellow, RequireFresh: true},
			want: Clause{Subject: "host:core", State: StateOK, Severity: new(exitcode.SeverityYellow), Fresh: true, Pass: true, Reasons: []string{}},
		},
		{
			name: "red host never passes",
			doc: func() *summary.Document {
				doc := greenDoc()
				doc.Hosts[0].Severity = exitcode.SeverityRed
				return doc
			}(),
			req:  Request{MaxSeverity: MaxYellow, RequireFresh: true},
			want: Clause{Subject: "host:core", State: StateOK, Severity: new(exitcode.SeverityRed), Fresh: true, Pass: false, Reasons: []string{}},
		},
		{
			name: "a colour outside the vocabulary is null and fails",
			doc: func() *summary.Document {
				doc := greenDoc()
				doc.Hosts[0].Severity = "PURPLE"
				return doc
			}(),
			req:  Request{MaxSeverity: MaxYellow, RequireFresh: true},
			want: Clause{Subject: "host:core", State: StateOK, Severity: nil, Fresh: true, Pass: false, Reasons: []string{}},
		},
		{
			name: "unknown host is missing",
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			doc:  greenDoc(),
			want: Clause{Subject: "host:spoke", State: StateMissing, Severity: nil, Fresh: false, Pass: false, Reasons: []string{ReasonSubjectMissing}},
		},
		{
			name: "a stale authority fails a fresh request",
			doc:  stale(),
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "host:core", State: StateStale, Severity: new(exitcode.SeverityGreen), Fresh: false, Pass: false, Reasons: []string{reasons.SourceStale}},
		},
		{
			name: "a stale authority passes when freshness is not required",
			doc:  stale(),
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: false},
			want: Clause{Subject: "host:core", State: StateOK, Severity: new(exitcode.SeverityGreen), Fresh: false, Pass: true, Reasons: []string{}},
		},
		{
			name: "a host with no simplex verdict is not fresh",
			doc: func() *summary.Document {
				doc := greenDoc()
				doc.Verdicts = nil
				return doc
			}(),
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "host:core", State: StateStale, Severity: new(exitcode.SeverityGreen), Fresh: false, Pass: false, Reasons: []string{reasons.SourceStale}},
		},
		{
			name: "a simplex row that disagrees with its verdict blocks",
			doc: func() *summary.Document {
				doc := greenDoc()
				doc.Sources[0].State = reasons.StateUnavailable
				return doc
			}(),
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "host:core", State: StateStale, Severity: new(exitcode.SeverityGreen), Fresh: false, Pass: false, Reasons: []string{reasons.SourceStale}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := hostClause(tc.doc, strings.TrimPrefix(tc.want.Subject, "host:"), tc.req)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("clause = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestAuthorityClause(t *testing.T) {
	augur := func(state string, severity *string, detail *string) *summary.Document {
		doc := greenDoc()
		doc.Verdicts = append(doc.Verdicts, summary.Verdict{Source: "augur", State: state, Severity: severity, Reasons: []string{}})
		doc.Sources = append(doc.Sources, summary.Source{ID: "augur", Kind: "augur", State: state, DetailCode: detail})
		return doc
	}
	cases := []struct {
		name string
		doc  *summary.Document
		id   string
		req  Request
		want Clause
	}{
		{
			name: "a readable authority passes",
			doc:  greenDoc(),
			id:   simplexdoc.Source,
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "authority:simplex", State: StateOK, Severity: new(exitcode.SeverityGreen), Fresh: true, Pass: true, Reasons: []string{}},
		},
		{
			name: "an unavailable authority fails with its row's code",
			doc:  augur(reasons.StateUnavailable, nil, new(reasons.SchemaMajor)),
			id:   "augur",
			req:  Request{MaxSeverity: MaxYellow, RequireFresh: true},
			want: Clause{Subject: "authority:augur", State: StateUnavailable, Severity: nil, Fresh: false, Pass: false, Reasons: []string{reasons.SchemaMajor}},
		},
		{
			name: "an unavailable authority with no code says why",
			doc:  augur(reasons.StateUnavailable, nil, nil),
			id:   "augur",
			req:  Request{MaxSeverity: MaxYellow, RequireFresh: true},
			want: Clause{Subject: "authority:augur", State: StateUnavailable, Severity: nil, Fresh: false, Pass: false, Reasons: []string{reasons.SourceUnavailable}},
		},
		{
			name: "a stale authority fails a fresh request",
			doc:  augur(reasons.StateStale, new(exitcode.SeverityGreen), new(reasons.SourceStale)),
			id:   "augur",
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "authority:augur", State: StateStale, Severity: new(exitcode.SeverityGreen), Fresh: false, Pass: false, Reasons: []string{reasons.SourceStale}},
		},
		{
			name: "a stale authority passes when freshness is not required",
			doc:  augur(reasons.StateStale, new(exitcode.SeverityGreen), new(reasons.SourceStale)),
			id:   "augur",
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: false},
			want: Clause{Subject: "authority:augur", State: StateOK, Severity: new(exitcode.SeverityGreen), Fresh: false, Pass: true, Reasons: []string{}},
		},
		{
			name: "a verdict over the ceiling fails",
			doc:  augur(reasons.StateOK, new(exitcode.SeverityYellow), nil),
			id:   "augur",
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "authority:augur", State: StateOK, Severity: new(exitcode.SeverityYellow), Fresh: true, Pass: false, Reasons: []string{}},
		},
		{
			name: "a verdict whose row disagrees is answered by the row",
			doc: func() *summary.Document {
				doc := augur(reasons.StateOK, new(exitcode.SeverityGreen), nil)
				doc.Sources[len(doc.Sources)-1].State = reasons.StateUnavailable
				doc.Sources[len(doc.Sources)-1].DetailCode = new(reasons.ClockSkew)
				return doc
			}(),
			id:  "augur",
			req: Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{
				Subject: "authority:augur", State: StateUnavailable, Severity: new(exitcode.SeverityGreen),
				Fresh: false, Pass: false, Reasons: []string{reasons.ClockSkew},
			},
		},
		{
			name: "a verdict with no row is missing",
			doc: func() *summary.Document {
				doc := greenDoc()
				doc.Sources = doc.Sources[1:]
				return doc
			}(),
			id:   simplexdoc.Source,
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "authority:simplex", State: StateMissing, Severity: nil, Fresh: false, Pass: false, Reasons: []string{ReasonSubjectMissing}},
		},
		{
			name: "a row with no verdict is missing",
			doc: func() *summary.Document {
				doc := greenDoc()
				doc.Verdicts = nil
				return doc
			}(),
			id:   simplexdoc.Source,
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "authority:simplex", State: StateMissing, Severity: nil, Fresh: false, Pass: false, Reasons: []string{ReasonSubjectMissing}},
		},
		{
			name: "an authority the summary does not name is missing",
			doc:  greenDoc(),
			id:   "augur",
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "authority:augur", State: StateMissing, Severity: nil, Fresh: false, Pass: false, Reasons: []string{ReasonSubjectMissing}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := authorityClause(tc.doc, tc.id, tc.req); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("clause = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestSourceClause(t *testing.T) {
	cubit := func(rows ...summary.Source) *summary.Document {
		doc := greenDoc()
		doc.Sources = append(doc.Sources, rows...)
		return doc
	}
	okRow := func(host string) summary.Source {
		return summary.Source{ID: "cubit", Kind: "cubit", Host: host, State: reasons.StateOK}
	}
	cases := []struct {
		name string
		doc  *summary.Document
		id   string
		req  Request
		want Clause
	}{
		{
			name: "an ok source passes with no colour of its own",
			doc:  greenDoc(),
			id:   scrydoc.Source,
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "source:scry", State: StateOK, Severity: nil, Fresh: true, Pass: true, Reasons: []string{}},
		},
		{
			name: "an authority source is held to its verdict",
			doc:  greenDoc(),
			id:   simplexdoc.Source,
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "source:simplex", State: StateOK, Severity: new(exitcode.SeverityGreen), Fresh: true, Pass: true, Reasons: []string{}},
		},
		{
			name: "an authority source over the ceiling fails",
			doc: func() *summary.Document {
				doc := greenDoc()
				doc.Verdicts[0].Severity = new(exitcode.SeverityRed)
				return doc
			}(),
			id:   simplexdoc.Source,
			req:  Request{MaxSeverity: MaxYellow, RequireFresh: true},
			want: Clause{Subject: "source:simplex", State: StateOK, Severity: new(exitcode.SeverityRed), Fresh: true, Pass: false, Reasons: []string{}},
		},
		{
			name: "every row must be ok",
			doc: cubit(
				okRow("core"),
				summary.Source{ID: "cubit", Kind: "cubit", Host: "spoke", State: reasons.StateUnavailable, DetailCode: new(reasons.SourceUnavailable)},
			),
			id:  "cubit",
			req: Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{
				Subject: "source:cubit", State: StateUnavailable, Severity: nil, Fresh: false,
				Pass: false, Reasons: []string{reasons.SourceUnavailable},
			},
		},
		{
			name: "a stale row fails a fresh request",
			doc: cubit(
				summary.Source{ID: "cubit", Kind: "cubit", Host: "core", State: reasons.StateStale, DetailCode: new(reasons.SourceStale)},
			),
			id:  "cubit",
			req: Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{
				Subject: "source:cubit", State: StateStale, Severity: nil, Fresh: false,
				Pass: false, Reasons: []string{reasons.SourceStale},
			},
		},
		{
			name: "a stale row passes when freshness is not required",
			doc: cubit(
				summary.Source{ID: "cubit", Kind: "cubit", Host: "core", State: reasons.StateStale, DetailCode: new(reasons.SourceStale)},
			),
			id:  "cubit",
			req: Request{MaxSeverity: MaxGreen, RequireFresh: false},
			want: Clause{
				Subject: "source:cubit", State: StateOK, Severity: nil, Fresh: false,
				Pass: true, Reasons: []string{reasons.SourceStale},
			},
		},
		{
			name: "a stale row keeps a later fresh row from passing",
			doc: cubit(
				summary.Source{ID: "cubit", Kind: "cubit", Host: "core", State: reasons.StateStale, DetailCode: new(reasons.SourceStale)},
				okRow("spoke"),
			),
			id:  "cubit",
			req: Request{MaxSeverity: MaxGreen, RequireFresh: false},
			want: Clause{
				Subject: "source:cubit", State: StateOK, Severity: nil, Fresh: false,
				Pass: true, Reasons: []string{reasons.SourceStale},
			},
		},
		{
			name: "one code is carried once",
			doc: cubit(
				summary.Source{ID: "cubit", Kind: "cubit", Host: "core", State: reasons.StateUnavailable, DetailCode: new(reasons.Timeout)},
				summary.Source{ID: "cubit", Kind: "cubit", Host: "spoke", State: reasons.StateUnavailable, DetailCode: new(reasons.Timeout)},
			),
			id:  "cubit",
			req: Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{
				Subject: "source:cubit", State: StateUnavailable, Severity: nil, Fresh: false,
				Pass: false, Reasons: []string{reasons.Timeout},
			},
		},
		{
			name: "an unnamed source is missing",
			doc:  greenDoc(),
			id:   "cubit",
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "source:cubit", State: StateMissing, Severity: nil, Fresh: false, Pass: false, Reasons: []string{ReasonSubjectMissing}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sourceClause(tc.doc, tc.id, tc.req); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("clause = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestClusterClause(t *testing.T) {
	withScry := func(block string, row summary.Source) *summary.Document {
		doc := greenDoc()
		doc.Scry = json.RawMessage(block)
		doc.Sources[1] = row
		return doc
	}
	okRow := summary.Source{ID: scrydoc.Source, Kind: scrydoc.Source, State: reasons.StateOK}
	cases := []struct {
		name string
		doc  *summary.Document
		id   string
		req  Request
		want Clause
	}{
		{
			name: "an observed cluster passes",
			doc:  greenDoc(),
			id:   "depot",
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "cluster:depot", State: StateOK, Severity: new(exitcode.SeverityGreen), Fresh: true, Pass: true, Reasons: []string{}},
		},
		{
			name: "another alias is missing",
			doc:  greenDoc(),
			id:   "annex",
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "cluster:annex", State: StateMissing, Severity: nil, Fresh: false, Pass: false, Reasons: []string{ReasonSubjectMissing}},
		},
		{
			name: "no block is missing",
			doc: func() *summary.Document {
				doc := greenDoc()
				doc.Scry = nil
				return doc
			}(),
			id:   "depot",
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "cluster:depot", State: StateMissing, Severity: nil, Fresh: false, Pass: false, Reasons: []string{ReasonSubjectMissing}},
		},
		{
			name: "a null block is missing",
			doc:  withScry("null", okRow),
			id:   "depot",
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "cluster:depot", State: StateMissing, Severity: nil, Fresh: false, Pass: false, Reasons: []string{ReasonSubjectMissing}},
		},
		{
			name: "an unreadable block is missing",
			doc:  withScry("{", okRow),
			id:   "depot",
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "cluster:depot", State: StateMissing, Severity: nil, Fresh: false, Pass: false, Reasons: []string{ReasonSubjectMissing}},
		},
		{
			name: "an unobserved block with no alias is missing",
			doc:  withScry(`{"observed":false}`, summary.Source{ID: scrydoc.Source, Kind: scrydoc.Source, State: reasons.StateUnavailable, DetailCode: new(reasons.SourceUnavailable)}),
			id:   "depot",
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "cluster:depot", State: StateMissing, Severity: nil, Fresh: false, Pass: false, Reasons: []string{ReasonSubjectMissing}},
		},
		{
			name: "an unobserved cluster fails and says why",
			doc:  withScry(`{"observed":false,"cluster_alias":"depot"}`, summary.Source{ID: scrydoc.Source, Kind: scrydoc.Source, State: reasons.StateUnavailable, DetailCode: new(reasons.SourceUnavailable)}),
			id:   "depot",
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "cluster:depot", State: StateUnobserved, Severity: nil, Fresh: false, Pass: false, Reasons: []string{reasons.SourceUnavailable}},
		},
		{
			name: "an unobserved cluster keeps the codes it published",
			doc:  withScry(`{"observed":false,"cluster_alias":"depot","reasons":["no_nodes"]}`, okRow),
			id:   "depot",
			req:  Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{Subject: "cluster:depot", State: StateUnobserved, Severity: nil, Fresh: false, Pass: false, Reasons: []string{"no_nodes"}},
		},
		{
			name: "a red cluster fails",
			doc:  withScry(`{"observed":true,"cluster_alias":"depot","severity":"RED","reasons":["readyz_failed"]}`, okRow),
			id:   "depot",
			req:  Request{MaxSeverity: MaxYellow, RequireFresh: true},
			want: Clause{Subject: "cluster:depot", State: StateOK, Severity: new(exitcode.SeverityRed), Fresh: true, Pass: false, Reasons: []string{"readyz_failed"}},
		},
		{
			name: "a yellow cluster passes under yellow",
			doc:  withScry(`{"observed":true,"cluster_alias":"depot","severity":"YELLOW","reasons":[]}`, okRow),
			id:   "depot",
			req:  Request{MaxSeverity: MaxYellow, RequireFresh: true},
			want: Clause{Subject: "cluster:depot", State: StateOK, Severity: new(exitcode.SeverityYellow), Fresh: true, Pass: true, Reasons: []string{}},
		},
		{
			name: "a stale row fails a fresh request",
			doc: withScry(`{"observed":true,"cluster_alias":"depot","severity":"GREEN","reasons":[]}`,
				summary.Source{ID: scrydoc.Source, Kind: scrydoc.Source, State: reasons.StateStale, DetailCode: new(reasons.SourceStale)}),
			id:  "depot",
			req: Request{MaxSeverity: MaxGreen, RequireFresh: true},
			want: Clause{
				Subject: "cluster:depot", State: StateStale, Severity: new(exitcode.SeverityGreen),
				Fresh: false, Pass: false, Reasons: []string{reasons.SourceStale},
			},
		},
		{
			name: "a stale row passes when freshness is not required",
			doc: withScry(`{"observed":true,"cluster_alias":"depot","severity":"GREEN","reasons":[]}`,
				summary.Source{ID: scrydoc.Source, Kind: scrydoc.Source, State: reasons.StateStale, DetailCode: new(reasons.SourceStale)}),
			id:  "depot",
			req: Request{MaxSeverity: MaxGreen, RequireFresh: false},
			want: Clause{
				Subject: "cluster:depot", State: StateOK, Severity: new(exitcode.SeverityGreen),
				Fresh: false, Pass: true, Reasons: []string{reasons.SourceStale},
			},
		},
		{
			name: "a block with no scry row is unavailable",
			doc: func() *summary.Document {
				doc := greenDoc()
				doc.Sources = doc.Sources[:1]
				return doc
			}(),
			id:  "depot",
			req: Request{MaxSeverity: MaxGreen, RequireFresh: false},
			want: Clause{
				Subject: "cluster:depot", State: StateUnavailable, Severity: new(exitcode.SeverityGreen),
				Fresh: false, Pass: false, Reasons: []string{reasons.SourceUnavailable},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := clusterClause(tc.doc, tc.id, tc.req); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("clause = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestStatusAndDetailEdges covers the small vocabulary helpers on their own, so
// a change to one is not read as a change to a clause.
func TestStatusAndDetailEdges(t *testing.T) {
	for _, tc := range []struct {
		state   string
		rank    int
		allowed bool
	}{
		{reasons.StateOK, 0, true},
		{reasons.StateStale, 1, false},
		{reasons.StateUnavailable, 2, false},
		{"unknown", 2, false},
	} {
		if got := stateRank(tc.state); got != tc.rank {
			t.Errorf("stateRank(%q) = %d, want %d", tc.state, got, tc.rank)
		}
	}
	for _, tc := range []struct{ a, b, want string }{
		{"ok", "ok", "ok"},
		{"ok", "stale", "stale"},
		{"stale", "ok", "stale"},
		{"stale", "unavailable", "unavailable"},
		{"unavailable", "ok", "unavailable"},
		{"unknown", "stale", "unknown"},
		{"unavailable", "unknown", "unavailable"},
		{"unknown", "unavailable", "unknown"},
	} {
		if got := worstState(tc.a, tc.b); got != tc.want {
			t.Errorf("worstState(%q, %q) = %q, want %q", tc.a, tc.b, got, tc.want)
		}
	}
	for _, tc := range []struct {
		code     *string
		fallback string
		want     string
	}{
		{nil, "source_unavailable", "source_unavailable"},
		{new(""), "source_stale", "source_stale"},
		{new(reasons.ClockSkew), "source_stale", reasons.ClockSkew},
	} {
		if got := codeOr(tc.code, tc.fallback); got != tc.want {
			t.Errorf("codeOr(%v) = %q, want %q", tc.code, got, tc.want)
		}
	}
	if got := addCodes([]string{"a"}, []string{"", "a", "b", "b"}); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("addCodes = %v, want [a b]", got)
	}
	if got := codes(nil); got == nil || len(got) != 0 {
		t.Errorf("codes(nil) = %v, want an empty list", got)
	}
	if got := colour(exitcode.SeverityRed); got == nil || *got != exitcode.SeverityRed {
		t.Errorf("colour = %v", got)
	}
	if got := colour("PURPLE"); got != nil {
		t.Errorf("colour of an unknown word = %v, want null", *got)
	}
	if got := keepColour(nil); got != nil {
		t.Errorf("keepColour(nil) = %v, want null", *got)
	}
	for _, tc := range []struct {
		severity *string
		max      string
		want     bool
	}{
		{nil, MaxYellow, false},
		{new(exitcode.SeverityGreen), MaxGreen, true},
		{new(exitcode.SeverityGreen), MaxYellow, true},
		{new(exitcode.SeverityYellow), MaxGreen, false},
		{new(exitcode.SeverityYellow), MaxYellow, true},
		{new(exitcode.SeverityRed), MaxYellow, false},
	} {
		if got := withinMax(tc.severity, tc.max); got != tc.want {
			t.Errorf("withinMax(%v, %q) = %v, want %v", tc.severity, tc.max, got, tc.want)
		}
	}
}

// TestEvaluateRealSummaries runs the gate over the repository's own goldens, so
// a change to the summary's shape is answered here as a clause, not as a pass.
func TestEvaluateRealSummaries(t *testing.T) {
	cases := []struct {
		name    string
		summary string
		spec    string
		fresh   bool
		max     string
		pass    bool
		state   string
	}{
		{"a green cluster passes", "scry-green", "cluster:lab-one", true, MaxGreen, true, StateOK},
		{"a red cluster fails", "scry-red", "cluster:lab-one", true, MaxGreen, false, StateOK},
		{"a stale cluster fails a fresh request", "scry-stale", "cluster:lab-one", true, MaxGreen, false, StateStale},
		{"a stale cluster passes when freshness is not required", "scry-stale", "cluster:lab-one", false, MaxGreen, true, StateOK},
		{"an unobserved cluster fails", "scry-unobserved", "cluster:lab-one", true, MaxGreen, false, StateMissing},
		{"a stale authority fails a fresh request", "simplex-stale-green", "authority:simplex", true, MaxGreen, false, StateStale},
		{"an unavailable authority fails", "augur-unavailable", "authority:augur", true, MaxYellow, false, StateUnavailable},
		{"no authority fails", "all-unavailable", "authority:simplex", true, MaxYellow, false, StateUnavailable},
		{"a readable host passes", "simplex-green", "host:edge", true, MaxGreen, true, StateOK},
		{"no colour is not a pass", "all-unavailable", "source:simplex", true, MaxYellow, false, StateUnavailable},
		{"an observed source passes", "scry-green", "source:scry", true, MaxGreen, true, StateOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := needs(Request{MaxSeverity: tc.max, RequireFresh: tc.fresh}, tc.spec)
			got := Evaluate(fixtureDoc(t, tc.summary), req, pinned)
			if len(got.Clauses) != 1 {
				t.Fatalf("clauses = %d", len(got.Clauses))
			}
			clause := got.Clauses[0]
			if got.Pass != tc.pass || clause.Pass != tc.pass {
				t.Errorf("pass = %v/%v, want %v: %+v", got.Pass, clause.Pass, tc.pass, clause)
			}
			if clause.State != tc.state {
				t.Errorf("state = %q, want %q", clause.State, tc.state)
			}
		})
	}
}

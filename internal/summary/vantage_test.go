package summary_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/simplexdoc"
	"github.com/Hedronite/vigil/internal/summary"
)

// vantage builds one fresh Simplex vantage carrying its own document.
func vantage(slug, severity string, hosts ...simplexdoc.Host) summary.Vantage {
	d := document(severity)
	d.Vantage = &simplexdoc.Vantage{ID: slug, Status: "ok"}
	d.Hosts = hosts
	return summary.Vantage{Slug: slug, StaleAfter: 120 * time.Second, Document: d}
}

// multiVantageAuthority builds a pushed Simplex authority with per-vantage
// documents.
func multiVantageAuthority(vs ...summary.Vantage) summary.Authority {
	return summary.Authority{ID: "simplex", StaleAfter: 120 * time.Second, Vantages: vs}
}

type matrixDoc struct {
	Reducer        string   `json:"reducer"`
	ReducerVersion string   `json:"reducer_version"`
	Quorum         int      `json:"quorum"`
	Vantages       []string `json:"vantages"`
	Hosts          []struct {
		Host    string `json:"host"`
		Status  string `json:"status"`
		Up      int    `json:"up"`
		Down    int    `json:"down"`
		Unknown int    `json:"unknown"`
		Fabrics []struct {
			Fabric  string `json:"fabric"`
			Status  string `json:"status"`
			Up      int    `json:"up"`
			Down    int    `json:"down"`
			Unknown int    `json:"unknown"`
		} `json:"fabrics"`
	} `json:"hosts"`
	Findings []struct {
		Kind    string `json:"kind"`
		Host    string `json:"host"`
		Vantage string `json:"vantage"`
	} `json:"findings"`
}

func decodeMatrix(t *testing.T, doc *summary.Document) matrixDoc {
	t.Helper()
	if len(doc.Matrix) == 0 {
		t.Fatal("the summary has no matrix block")
	}
	var raw map[string]any
	if err := json.Unmarshal(doc.Matrix, &raw); err != nil {
		t.Fatalf("decode matrix object: %v", err)
	}
	if _, has := raw["apiVersion"]; has {
		t.Errorf("matrix carries apiVersion: %s", doc.Matrix)
	}
	var out matrixDoc
	if err := json.Unmarshal(doc.Matrix, &out); err != nil {
		t.Fatalf("decode matrix: %v", err)
	}
	return out
}

func findingKinds(m matrixDoc) []string {
	kinds := make([]string, 0, len(m.Findings))
	for _, f := range m.Findings {
		kinds = append(kinds, f.Kind)
	}
	return kinds
}

// TestMatrixOnlyWithTwoFreshVantages: matrix{} appears only when at least two
// fresh vantages supplied rows, and a single-vantage summary is unchanged.
func TestMatrixOnlyWithTwoFreshVantages(t *testing.T) {
	t.Run("two fresh vantages reduce", func(t *testing.T) {
		a := multiVantageAuthority(
			vantage("lab", green, host("edge", green), host("lab", green)),
			vantage("edge", green, host("edge", green), host("lab", green)),
		)
		doc := combine(t, input(a))
		m := decodeMatrix(t, doc)
		if m.Reducer != "simplex.matrix/v0" || m.ReducerVersion == "" || m.Quorum != 2 {
			t.Errorf("matrix header = %+v", m)
		}
		if !slices.Equal(m.Vantages, []string{"edge", "lab"}) {
			t.Errorf("vantages = %v, want sorted edge lab", m.Vantages)
		}
		if len(m.Hosts) != 2 || m.Hosts[0].Host != "edge" || m.Hosts[0].Status != "up" || m.Hosts[0].Up != 2 {
			t.Errorf("hosts = %+v", m.Hosts)
		}
		if doc.Vantage != nil {
			t.Errorf("a multi-vantage summary named top-level vantage %+v", doc.Vantage)
		}
		if len(doc.Sources) != 2 || doc.Sources[0].Vantage != "edge" || doc.Sources[1].Vantage != "lab" {
			t.Errorf("per-vantage source rows = %+v", doc.Sources)
		}
		if overall(doc) != green || summary.ExitCode(doc) != 0 {
			t.Errorf("overall %s exit %d", overall(doc), summary.ExitCode(doc))
		}
	})

	t.Run("a single configured vantage emits no matrix", func(t *testing.T) {
		a := multiVantageAuthority(vantage("edge", green, host("core", green)))
		doc := combine(t, input(a))
		if doc.Matrix != nil {
			t.Errorf("single vantage emitted matrix: %s", doc.Matrix)
		}
		if doc.Vantage == nil || doc.Vantage.ID != "edge" {
			t.Errorf("top-level vantage = %+v", doc.Vantage)
		}
		if len(doc.Sources) != 1 || doc.Sources[0].Vantage != "edge" || *doc.Sources[0].ObservedAt != "2026-11-13T18:00:00Z" {
			t.Errorf("single-vantage source row = %+v", doc.Sources)
		}
		if len(doc.Hosts) != 1 || doc.Hosts[0].ID != "core" {
			t.Errorf("hosts = %+v", doc.Hosts)
		}
		encoded := encode(t, emit(t, doc))
		if strings.Contains(encoded, `"matrix"`) {
			t.Errorf("single-vantage document carries a matrix member: %s", encoded)
		}
	})

	t.Run("a single readable vantage without its own vantage id", func(t *testing.T) {
		d := document(green)
		doc := combine(t, input(multiVantageAuthority(summary.Vantage{Slug: "edge", StaleAfter: time.Minute, Document: d})))
		if doc.Vantage != nil {
			t.Errorf("top-level vantage = %+v", doc.Vantage)
		}
	})

	t.Run("only one of two configured vantages is fresh", func(t *testing.T) {
		missing := summary.Vantage{Slug: "spoke", StaleAfter: 120 * time.Second}
		a := multiVantageAuthority(vantage("edge", green, host("core", green)), missing)
		doc := combine(t, input(a))
		if doc.Matrix != nil {
			t.Errorf("one fresh vantage emitted matrix: %s", doc.Matrix)
		}
		if overall(doc) != yellow || summary.ExitCode(doc) != 1 {
			t.Errorf("overall %s exit %d, want YELLOW 1", overall(doc), summary.ExitCode(doc))
		}
		v := doc.Verdicts[0]
		if v.State != "stale" || v.Severity == nil || *v.Severity != green {
			t.Errorf("verdict = %+v", v)
		}
		if !slices.Equal(v.Reasons, []string{"source_unavailable"}) {
			t.Errorf("verdict reasons = %v", v.Reasons)
		}
		if len(doc.Sources) != 2 || doc.Sources[0].Vantage != "edge" || doc.Sources[0].State != "ok" ||
			doc.Sources[1].Vantage != "spoke" || doc.Sources[1].State != "unavailable" ||
			doc.Sources[1].DetailCode == nil || *doc.Sources[1].DetailCode != "source_unavailable" {
			t.Errorf("source rows = %+v", doc.Sources)
		}
		if len(doc.Hosts) != 1 || doc.Hosts[0].ID != "core" {
			t.Errorf("hosts = %+v", doc.Hosts)
		}
	})

	t.Run("no fresh vantage is unavailable", func(t *testing.T) {
		a := multiVantageAuthority(
			summary.Vantage{Slug: "edge", StaleAfter: 120 * time.Second},
			summary.Vantage{Slug: "lab", StaleAfter: 120 * time.Second},
		)
		doc := combine(t, input(a))
		if doc.Matrix != nil || doc.Overall != nil || summary.ExitCode(doc) != 4 {
			t.Errorf("matrix %v overall %v exit %d", doc.Matrix, doc.Overall, summary.ExitCode(doc))
		}
		v := doc.Verdicts[0]
		if v.State != "unavailable" || v.Severity != nil || !slices.Equal(v.Reasons, []string{"authority_unavailable"}) {
			t.Errorf("verdict = %+v", v)
		}
		if len(doc.Sources) != 2 || doc.Sources[0].State != "unavailable" || doc.Sources[1].State != "unavailable" {
			t.Errorf("source rows = %+v", doc.Sources)
		}
		if len(doc.Hosts) != 0 {
			t.Errorf("hosts = %+v", doc.Hosts)
		}
	})
}

// TestVantageStalenessIsPerVantage: each vantage keeps its own received_at and
// age bound, and the combined verdict says stale when any configured vantage
// is stale or missing.
func TestVantageStalenessIsPerVantage(t *testing.T) {
	t.Run("tight and default bounds", func(t *testing.T) {
		edge := vantage("edge", green, host("core", green))
		edge.StaleAfter = 60 * time.Second
		edge.Document.GeneratedAt, edge.Document.ReceivedAt = ago(61), ago(61)
		lab := vantage("lab", green, host("core", green))
		lab.StaleAfter = 0 // fall back to the authority's 120s bound
		lab.Document.GeneratedAt, lab.Document.ReceivedAt = ago(61), ago(61)
		doc := combine(t, input(multiVantageAuthority(lab, edge)))
		if len(doc.Sources) != 2 || doc.Sources[0].Vantage != "edge" || doc.Sources[1].Vantage != "lab" {
			t.Fatalf("source rows are not sorted by slug: %+v", doc.Sources)
		}
		edgeRow, labRow := doc.Sources[0], doc.Sources[1]
		if edgeRow.State != "stale" || edgeRow.DetailCode == nil || *edgeRow.DetailCode != "source_stale" {
			t.Errorf("tight-bound vantage row = %+v", edgeRow)
		}
		if labRow.State != "ok" || labRow.DetailCode != nil {
			t.Errorf("default-bound vantage row = %+v", labRow)
		}
		if edgeRow.ReceivedAt == nil || *edgeRow.ReceivedAt != vantageStamp(ago(61)) ||
			labRow.ReceivedAt == nil || *labRow.ReceivedAt != vantageStamp(ago(61)) {
			t.Errorf("per-vantage received_at = %v / %v", edgeRow.ReceivedAt, labRow.ReceivedAt)
		}
		v := doc.Verdicts[0]
		if v.State != "stale" || !slices.Equal(v.Reasons, []string{"source_stale"}) || overall(doc) != yellow {
			t.Errorf("combined verdict = %+v overall %s", v, overall(doc))
		}
		if doc.Matrix != nil {
			t.Errorf("one fresh vantage emitted matrix: %s", doc.Matrix)
		}
	})

	t.Run("each fresh vantage keeps its own sighting", func(t *testing.T) {
		edge := vantage("edge", green, host("core", green))
		edge.Document.GeneratedAt, edge.Document.ReceivedAt = ago(10), ago(5)
		lab := vantage("lab", green, host("core", green))
		lab.Document.GeneratedAt, lab.Document.ReceivedAt = ago(20), ago(2)
		doc := combine(t, input(multiVantageAuthority(edge, lab)))
		if len(doc.Sources) != 2 || doc.Sources[0].ReceivedAt == nil || *doc.Sources[0].ReceivedAt != vantageStamp(ago(5)) ||
			doc.Sources[1].ReceivedAt == nil || *doc.Sources[1].ReceivedAt != vantageStamp(ago(2)) {
			t.Errorf("per-vantage received_at = %+v", doc.Sources)
		}
		if len(doc.Matrix) == 0 {
			t.Fatal("two fresh vantages gave no matrix")
		}
	})
}

func vantageStamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// TestAggregateVerdictRules: the authority verdict takes the worst severity,
// deduplicates reasons in vantage order, reports a missing vantage, and takes
// its header from the worst document.
func TestAggregateVerdictRules(t *testing.T) {
	edge := vantage("edge", yellow, host("core", green))
	edge.Document.GeneratedAt, edge.Document.ReceivedAt = ago(5), ago(4)
	edge.Document.ValidFor, edge.Document.Declaration, edge.Document.Reasons = new(60), new(digestA), []string{"watchdog_only"}
	lab := vantage("lab", red, host("core", red), host("depot", green))
	lab.Document.GeneratedAt, lab.Document.ReceivedAt = ago(3), ago(2)
	lab.Document.ValidFor, lab.Document.Declaration, lab.Document.Reasons = new(90), new(digestB), []string{"rule_matched", "watchdog_only"}
	spoke := summary.Vantage{Slug: "spoke", StaleAfter: 120 * time.Second, DetailCode: "schema_major"}
	doc := combine(t, input(multiVantageAuthority(spoke, lab, edge)))
	v := doc.Verdicts[0]
	if v.State != "stale" || v.Severity == nil || *v.Severity != red {
		t.Fatalf("verdict = %+v", v)
	}
	if !slices.Equal(v.Reasons, []string{"watchdog_only", "rule_matched", "source_unavailable"}) {
		t.Errorf("reasons = %v", v.Reasons)
	}
	if v.ObservedAt == nil || *v.ObservedAt != vantageStamp(ago(3)) ||
		v.ReceivedAt == nil || *v.ReceivedAt != vantageStamp(ago(2)) ||
		v.ValidFor == nil || *v.ValidFor != 90 ||
		v.Declaration == nil || *v.Declaration != digestB {
		t.Errorf("header = %+v", v)
	}
	if overall(doc) != red || summary.ExitCode(doc) != 2 {
		t.Errorf("overall %s exit %d", overall(doc), summary.ExitCode(doc))
	}
	if len(doc.Sources) != 3 || doc.Sources[2].Vantage != "spoke" || doc.Sources[2].State != "unavailable" ||
		doc.Sources[2].DetailCode == nil || *doc.Sources[2].DetailCode != "schema_major" {
		t.Errorf("sources = %+v", doc.Sources)
	}
	if len(doc.Hosts) != 2 || doc.Hosts[0].ID != "core" || doc.Hosts[0].Severity != red ||
		doc.Hosts[1].ID != "depot" || doc.Hosts[1].Severity != green {
		t.Errorf("merged hosts = %+v", doc.Hosts)
	}
	m := decodeMatrix(t, doc)
	if !slices.Equal(m.Vantages, []string{"edge", "lab"}) {
		t.Errorf("fresh matrix vantages = %v, want only edge and lab", m.Vantages)
	}
	if !slices.Contains(findingKinds(m), "partition") {
		t.Errorf("disagreeing host gave no partition finding: %+v", m.Findings)
	}
}

// TestMergedHostsTakeTheWorstSeverity: green then yellow then red escalates,
// and a later equal severity leaves the host as it was.
func TestMergedHostsTakeTheWorstSeverity(t *testing.T) {
	a := multiVantageAuthority(
		vantage("unmapped", green, host("core", red)),
		vantage("spoke", green, host("core", red)),
		vantage("lab", green, host("core", yellow)),
		vantage("edge", green, host("core", green)),
	)
	doc := combine(t, input(a))
	if len(doc.Hosts) != 1 || doc.Hosts[0].ID != "core" || doc.Hosts[0].Severity != red {
		t.Fatalf("merged hosts = %+v, want core RED", doc.Hosts)
	}
}

// TestAggregateEqualSeverityKeepsFirst: two vantages tied for the worst
// severity leave the authority header on the first in slug order.
func TestAggregateEqualSeverityKeepsFirst(t *testing.T) {
	edge := vantage("edge", red, host("core", yellow))
	edge.Document.GeneratedAt, edge.Document.ReceivedAt = ago(8), ago(7)
	edge.Document.ValidFor, edge.Document.Declaration = new(60), new(digestA)
	lab := vantage("lab", red, host("core", red))
	lab.Document.GeneratedAt, lab.Document.ReceivedAt = ago(3), ago(2)
	lab.Document.ValidFor, lab.Document.Declaration = new(90), new(digestB)
	doc := combine(t, input(multiVantageAuthority(lab, edge)))
	v := doc.Verdicts[0]
	if v.Severity == nil || *v.Severity != red {
		t.Fatalf("verdict = %+v", v)
	}
	if v.ObservedAt == nil || *v.ObservedAt != vantageStamp(ago(8)) ||
		v.ReceivedAt == nil || *v.ReceivedAt != vantageStamp(ago(7)) ||
		v.ValidFor == nil || *v.ValidFor != 60 ||
		v.Declaration == nil || *v.Declaration != digestA {
		t.Errorf("tied worst severity took the later vantage's header: %+v", v)
	}
	if doc.Hosts[0].Severity != red {
		t.Errorf("merged host = %+v, want RED", doc.Hosts[0])
	}
}

// TestVantageDocumentUnusable: a document that cannot carry a verdict is
// unavailable, contributes no hosts and no matrix row.
func TestVantageDocumentUnusable(t *testing.T) {
	bad := document(red)
	bad.ValidFor = new(0)
	bad.Hosts = []simplexdoc.Host{host("core", red)}
	a := multiVantageAuthority(
		summary.Vantage{Slug: "edge", StaleAfter: 120 * time.Second, Document: bad},
		vantage("lab", green, host("depot", green)),
	)
	doc := combine(t, input(a))
	if len(doc.Sources) != 2 || doc.Sources[0].State != "unavailable" || doc.Sources[0].Vantage != "edge" {
		t.Fatalf("source rows = %+v", doc.Sources)
	}
	if doc.Sources[0].DetailCode == nil || *doc.Sources[0].DetailCode != "source_unavailable" {
		t.Errorf("unusable detail = %v", doc.Sources[0].DetailCode)
	}
	if len(doc.Hosts) != 1 || doc.Hosts[0].ID != "depot" {
		t.Errorf("hosts = %+v", doc.Hosts)
	}
	if doc.Matrix != nil {
		t.Errorf("one usable vantage emitted matrix: %s", doc.Matrix)
	}
	if overall(doc) != yellow || doc.Verdicts[0].State != "stale" {
		t.Errorf("overall %s verdict %+v", overall(doc), doc.Verdicts[0])
	}
}

// TestMatrixNeverRecoloursOverall: findings from the matrix, including
// self_partitioned and quorum_short, are data only and never change overall,
// the verdict severity or the exit code.
func TestMatrixNeverRecoloursOverall(t *testing.T) {
	t.Run("partition and self_partitioned", func(t *testing.T) {
		a := multiVantageAuthority(
			vantage("edge", green, host("core", green), host("depot", green)),
			vantage("lab", green, host("core", green), host("depot", green)),
			vantage("spoke", green, host("core", red), host("depot", red)),
		)
		doc := combine(t, input(a))
		m := decodeMatrix(t, doc)
		kinds := findingKinds(m)
		if !slices.Contains(kinds, "partition") || !slices.Contains(kinds, "self_partitioned") {
			t.Fatalf("findings = %+v, want partition and self_partitioned", m.Findings)
		}
		if overall(doc) != green || summary.ExitCode(doc) != 0 {
			t.Errorf("matrix findings coloured overall: %s exit %d", overall(doc), summary.ExitCode(doc))
		}
		if doc.Verdicts[0].State != "ok" || doc.Verdicts[0].Severity == nil || *doc.Verdicts[0].Severity != green {
			t.Errorf("verdict = %+v", doc.Verdicts[0])
		}
	})

	t.Run("quorum_short and unknown mappings", func(t *testing.T) {
		a := multiVantageAuthority(
			vantage("edge", green, host("core", yellow), host("lab", red)),
			vantage("lab", green, host("core", yellow), host("lab", yellow)),
		)
		doc := combine(t, input(a))
		m := decodeMatrix(t, doc)
		if !slices.Contains(findingKinds(m), "quorum_short") {
			t.Fatalf("findings = %+v, want quorum_short", m.Findings)
		}
		unknown := m.Hosts[0]
		if unknown.Host != "core" || unknown.Status != "unknown" || unknown.Up != 0 || unknown.Unknown != 2 {
			t.Errorf("yellow host entry = %+v", unknown)
		}
		lab := m.Hosts[1]
		if lab.Host != "lab" || lab.Status != "unknown" || lab.Up != 0 || lab.Down != 1 || lab.Unknown != 1 {
			t.Errorf("mixed host entry = %+v", lab)
		}
		if overall(doc) != green || summary.ExitCode(doc) != 0 {
			t.Errorf("matrix findings coloured overall: %s exit %d", overall(doc), summary.ExitCode(doc))
		}
	})
}

// TestFromSimplexVantage: the per-vantage projection carries the slug, the age
// bound and the reader's answer.
func TestFromSimplexVantage(t *testing.T) {
	seen := &simplexdoc.Observation{
		ReceivedAt: ago(3),
		Document: &simplexdoc.Document{
			GeneratedAt: ago(5), Overall: yellow, Vantage: simplexdoc.Vantage{ID: "edge", Status: "ok"},
			Hosts: []simplexdoc.Host{host("core", green)}, ValidFor: new(60), Declaration: new(digestA),
		},
	}
	v := summary.FromSimplexVantage("edge", seen, nil, 90*time.Second)
	if v.Slug != "edge" || v.StaleAfter != 90*time.Second || v.Document == nil || v.DetailCode != "" {
		t.Fatalf("vantage = %+v", v)
	}
	if v.Document.Severity != yellow || v.Document.Vantage.ID != "edge" || len(v.Document.Hosts) != 1 ||
		*v.Document.ValidFor != 60 || *v.Document.Declaration != digestA {
		t.Errorf("document = %+v", v.Document)
	}

	err := &simplexdoc.UnavailableError{DetailCode: "schema_major", Cause: errors.New("another version")}
	bad := summary.FromSimplexVantage("lab", nil, err, time.Minute)
	if bad.Slug != "lab" || bad.Document != nil || bad.DetailCode != "schema_major" {
		t.Errorf("refused vantage = %+v", bad)
	}
}

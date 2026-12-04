package bench_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/augurdoc"
	"github.com/Hedronite/vigil/internal/cubitdoc"
	"github.com/Hedronite/vigil/internal/scrydoc"
	"github.com/Hedronite/vigil/internal/simplexdoc"
	"github.com/Hedronite/vigil/internal/summary"
)

const stamped = "2026-01-15T12:00:00Z"

// BenchmarkReaderAtTheCap decodes a valid document near 4 MiB with each reader.
// The refused shapes, which cost less, are benchmarked beside each reader.
func BenchmarkReaderAtTheCap(b *testing.B) {
	for name, tc := range map[string]struct {
		body   []byte
		decode func([]byte) error
	}{
		"simplex": {simplexAtTheCap(b, stamped), func(body []byte) error { _, err := simplexdoc.Decode(body); return err }},
		"augur":   {augurAtTheCap(b, stamped), func(body []byte) error { _, err := augurdoc.Decode(body); return err }},
		"scry":    {scryAtTheCap(b), func(body []byte) error { _, err := scrydoc.Decode(body); return err }},
		"cubit":   {cubitAtTheCap(b, "lab", stamped), func(body []byte) error { _, err := cubitdoc.Decode(body); return err }},
	} {
		b.Run(name, func(b *testing.B) {
			if len(tc.body) > capBytes || len(tc.body) < capBytes/2 {
				b.Fatalf("%d bytes is not near the cap", len(tc.body))
			}
			b.SetBytes(int64(len(tc.body)))
			b.ReportAllocs()
			for b.Loop() {
				if err := tc.decode(tc.body); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// fourSources is a combiner input with every producer: both authorities, the
// Scry row and block, and sixteen Cubit hosts each carrying scan.
func fourSources(b *testing.B, scan []byte) summary.Input {
	b.Helper()
	at, err := time.Parse(time.RFC3339, stamped)
	if err != nil {
		b.Fatal(err)
	}
	simplex, err := simplexdoc.Decode(repoFile(b, "testdata", "simplex", "green", "document.json"))
	if err != nil {
		b.Fatal(err)
	}
	augur, err := augurdoc.Decode(repoFile(b, "testdata", "augur", "red-escalated", "verdict.json"))
	if err != nil {
		b.Fatal(err)
	}
	scry, err := scrydoc.Decode(repoFile(b, "testdata", "scry", "green", "status.json"))
	if err != nil {
		b.Fatal(err)
	}
	augurAuthority, augurBlock := summary.FromAugur(&augurdoc.Observation{Document: augur, ReceivedAt: at}, nil, time.Minute)
	scryRow, scryBlock := summary.FromScry(&scrydoc.Observation{Document: scry, ReceivedAt: at}, nil, time.Minute, time.Second, at)
	in := summary.Input{
		Authorities: []summary.Authority{
			summary.FromSimplex(&simplexdoc.Observation{Document: simplex, ReceivedAt: at}, nil, time.Minute),
			augurAuthority,
		},
		Sources: []summary.Source{scryRow},
		Augur:   augurBlock,
		Scry:    scryBlock,
	}
	doc, err := cubitdoc.Decode(scan)
	if err != nil {
		b.Fatal(err)
	}
	hosts := make([]cubitdoc.Host, 0, cubitHosts)
	for i := range cubitHosts {
		row, entry := summary.FromCubit(slug(i), doc, at, nil, summary.CubitStaleAfter, time.Second, at)
		entry.Host = slug(i)
		in.Sources = append(in.Sources, row)
		hosts = append(hosts, entry)
	}
	in.Cubit = summary.CubitBlock(hosts)
	return in
}

// BenchmarkCombine builds and encodes the summary with all four producers and
// sixteen Cubit hosts: with each host's vendored scan, and with the largest.
func BenchmarkCombine(b *testing.B) {
	for name, scan := range map[string][]byte{
		"vendored_scans": repoFile(b, "testdata", "cubit", "full", "scan.json"),
		"largest_scans":  cubitAtTheCap(b, "lab", stamped),
	} {
		b.Run(name, func(b *testing.B) {
			in := fourSources(b, scan)
			at, err := time.Parse(time.RFC3339, stamped)
			if err != nil {
				b.Fatal(err)
			}
			size := 0
			b.ReportAllocs()
			for b.Loop() {
				body, err := json.Marshal(summary.Combine(in, at))
				if err != nil {
					b.Fatal(err)
				}
				size = len(body)
			}
			b.ReportMetric(float64(size), "summary-bytes")
		})
	}
}

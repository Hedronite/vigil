package summary_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/cubitdoc"
	"github.com/Hedronite/vigil/internal/summary"
)

// TestCubitObservingGoldenComesFromThePipeline: the cubit-observing golden is
// built from a hand-written input whose document time is months before the
// summary. This builds the same rows and block through the reader, the freshness
// rules and the projection, from a document a minute old, and wants the golden
// back with only that time changed.
func TestCubitObservingGoldenComesFromThePipeline(t *testing.T) {
	generated := clock.Add(-time.Minute).UTC().Format("2006-01-02T15:04:05Z")
	doc, err := cubitdoc.Decode([]byte(`{"apiVersion":"cubit.scan/v0","host":"lab","generated_at":"` + generated +
		`","valid_for":1800,"observed":true,"roots":[],"caps":{},"warnings":[]}`))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	edgeRow, edge := summary.FromCubit("edge", nil, time.Time{}, nil, summary.CubitStaleAfter, 0, clock)
	labRow, lab := summary.FromCubit("lab", doc, clock.Add(-30*time.Second), nil, summary.CubitStaleAfter, 0, clock)
	in := input(goldenSimplex(green))
	in.Sources = append(append([]summary.Source{}, in.Sources...), edgeRow, labRow)
	in.Cubit = summary.CubitBlock([]cubitdoc.Host{lab, edge})

	golden, err := os.ReadFile(filepath.Join(repoRoot(t), "testdata", "summary", "cubit-observing", "document.json"))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var want map[string]any
	if err := json.Unmarshal([]byte(strings.ReplaceAll(string(golden), "2026-01-15T12:00:00Z", generated)), &want); err != nil {
		t.Fatalf("decode the golden: %v", err)
	}
	if got := strip(t, emit(t, summary.Combine(in, clock))); !reflect.DeepEqual(got, want) {
		t.Errorf("the pipeline builds\n%v\nthe golden holds\n%v", got, want)
	}
}

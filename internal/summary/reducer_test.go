package summary

import (
	"encoding/json"
	"runtime/debug"
	"testing"

	"github.com/Hedronite/simplex/matrix"
)

func stubBuildInfo(t *testing.T, info *debug.BuildInfo, ok bool) {
	t.Helper()
	old := readBuildInfo
	t.Cleanup(func() { readBuildInfo = old })
	readBuildInfo = func() (*debug.BuildInfo, bool) { return info, ok }
}

// TestReducerVersion: the matrix block names the Simplex module version from
// build information, honoring a replacement, and reports unknown when the build
// carries no usable version.
func TestReducerVersion(t *testing.T) {
	cases := []struct {
		name string
		info *debug.BuildInfo
		ok   bool
		want string
	}{
		{"module version", &debug.BuildInfo{Deps: []*debug.Module{{Path: simplexModule, Version: "v1.2.3"}}}, true, "v1.2.3"},
		{"replaced module", &debug.BuildInfo{Deps: []*debug.Module{
			{Path: simplexModule, Version: "v1.0.0", Replace: &debug.Module{Path: "local", Version: "v1.1.0"}},
		}}, true, "v1.1.0"},
		{"unversioned dependency", &debug.BuildInfo{Deps: []*debug.Module{{Path: simplexModule, Version: "(devel)"}}}, true, "unknown"},
		{"empty dependency version", &debug.BuildInfo{Deps: []*debug.Module{{Path: simplexModule, Version: ""}}}, true, "unknown"},
		{"unversioned replacement", &debug.BuildInfo{Deps: []*debug.Module{
			{Path: simplexModule, Version: "v1.0.0", Replace: &debug.Module{Path: "local", Version: "(devel)"}},
		}}, true, "unknown"},
		{"main version fallback", &debug.BuildInfo{Main: debug.Module{Version: "v2.0.0"}}, true, "v2.0.0"},
		{"main unversioned fallback", &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, true, "unknown"},
		{"main empty fallback", &debug.BuildInfo{Main: debug.Module{Version: ""}}, true, "unknown"},
		{"no build info", nil, false, "unknown"},
		{"nil build info", nil, true, "unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubBuildInfo(t, tc.info, tc.ok)
			if got := reducerVersion(); got != tc.want {
				t.Errorf("reducerVersion() = %q, want %q", got, tc.want)
			}
		})
	}
	if got := versionOrUnknown("v9.9.9"); got != "v9.9.9" {
		t.Errorf("versionOrUnknown normal = %q", got)
	}
}

// TestBuildMatrixThreshold: the block is emitted at two reduced vantages and
// absent below that, with no apiVersion member.
func TestBuildMatrixThreshold(t *testing.T) {
	stubBuildInfo(t, &debug.BuildInfo{Deps: []*debug.Module{{Path: simplexModule, Version: "v1.2.3"}}}, true)
	rows := []matrix.Row{
		{Vantage: "edge", Host: "core", Result: matrix.ResultUp},
		{Vantage: "lab", Host: "core", Result: matrix.ResultUp},
	}
	if got := buildMatrix(nil); got != nil {
		t.Errorf("no rows emitted %s", got)
	}
	if got := buildMatrix(rows[:1]); got != nil {
		t.Errorf("one vantage emitted %s", got)
	}
	body := buildMatrix(rows)
	if len(body) == 0 {
		t.Fatal("two vantages emitted no matrix")
	}
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, has := decoded["apiVersion"]; has {
		t.Errorf("matrix has apiVersion: %s", body)
	}
	if decoded["reducer"] != matrix.APIVersion || decoded["reducer_version"] != "v1.2.3" || decoded["quorum"] != float64(2) {
		t.Errorf("matrix header = %v", decoded)
	}
}

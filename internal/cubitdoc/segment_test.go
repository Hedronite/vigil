package cubitdoc_test

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"github.com/Hedronite/vigil/internal/cubitdoc"
)

// TestEveryVendoredBlockMatches: each oracle pair projects to its block byte
// for byte, in the oracle's own layout.
func TestEveryVendoredBlockMatches(t *testing.T) {
	for _, name := range caseNames {
		doc, err := cubitdoc.Decode(caseFile(t, name, "scan.json"))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		body, err := json.MarshalIndent(cubitdoc.Project(doc), "", "  ")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got, want := append(body, '\n'), caseFile(t, name, "block.json"); !bytes.Equal(got, want) {
			t.Errorf("%s projects to\n%s\nwant\n%s", name, got, want)
		}
	}
}

// TestAnySegmentDropsTheLabel: an address shape or a tailnet name in any place
// drops the whole label, and the near misses of both are kept.
func TestAnySegmentDropsTheLabel(t *testing.T) {
	tailnet := "host.example" + "." + "ts" + "." + "net"
	dropped := []string{
		"192.0.2.5/build", "build/192.0.2.7/debug", "build/192.0.2.9", "192.0.2.999/build",
		"010.1.2.3/build", tailnet + "/build", "libs/" + tailnet + "/out", "build/" + tailnet,
	}
	// The suffix only counts where a segment ends: one that goes on past it, or
	// carries a trailer, is not a tailnet name.
	kept := []string{
		"v1.2.3/build", "192.0.2.1000/build", "build/192.0.2.5.6", "1.2.3/build", "libs/ts.net",
		"host.example" + "." + "ts" + "." + "network/build", "build/x" + "." + "ts" + "." + "net-ci",
	}
	for _, name := range slices.Concat(dropped, kept) {
		root := cubitdoc.Root{Alias: "a", Mode: "workspace-root", Success: true, Workspaces: []cubitdoc.Workspace{{Name: name, Bytes: 1}}}
		host := cubitdoc.Project(&cubitdoc.Document{Host: "lab", Observed: true, GeneratedAtText: "2026-01-15T12:00:00Z", Roots: []cubitdoc.Root{root}})
		if got, want := len(host.Disk.Roots[0].Top) == 1, slices.Contains(kept, name); got != want {
			t.Errorf("%s: kept %v, want %v", name, got, want)
		}
		validateHost(t, host)
	}
}

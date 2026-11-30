package cubitdoc

import (
	"net/netip"
	"sort"
	"strings"
)

// TopEntries caps top[] in a root.
const TopEntries = 5

// tailnetSuffix is the domain a workspace label must not carry into the block.
const tailnetSuffix = ".ts" + ".net"

// Host is one cubit{} host entry, in the summary's key order. It carries disk
// data only: no severity, no status, no path, no cap and no freshness header.
type Host struct {
	Host        string `json:"host"`
	Observed    bool   `json:"observed"`
	GeneratedAt string `json:"generated_at,omitempty"`
	Disk        *Disk  `json:"disk,omitempty"`
}

// Disk is the collectors grouped under one host. Wave B adds siblings beside
// roots rather than new host members.
type Disk struct {
	Roots []BlockRoot `json:"roots"`
}

// BlockRoot is one root as the block carries it.
type BlockRoot struct {
	Alias   string       `json:"alias"`
	Mode    string       `json:"mode"`
	Bytes   int64        `json:"bytes"`
	Success bool         `json:"success"`
	Partial bool         `json:"partial"`
	Top     []Top        `json:"top"`
	Caches  []BlockCache `json:"caches"`
}

// Top is one workspace in the root's largest few.
type Top struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
}

// BlockCache is one fixed cache area.
type BlockCache struct {
	Kind  string `json:"kind"`
	Bytes int64  `json:"bytes"`
}

// Unobserved is the entry for a configured host that has never pushed: Vigil
// knows the host from its config and has nothing to carry, so no time is
// invented.
func Unobserved(host string) Host {
	return Host{Host: host, Observed: false}
}

// Project returns the host entry for a decoded document.
//
// The block is a bounded projection, not a mirror: the scan document stays the
// source of truth. A document that observed nothing carries the flag and its
// time and no disk, because there is nothing to show rather than zero bytes. An
// observed one carries every root, its largest workspaces, and its cache areas.
func Project(doc *Document) Host {
	host := Host{Host: doc.Host, Observed: doc.Observed, GeneratedAt: doc.GeneratedAtText}
	if !doc.Observed {
		return host
	}
	disk := &Disk{Roots: make([]BlockRoot, 0, len(doc.Roots))}
	for i := range doc.Roots {
		disk.Roots = append(disk.Roots, projectRoot(&doc.Roots[i]))
	}
	sort.SliceStable(disk.Roots, func(i, j int) bool { return disk.Roots[i].Alias < disk.Roots[j].Alias })
	host.Disk = disk
	return host
}

func projectRoot(r *Root) BlockRoot {
	return BlockRoot{
		Alias: r.Alias, Mode: r.Mode, Bytes: r.Bytes, Success: r.Success, Partial: r.Partial,
		Top: topOf(r.Workspaces), Caches: cachesOf(r.Caches),
	}
}

// topOf keeps the exportable workspaces, biggest first, ties by name, and cuts
// at TopEntries. The document's own order is not trusted.
func topOf(workspaces []Workspace) []Top {
	out := make([]Top, 0, len(workspaces))
	for _, workspace := range workspaces {
		if exportable(workspace.Name) {
			out = append(out, Top(workspace))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes > out[j].Bytes
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > TopEntries {
		out = out[:TopEntries]
	}
	return out
}

func cachesOf(caches []Cache) []BlockCache {
	out := make([]BlockCache, 0, len(caches))
	for _, cache := range caches {
		out = append(out, BlockCache(cache))
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Kind < out[j].Kind })
	return out
}

// exportable reports whether a workspace label may leave Cubit: a relative
// lowercase label of the contract's shape, and not an address or a tailnet
// name. A name outside the label pattern is refused at Decode; this check
// repeats the label rule so Project never has to trust its input.
func exportable(name string) bool {
	if !workspaceLabel(name) {
		return false
	}
	if addr, err := netip.ParseAddr(name); err == nil && addr.Is4() {
		return false
	}
	return !strings.HasSuffix(name, tailnetSuffix)
}

// workspaceLabel is Cubit's exact workspace pattern: relative, lowercase,
// components joined by a slash, at most 64 bytes, no dot segment.
func workspaceLabel(name string) bool {
	if name == "" || len(name) > 64 || !workspacePattern.MatchString(name) {
		return false
	}
	for _, segment := range strings.Split(name, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

package cubitdoc

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

// TopEntries caps top[] in a root.
const TopEntries = 5

// The schema's two not patterns on a workspace name, applied to one segment of
// it. A name the schema refuses never reaches the block, including a
// quad-shaped segment that is not a real address (a leading zero, an octet over
// 255) and that an address parser would therefore accept.
var (
	ipv4Shape    = regexp.MustCompile(`^([0-9]{1,3}\.){3}[0-9]{1,3}$`)
	tailnetShape = regexp.MustCompile(`\.ts\.net$`)
)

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
	slices.SortStableFunc(disk.Roots, func(a, b BlockRoot) int { return strings.Compare(a.Alias, b.Alias) })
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
	slices.SortFunc(out, func(a, b Top) int {
		return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), strings.Compare(a.Name, b.Name))
	})
	return out[:min(len(out), TopEntries)]
}

func cachesOf(caches []Cache) []BlockCache {
	out := make([]BlockCache, 0, len(caches))
	for _, cache := range caches {
		out = append(out, BlockCache(cache))
	}
	slices.SortStableFunc(out, func(a, b BlockCache) int { return strings.Compare(a.Kind, b.Kind) })
	return out
}

// exportable reports whether a workspace label may leave Cubit: a relative
// lowercase label of the contract's shape, with no segment that is an address
// or a tailnet name. One such segment drops the whole label. A name outside the
// label pattern is refused at Decode; this check repeats the label rule so
// Project never has to trust its input.
func exportable(name string) bool {
	if !workspaceLabel(name) {
		return false
	}
	for _, segment := range strings.Split(name, "/") {
		if ipv4Shape.MatchString(segment) || tailnetShape.MatchString(segment) {
			return false
		}
	}
	return true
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

package scrydoc

import "time"

// Block is the scry{} content, in the summary's key order. It carries counts
// and reasons only: no node name, no server version or flavor, no address, no
// readyz check name, and no status of its own.
type Block struct {
	Observed     bool     `json:"observed"`
	GeneratedAt  string   `json:"generated_at"`
	ClusterAlias string   `json:"cluster_alias"`
	Severity     *string  `json:"severity"`
	Reasons      []string `json:"reasons"`
	Counts       *Counts  `json:"counts,omitempty"`
}

// Counts is the cluster's shape as counts: nodes, and whether /readyz answered.
type Counts struct {
	NodesTotal int `json:"nodes_total"`
	NodesReady int `json:"nodes_ready"`
	ReadyzPass int `json:"readyz_pass"`
	ReadyzFail int `json:"readyz_fail"`
}

// Minimal is the scry{} block for a file Vigil could not use: it says only that
// nothing was observed. A missing file, an unreadable one, one over the cap, a
// document the contract refuses and an unknown major all give this shape.
type Minimal struct {
	Observed bool `json:"observed"`
}

// Refused is the minimal block.
func Refused() Minimal { return Minimal{Observed: false} }

// Project returns the scry{} block for a decoded document.
//
// The block is a bounded projection, not a mirror: the status file stays the
// source of truth. A cluster Scry could not observe has no counts, and a
// document with no readyz answer or no nodes counts zero rather than guessing.
func Project(doc *Document) Block {
	block := Block{
		Observed:     doc.Observed,
		GeneratedAt:  stamp(doc.GeneratedAt),
		ClusterAlias: doc.Cluster,
		Severity:     doc.Severity,
		Reasons:      nonNil(doc.Reasons),
	}
	if doc.Observed {
		block.Counts = countsOf(doc)
	}
	return block
}

// countsOf is the cluster's shape as the block's four counts. An absent member
// counts zero: "not answered" and "none" are the same fact to a reader of the
// block, and the file keeps the difference.
func countsOf(doc *Document) *Counts {
	counts := &Counts{}
	if doc.Nodes != nil {
		counts.NodesTotal, counts.NodesReady = doc.Nodes.Total, doc.Nodes.Ready
	}
	if doc.Readyz != nil {
		if *doc.Readyz {
			counts.ReadyzPass = 1
		} else {
			counts.ReadyzFail = 1
		}
	}
	return counts
}

// stamp is the summary's own timestamp form: RFC 3339 in UTC, the fraction kept
// only when there is one.
func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// nonNil writes an empty list, never null.
func nonNil(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

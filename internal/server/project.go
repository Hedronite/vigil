package server

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/Hedronite/vigil/internal/augurdoc"
	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/simplexdoc"
	"github.com/Hedronite/vigil/internal/summary"
)

// A summary read must not decode a document again: at the cap one verdict costs
// tens of milliseconds. So a document is projected once, when it is accepted or
// first read, and a read combines projections. Nothing a read does may change
// a projection, because reads share it.

// AugurProjection is what a summary takes from one verdict: the authority
// without its sighting, and the augur{} block.
type AugurProjection struct {
	authority summary.Authority
	block     json.RawMessage
	// Generated is the document's own generated_at.
	Generated time.Time
}

// ProjectAugur takes the projection of a decoded verdict.
func ProjectAugur(doc *augurdoc.Document) *AugurProjection {
	authority, block := summary.FromAugur(&augurdoc.Observation{Document: doc}, nil, 0)
	return &AugurProjection{authority: authority, block: block, Generated: doc.GeneratedAt}
}

// At is the authority as first sighted at received, under the config's age
// bound, and the block.
func (p *AugurProjection) At(received time.Time, staleAfter time.Duration) (summary.Authority, json.RawMessage) {
	authority := p.authority
	authority.StaleAfter = staleAfter
	if authority.Document != nil {
		document := *authority.Document
		document.ReceivedAt = received
		authority.Document = &document
	}
	return authority, p.block
}

// projection is what one accepted authority document is kept as: Simplex's
// decoded document, which is what a summary reads, or Augur's projection.
type projection struct {
	simplex *simplexdoc.Document
	augur   *AugurProjection
}

// simplexTestimonyKey says whether a store key belongs to Simplex: either the
// single-vantage authority key or one per-vantage key simplex/<vantage>.
func simplexTestimonyKey(source string) bool {
	return source == simplexdoc.Source || strings.HasPrefix(source, simplexdoc.Source+"/")
}

// readTestimony decodes a testimony body with its source's reader, once, and
// returns the generated_at the store orders by with what a summary will read.
func readTestimony(source string, body []byte) (time.Time, projection, error) {
	if simplexTestimonyKey(source) {
		doc, err := simplexdoc.Decode(body)
		if err != nil {
			return time.Time{}, projection{}, err
		}
		return doc.GeneratedAt, projection{simplex: doc}, nil
	}
	doc, err := augurdoc.Decode(body)
	if err != nil {
		return time.Time{}, projection{}, err
	}
	return doc.GeneratedAt, projection{augur: ProjectAugur(doc)}, nil
}

// Authority is a pushed authority as the summary takes it, with the augur{}
// block for Augur, from the projection kept when the document was accepted. A
// source with no testimony yet is unavailable.
func (s *TestimonyStore) Authority(source string, st *State, staleAfter time.Duration, now time.Time) (summary.Authority, json.RawMessage) {
	if !isAuthoritySource(source) {
		return summary.Authority{ID: source, DetailCode: reasons.SourceUnavailable}, nil
	}
	held, received, err := s.projected(source, st, now)
	if source == simplexdoc.Source {
		return simplexAuthority(held.simplex, received, err, staleAfter), nil
	}
	if held.augur == nil {
		return summary.FromAugur(nil, err, staleAfter)
	}
	return held.augur.At(received, staleAfter)
}

// projected is an authority's stored projection and its sighting, both zero
// when nothing is stored. Only a body stored through Accept lacks one, and it
// is decoded here.
func (s *TestimonyStore) projected(source string, st *State, now time.Time) (projection, time.Time, error) {
	ent, received, ok := s.latest(source, st, now)
	if !ok || ent.projection != (projection{}) {
		return ent.projection, received, nil
	}
	_, held, err := readTestimony(source, ent.body)
	return held, received, err
}

func simplexAuthority(doc *simplexdoc.Document, received time.Time, err error, staleAfter time.Duration) summary.Authority {
	if doc == nil {
		return summary.FromSimplex(nil, err, staleAfter)
	}
	return summary.FromSimplex(&simplexdoc.Observation{Document: doc, ReceivedAt: received}, nil, staleAfter)
}

package summary

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/scrydoc"
)

// minimalScry is the block a source Vigil could not use still carries.
var minimalScry = json.RawMessage(`{"observed":false}`)

// FromScry turns the reader's answer into the Scry row and its block. Scry is
// informational: it contributes one sources[] row and the scry{} block, never a
// verdict entry, and it never reaches overall, hosts[] or the exit code,
// whatever it says.
//
// A file Vigil could not use gives the minimal observed-false block. A file it
// read gives the projection, and the row says whether that document is current:
// a document that observed nothing is unavailable, and a reason it published
// stays in the block rather than the row.
func FromScry(seen *scrydoc.Observation, err error, staleAfter, skewBudget time.Duration, now time.Time) (Source, json.RawMessage) {
	row := Source{ID: scrydoc.Source, Kind: scrydoc.Source}
	var refused *scrydoc.UnavailableError
	switch {
	case errors.As(err, &refused):
		row.State, row.DetailCode = reasons.StateUnavailable, new(refused.DetailCode)
	case err != nil || seen == nil || seen.Document == nil:
		row.State, row.DetailCode = reasons.StateUnavailable, new(reasons.SourceUnavailable)
	default:
		return scryRow(row, seen, staleAfter, skewBudget, now)
	}
	return row, minimalScry
}

// scryRow is the row and the block for a document that was read.
func scryRow(row Source, seen *scrydoc.Observation, staleAfter, skewBudget time.Duration, now time.Time) (Source, json.RawMessage) {
	d := seen.Document
	// A sighting cannot be later than now, whatever the caller was told.
	received := seen.ReceivedAt
	if received.After(now) {
		received = now
	}
	observed, sighted := stamp(d.GeneratedAt), stamp(received)
	row.ObservedAt, row.ReceivedAt = &observed, &sighted
	row.ValidFor, row.Declaration = d.ValidFor, d.Declaration
	block := blockOf(scrydoc.Project(d))
	if !d.Observed {
		// A current file that observed nothing is not a working source, and the
		// reason it published stays in the block.
		row.State, row.DetailCode = reasons.StateUnavailable, new(reasons.SourceUnavailable)
		return row, block
	}
	row.State, row.LastOK = reasons.StateOK, &observed
	if stale, why := scryStale(d, received, staleAfter, skewBudget, now); stale {
		row.State, row.DetailCode = reasons.StateStale, new(why)
	}
	return row, block
}

// scryStale says whether the row reads stale and on what ground: a document
// that leads the clock by more than the skew budget is stale on that, and one
// that is merely old is stale on its age.
func scryStale(d *scrydoc.Document, received time.Time, staleAfter, skewBudget time.Duration, now time.Time) (bool, string) {
	if d.GeneratedAt.After(received.Add(skewBudget)) {
		return true, reasons.ClockSkew
	}
	life := lifetime(d.ValidFor, staleAfter)
	if now.Sub(received) > life || now.Sub(d.GeneratedAt) > life+skewBudget {
		return true, reasons.SourceStale
	}
	return false, ""
}

// blockOf encodes a projection. A struct of numbers, strings and booleans
// cannot fail to encode; the minimal block is the answer if one ever did.
func blockOf(v any) json.RawMessage {
	body, err := json.Marshal(v)
	if err != nil {
		return minimalScry
	}
	return body
}

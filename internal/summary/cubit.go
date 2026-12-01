package summary

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Hedronite/vigil/internal/cubitdoc"
	"github.com/Hedronite/vigil/internal/reasons"
)

// CubitStaleAfter is how long a Cubit host's document stands when its own
// valid_for does not shorten it: 900 seconds, a small multiple of the default
// scan interval.
const CubitStaleAfter = 900 * time.Second

// CubitHosts is the cubit{} block: one entry per configured host, sorted by
// slug.
type CubitHosts struct {
	Hosts []cubitdoc.Host `json:"hosts"`
}

// CubitBlock encodes the block from host entries, sorted by slug.
func CubitBlock(hosts []cubitdoc.Host) json.RawMessage {
	sorted := append([]cubitdoc.Host{}, hosts...)
	slices.SortStableFunc(sorted, func(a, b cubitdoc.Host) int { return strings.Compare(a.Host, b.Host) })
	body, err := json.Marshal(CubitHosts{Hosts: sorted})
	if err != nil {
		return json.RawMessage(`{"hosts":[]}`)
	}
	return body
}

// FromCubit turns one host's stored document into its sources[] row and its
// block entry. Cubit is informational: it contributes a row per host and the
// cubit{} block, never a verdict entry, and it never reaches overall, hosts[]
// or the exit code, whatever it says.
//
// No document (doc nil, no error) is the no-testimony shape: the row is
// unavailable with source_unavailable and the entry says only that the host was
// not observed. A document that observed nothing keeps its flag and its time.
func FromCubit(host string, doc *cubitdoc.Document, received time.Time, readErr error, staleAfter, skewBudget time.Duration, now time.Time) (Source, cubitdoc.Host) {
	row := Source{ID: cubitdoc.Source, Kind: cubitdoc.Source, Host: host}
	var refused *cubitdoc.UnavailableError
	switch {
	case errors.As(readErr, &refused):
		row.State, row.DetailCode = reasons.StateUnavailable, new(refused.DetailCode)
	case readErr != nil || doc == nil:
		row.State, row.DetailCode = reasons.StateUnavailable, new(reasons.SourceUnavailable)
	default:
		return cubitRow(row, doc, received, staleAfter, skewBudget, now)
	}
	return row, cubitdoc.Unobserved(host)
}

// cubitRow is the row and the entry for a document that was read.
func cubitRow(row Source, doc *cubitdoc.Document, received time.Time, staleAfter, skewBudget time.Duration, now time.Time) (Source, cubitdoc.Host) {
	// A sighting cannot be later than now, whatever the caller was told.
	if received.After(now) {
		received = now
	}
	observed, sighted := stamp(doc.GeneratedAt), stamp(received)
	row.ObservedAt, row.ReceivedAt = &observed, &sighted
	row.ValidFor, row.Declaration = doc.ValidFor, doc.Declaration
	entry := cubitdoc.Project(doc)
	if !doc.Observed {
		row.State, row.DetailCode = reasons.StateUnavailable, new(reasons.SourceUnavailable)
		return row, entry
	}
	row.State, row.LastOK = reasons.StateOK, &observed
	if stale, why := cubitStale(doc, received, staleAfter, skewBudget, now); stale {
		row.State, row.DetailCode = reasons.StateStale, new(why)
	}
	return row, entry
}

// cubitStale says whether the row reads stale and on what ground: a document
// that leads the clock by more than the skew budget is stale on that, and one
// that is merely old is stale on its age.
func cubitStale(doc *cubitdoc.Document, received time.Time, staleAfter, skewBudget time.Duration, now time.Time) (bool, string) {
	if doc.GeneratedAt.After(received.Add(skewBudget)) {
		return true, reasons.ClockSkew
	}
	life := lifetime(doc.ValidFor, staleAfter)
	if now.Sub(received) > life || now.Sub(doc.GeneratedAt) > life+skewBudget {
		return true, reasons.SourceStale
	}
	return false, ""
}

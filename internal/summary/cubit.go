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
	if readErr != nil || doc == nil {
		return cubitRefused(host, readErr)
	}
	return FromCubitEntry(host, doc.Observed, doc.GeneratedAt, doc.ValidFor, doc.Declaration, cubitdoc.Project(doc), nil, received, staleAfter, skewBudget, now)
}

// FromCubitEntry is FromCubit for a document the store already projected: the
// row fields and the host entry are the accepted ones, not a re-decode.
func FromCubitEntry(host string, observed bool, generated time.Time, validFor *int, declaration *string, entry cubitdoc.Host, readErr error, received time.Time, staleAfter, skewBudget time.Duration, now time.Time) (Source, cubitdoc.Host) {
	if readErr != nil {
		return cubitRefused(host, readErr)
	}
	row := Source{ID: cubitdoc.Source, Kind: cubitdoc.Source, Host: host}
	if received.After(now) {
		received = now
	}
	observedText, sighted := stamp(generated), stamp(received)
	row.ObservedAt, row.ReceivedAt = &observedText, &sighted
	row.ValidFor, row.Declaration = validFor, declaration
	if !observed {
		row.State, row.DetailCode = reasons.StateUnavailable, new(reasons.SourceUnavailable)
		return row, entry
	}
	row.State, row.LastOK = reasons.StateOK, &observedText
	if stale, why := cubitStale(generated, validFor, received, staleAfter, skewBudget, now); stale {
		row.State, row.DetailCode = reasons.StateStale, new(why)
	}
	return row, entry
}

// cubitRefused is the row and the no-testimony entry for a host with no usable
// document.
func cubitRefused(host string, readErr error) (Source, cubitdoc.Host) {
	row := Source{ID: cubitdoc.Source, Kind: cubitdoc.Source, Host: host, State: reasons.StateUnavailable, DetailCode: new(reasons.SourceUnavailable)}
	if refused, ok := errors.AsType[*cubitdoc.UnavailableError](readErr); ok {
		row.DetailCode = new(refused.DetailCode)
	}
	return row, cubitdoc.Unobserved(host)
}

// cubitStale says whether the row reads stale and on what ground: a document
// that leads the clock by more than the skew budget is stale on that, and one
// that is merely old is stale on its age.
func cubitStale(generated time.Time, validFor *int, received time.Time, staleAfter, skewBudget time.Duration, now time.Time) (bool, string) {
	if generated.After(received.Add(skewBudget)) {
		return true, reasons.ClockSkew
	}
	life := lifetime(validFor, staleAfter)
	if now.Sub(received) > life || now.Sub(generated) > life+skewBudget {
		return true, reasons.SourceStale
	}
	return false, ""
}

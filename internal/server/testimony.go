package server

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/Hedronite/vigil/internal/augurdoc"
	"github.com/Hedronite/vigil/internal/config"
	"github.com/Hedronite/vigil/internal/cubitdoc"
	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/simplexdoc"
)

// ErrStaleTestimony is returned when a post would regress the stored document.
var ErrStaleTestimony = errors.New("stale_testimony")

// MaxTestimonyBytes is the largest testimony body that is read. Both readers
// cap at the same size; a test holds the three together.
const MaxTestimonyBytes = 4 << 20

// Receipt is vigil.receipt/v0 returned on accept.
type Receipt struct {
	APIVersion  string `json:"apiVersion"`
	Source      string `json:"source"`
	GeneratedAt string `json:"generated_at"`
	ReceivedAt  string `json:"received_at"`
}

// maxDecodes is how many pushes are decoded at once. A body at its cap can
// take tens of MiB to decode, so a burst waits its turn rather than all of it
// being decoded together.
const maxDecodes = 2

// TestimonyStore holds the newest pushed testimony per source.
type TestimonyStore struct {
	mu      sync.Mutex
	entries map[string]storedTestimony
	// decodes holds one value for each push being decoded.
	decodes chan struct{}
}

type storedTestimony struct {
	generated time.Time
	body      []byte
	// sum is the body's SHA-256, taken at accept and used for the sighting.
	sum [32]byte
	// cubit is the projection and row fields stored at accept, so a summary
	// never re-decodes a Cubit body.
	cubit *CubitStored
	// projection is the same for an authority document.
	projection projection
}

// CubitStored is one host's accepted document, already projected: the row
// fields a summary needs and the cubit{} host entry itself.
type CubitStored struct {
	Generated   time.Time
	Observed    bool
	ValidFor    *int
	Declaration *string
	Entry       cubitdoc.Host
}

// NewTestimonyStore returns an empty push testimony store.
func NewTestimonyStore() *TestimonyStore {
	return &TestimonyStore{entries: map[string]storedTestimony{}, decodes: make(chan struct{}, maxDecodes)}
}

// decoding runs decode once one of the store's slots is free. A request that
// ends while it waits is not decoded: it is answered, and the result is false.
func (s *TestimonyStore) decoding(w http.ResponseWriter, r *http.Request, decode func()) bool {
	select {
	case s.decodes <- struct{}{}:
	case <-r.Context().Done():
		writeAPI(w, http.StatusInternalServerError, "internal")
		return false
	}
	defer func() { <-s.decodes }()
	decode()
	return true
}

func formatRFC3339(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05Z")
}

func newReceipt(source string, generated, received time.Time) Receipt {
	return Receipt{
		APIVersion:  "vigil.receipt/v0",
		Source:      source,
		GeneratedAt: formatRFC3339(generated),
		ReceivedAt:  formatRFC3339(received),
	}
}

// Accept stores testimony when it is newer than or equal with the same body.
// generated is the document's own generated_at, the key the store orders by.
func (s *TestimonyStore) Accept(source string, body []byte, generated time.Time, st *State, now time.Time) (Receipt, error) {
	return s.accept(source, storedTestimony{body: body}, generated, st, now)
}

// AcceptCubit stores one host's document with its projection already taken, so
// the summary reads the entry rather than re-decoding the body.
func (s *TestimonyStore) AcceptCubit(host string, body []byte, doc *cubitdoc.Document, st *State, now time.Time) (Receipt, error) {
	stored := &CubitStored{
		Generated:   doc.GeneratedAt.UTC(),
		Observed:    doc.Observed,
		ValidFor:    doc.ValidFor,
		Declaration: doc.Declaration,
		Entry:       cubitdoc.Project(doc),
	}
	return s.accept(cubitKey(host), storedTestimony{body: body, cubit: stored}, doc.GeneratedAt, st, now)
}

// AcceptVantage stores one Simplex vantage's document with its projection
// already taken, under the vantage's own key.
func (s *TestimonyStore) AcceptVantage(vantage string, body []byte, doc *simplexdoc.Document, st *State, now time.Time) (Receipt, error) {
	return s.accept(vantageKey(vantage), storedTestimony{body: body, projection: projection{simplex: doc}}, doc.GeneratedAt, st, now)
}

// accept stores next, which carries the body and its projections, when its
// document is newer than the stored one or the same bytes again.
func (s *TestimonyStore) accept(source string, next storedTestimony, generated time.Time, st *State, now time.Time) (Receipt, error) {
	next.generated, next.sum = generated.UTC(), sha256.Sum256(next.body)
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.entries[source]
	switch {
	case !ok || next.generated.After(cur.generated.UTC()):
		next.body = bytes.Clone(next.body)
		s.entries[source] = next
	case next.generated.Before(cur.generated.UTC()) || !bytes.Equal(cur.body, next.body):
		return Receipt{}, ErrStaleTestimony
	}
	received := st.ReceivedSum(source, next.generated, next.sum, now)
	return newReceipt(source, next.generated, received), nil
}

// latest returns the entry stored under a key and when it was first sighted.
// Both are read under the store's lock: a key holds one sighting, so an accept
// landing between the two would let the older document take the newer one's.
func (s *TestimonyStore) latest(key string, st *State, now time.Time) (storedTestimony, time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ent, ok := s.entries[key]
	if !ok {
		return storedTestimony{}, time.Time{}, false
	}
	return ent, st.ReceivedSum(key, ent.generated, ent.sum, now), true
}

// AugurObservation decodes the stored verdict whole, or returns nil when
// empty. A summary reads Authority instead, which decodes nothing.
func (s *TestimonyStore) AugurObservation(source string, st *State, now time.Time) (*augurdoc.Observation, error) {
	ent, received, ok := s.latest(source, st, now)
	if !ok {
		return nil, nil
	}
	doc, err := augurdoc.Decode(ent.body)
	if err != nil {
		return nil, err
	}
	return &augurdoc.Observation{Document: doc, ReceivedAt: received}, nil
}

// CubitObservation returns one host's accepted projection and the instant Vigil
// first saw it. Empty means the host has never pushed. A body stored without a
// projection (an older or externally seeded entry) is decoded once here; an
// undecodable one is an error the caller treats as unavailable.
func (s *TestimonyStore) CubitObservation(host string, st *State, now time.Time) (*CubitStored, time.Time, error) {
	ent, received, ok := s.latest(cubitKey(host), st, now)
	if !ok {
		return nil, time.Time{}, nil
	}
	if ent.cubit != nil {
		return ent.cubit, received, nil
	}
	doc, err := cubitdoc.Decode(ent.body)
	if err != nil {
		return nil, time.Time{}, err
	}
	stored := &CubitStored{Generated: doc.GeneratedAt.UTC(), Observed: doc.Observed, ValidFor: doc.ValidFor, Declaration: doc.Declaration, Entry: cubitdoc.Project(doc)}
	return stored, received, nil
}

// Observation returns the stored Simplex document and its sighting, or nil when
// empty.
func (s *TestimonyStore) Observation(source string, st *State, now time.Time) (*simplexdoc.Observation, error) {
	return s.observation(source, st, now)
}

// VantageObservation returns one Simplex vantage's stored document and its
// sighting, or nil when that vantage has never pushed.
func (s *TestimonyStore) VantageObservation(vantage string, st *State, now time.Time) (*simplexdoc.Observation, error) {
	return s.observation(vantageKey(vantage), st, now)
}

func (s *TestimonyStore) observation(key string, st *State, now time.Time) (*simplexdoc.Observation, error) {
	ent, received, ok := s.latest(key, st, now)
	if !ok {
		return nil, nil
	}
	doc := ent.projection.simplex
	if doc == nil {
		var err error
		if doc, err = simplexdoc.Decode(ent.body); err != nil {
			return nil, err
		}
	}
	return &simplexdoc.Observation{Document: doc, ReceivedAt: received}, nil
}

// pushAuthorityConfigured says whether source is an authority that reads
// testimony: any authority configured with via: push, whichever reader it has.
func pushAuthorityConfigured(cfg *config.Config, source string) bool {
	if cfg == nil {
		return false
	}
	for _, a := range cfg.Authorities {
		if a.ID == source && a.ViaEffective() == "push" {
			return true
		}
	}
	return false
}

// anyPushAuthority says whether some configured authority reads testimony, so
// the listener knows whether a testimony token is needed at all.
func anyPushAuthority(cfg *config.Config) bool {
	if cfg == nil {
		return false
	}
	for _, a := range cfg.Authorities {
		if a.ViaEffective() == "push" {
			return true
		}
	}
	return false
}

func testimonyRoutes(opts Options) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeAPI(w, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		presented := bearerToken(r.Header.Get("Authorization"))
		if !holdsPushToken(opts, presented) {
			unauthorized(w)
			return
		}
		routeTestimony(w, r, opts, presented)
	})
}

// holdsPushToken says whether the credential is any push token: the testimony
// token or some Cubit host's. It is asked before the source name is looked at,
// so a caller without one gets the same 401 for every name. A caller with one
// is trusted that far: by 401 against 404 it can tell which push routes are
// configured, those its token does not open among them. Both comparisons
// always run.
func holdsPushToken(opts Options, presented []byte) bool {
	testimony := tokenAuthorized(presented, opts.TestimonyToken)
	_, cubit := identifyCubitToken(opts.CubitTokens, presented)
	_, vantage := identifyVantageToken(opts.VantageTokens, presented)
	return testimony || cubit || vantage
}

// routeTestimony serves a caller who holds some push token: a source that is
// not a configured route is 404, and a token that does not open the route is
// the same 401 as no token.
func routeTestimony(w http.ResponseWriter, r *http.Request, opts Options, presented []byte) {
	source := r.PathValue("source")
	switch {
	case source == cubitdoc.Source && pushCubitConfigured(opts.Config):
		postCubitTestimony(w, r, opts)
	case source == simplexdoc.Source && simplexVantagesConfigured(opts.Config):
		postVantageTestimony(w, r, opts)
	case isAuthoritySource(source) && pushAuthorityConfigured(opts.Config, source):
		if !tokenAuthorized(presented, opts.TestimonyToken) {
			unauthorized(w)
			return
		}
		postTestimony(w, r, opts, source)
	default:
		writeAPI(w, http.StatusNotFound, "unknown_source")
	}
}

func isAuthoritySource(source string) bool {
	return source == simplexdoc.Source || source == augurdoc.Source
}

// unauthorized is the one 401 every refused caller gets, byte for byte: a
// missing token, a wrong token, another route's token and a Cubit token on an
// authority route all look the same.
func unauthorized(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	writeBody(w, []byte(UnauthorizedBody))
}

// pushCubitConfigured says whether a Cubit source is configured to receive
// push testimony. An unconfigured one is 404 unknown_source to a push token.
func pushCubitConfigured(cfg *config.Config) bool {
	if cfg == nil {
		return false
	}
	for _, s := range cfg.Sources {
		if s.ID == cubitdoc.Source && s.ViaEffective() == "push" {
			return true
		}
	}
	return false
}

// identifyCubitToken returns the host whose token was presented. The comparison
// runs over every configured host, so a wrong token learns nothing from timing.
func identifyCubitToken(tokens map[string][32]byte, presented []byte) (string, bool) {
	return identifyToken(tokens, presented)
}

// identifyVantageToken returns the vantage whose token was presented. The
// token, never the path, is the only source of vantage identity.
func identifyVantageToken(tokens map[string][32]byte, presented []byte) (string, bool) {
	return identifyToken(tokens, presented)
}

func identifyToken(tokens map[string][32]byte, presented []byte) (string, bool) {
	if len(presented) == 0 {
		return "", false
	}
	got := sha256.Sum256(presented)
	name := ""
	for entry, want := range tokens {
		if subtle.ConstantTimeCompare(got[:], want[:]) == 1 {
			name = entry
		}
	}
	return name, name != ""
}

// simplexVantagesConfigured says whether simplex is a pushed authority with
// per-vantage tokens; its route then chooses the vantage by token alone.
func simplexVantagesConfigured(cfg *config.Config) bool {
	if cfg == nil {
		return false
	}
	for _, a := range cfg.Authorities {
		if a.ID == simplexdoc.Source && a.ViaEffective() == "push" && len(a.Vantages) > 0 {
			return true
		}
	}
	return false
}

// postVantageTestimony accepts one Simplex vantage's document. The token
// selects the vantage; the document must name that same vantage, and a document
// from the future is refused before the store is touched.
func postVantageTestimony(w http.ResponseWriter, r *http.Request, opts Options) {
	vantage, ok := vantageTestimonyTarget(w, r, opts)
	if !ok {
		return
	}
	body, ok := readTestimonyBody(w, r)
	if !ok {
		return
	}
	var doc *simplexdoc.Document
	var err error
	if !opts.Testimony.decoding(w, r, func() { doc, err = simplexdoc.Decode(body) }) {
		return
	}
	if err != nil {
		writeAPI(w, http.StatusBadRequest, refusal(err))
		return
	}
	if doc.Vantage.ID != vantage {
		writeAPI(w, http.StatusForbidden, "vantage_mismatch")
		return
	}
	now := opts.now()
	if doc.GeneratedAt.After(now.Add(opts.SkewBudget)) {
		writeAPI(w, http.StatusBadRequest, reasons.ClockSkew)
		return
	}
	receipt, err := opts.Testimony.AcceptVantage(vantage, body, doc, opts.State, now)
	if errors.Is(err, ErrStaleTestimony) {
		writeAPI(w, http.StatusConflict, "stale_testimony")
		return
	}
	if err != nil {
		writeAPI(w, http.StatusInternalServerError, "internal")
		return
	}
	receipt.Source = simplexdoc.Source
	replyReceipt(w, receipt, nil)
}

// vantageTestimonyTarget checks the listener state and returns the vantage
// whose token opened the route. It writes the refusal and returns false when
// either is missing.
func vantageTestimonyTarget(w http.ResponseWriter, r *http.Request, opts Options) (string, bool) {
	if opts.Testimony == nil || opts.State == nil {
		writeAPI(w, http.StatusInternalServerError, "internal")
		return "", false
	}
	vantage, ok := identifyVantageToken(opts.VantageTokens, bearerToken(r.Header.Get("Authorization")))
	if !ok {
		unauthorized(w)
		return "", false
	}
	return vantage, true
}

// vantageKey is the store key of one Simplex vantage: one document per
// vantage, separate from the single-vantage authority key.
func vantageKey(vantage string) string { return simplexdoc.Source + "/" + vantage }

// postCubitTestimony accepts one Cubit host's document. The token selects the
// host; the document must name that same host, and a document from the future
// is refused before the store is touched.
func postCubitTestimony(w http.ResponseWriter, r *http.Request, opts Options) {
	if opts.Testimony == nil || opts.State == nil {
		writeAPI(w, http.StatusInternalServerError, "internal")
		return
	}
	host, ok := identifyCubitToken(opts.CubitTokens, bearerToken(r.Header.Get("Authorization")))
	if !ok {
		unauthorized(w)
		return
	}
	body, ok := readTestimonyBody(w, r)
	if !ok {
		return
	}
	var doc *cubitdoc.Document
	var err error
	if !opts.Testimony.decoding(w, r, func() { doc, err = cubitdoc.Decode(body) }) {
		return
	}
	if err != nil {
		writeAPI(w, http.StatusBadRequest, refusal(err))
		return
	}
	if doc.Host != host {
		writeAPI(w, http.StatusForbidden, "host_mismatch")
		return
	}
	now := opts.now()
	if doc.GeneratedAt.After(now.Add(opts.SkewBudget)) {
		writeAPI(w, http.StatusBadRequest, reasons.ClockSkew)
		return
	}
	receipt, err := opts.Testimony.AcceptCubit(host, body, doc, opts.State, opts.now())
	receipt.Source = cubitdoc.Source
	replyReceipt(w, receipt, err)
}

// cubitKey is the store key of one Cubit host: one document per host, and no
// key a configured host cannot reach.
func cubitKey(host string) string { return cubitdoc.Source + "/" + host }

func postTestimony(w http.ResponseWriter, r *http.Request, opts Options, source string) {
	if opts.Testimony == nil || opts.State == nil {
		writeAPI(w, http.StatusInternalServerError, "internal")
		return
	}
	body, ok := readTestimonyBody(w, r)
	if !ok {
		return
	}
	var generated time.Time
	var held projection
	var err error
	if !opts.Testimony.decoding(w, r, func() { generated, held, err = readTestimony(source, body) }) {
		return
	}
	if err != nil {
		writeAPI(w, http.StatusBadRequest, refusal(err))
		return
	}
	now := opts.now()
	// A document dated ahead of the server's own clock would win newest-wins and
	// hold the store against every real push until a restart, so it is refused
	// before the store is touched. The budget is the one freshness uses.
	if generated.After(now.Add(opts.SkewBudget)) {
		writeAPI(w, http.StatusBadRequest, reasons.ClockSkew)
		return
	}
	storeAndReceipt(w, opts, source, storedTestimony{body: body, projection: held}, generated)
}

// storeAndReceipt accepts an authority document into its source's slot and
// answers with the receipt.
func storeAndReceipt(w http.ResponseWriter, opts Options, source string, next storedTestimony, generated time.Time) {
	receipt, err := opts.Testimony.accept(source, next, generated, opts.State, opts.now())
	if errors.Is(err, ErrStaleTestimony) {
		writeAPI(w, http.StatusConflict, "stale_testimony")
		return
	}
	if err != nil {
		writeAPI(w, http.StatusInternalServerError, "internal")
		return
	}
	receipt.Source = source
	replyReceipt(w, receipt, nil)
}

// replyReceipt writes a stored receipt, or the refusal the store returned.
func replyReceipt(w http.ResponseWriter, receipt Receipt, err error) {
	if errors.Is(err, ErrStaleTestimony) {
		writeAPI(w, http.StatusConflict, "stale_testimony")
		return
	}
	if err != nil {
		writeAPI(w, http.StatusInternalServerError, "internal")
		return
	}
	b, err := json.Marshal(receipt)
	if err != nil {
		writeAPI(w, http.StatusInternalServerError, "internal")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	writeBody(w, append(b, '\n'))
}

func readTestimonyBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	lim := http.MaxBytesReader(w, r.Body, MaxTestimonyBytes+1)
	body, err := io.ReadAll(lim)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeAPI(w, http.StatusRequestEntityTooLarge, reasons.BodyCap)
			return nil, false
		}
		writeAPI(w, http.StatusBadRequest, reasons.SourceUnavailable)
		return nil, false
	}
	if len(body) > MaxTestimonyBytes {
		writeAPI(w, http.StatusRequestEntityTooLarge, reasons.BodyCap)
		return nil, false
	}
	return body, true
}

// DecodeTestimonyBody reads a testimony POST body with its source's reader and
// returns the generated_at the store orders by, or the refusal code and status.
func DecodeTestimonyBody(source string, body []byte) (time.Time, string, int) {
	if !isAuthoritySource(source) {
		return time.Time{}, "unknown_source", http.StatusNotFound
	}
	generated, _, err := readTestimony(source, body)
	if err != nil {
		return time.Time{}, refusal(err), http.StatusBadRequest
	}
	return generated, "", 0
}

// refusal is the code a reader's error reports: its own detail code, or
// source_unavailable when the error did not come from a reader.
func refusal(err error) string {
	var simplexRefused *simplexdoc.UnavailableError
	if errors.As(err, &simplexRefused) {
		return simplexRefused.DetailCode
	}
	var augurRefused *augurdoc.UnavailableError
	if errors.As(err, &augurRefused) {
		return augurRefused.DetailCode
	}
	var cubitRefused *cubitdoc.UnavailableError
	if errors.As(err, &cubitRefused) {
		return cubitRefused.DetailCode
	}
	return reasons.SourceUnavailable
}

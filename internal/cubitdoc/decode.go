package cubitdoc

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/Hedronite/vigil/internal/jsonbound"
	"github.com/Hedronite/vigil/internal/reasons"
)

const (
	// Version is the document Cubit pushes.
	Version = "cubit.scan/v0"
	// Source is the informational source's slug in the summary.
	Source = "cubit"
	// MaxBytes is the largest document the testimony route accepts.
	MaxBytes = 4 << 20
	// MaxRoots bounds the roots one document may carry, and MaxWorkspaces the
	// labelled workspaces one root may carry. Both are decode caps, not schema
	// members: a document over either is refused rather than echoed.
	MaxRoots      = 64
	MaxWorkspaces = 1024
)

var (
	versionShape = regexp.MustCompile(`^[a-z][a-z0-9._-]*/v[0-9][a-z0-9]*$`)
	// Cubit's own timestamp pattern: RFC 3339, UTC, an optional fraction.
	stampPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?Z$`)
	// hostPattern is the summary's slug: a Vigil host starts with a letter.
	hostPattern  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	aliasPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	// workspacePattern is Cubit's exact workspace label pattern.
	workspacePattern = regexp.MustCompile(`^[a-z0-9._-]+(/[a-z0-9._-]+)*$`)
	integerShape     = regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`)
	declPattern      = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	modes            = []string{"workspace-root", "target-dir", "cargo-home", "sccache", "go-mod-cache", "bun-cache", "npm-cache"}
	cacheKinds       = []string{
		"registry-cache", "registry-src", "registry-index", "git-db",
		"git-checkouts", "cargo-bin", "sccache",
		"go-mod-cache", "bun-cache", "npm-cache",
	}
)

// UnavailableError says that the document cannot be used and why, as the detail
// code of a source row: source_unavailable or schema_major. Cause is for
// diagnosis and may quote a member name, so it is not for printing to a caller.
type UnavailableError struct {
	DetailCode string
	Cause      error
}

func (e *UnavailableError) Error() string {
	return fmt.Sprintf("cubit document %s: %s", e.DetailCode, e.Cause)
}

// Unwrap exposes the cause.
func (e *UnavailableError) Unwrap() error { return e.Cause }

func unavailable(cause error) error {
	return &UnavailableError{DetailCode: reasons.SourceUnavailable, Cause: cause}
}

// schemaMajor says the document is on a major this build does not read.
func schemaMajor(cause error) error {
	return &UnavailableError{DetailCode: reasons.SchemaMajor, Cause: cause}
}

// Document is what Vigil takes from cubit.scan/v0. The caps, the skipped
// counts, the durations and the error reasons are not read: none of them may
// reach the summary.
type Document struct {
	Host     string
	Observed bool
	// GeneratedAt is the document's own clock, and GeneratedAtText is the
	// member as published, kept so the block reproduces it byte for byte.
	GeneratedAt     time.Time
	GeneratedAtText string
	// ValidFor and Declaration are the testimony header; each is nil when the
	// document leaves it out, and Declaration also when it is null.
	ValidFor    *int
	Declaration *string
	Roots       []Root
}

// Root is one scanned root, in the document's order.
type Root struct {
	Alias      string
	Mode       string
	Bytes      int64
	Success    bool
	Partial    bool
	Workspaces []Workspace
	Caches     []Cache
}

// Workspace is one labelled workspace.
type Workspace struct {
	Name  string
	Bytes int64
}

// Cache is one fixed cache area.
type Cache struct {
	Kind  string
	Bytes int64
}

// wire is the document as read. Every member Vigil reads is a pointer, so an
// absent one is told from a present one; every member that may be null keeps
// its raw value. A member the contract does not name is ignored, because v0
// changes additively: a refusal applies to the members Vigil reads, never to a
// member it has never heard of.
type wire struct {
	APIVersion  *string        `json:"apiVersion"`
	GeneratedAt *string        `json:"generated_at"`
	Observed    *bool          `json:"observed"`
	ValidFor    jsontext.Value `json:"valid_for"`
	Declaration jsontext.Value `json:"declaration"`
	Host        *string        `json:"host"`
	Roots       *rootList      `json:"roots"`
}

type wireRoot struct {
	Alias      *string        `json:"alias"`
	Mode       *string        `json:"mode"`
	Bytes      jsontext.Value `json:"bytes"`
	Success    *bool          `json:"success"`
	Partial    *bool          `json:"partial"`
	Workspaces *workspaceList `json:"workspaces"`
	Caches     *cacheList     `json:"caches"`
}

type wireWorkspace struct {
	Name  *string        `json:"name"`
	Bytes jsontext.Value `json:"bytes"`
}

type wireCache struct {
	Kind  *string        `json:"kind"`
	Bytes jsontext.Value `json:"bytes"`
}

// rootList, workspaceList and cacheList hold what the lists are checked into.
// Each element is checked as it is read, so a body full of refused elements,
// or one past a cap, is refused there rather than after all of it is built.
type (
	rootList      []Root
	workspaceList []Workspace
	cacheList     []Cache
)

// UnmarshalJSONFrom implements json.UnmarshalerFrom.
func (l *rootList) UnmarshalJSONFrom(dec *jsontext.Decoder) (err error) {
	aliases := map[string]bool{}
	*l, err = jsonbound.Each(dec, func(i int, w *wireRoot) (Root, error) {
		if i >= MaxRoots {
			return Root{}, errors.New("too many roots")
		}
		root, err := w.root()
		if err != nil {
			// The index, not the value: a message never echoes a document.
			return Root{}, fmt.Errorf("roots[%d]: %w", i, err)
		}
		if aliases[root.Alias] {
			return Root{}, fmt.Errorf("roots[%d]: duplicate alias", i)
		}
		aliases[root.Alias] = true
		return root, nil
	})
	return err
}

// UnmarshalJSONFrom implements json.UnmarshalerFrom.
func (l *workspaceList) UnmarshalJSONFrom(dec *jsontext.Decoder) (err error) {
	*l, err = jsonbound.Each(dec, func(i int, w *wireWorkspace) (Workspace, error) {
		if i >= MaxWorkspaces {
			return Workspace{}, errors.New("too many workspaces")
		}
		return w.check(i)
	})
	return err
}

// UnmarshalJSONFrom implements json.UnmarshalerFrom. A kind appears once, so
// the closed vocabulary is the cap.
func (l *cacheList) UnmarshalJSONFrom(dec *jsontext.Decoder) (err error) {
	kinds := map[string]bool{}
	*l, err = jsonbound.Each(dec, func(i int, w *wireCache) (Cache, error) {
		cache, err := w.check(i)
		if err != nil {
			return Cache{}, err
		}
		if kinds[cache.Kind] {
			return Cache{}, fmt.Errorf("caches[%d].kind is a duplicate", i)
		}
		kinds[cache.Kind] = true
		return cache, nil
	})
	return err
}

// Decode reads one document. The error is always an *UnavailableError: an
// unknown major is schema_major, and everything else, including a document the
// vendored schema refuses, is source_unavailable.
//
// Member names match exactly and may appear once: encoding/json/v2 refuses a
// duplicate and never folds case, so a member that is not ours cannot replace
// one that is. Trailing data and invalid UTF-8 are refused the same way. A
// member the contract does not name is ignored.
func Decode(body []byte) (*Document, error) {
	if err := jsonbound.Check(body); err != nil {
		return nil, unavailable(fmt.Errorf("decode: %w", err))
	}
	if err := checkVersion(body); err != nil {
		return nil, err
	}
	var w wire
	if err := json.Unmarshal(body, &w, jsonbound.Option()); err != nil {
		return nil, unavailable(fmt.Errorf("decode: %w", err))
	}
	doc, err := w.document()
	if err != nil {
		return nil, unavailable(err)
	}
	return doc, nil
}

// checkVersion reads the one member that says what the rest means, before
// anything another version may have changed.
func checkVersion(body []byte) error {
	var head struct {
		APIVersion string `json:"apiVersion"`
	}
	if err := json.Unmarshal(body, &head, jsonbound.Option()); err != nil {
		return unavailable(fmt.Errorf("decode: %w", err))
	}
	switch {
	case head.APIVersion == Version:
		return nil
	case versionShape.MatchString(head.APIVersion):
		return schemaMajor(errors.New("apiVersion is not " + Version))
	}
	return unavailable(errors.New("apiVersion is missing or malformed"))
}

// document holds every member Vigil reads to the contract.
func (w *wire) document() (*Document, error) {
	doc := &Document{}
	var err error
	if doc.Host, err = requiredHost(w.Host); err != nil {
		return nil, err
	}
	if doc.Observed, err = requiredBool("observed", w.Observed); err != nil {
		return nil, err
	}
	if doc.GeneratedAt, doc.GeneratedAtText, err = stampOf(w.GeneratedAt); err != nil {
		return nil, err
	}
	if doc.Roots, err = checkRoots(w.Roots); err != nil {
		return nil, err
	}
	if err := doc.readHeader(w); err != nil {
		return nil, err
	}
	return doc, nil
}

// readHeader reads the members the contract makes optional.
func (d *Document) readHeader(w *wire) (err error) {
	if d.ValidFor, err = optionalCount(w.ValidFor); err != nil {
		return err
	}
	if d.Declaration, err = nullableText("declaration", w.Declaration); err != nil {
		return err
	}
	if d.Declaration != nil && !declPattern.MatchString(*d.Declaration) {
		return errors.New("declaration is not a sha256 digest")
	}
	return nil
}

// requiredHost reads the host slug the testimony is filed under.
func requiredHost(value *string) (string, error) {
	if value == nil {
		return "", errors.New("host is missing")
	}
	if !hostPattern.MatchString(*value) {
		return "", errors.New("host is not a slug")
	}
	return *value, nil
}

// stampOf reads a required timestamp and keeps its text.
func stampOf(value *string) (time.Time, string, error) {
	if value == nil {
		return time.Time{}, "", errors.New("generated_at is missing")
	}
	if !stampPattern.MatchString(*value) {
		return time.Time{}, "", errors.New("generated_at is not an RFC 3339 UTC time")
	}
	at, err := time.Parse(time.RFC3339Nano, *value)
	if err != nil {
		return time.Time{}, "", errors.New("generated_at is not a real time")
	}
	return at.UTC(), *value, nil
}

// checkRoots wants the roots, checked as they were read. The list is required:
// a scan document that observed nothing still carries the roots that failed.
func checkRoots(roots *rootList) ([]Root, error) {
	if roots == nil {
		return nil, errors.New("roots is missing")
	}
	return *roots, nil
}

// root reads one root, in the order the contract requires.
func (w *wireRoot) root() (Root, error) {
	r, err := w.header()
	if err != nil {
		return Root{}, err
	}
	if r.Workspaces, err = checkWorkspaces(w.Workspaces); err != nil {
		return Root{}, err
	}
	if r.Caches, err = checkCaches(w.Caches); err != nil {
		return Root{}, err
	}
	return r, nil
}

// header reads the scalar members of a root. partial is never true when success
// is false: a cut-short scan with no usable result reports neither.
func (w *wireRoot) header() (Root, error) {
	var r Root
	var err error
	if r.Alias, err = requiredAlias(w.Alias); err != nil {
		return Root{}, err
	}
	if r.Mode, err = requiredMode(w.Mode); err != nil {
		return Root{}, err
	}
	if r.Bytes, err = whole("bytes", w.Bytes); err != nil {
		return Root{}, err
	}
	if r.Bytes < 0 {
		return Root{}, errors.New("bytes is negative")
	}
	if r.Success, err = requiredBool("success", w.Success); err != nil {
		return Root{}, err
	}
	if r.Partial, err = requiredBool("partial", w.Partial); err != nil {
		return Root{}, err
	}
	if r.Partial && !r.Success {
		return Root{}, errors.New("partial is true and success is false")
	}
	return r, nil
}

// requiredAlias reads a root alias: Cubit's own pattern, which may start with a
// digit.
func requiredAlias(value *string) (string, error) {
	if value == nil {
		return "", errors.New("alias is missing")
	}
	if !aliasPattern.MatchString(*value) {
		return "", errors.New("alias is not a root alias")
	}
	return *value, nil
}

// requiredMode reads the closed mode vocabulary.
func requiredMode(value *string) (string, error) {
	if value == nil {
		return "", errors.New("mode is missing")
	}
	if !slices.Contains(modes, *value) {
		return "", errors.New("mode is not one of the contract's values")
	}
	return *value, nil
}

// checkWorkspaces wants the labelled workspaces. The member is required by the
// contract; a cache mode carries an empty list.
func checkWorkspaces(items *workspaceList) ([]Workspace, error) {
	if items == nil {
		return nil, errors.New("workspaces is missing")
	}
	return *items, nil
}

// check reads one labelled workspace.
func (w *wireWorkspace) check(i int) (Workspace, error) {
	if w.Name == nil {
		return Workspace{}, fmt.Errorf("workspaces[%d].name is missing", i)
	}
	bytes, err := whole("workspaces["+strconv.Itoa(i)+"].bytes", w.Bytes)
	if err != nil {
		return Workspace{}, err
	}
	if bytes < 0 {
		return Workspace{}, fmt.Errorf("workspaces[%d].bytes is negative", i)
	}
	// A name outside the label pattern is refused; a pattern-valid address
	// or tailnet name is accepted here and dropped at Project, as Cubit's
	// own oracle does.
	if !workspaceLabel(*w.Name) {
		return Workspace{}, fmt.Errorf("workspaces[%d].name is not a workspace label", i)
	}
	return Workspace{Name: *w.Name, Bytes: bytes}, nil
}

// checkCaches wants the cache areas. The member is required; a workspace mode
// carries an empty list.
func checkCaches(items *cacheList) ([]Cache, error) {
	if items == nil {
		return nil, errors.New("caches is missing")
	}
	return *items, nil
}

// check reads one cache area.
func (w *wireCache) check(i int) (Cache, error) {
	if w.Kind == nil {
		return Cache{}, fmt.Errorf("caches[%d].kind is missing", i)
	}
	if !slices.Contains(cacheKinds, *w.Kind) {
		return Cache{}, fmt.Errorf("caches[%d].kind is not one of the contract's values", i)
	}
	bytes, err := whole("caches["+strconv.Itoa(i)+"].bytes", w.Bytes)
	if err != nil {
		return Cache{}, err
	}
	if bytes < 0 {
		return Cache{}, fmt.Errorf("caches[%d].bytes is negative", i)
	}
	return Cache{Kind: *w.Kind, Bytes: bytes}, nil
}

// whole reads an integer exactly: no fraction, no exponent, no overflow. The
// shape is checked before parsing, because a JSON number parser would accept
// forms the contract's integer member does not.
func whole(name string, raw jsontext.Value) (int64, error) {
	if raw == nil {
		return 0, fmt.Errorf("%s is missing", name)
	}
	// The shape is checked on the member's own text: a JSON string arrives
	// quoted, so its text never matches, and the kind check would be redundant.
	text := raw.String()
	if !integerShape.MatchString(text) {
		return 0, fmt.Errorf("%s is not a whole number", name)
	}
	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s is out of range", name)
	}
	return value, nil
}

// optionalCount reads valid_for: optional, a whole number, at least one.
func optionalCount(raw jsontext.Value) (*int, error) {
	if raw == nil {
		return nil, nil
	}
	if raw.Kind() == jsontext.KindNull {
		return nil, errors.New("valid_for is null")
	}
	value, err := whole("valid_for", raw)
	if err != nil {
		return nil, err
	}
	if value < 1 {
		return nil, errors.New("valid_for is less than 1")
	}
	count := int(value)
	return &count, nil
}

// nullableText reads a member the schema allows to be null. Absent and null are
// both nil; the caller decides which of the two it accepts.
func nullableText(name string, raw jsontext.Value) (*string, error) {
	if raw == nil || raw.Kind() == jsontext.KindNull {
		return nil, nil
	}
	var value string
	if err := json.Unmarshal(raw, &value, jsonbound.Option()); err != nil {
		return nil, fmt.Errorf("%s is not a string", name)
	}
	return &value, nil
}

// requiredBool reads a required boolean member.
func requiredBool(name string, value *bool) (bool, error) {
	if value == nil {
		return false, fmt.Errorf("%s is missing", name)
	}
	return *value, nil
}

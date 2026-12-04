package scrydoc

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"

	"github.com/Hedronite/vigil/internal/jsonbound"
)

const (
	// Version is the contract this package reads.
	Version = "scry.status/v0"
	// Source is the informational source's slug in the summary.
	Source = "scry"
	// MaxReasons caps the reason codes of one document: the number of codes in
	// Scry's table. Scry lists each code once, so it never publishes more.
	MaxReasons = 22
)

var (
	versionShape = regexp.MustCompile(`^[a-z][a-z0-9._-]*/v[0-9][a-z0-9]*$`)
	// Scry's own timestamp pattern: whole seconds, no fraction.
	stampPattern  = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$`)
	aliasPattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	declPattern   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	severityWords = []string{"GREEN", "YELLOW", "RED"}

	// reasonCodes is the closed enum of the vendored status schema. A code
	// outside it is a value the pinned contract refuses; a new one arrives with
	// a re-vendored schema, as the contract says.
	reasonCodes = []string{
		"expected_dark", "apiserver_down", "http_unresponsive", "readyz_failed",
		"no_nodes", "node_not_ready", "network_unavailable", "timeout",
		"wait_expected_dark", "auth_rejected", "rbac_denied", "tls_verify_failed",
		"tls_cert_expired", "kubeconfig_missing", "kubeconfig_invalid",
		"exec_auth_refused", "auth_provider_refused", "insecure_tls_refused",
		"config_invalid", "allowlist_denied", "out_write_failed", "internal",
	}
)

// Document is what Vigil takes from scry.status/v0. The node items, the server
// version, the readyz check names and the apiserver detail are not read: none
// of them may reach the summary.
type Document struct {
	GeneratedAt time.Time
	Observed    bool
	Cluster     string
	// Severity is Scry's own colour, nil when it observed nothing. It never
	// becomes a verdict.
	Severity *string
	Reasons  []string
	// Nodes and Readyz are nil when the document has no such member, which is
	// how a declared dark period reads.
	Nodes  *Nodes
	Readyz *bool
	// ValidFor and Declaration are the testimony header; each is nil when the
	// document leaves it out, and Declaration also when it is null.
	ValidFor    *int
	Declaration *string
}

// Nodes is how many nodes the cluster has and how many are ready.
type Nodes struct {
	Total int
	Ready int
}

// wire is the document as read. Every member the vendored schema requires is a
// pointer, so an absent one is told from a present one; the members that may be
// null keep their raw value. Members the schema does not name, and the members
// Vigil does not read, are ignored.
type wire struct {
	Schema      *string        `json:"schema"`
	GeneratedAt *string        `json:"generated_at"`
	ValidFor    jsontext.Value `json:"valid_for"`
	Declaration jsontext.Value `json:"declaration"`
	Cluster     *wireCluster   `json:"cluster"`
	Readyz      jsontext.Value `json:"readyz"`
	Nodes       jsontext.Value `json:"nodes"`
	Observed    *bool          `json:"observed"`
	Severity    jsontext.Value `json:"severity"`
	Reasons     *reasonList    `json:"reasons"`
}

// reasonList holds the reason codes, each checked as it is read, so a body that
// repeats them is refused at the cap rather than echoed.
type reasonList []string

// UnmarshalJSONFrom implements json.UnmarshalerFrom.
func (l *reasonList) UnmarshalJSONFrom(dec *jsontext.Decoder) (err error) {
	*l, err = jsonbound.Each(dec, func(i int, code *string) (string, error) {
		if i >= MaxReasons {
			return "", errors.New("too many reasons")
		}
		if !slices.Contains(reasonCodes, *code) {
			// The index, not the value: a message never echoes a document.
			return "", fmt.Errorf("reasons[%d] is not a reason code", i)
		}
		return *code, nil
	})
	return err
}

type wireCluster struct {
	Alias *string `json:"alias"`
}

type wireReadyz struct {
	OK *bool `json:"ok"`
}

type wireNodes struct {
	Total *int `json:"total"`
	Ready *int `json:"ready"`
}

// Decode reads one document. The error is always an *UnavailableError: an
// unknown major is schema_major, and everything else, including a document the
// vendored schema refuses, is source_unavailable.
//
// Member names match exactly and may appear once. A reader that folded case or
// kept the last duplicate would let a member that is not ours replace the
// verdict. A member the contract does not name is ignored, because v0 changes
// additively: a refusal applies to the members Vigil reads, never to a member
// it has never heard of.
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
		Schema string `json:"schema"`
	}
	if err := json.Unmarshal(body, &head, jsonbound.Option()); err != nil {
		return unavailable(fmt.Errorf("decode: %w", err))
	}
	switch {
	case head.Schema == Version:
		return nil
	case versionShape.MatchString(head.Schema):
		return schemaMajor(errors.New("schema is not " + Version))
	}
	return unavailable(errors.New("schema is missing or malformed"))
}

// document holds every member Vigil reads to the vendored contract.
func (w *wire) document() (*Document, error) {
	generated, err := stampOf(w.GeneratedAt)
	if err != nil {
		return nil, err
	}
	observed, err := requiredBool("observed", w.Observed)
	if err != nil {
		return nil, err
	}
	cluster, err := checkCluster(w.Cluster)
	if err != nil {
		return nil, err
	}
	severity, err := checkSeverity(w.Severity, observed)
	if err != nil {
		return nil, err
	}
	reasons, err := checkReasons(w.Reasons)
	if err != nil {
		return nil, err
	}
	nodes, err := checkNodes(w.Nodes)
	if err != nil {
		return nil, err
	}
	readyz, err := checkReadyz(w.Readyz)
	if err != nil {
		return nil, err
	}
	doc := &Document{
		GeneratedAt: generated,
		Observed:    observed,
		Cluster:     cluster,
		Severity:    severity,
		Reasons:     reasons,
		Nodes:       nodes,
		Readyz:      readyz,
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

// checkCluster reads the alias, the one cluster member the block carries.
func checkCluster(c *wireCluster) (string, error) {
	if c == nil || c.Alias == nil {
		return "", errors.New("cluster.alias is missing")
	}
	if !aliasPattern.MatchString(*c.Alias) {
		return "", errors.New("cluster.alias is not a cluster alias")
	}
	return *c.Alias, nil
}

// checkSeverity reads the colour. It is required when Scry observed, and must
// be absent when it did not: a silent cluster has no colour to publish.
func checkSeverity(raw jsontext.Value, observed bool) (*string, error) {
	if !observed {
		if raw != nil {
			return nil, errors.New("severity is present and observed is false")
		}
		return nil, nil
	}
	if raw == nil {
		return nil, errors.New("severity is missing")
	}
	var value string
	if err := json.Unmarshal(raw, &value, jsonbound.Option()); err != nil {
		return nil, errors.New("severity is not a string")
	}
	if !slices.Contains(severityWords, value) {
		return nil, errors.New("severity is not one of the contract's values")
	}
	return &value, nil
}

// checkReasons wants the reason codes, checked as they were read; they pass
// through to the block.
func checkReasons(codes *reasonList) ([]string, error) {
	if codes == nil {
		return nil, errors.New("reasons is missing")
	}
	return *codes, nil
}

// checkNodes reads the two counts and nothing else: the node items carry names.
// The member is an object in the contract, so null is refused rather than read
// as absent, and a cluster cannot report more ready nodes than it has.
func checkNodes(raw jsontext.Value) (*Nodes, error) {
	if raw == nil {
		return nil, nil
	}
	if raw.Kind() == jsontext.KindNull {
		return nil, errors.New("nodes is null")
	}
	var n wireNodes
	if err := json.Unmarshal(raw, &n, jsonbound.Option()); err != nil {
		return nil, errors.New("nodes is not the contract's type")
	}
	return n.nodes()
}

// nodes reads the two counts: both are required, neither is negative, and a
// cluster cannot report more ready nodes than it has.
func (n *wireNodes) nodes() (*Nodes, error) {
	if n.Total == nil || n.Ready == nil {
		return nil, errors.New("nodes.total or nodes.ready is missing")
	}
	if *n.Total < 0 || *n.Ready < 0 {
		return nil, errors.New("a node count is negative")
	}
	if *n.Ready > *n.Total {
		return nil, errors.New("nodes.ready is more than nodes.total")
	}
	return &Nodes{Total: *n.Total, Ready: *n.Ready}, nil
}

// checkReadyz reads the one readyz member the block carries. It is an object in
// the contract too, so null is refused rather than read as a missing answer.
func checkReadyz(raw jsontext.Value) (*bool, error) {
	if raw == nil {
		return nil, nil
	}
	if raw.Kind() == jsontext.KindNull {
		return nil, errors.New("readyz is null")
	}
	var r wireReadyz
	if err := json.Unmarshal(raw, &r, jsonbound.Option()); err != nil {
		return nil, errors.New("readyz is not the contract's type")
	}
	if r.OK == nil {
		return nil, errors.New("readyz.ok is missing")
	}
	ok := *r.OK
	return &ok, nil
}

// stampOf reads a required timestamp.
func stampOf(value *string) (time.Time, error) {
	if value == nil {
		return time.Time{}, errors.New("generated_at is missing")
	}
	return parseStamp("generated_at", *value)
}

// parseStamp wants RFC 3339 in UTC with whole seconds. The pattern refuses the
// offsets and the fraction that time.Parse accepts; Parse refuses impossible
// dates.
func parseStamp(name, value string) (time.Time, error) {
	if !stampPattern.MatchString(value) {
		return time.Time{}, fmt.Errorf("%s is not an RFC 3339 UTC time", name)
	}
	at, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("%s: %w", name, err)
	}
	return at, nil
}

// requiredBool reads a required boolean member.
func requiredBool(name string, value *bool) (bool, error) {
	if value == nil {
		return false, fmt.Errorf("%s is missing", name)
	}
	return *value, nil
}

// optionalCount reads valid_for: optional, a whole number, at least one.
func optionalCount(raw jsontext.Value) (*int, error) {
	if raw == nil {
		return nil, nil
	}
	if raw.Kind() == jsontext.KindNull {
		return nil, errors.New("valid_for is null")
	}
	var value int
	if err := json.Unmarshal(raw, &value, jsonbound.Option()); err != nil {
		return nil, errors.New("valid_for is not the contract's type")
	}
	if value < 1 {
		return nil, errors.New("valid_for is less than 1")
	}
	return &value, nil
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

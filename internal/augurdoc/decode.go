package augurdoc

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/jsonbound"
)

const (
	// Version is the verdict document this package reads.
	Version = "augur.verdict/v0"
	// BlockVersion is the version of the block the summary carries.
	BlockVersion = "augur.vigil-block/v0"
	// Source is the authority slug for Augur.
	Source = "augur"
	// MaxAlerts caps alerts[] in the block.
	MaxAlerts = 50
)

var (
	versionShape  = regexp.MustCompile(`^[a-z][a-z0-9._-]*/v[0-9][a-z0-9]*$`)
	stampPattern  = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?Z$`)
	digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	declPattern   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	namePattern   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_:]{0,127}$`)
	slugPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	rulePattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	shortPattern  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	targetPattern = regexp.MustCompile(`^[A-Za-z0-9/._ -]{1,64}$`)

	// reasonCodes is the closed enum of the vendored verdict schema. A code
	// outside it is a value the pinned contract refuses; a new one arrives with
	// a re-vendored schema, as the contract says.
	reasonCodes = []string{
		"alert_clock_skew", "alertmanager_stale", "alertmanager_unreachable",
		"alerts_over_cap", "announced_dark_expired", "escalate_both_views",
		"escalate_single_view", "escalate_views_split", "escalate_within_hold",
		"evaluation_clock_backwards", "heartbeat", "held_announced_dark",
		"held_expected_dark", "held_known", "inhibited",
		"node_exporter_down_both_views", "node_exporter_down_single_view",
		"node_exporter_views_split", "node_exporter_within_hold",
		"observability_blind", "rule_matched", "silenced", "unmapped_host",
		"unmatched_default", "watchdog_missing", "watchdog_only",
	}

	timeSources   = []string{"flag", "wall"}
	sourceStates  = []string{"ok", "unreachable", "stale"}
	alertStatuses = []string{"active", "suppressed"}
)

// Document is what Vigil takes from augur.verdict/v0. Severity is the colour
// Augur published; nothing here is derived from the alert detail.
type Document struct {
	GeneratedAt  time.Time
	Overall      string
	Reasons      []string
	PolicySHA256 string
	Watchdog     Watchdog
	Sources      []AlertSource
	Alerts       []Alert
	// Observed, ValidFor and Declaration are the testimony header. Each is nil
	// when the document leaves it out, and Declaration also when it is null.
	Observed    *bool
	ValidFor    *int
	Declaration *string
}

// Watchdog is the heartbeat as published.
type Watchdog struct {
	Seen     bool
	LastSeen *time.Time
}

// AlertSource is one alert source Augur read.
type AlertSource struct {
	ID     string
	State  string
	LastOK *time.Time
	Count  int
}

// Alert is one alert as published, reasons in the order given.
type Alert struct {
	Name string
	Host string
	// Target names the thing on the host the alert is about, when Augur
	// published one. Empty means the key was absent.
	Target   string
	Severity string
	Expected bool
	Status   string
	StartsAt time.Time
	Replicas []string
	RuleID   *string
	Reasons  []string
}

// wire is the document as read. Every member the vendored schema requires is
// a pointer, so an absent one is told from a present one; every member that may
// be null keeps its raw value, so null is told from absent. Members the schema
// does not name are ignored: v0 changes additively, and a reader that refused a
// member it does not know would break on a document that is still v0.
type wire struct {
	APIVersion   *string        `json:"apiVersion"`
	GeneratedAt  *string        `json:"generated_at"`
	Observed     jsontext.Value `json:"observed"`
	ValidFor     jsontext.Value `json:"valid_for"`
	Declaration  jsontext.Value `json:"declaration"`
	TimeSource   *string        `json:"time_source"`
	Overall      *string        `json:"overall"`
	PolicySHA256 *string        `json:"policy_sha256"`
	Reasons      *codeList      `json:"reasons"`
	Watchdog     *wireWatchdog  `json:"watchdog"`
	Sources      *sourceList    `json:"sources"`
	Alerts       *alertList     `json:"alerts"`
}

// sourceList and alertList hold what the lists are checked into. Each element
// is checked as it is read, so a body full of refused elements is refused at
// its first one rather than after all of them are built.
type (
	sourceList []AlertSource
	alertList  []Alert
)

// UnmarshalJSONFrom implements json.UnmarshalerFrom.
func (l *sourceList) UnmarshalJSONFrom(dec *jsontext.Decoder) (err error) {
	*l, err = jsonbound.Each(dec, func(i int, s *wireSource) (AlertSource, error) {
		source, err := s.check()
		if err != nil {
			return AlertSource{}, fmt.Errorf("sources[%d]: %w", i, err)
		}
		return source, nil
	})
	return err
}

// UnmarshalJSONFrom implements json.UnmarshalerFrom.
func (l *alertList) UnmarshalJSONFrom(dec *jsontext.Decoder) (err error) {
	*l, err = jsonbound.Each(dec, func(i int, a *wireAlert) (Alert, error) {
		alert, err := a.check()
		if err != nil {
			return Alert{}, fmt.Errorf("alerts[%d]: %w", i, err)
		}
		return alert, nil
	})
	return err
}

// codeList and replicaList are lists of distinct strings, each checked as it
// is read: a reason code against the contract's closed enum, never
// interpreted, and a replica against the slug pattern.
type (
	codeList    []string
	replicaList []string
)

// UnmarshalJSONFrom implements json.UnmarshalerFrom.
func (l *codeList) UnmarshalJSONFrom(dec *jsontext.Decoder) (err error) {
	*l, err = jsonbound.Strings(dec, func(code string) bool { return slices.Contains(reasonCodes, code) })
	return err
}

// UnmarshalJSONFrom implements json.UnmarshalerFrom.
func (l *replicaList) UnmarshalJSONFrom(dec *jsontext.Decoder) (err error) {
	*l, err = jsonbound.Strings(dec, slugPattern.MatchString)
	return err
}

type wireWatchdog struct {
	Seen     *bool          `json:"seen"`
	LastSeen jsontext.Value `json:"last_seen"`
	Deadman  jsontext.Value `json:"deadman_since"`
}

type wireSource struct {
	ID     *string        `json:"id"`
	State  *string        `json:"state"`
	LastOK jsontext.Value `json:"last_ok"`
	Count  *int           `json:"alert_count"`
}

type wireAlert struct {
	Name           *string        `json:"name"`
	Host           *string        `json:"host"`
	Target         jsontext.Value `json:"target"`
	Severity       *string        `json:"severity"`
	SourceSeverity jsontext.Value `json:"source_severity"`
	Expected       *bool          `json:"expected"`
	Status         *string        `json:"status"`
	StartsAt       *string        `json:"starts_at"`
	Replicas       *replicaList   `json:"replicas"`
	RuleID         jsontext.Value `json:"rule_id"`
	Reasons        *codeList      `json:"reasons"`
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

// document holds every member to the vendored contract. Each check is the
// schema's own clause: a member it requires, a value in its enum, a string its
// pattern admits, a list it says is unique.
func (w *wire) document() (*Document, error) {
	generated, err := stampOf("generated_at", w.GeneratedAt)
	if err != nil {
		return nil, err
	}
	overall, err := oneOf("overall", w.Overall, exitcode.Severities)
	if err != nil {
		return nil, err
	}
	if _, err := oneOf("time_source", w.TimeSource, timeSources); err != nil {
		return nil, err
	}
	digest, err := digestOf(w.PolicySHA256)
	if err != nil {
		return nil, err
	}
	reasons, err := checkReasons(w.Reasons)
	if err != nil {
		return nil, err
	}
	watchdog, err := checkWatchdog(w.Watchdog)
	if err != nil {
		return nil, err
	}
	sources, err := checkSources(w.Sources)
	if err != nil {
		return nil, err
	}
	alerts, err := checkAlerts(w.Alerts)
	if err != nil {
		return nil, err
	}
	doc := &Document{
		GeneratedAt:  generated,
		Overall:      overall,
		Reasons:      reasons,
		PolicySHA256: digest,
		Watchdog:     watchdog,
		Sources:      sources,
		Alerts:       alerts,
	}
	if err := doc.readHeader(w); err != nil {
		return nil, err
	}
	return doc, nil
}

// readHeader reads the members the contract makes optional.
func (d *Document) readHeader(w *wire) (err error) {
	if d.Observed, err = optional[bool]("observed", w.Observed); err != nil {
		return err
	}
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

// checkWatchdog reads the heartbeat. seen is required; last_seen is required
// and may be null; deadman_since is optional and may not.
func checkWatchdog(w *wireWatchdog) (Watchdog, error) {
	if w == nil {
		return Watchdog{}, errors.New("watchdog is missing")
	}
	if w.Seen == nil {
		return Watchdog{}, errors.New("watchdog.seen is missing")
	}
	last, err := stampMember("watchdog.last_seen", w.LastSeen)
	if err != nil {
		return Watchdog{}, err
	}
	if _, err := stampOptional("watchdog.deadman_since", w.Deadman); err != nil {
		return Watchdog{}, err
	}
	return Watchdog{Seen: *w.Seen, LastSeen: last}, nil
}

// checkSources wants the alert sources, checked as they were read and kept in
// the order published.
func checkSources(list *sourceList) ([]AlertSource, error) {
	if list == nil {
		return nil, errors.New("sources is missing")
	}
	return *list, nil
}

func (s *wireSource) check() (AlertSource, error) {
	if s.ID == nil || *s.ID == "" {
		return AlertSource{}, errors.New("id is missing or empty")
	}
	state, err := oneOf("state", s.State, sourceStates)
	if err != nil {
		return AlertSource{}, err
	}
	last, err := stampMember("last_ok", s.LastOK)
	if err != nil {
		return AlertSource{}, err
	}
	if s.Count == nil {
		return AlertSource{}, errors.New("alert_count is missing")
	}
	if *s.Count < 0 {
		return AlertSource{}, errors.New("alert_count is negative")
	}
	return AlertSource{ID: *s.ID, State: state, LastOK: last, Count: *s.Count}, nil
}

// checkAlerts wants the alerts, checked as they were read and kept in the
// order published.
func checkAlerts(list *alertList) ([]Alert, error) {
	if list == nil {
		return nil, errors.New("alerts is missing")
	}
	return *list, nil
}

// check builds one alert. Every member is dereferenced only after the check
// that refuses it when absent.
func (a *wireAlert) check() (Alert, error) {
	if err := a.checkIdentity(); err != nil {
		return Alert{}, err
	}
	target, err := a.checkTarget()
	if err != nil {
		return Alert{}, err
	}
	if err := a.checkColour(); err != nil {
		return Alert{}, err
	}
	if err := a.checkState(); err != nil {
		return Alert{}, err
	}
	starts, err := a.checkTime()
	if err != nil {
		return Alert{}, err
	}
	rule, err := a.checkLists()
	if err != nil {
		return Alert{}, err
	}
	return Alert{
		Name:     *a.Name,
		Host:     *a.Host,
		Target:   target,
		Severity: *a.Severity,
		Expected: *a.Expected,
		Status:   *a.Status,
		StartsAt: starts,
		Replicas: *a.Replicas,
		RuleID:   rule,
		Reasons:  *a.Reasons,
	}, nil
}

func (a *wireAlert) checkIdentity() error {
	if a.Name == nil || !namePattern.MatchString(*a.Name) {
		return errors.New("name is not an alert name")
	}
	if a.Host == nil || !slugPattern.MatchString(*a.Host) {
		return errors.New("host is not a slug")
	}
	return nil
}

// checkTarget reads the optional target: absent is no target, and a present
// one is a string within the contract's bound. Null is not a way of leaving it
// out.
func (a *wireAlert) checkTarget() (string, error) {
	if a.Target == nil {
		return "", nil
	}
	if a.Target.Kind() == jsontext.KindNull {
		return "", errors.New("target is null")
	}
	var value string
	if err := json.Unmarshal(a.Target, &value, jsonbound.Option()); err != nil {
		return "", errors.New("target is not a string")
	}
	if !targetPattern.MatchString(value) {
		return "", errors.New("target is not a target")
	}
	if strings.HasPrefix(value, " ") || strings.HasSuffix(value, " ") || strings.Contains(value, "  ") {
		return "", errors.New("target has a leading, trailing or repeated space")
	}
	return value, nil
}

func (a *wireAlert) checkColour() error {
	if _, err := oneOf("severity", a.Severity, exitcode.Severities); err != nil {
		return err
	}
	if a.SourceSeverity == nil {
		return errors.New("source_severity is missing")
	}
	source, err := nullableText("source_severity", a.SourceSeverity)
	if err != nil {
		return err
	}
	if source != nil && !shortPattern.MatchString(*source) {
		return errors.New("source_severity is not a short identifier")
	}
	return nil
}

func (a *wireAlert) checkState() error {
	if a.Expected == nil {
		return errors.New("expected is missing")
	}
	_, err := oneOf("status", a.Status, alertStatuses)
	return err
}

func (a *wireAlert) checkTime() (time.Time, error) {
	if a.StartsAt == nil {
		return time.Time{}, errors.New("starts_at is missing")
	}
	return parseStamp("starts_at", *a.StartsAt)
}

// checkLists reads replicas, rule_id and reasons, and returns rule_id, which
// the projection carries as published.
func (a *wireAlert) checkLists() (*string, error) {
	if a.Replicas == nil {
		return nil, errors.New("replicas is missing")
	}
	if a.RuleID == nil {
		return nil, errors.New("rule_id is missing")
	}
	rule, err := nullableText("rule_id", a.RuleID)
	if err != nil {
		return nil, err
	}
	if rule != nil && !rulePattern.MatchString(*rule) {
		return nil, errors.New("rule_id is not a rule id")
	}
	if a.Reasons == nil {
		return nil, errors.New("reasons is missing")
	}
	return rule, nil
}

// checkReasons reads the top-level rollup, which is required. Its codes were
// held to the enum, and to appearing once, as they were read.
func checkReasons(codes *codeList) ([]string, error) {
	if codes == nil {
		return nil, errors.New("reasons is missing")
	}
	return *codes, nil
}

// oneOf refuses an absent member and a value outside the contract's enum.
func oneOf(name string, value *string, allowed []string) (string, error) {
	if value == nil {
		return "", fmt.Errorf("%s is missing", name)
	}
	if !slices.Contains(allowed, *value) {
		return "", fmt.Errorf("%s is not one of the contract's values", name)
	}
	return *value, nil
}

// digestOf refuses an absent policy digest and one that is not 64 hex digits.
func digestOf(value *string) (string, error) {
	if value == nil {
		return "", errors.New("policy_sha256 is missing")
	}
	if !digestPattern.MatchString(*value) {
		return "", errors.New("policy_sha256 is not a sha256 hex digest")
	}
	return *value, nil
}

// stampOf reads a required timestamp.
func stampOf(name string, value *string) (time.Time, error) {
	if value == nil {
		return time.Time{}, fmt.Errorf("%s is missing", name)
	}
	return parseStamp(name, *value)
}

// parseStamp wants RFC 3339 in UTC. The pattern refuses the offsets and the
// comma fraction that time.Parse accepts; Parse refuses impossible dates.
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

// stampMember reads a timestamp member the schema requires and allows to be
// null.
func stampMember(name string, raw jsontext.Value) (*time.Time, error) {
	if raw == nil {
		return nil, fmt.Errorf("%s is missing", name)
	}
	if raw.Kind() == jsontext.KindNull {
		return nil, nil
	}
	var value string
	if err := json.Unmarshal(raw, &value, jsonbound.Option()); err != nil {
		return nil, fmt.Errorf("%s is not a string", name)
	}
	at, err := parseStamp(name, value)
	if err != nil {
		return nil, err
	}
	return &at, nil
}

// stampOptional reads a timestamp member that may be left out and may not be
// null.
func stampOptional(name string, raw jsontext.Value) (*time.Time, error) {
	if raw == nil {
		return nil, nil
	}
	if raw.Kind() == jsontext.KindNull {
		return nil, fmt.Errorf("%s is null", name)
	}
	var value string
	if err := json.Unmarshal(raw, &value, jsonbound.Option()); err != nil {
		return nil, fmt.Errorf("%s is not a string", name)
	}
	at, err := parseStamp(name, value)
	if err != nil {
		return nil, err
	}
	return &at, nil
}

// optional decodes a member that may be left out. Absent is nil; null is not a
// way of leaving it out.
func optional[T any](name string, raw jsontext.Value) (*T, error) {
	if raw == nil {
		return nil, nil
	}
	if raw.Kind() == jsontext.KindNull {
		return nil, fmt.Errorf("%s is null", name)
	}
	value := new(T)
	if err := json.Unmarshal(raw, value, jsonbound.Option()); err != nil {
		return nil, fmt.Errorf("%s is not the contract's type", name)
	}
	return value, nil
}

// optionalCount reads valid_for: optional, a whole number, at least one.
func optionalCount(raw jsontext.Value) (*int, error) {
	value, err := optional[int]("valid_for", raw)
	if err != nil || value == nil {
		return value, err
	}
	if *value < 1 {
		return nil, errors.New("valid_for is less than 1")
	}
	return value, nil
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

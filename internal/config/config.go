// Package config loads the two documents Vigil is configured with:
// vigil.config/v0, which names the backends, the authorities, the tolerance for
// stale documents and the named queries, and vigil.overlay/v0, which holds the
// addresses and the host mapping and is never tracked in the repository.
//
// The loader is strict: an unknown key, an unknown major, a duplicate id or a
// malformed value is an error, because a typo that silently drops a backend
// would otherwise read as a healthy mesh with nothing in it. The Go checks
// mirror schema/, and the fixture tests prove the two agree; the binary never
// runs the JSON Schema validator.
package config

import (
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Hedronite/vigil/internal/exitcode"
	"go.yaml.in/yaml/v3"
)

// API versions and defaults.
const (
	ConfigMajor   = "vigil.config/v0"
	OverlayMajor  = "vigil.overlay/v0"
	DefaultListen = "127.0.0.1:10082"
	// DefaultQueryTimeout and DefaultMaxSeries apply when a named query leaves
	// them out. The maxima are the contract's limits, not preferences.
	DefaultQueryTimeout = "5s"
	DefaultMaxSeries    = 200
	MaxQueryTimeout     = "10s"
	maxSeriesCap        = 200
	maxExprLength       = 2048
	// The freshness defaults apply to every key a config leaves out, the
	// whole block included.
	DefaultStaleAfter        = "120s"
	DefaultSkewBudget        = "10s"
	DefaultDeclarationGraceS = 240
	maxDeclarationGraceS     = 86400
)

// Error is a configuration failure that already knows its exit code: a bad
// document is a usage error (3), an unspecified listen address is a startup
// refusal (5).
type Error struct {
	Code  int
	File  string
	Field string
	Msg   string
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString(e.File)
	if e.Field != "" {
		b.WriteString(": ")
		b.WriteString(e.Field)
	}
	b.WriteString(": ")
	b.WriteString(e.Msg)
	return b.String()
}

func usageErr(file, field, format string, a ...any) *Error {
	return &Error{Code: exitcode.Usage, File: file, Field: field, Msg: fmt.Sprintf(format, a...)}
}

func startupErr(file, field, format string, a ...any) *Error {
	return &Error{Code: exitcode.Startup, File: file, Field: field, Msg: fmt.Sprintf(format, a...)}
}

// Config is vigil.config/v0 with defaults applied.
type Config struct {
	APIVersion  string      `yaml:"apiVersion"`
	Declaration *string     `yaml:"declaration"`
	Listen      string      `yaml:"listen"`
	Backends    []Backend   `yaml:"backends"`
	Authorities []Authority `yaml:"authorities"`
	Sources     []Source    `yaml:"sources"`
	Queries     []Query     `yaml:"queries"`
	Freshness   *Freshness  `yaml:"freshness"`
	Tokens      *Tokens     `yaml:"tokens"`

	file string
}

// Backend is one named backend. It has no address: the address lives in the
// overlay, keyed by Id.
type Backend struct {
	ID      string `yaml:"id"`
	Kind    string `yaml:"kind"`
	Vantage string `yaml:"vantage"`
}

// Authority is a document whose own severity is combined into the summary.
type Authority struct {
	ID         string             `yaml:"id"`
	Via        string             `yaml:"via"`
	PathRef    string             `yaml:"path_ref"`
	StaleAfter string             `yaml:"stale_after"`
	Vantages   []AuthorityVantage `yaml:"vantages"`
}

// AuthorityVantage is one pushed Simplex vantage: its public slug and the file
// holding its own testimony token.
type AuthorityVantage struct {
	Slug      string `yaml:"slug"`
	TokenFile string `yaml:"token_file"`
}

// ViaEffective is file when via is empty or file; otherwise push.
func (a Authority) ViaEffective() string {
	if a.Via == "" || a.Via == "file" {
		return "file"
	}
	return a.Via
}

// Source is an informational document that never colours the summary.
type Source struct {
	ID         string       `yaml:"id"`
	Via        string       `yaml:"via"`
	PathRef    string       `yaml:"path_ref"`
	StaleAfter string       `yaml:"stale_after"`
	Hosts      []SourceHost `yaml:"hosts"`
}

// DefaultSourceStaleAfter is how long a pushed Cubit source's document stands
// when the config does not shorten it.
const DefaultSourceStaleAfter = "900s"

// StaleAfterSeconds is the source's stale_after in whole seconds, defaulted.
func (s Source) StaleAfterSeconds() int {
	if s.StaleAfter == "" {
		return 900
	}
	seconds, err := strconv.Atoi(strings.TrimSuffix(s.StaleAfter, "s"))
	if err != nil {
		return 900
	}
	return seconds
}

// SourceHost is one Cubit build host: its public slug and the file holding its
// own token.
type SourceHost struct {
	Slug      string `yaml:"slug"`
	TokenFile string `yaml:"token_file"`
}

// ViaEffective is file when via is empty or file; otherwise push.
func (s Source) ViaEffective() string {
	if s.Via == "" || s.Via == "file" {
		return "file"
	}
	return s.Via
}

// Query is a named PromQL query. Expr may contain only the literal {{.host}}.
type Query struct {
	Name      string `yaml:"name"`
	Backend   string `yaml:"backend"`
	Expr      string `yaml:"expr"`
	Timeout   string `yaml:"timeout"`
	MaxSeries int    `yaml:"max_series"`
}

// Freshness holds the global age bound for authority documents, the clock
// difference tolerated before it is reported, and how long a changed
// declaration may differ from a witness before the drift counts.
type Freshness struct {
	StaleAfter        string   `yaml:"stale_after"`
	SkewBudget        string   `yaml:"skew_budget"`
	DeclarationGraceS *Seconds `yaml:"declaration_grace_s"`
}

// Seconds is a whole number of seconds. The decoder would truncate 1.5 to 1,
// so anything but an integer literal is refused.
type Seconds int

// UnmarshalYAML accepts an integer literal only.
func (s *Seconds) UnmarshalYAML(node *yaml.Node) error {
	if node.ShortTag() != "!!int" {
		return fmt.Errorf("line %d: want whole seconds, got %q", node.Line, node.Value)
	}
	return node.Decode((*int)(s))
}

// Tokens holds the paths to the read, signal and testimony tokens.
type Tokens struct {
	ReadFile      string `yaml:"read_file"`
	SignalFile    string `yaml:"signal_file"`
	TestimonyFile string `yaml:"testimony_file"`
}

// Overlay is vigil.overlay/v0: the only place an address exists, plus the map
// from a target instance label to a public slug.
type Overlay struct {
	APIVersion string           `yaml:"apiVersion"`
	Backends   []OverlayBackend `yaml:"backends"`
	Hosts      []OverlayHost    `yaml:"hosts"`

	file string
}

// OverlayBackend binds a backend id from the config to an address.
type OverlayBackend struct {
	ID      string `yaml:"id"`
	Address string `yaml:"address"`
}

// OverlayHost maps the instance labels a backend reports onto one public slug.
type OverlayHost struct {
	Slug      string   `yaml:"slug"`
	Instances []string `yaml:"instances"`
}

var (
	slugPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	// pushHostPattern bounds a pushed Cubit host: "cubit-" plus the host must
	// still be a summary subject slug, so the host is at most 26 characters.
	pushHostPattern    = regexp.MustCompile(`^[a-z][a-z0-9-]{0,25}$`)
	declarationPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	durationPattern    = regexp.MustCompile(`^[1-9][0-9]{0,3}s$`)
	// skewPattern is 1s to 300s.
	skewPattern    = regexp.MustCompile(`^([1-9]|[1-9][0-9]|[12][0-9]{2}|300)s$`)
	timeoutPattern = regexp.MustCompile(`^([1-9]|10)s$`)
	// exprPattern permits braces only as the literal {{.host}}; a label
	// selector such as up{job="node"} still passes.
	exprPattern     = regexp.MustCompile(`^([^{]|\{[^{]|\{\{\.host\}\}|\{$)*$`)
	locatorPattern  = regexp.MustCompile(`^(env:[A-Z][A-Z0-9_]{1,63}|/[A-Za-z0-9._/-]{1,255})$`)
	instancePattern = regexp.MustCompile(`^[A-Za-z0-9._:\[\]-]{1,255}$`)
	jobPattern      = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
)

// Load reads and validates vigil.config/v0.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, usageErr(path, "", "read config: %v", err)
	}
	var c Config
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, usageErr(path, "", "decode config: %v", err)
	}
	c.file = path
	if err := c.validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

func (c *Config) validate() error {
	if err := c.validateHeader(); err != nil {
		return err
	}
	backendIDs, err := c.validateBackends()
	if err != nil {
		return err
	}
	if err := c.validateAuthorities(); err != nil {
		return err
	}
	if err := c.validateSources(); err != nil {
		return err
	}
	if err := c.checkFreshness(); err != nil {
		return err
	}
	if err := c.validateQueries(backendIDs); err != nil {
		return err
	}
	return c.validateTokens()
}

// validateHeader checks the version, declaration, listen default and bind.
func (c *Config) validateHeader() error {
	if c.APIVersion != ConfigMajor {
		return usageErr(c.file, "apiVersion", "want %q, got %q", ConfigMajor, c.APIVersion)
	}
	if err := c.checkDeclaration(); err != nil {
		return err
	}
	if c.Listen == "" {
		c.Listen = DefaultListen
	}
	return checkListen(c.file, c.Listen)
}

// validateBackends checks each backend and returns the declared ids.
func (c *Config) validateBackends() (map[string]bool, error) {
	backendIDs := map[string]bool{}
	for i, b := range c.Backends {
		field := fmt.Sprintf("backends[%d]", i)
		if !slugPattern.MatchString(b.ID) {
			return nil, usageErr(c.file, field+".id", "%q is not a slug", b.ID)
		}
		if backendIDs[b.ID] {
			return nil, usageErr(c.file, field+".id", "duplicate id %q", b.ID)
		}
		backendIDs[b.ID] = true
		if !knownBackendKind(b.Kind) {
			return nil, usageErr(c.file, field+".kind", "want prom or grafana, got %q", b.Kind)
		}
		if !validOptionalSlug(b.Vantage) {
			return nil, usageErr(c.file, field+".vantage", "%q is not a slug", b.Vantage)
		}
	}
	return backendIDs, nil
}

func knownBackendKind(kind string) bool { return kind == "prom" || kind == "grafana" }

func validOptionalSlug(value string) bool { return value == "" || slugPattern.MatchString(value) }

// validateQueries checks query names, backends, expressions, timeouts and caps.
func (c *Config) validateQueries(backendIDs map[string]bool) error {
	names := map[string]bool{}
	for i := range c.Queries {
		if err := c.validateQuery(i, backendIDs, names); err != nil {
			return err
		}
	}
	return nil
}

func (c *Config) validateQuery(i int, backendIDs, names map[string]bool) error {
	q := &c.Queries[i]
	field := fmt.Sprintf("queries[%d]", i)
	if !jobPattern.MatchString(q.Name) {
		return usageErr(c.file, field+".name", "%q is not a name", q.Name)
	}
	if names[q.Name] {
		return usageErr(c.file, field+".name", "duplicate name %q", q.Name)
	}
	names[q.Name] = true
	if !backendIDs[q.Backend] {
		return usageErr(c.file, field+".backend", "no backend %q", q.Backend)
	}
	if err := validateQueryExpr(c.file, field, q.Expr); err != nil {
		return err
	}
	if q.Timeout == "" {
		q.Timeout = DefaultQueryTimeout
	}
	if !timeoutPattern.MatchString(q.Timeout) {
		return usageErr(c.file, field+".timeout", "want 1s to %s, got %q", MaxQueryTimeout, q.Timeout)
	}
	if q.MaxSeries == 0 {
		q.MaxSeries = DefaultMaxSeries
	}
	if err := validateMaxSeries(c.file, field, q.MaxSeries); err != nil {
		return err
	}
	return nil
}

func validateQueryExpr(file, field, expr string) error {
	if len(expr) == 0 || len(expr) > maxExprLength {
		return usageErr(file, field+".expr", "want 1 to %d bytes", maxExprLength)
	}
	if strings.ContainsAny(expr, "\r\n") {
		return usageErr(file, field+".expr", "must be a single line")
	}
	if !exprPattern.MatchString(expr) {
		return usageErr(file, field+".expr", "only the literal {{.host}} may appear in braces")
	}
	return nil
}

func validateMaxSeries(file, field string, n int) error {
	if n < 1 || n > maxSeriesCap {
		return usageErr(file, field+".max_series", "want 1 to %d, got %d", maxSeriesCap, n)
	}
	return nil
}

// validateSources checks the informational sources. A Scry source is read from
// a file; a Cubit source is either a file or a push from one to sixteen hosts,
// each with its own token file, and a pushed one forbids path_ref.
func (c *Config) validateSources() error {
	seen := map[string]bool{}
	for i, s := range c.Sources {
		field := fmt.Sprintf("sources[%d]", i)
		switch s.ID {
		case "scry", "cubit":
		default:
			return usageErr(c.file, field+".id", "want scry or cubit, got %q", s.ID)
		}
		if seen[s.ID] {
			return usageErr(c.file, field+".id", "duplicate id %q", s.ID)
		}
		seen[s.ID] = true
		if err := c.checkSource(field, s); err != nil {
			return err
		}
	}
	return nil
}

// checkSource checks one informational source against its transport.
func (c *Config) checkSource(field string, s Source) error {
	if s.ID == "scry" {
		if s.ViaEffective() != "file" {
			return usageErr(c.file, field+".via", "scry is read from a file")
		}
		if len(s.Hosts) > 0 {
			return usageErr(c.file, field+".hosts", "scry takes no hosts")
		}
		if s.StaleAfter != "" {
			return usageErr(c.file, field+".stale_after", "scry takes no stale_after")
		}
		return checkLocator(c.file, field+".path_ref", s.PathRef)
	}
	if s.ViaEffective() == "push" {
		return c.checkCubitPush(field, s)
	}
	if s.StaleAfter != "" {
		return usageErr(c.file, field+".stale_after", "only a pushed source takes stale_after")
	}
	if s.Via != "" && s.Via != "file" {
		return usageErr(c.file, field+".via", "want file or push, got %q", s.Via)
	}
	if len(s.Hosts) > 0 {
		return usageErr(c.file, field+".hosts", "a file source takes no hosts")
	}
	return checkLocator(c.file, field+".path_ref", s.PathRef)
}

// checkCubitPush checks a pushed Cubit source: no path_ref, and one to sixteen
// hosts with distinct slugs and a token file each.
func (c *Config) checkCubitPush(field string, s Source) error {
	if s.PathRef != "" {
		return usageErr(c.file, field+".path_ref", "a pushed source forbids path_ref")
	}
	if s.StaleAfter != "" && !durationPattern.MatchString(s.StaleAfter) {
		return usageErr(c.file, field+".stale_after", "%q is not a duration in seconds", s.StaleAfter)
	}
	if len(s.Hosts) < 1 || len(s.Hosts) > 16 {
		return usageErr(c.file, field+".hosts", "want 1 to 16 hosts, got %d", len(s.Hosts))
	}
	seen := map[string]bool{}
	for j, h := range s.Hosts {
		hostField := fmt.Sprintf("%s.hosts[%d]", field, j)
		if !pushHostPattern.MatchString(h.Slug) {
			return usageErr(c.file, hostField+".slug", "%q is not a slug of at most 26 characters (a drift witness is cubit- plus the host)", h.Slug)
		}
		if seen[h.Slug] {
			return usageErr(c.file, hostField+".slug", "duplicate host %q", h.Slug)
		}
		seen[h.Slug] = true
		if err := checkLocator(c.file, hostField+".token_file", h.TokenFile); err != nil {
			return err
		}
	}
	return nil
}

func (c *Config) validateAuthorities() error {
	if len(c.Authorities) == 0 {
		return usageErr(c.file, "authorities", "at least one authority is required")
	}
	seen := map[string]bool{}
	var anyPush bool
	for i, a := range c.Authorities {
		push, err := checkAuthority(c.file, fmt.Sprintf("authorities[%d]", i), a, seen)
		if err != nil {
			return err
		}
		anyPush = anyPush || push
	}
	return requireTestimonyToken(c.file, c, anyPush)
}

func checkAuthority(file, field string, a Authority, seen map[string]bool) (bool, error) {
	switch a.ID {
	case "simplex", "augur":
	default:
		return false, usageErr(file, field+".id", "want simplex or augur, got %q", a.ID)
	}
	if seen[a.ID] {
		return false, usageErr(file, field+".id", "duplicate id %q", a.ID)
	}
	seen[a.ID] = true
	push, err := checkAuthorityVia(file, field, a)
	if err != nil {
		return false, err
	}
	if a.StaleAfter != "" && !durationPattern.MatchString(a.StaleAfter) {
		return push, usageErr(file, field+".stale_after", "%q is not a duration in seconds", a.StaleAfter)
	}
	if err := checkAuthorityVantages(file, field, a, push); err != nil {
		return push, err
	}
	return push, nil
}

// checkAuthorityVantages checks the optional per-vantage push form: simplex
// only, one to sixteen slugs with distinct token files.
func checkAuthorityVantages(file, field string, a Authority, push bool) error {
	if a.Vantages == nil {
		return nil
	}
	if !push || a.ID != "simplex" {
		return usageErr(file, field+".vantages", "only a pushed simplex authority takes vantages")
	}
	if len(a.Vantages) < 1 || len(a.Vantages) > 16 {
		return usageErr(file, field+".vantages", "want 1 to 16 vantages, got %d", len(a.Vantages))
	}
	seen := map[string]bool{}
	for j, v := range a.Vantages {
		vantageField := fmt.Sprintf("%s.vantages[%d]", field, j)
		if !slugPattern.MatchString(v.Slug) {
			return usageErr(file, vantageField+".slug", "%q is not a slug", v.Slug)
		}
		if seen[v.Slug] {
			return usageErr(file, vantageField+".slug", "duplicate vantage %q", v.Slug)
		}
		seen[v.Slug] = true
		if err := checkLocator(file, vantageField+".token_file", v.TokenFile); err != nil {
			return err
		}
	}
	return nil
}

func checkAuthorityVia(file, field string, a Authority) (bool, error) {
	via := a.ViaEffective()
	switch via {
	case "file":
		if err := checkLocator(file, field+".path_ref", a.PathRef); err != nil {
			return false, err
		}
	case "push":
		if a.PathRef != "" {
			return true, usageErr(file, field+".path_ref", "forbidden when via is push")
		}
	default:
		return false, usageErr(file, field+".via", "want file or push, got %q", a.Via)
	}
	return via == "push", nil
}

func requireTestimonyToken(file string, c *Config, anyPush bool) error {
	if !anyPush {
		return nil
	}
	if c.Tokens == nil || c.Tokens.TestimonyFile == "" {
		return usageErr(file, "tokens.testimony_file", "required when any authority uses push")
	}
	return nil
}

func (c *Config) validateTokens() error {
	if c.Tokens == nil {
		return nil
	}
	for _, loc := range []struct {
		field string
		value string
	}{
		{"tokens.read_file", c.Tokens.ReadFile},
		{"tokens.signal_file", c.Tokens.SignalFile},
		{"tokens.testimony_file", c.Tokens.TestimonyFile},
	} {
		if loc.value == "" {
			continue
		}
		if err := checkLocator(c.file, loc.field, loc.value); err != nil {
			return err
		}
	}
	return nil
}

// checkDeclaration verifies the optional SHA-256 watch declaration digest.
func (c *Config) checkDeclaration() error {
	if c.Declaration != nil && !declarationPattern.MatchString(*c.Declaration) {
		return usageErr(c.file, "declaration", "must match ^sha256:[0-9a-f]{64}$")
	}
	return nil
}

// checkFreshness applies the freshness defaults and checks the bounds.
func (c *Config) checkFreshness() error {
	if c.Freshness == nil {
		c.Freshness = &Freshness{}
	}
	f := c.Freshness
	f.applyDefaults()
	if !durationPattern.MatchString(f.StaleAfter) {
		return usageErr(c.file, "freshness.stale_after", "%q is not a duration in seconds", f.StaleAfter)
	}
	if !skewPattern.MatchString(f.SkewBudget) {
		return usageErr(c.file, "freshness.skew_budget", "want 1s to 300s, got %q", f.SkewBudget)
	}
	if grace := *f.DeclarationGraceS; grace < 0 || grace > maxDeclarationGraceS {
		return usageErr(c.file, "freshness.declaration_grace_s", "want 0 to %d, got %d", maxDeclarationGraceS, grace)
	}
	return nil
}

// applyDefaults fills the keys the document left out. A grace of zero is a
// choice, not an omission, which is why that field is a pointer.
func (f *Freshness) applyDefaults() {
	if f.StaleAfter == "" {
		f.StaleAfter = DefaultStaleAfter
	}
	if f.SkewBudget == "" {
		f.SkewBudget = DefaultSkewBudget
	}
	if f.DeclarationGraceS == nil {
		grace := Seconds(DefaultDeclarationGraceS)
		f.DeclarationGraceS = &grace
	}
}

// checkListen rejects every spelling of a wildcard. netip decides whether an
// address is unspecified, which covers 0.0.0.0, ::, every zero-spelled IPv6
// form and the IPv4-mapped forms; a value with no host at all is the remaining
// spelling. A wildcard is a refusal to start (5), not a typo (3).
func checkListen(file, value string) error {
	if strings.HasPrefix(value, ":") || value == "" {
		return startupErr(file, "listen", "a wildcard address is refused; bind one address")
	}
	ap, err := netip.ParseAddrPort(value)
	if err != nil {
		return usageErr(file, "listen", "want ip:port, got %q", value)
	}
	if ap.Addr().IsUnspecified() || (ap.Addr().Is4In6() && ap.Addr().Unmap().IsUnspecified()) {
		return startupErr(file, "listen", "a wildcard address is refused; bind one address")
	}
	if ap.Port() == 0 {
		return usageErr(file, "listen", "port 0 is not a listen port")
	}
	return nil
}

// checkLocator accepts an environment indirection or an absolute path. A URL is
// not a locator, and no segment may be "." or "..": the path is read as given,
// so a traversal would step outside the file the operator named.
func checkLocator(file, field, value string) error {
	if !locatorPattern.MatchString(value) {
		return usageErr(file, field, "want env:NAME or an absolute path, got %q", value)
	}
	if strings.HasPrefix(value, "env:") {
		return nil
	}
	for seg := range strings.SplitSeq(value, "/") {
		if seg == "." || seg == ".." {
			return usageErr(file, field, "path segments may not be . or ..")
		}
	}
	return nil
}

// LoadOverlay reads and validates vigil.overlay/v0.
func LoadOverlay(path string) (*Overlay, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, usageErr(path, "", "read overlay: %v", err)
	}
	var o Overlay
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	if err := dec.Decode(&o); err != nil {
		return nil, usageErr(path, "", "decode overlay: %v", err)
	}
	o.file = path
	if err := o.validate(); err != nil {
		return nil, err
	}
	return &o, nil
}

func (o *Overlay) validate() error {
	if o.APIVersion != OverlayMajor {
		return usageErr(o.file, "apiVersion", "want %q, got %q", OverlayMajor, o.APIVersion)
	}
	if err := o.validateBackends(); err != nil {
		return err
	}
	return o.validateHosts()
}

// validateBackends checks overlay backend slugs, uniqueness and addresses.
func (o *Overlay) validateBackends() error {
	ids := map[string]bool{}
	for i, b := range o.Backends {
		field := fmt.Sprintf("backends[%d]", i)
		if !slugPattern.MatchString(b.ID) {
			return usageErr(o.file, field+".id", "%q is not a slug", b.ID)
		}
		if ids[b.ID] {
			return usageErr(o.file, field+".id", "duplicate id %q", b.ID)
		}
		ids[b.ID] = true
		if err := checkAddress(o.file, field+".address", b.Address); err != nil {
			return err
		}
	}
	return nil
}

// validateHosts checks overlay host slugs and their instance ownership.
func (o *Overlay) validateHosts() error {
	slugs := map[string]bool{}
	instances := map[string]string{}
	for i, h := range o.Hosts {
		if err := o.validateHost(i, h, slugs, instances); err != nil {
			return err
		}
	}
	return nil
}

func (o *Overlay) validateHost(i int, h OverlayHost, slugs map[string]bool, instances map[string]string) error {
	field := fmt.Sprintf("hosts[%d]", i)
	if !slugPattern.MatchString(h.Slug) {
		return usageErr(o.file, field+".slug", "%q is not a slug", h.Slug)
	}
	if slugs[h.Slug] {
		return usageErr(o.file, field+".slug", "duplicate slug %q", h.Slug)
	}
	slugs[h.Slug] = true
	if len(h.Instances) == 0 {
		return usageErr(o.file, field+".instances", "at least one instance label is required")
	}
	return o.validateInstances(field, h, instances)
}

func (o *Overlay) validateInstances(field string, h OverlayHost, instances map[string]string) error {
	for j, inst := range h.Instances {
		ifail := fmt.Sprintf("%s.instances[%d]", field, j)
		if !instancePattern.MatchString(inst) {
			return usageErr(o.file, ifail, "%q is not an instance label", inst)
		}
		if owner, ok := instances[inst]; ok {
			return usageErr(o.file, ifail, "instance %q already maps to %q", inst, owner)
		}
		instances[inst] = h.Slug
	}
	return nil
}

// checkAddress accepts an http or https base URL with no credentials, query or
// fragment, and no dot segments: the base is joined with fixed paths, so a
// traversal in it would escape the prefix the operator wrote.
func checkAddress(file, field, value string) error {
	u, err := url.Parse(value)
	if err != nil {
		return usageErr(file, field, "not a URL: %v", err)
	}
	if err := checkAddressShape(file, field, u); err != nil {
		return err
	}
	if hasDotPathSegment(u.Path) {
		return usageErr(file, field, "path segments may not be . or ..")
	}
	return nil
}

func checkAddressShape(file, field string, u *url.URL) error {
	if !validAddressScheme(u.Scheme) {
		return usageErr(file, field, "want http or https, got %q", u.Scheme)
	}
	if u.Host == "" {
		return usageErr(file, field, "no host")
	}
	if u.User != nil {
		return usageErr(file, field, "credentials are not allowed in an address")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return usageErr(file, field, "no query or fragment")
	}
	return nil
}

func validAddressScheme(s string) bool { return s == "http" || s == "https" }

func hasDotPathSegment(path string) bool {
	for seg := range strings.SplitSeq(path, "/") {
		if seg == "." || seg == ".." {
			return true
		}
	}
	return false
}

// Backend returns the named backend, if the config declares it.
func (c *Config) Backend(id string) (Backend, bool) {
	for _, b := range c.Backends {
		if b.ID == id {
			return b, true
		}
	}
	return Backend{}, false
}

// Query returns the named query, if the config declares it.
func (c *Config) Query(name string) (Query, bool) {
	for _, q := range c.Queries {
		if q.Name == name {
			return q, true
		}
	}
	return Query{}, false
}

// Address returns the address bound to a backend id.
func (o *Overlay) Address(id string) (string, bool) {
	for _, b := range o.Backends {
		if b.ID == id {
			return b.Address, true
		}
	}
	return "", false
}

// SlugFor maps a target instance label to its public slug.
func (o *Overlay) SlugFor(instance string) (string, bool) {
	for _, h := range o.Hosts {
		if slices.Contains(h.Instances, instance) {
			return h.Slug, true
		}
	}
	return "", false
}

// Bind checks the cross-document references: every overlay address names a
// backend the config declares, and every queried backend has an address.
func (o *Overlay) Bind(c *Config) error {
	for _, b := range o.Backends {
		if _, ok := c.Backend(b.ID); !ok {
			return usageErr(o.file, "backends", "no backend %q in the config", b.ID)
		}
	}
	for _, q := range c.Queries {
		if _, ok := o.Address(q.Backend); !ok {
			return usageErr(c.file, "queries."+q.Name+".backend", "backend %q has no address in the overlay", q.Backend)
		}
	}
	return nil
}

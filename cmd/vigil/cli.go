package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/Hedronite/vigil/internal/exitcode"
)

// Invocation is what a command handler receives. Handlers write the document
// to Stdout and return nil, or return an error and write nothing: the command
// layer discards Stdout on any failure, so a failed command prints no stdout.
// A summary's verdict is not a failure: see verdictExit.
type Invocation struct {
	// Name is the query name for prom query; empty for the other commands.
	Name string
	// Host is the --host slug for prom query; empty when absent.
	Host string
	// ConfigPath and OverlayPath are the --config and --overlay values.
	ConfigPath  string
	OverlayPath string
	// JSON asks for the document alone instead of the human table.
	JSON bool
	// Now is the pinned clock from --now; the zero time means use the real one.
	Now time.Time
	// Stdout collects the output; it is flushed only if the handler succeeds.
	Stdout io.Writer
}

// Handler runs one command. A returned *exitcode.Error picks the exit code and
// the machine code; any other error is an internal failure.
type Handler func(ctx context.Context, inv Invocation) error

// Handlers is the table of command bodies. The command layer owns parsing,
// validation and error output; each body owns one backend or document.
type Handlers struct {
	PromTargets    Handler
	PromQuery      Handler
	GrafanaHealth  Handler
	Sources        Handler
	Validate       Handler
	SimplexSummary Handler
	Gate           GateHandler
}

// notImplemented is the body of a command whose backend has not landed yet.
func notImplemented(context.Context, Invocation) error {
	return exitcode.Newf(exitcode.Internal, "not_implemented", "this command is not wired yet")
}

// notImplementedGate is notImplemented for the gate's own signature.
func notImplementedGate(context.Context, GateInvocation) error {
	return exitcode.Newf(exitcode.Internal, "not_implemented", "this command is not wired yet")
}

func defaultHandlers() Handlers {
	return Handlers{
		PromTargets:    notImplemented,
		PromQuery:      notImplemented,
		GrafanaHealth:  notImplemented,
		Sources:        notImplemented,
		Validate:       notImplemented,
		SimplexSummary: notImplemented,
		Gate:           notImplementedGate,
	}
}

// Shapes of the values commands accept. Both match the config schema, so a
// value that cannot be a configured name never gets past the parser.
var (
	queryNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)
	hostSlugPattern  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
)

// run builds the command tree for one invocation, runs it and returns the
// exit code. Every failure prints exactly one vigil.error/v0 line on stderr
// and nothing on stdout. A verdict code comes only with its document.
func run(ctx context.Context, args []string, stdout, stderr io.Writer, h Handlers) int {
	var out bytes.Buffer
	root := newRoot(ctx, &out, h)
	root.SetArgs(args)
	root.SetOut(stdout) // help text only: --help is a success
	root.SetErr(io.Discard)
	root.SilenceErrors = true
	root.SilenceUsage = true

	err := root.ExecuteContext(ctx)
	var verdict verdictExit // zero is GREEN, which is also what no error means
	if err == nil || errors.As(err, &verdict) {
		return flush(stdout, stderr, out.Bytes(), int(verdict))
	}
	ee, ok := exitcode.As(err)
	if !ok {
		ee = classifyUsage(err)
	}
	return writeError(stderr, ee).Exit
}

// flush writes the held output and returns code. A document that did not reach
// stdout is not a verdict.
func flush(stdout, stderr io.Writer, out []byte, code int) int {
	if _, err := stdout.Write(out); err != nil {
		return writeError(stderr, exitcode.New(exitcode.Internal, "internal")).Exit
	}
	return code
}

// handlerError keeps what a handler may answer with: a verdict or a coded
// failure. Text from any other error could carry an address.
func handlerError(err error) error {
	var verdict verdictExit
	if err == nil || errors.As(err, &verdict) {
		return err
	}
	if coded, ok := exitcode.As(err); ok {
		return coded
	}
	return exitcode.New(exitcode.Internal, "internal")
}

type invocationFunc func(name, host string) (Invocation, error)

// globalFlags holds the persistent flags every subcommand shares.
type globalFlags struct {
	config, overlay, now string
	asJSON               bool
	allowNonLoopback     bool
	out                  *bytes.Buffer
}

// bind attaches the persistent flags to the root command's flag set.
func (g *globalFlags) bind(f *pflag.FlagSet) {
	f.StringVar(&g.config, "config", "", "path to the vigil.config/v0 file")
	f.StringVar(&g.overlay, "overlay", "", "path to the vigil.overlay/v0 file (backend addresses)")
	f.BoolVar(&g.asJSON, "json", false, "print the document alone on stdout")
	f.StringVar(&g.now, "now", "", "pin the clock to an RFC 3339 time (tests and deterministic renders)")
}

// checkPaths refuses URL-shaped paths before any command runs.
func (g *globalFlags) checkPaths() error {
	for _, p := range []string{g.config, g.overlay} {
		if p != "" && !plainPath(p) {
			return usage("a path is required here, not a URL")
		}
	}
	return nil
}

// invocation turns the current persistent flags and command arguments into one
// handler invocation.
func (g *globalFlags) invocation(name, host string) (Invocation, error) {
	i := Invocation{
		Name: name, Host: host, ConfigPath: g.config, OverlayPath: g.overlay,
		JSON: g.asJSON, Stdout: g.out,
	}
	if err := g.checkPaths(); err != nil {
		return i, err
	}
	if g.now != "" {
		t, err := time.Parse(time.RFC3339, g.now)
		if err != nil {
			return i, usage("--now must be an RFC 3339 time")
		}
		i.Now = t
	}
	return i, nil
}

// newRoot builds the tree. out collects handler output.
func newRoot(ctx context.Context, out *bytes.Buffer, h Handlers) *cobra.Command {
	globals := &globalFlags{out: out}
	root := &cobra.Command{
		Use:   "vigil",
		Short: "Vigil: one query surface over the mesh's named backends",
		Long: "Vigil reads named backends (Prometheus, Grafana) and authority documents\n" +
			"through names in its config. No command takes a URL, a selector or PromQL.",
		Args: noArgs,
		RunE: func(*cobra.Command, []string) error { return usage("a command is required") },
		// Completion is not part of the surface.
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
	}
	root.SetContext(ctx)
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return flagUsage(err) })
	globals.bind(root.PersistentFlags())

	summarize := commandRun(ctx, globals.invocation, h.SimplexSummary, nil, nil)
	root.AddCommand(
		versionCommand(out),
		promCommand(ctx, globals, h),
		grafanaCommand(ctx, globals, h),
		leafCommand(ctx, globals, h.Sources, "sources", "List the configured backends and their reachability"),
		leafCommand(ctx, globals, h.Validate, "validate", "Validate config and optional overlay without probing"),
		summaryCommand(summarize),
		simplexCommand(summarize),
	)
	addGateCommand(ctx, root, h.Gate, func() (Invocation, error) { return globals.invocation("", "") })
	addServeCommand(ctx, root, globals.invocation, &globals.allowNonLoopback)
	return root
}

// commandRun builds a Cobra handler that resolves the invocation and passes the
// command context to the handler.
func commandRun(ctx context.Context, inv invocationFunc, handler Handler, name func(args []string) string, host *string) func(*cobra.Command, []string) error {
	return func(_ *cobra.Command, args []string) error {
		n, hv := "", ""
		if name != nil {
			n = name(args)
		}
		if host != nil {
			hv = *host
		}
		i, err := inv(n, hv)
		if err != nil {
			return err
		}
		return handlerError(handler(ctx, i))
	}
}

// versionCommand builds the version subcommand.
func versionCommand(out *bytes.Buffer) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version, the commit and the Go runtime",
		Args:  noArgs,
		RunE: func(*cobra.Command, []string) error {
			_, _ = fmt.Fprintln(out, versionLine())
			return nil
		},
	}
}

// promCommand builds the prom group and its targets and query subcommands.
func promCommand(ctx context.Context, globals *globalFlags, h Handlers) *cobra.Command {
	prom := group("prom", "Query the named Prometheus backend")
	targets := &cobra.Command{
		Use:   "targets",
		Short: "List scrape targets: host slug, health, last scrape",
		Args:  noArgs,
		RunE:  commandRun(ctx, globals.invocation, h.PromTargets, nil, nil),
	}
	var host string
	query := &cobra.Command{
		Use:   "query <name>",
		Short: "Run one named query from the config",
		Long: "Run one named query from the config. The name is the only handle:\n" +
			"there is no free-form PromQL. --host fills the {{.host}} placeholder.",
		Args: validateQueryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkQueryHost(host); err != nil {
				return err
			}
			return commandRun(ctx, globals.invocation, h.PromQuery, firstArg, &host)(cmd, args)
		},
	}
	query.Flags().StringVar(&host, "host", "", "host slug for the {{.host}} placeholder")
	prom.AddCommand(targets, query)
	return prom
}

// validateQueryArgs checks the single query-name argument.
func validateQueryArgs(_ *cobra.Command, args []string) error {
	if len(args) != 1 {
		return usage("a query name is required")
	}
	if !queryNamePattern.MatchString(args[0]) {
		return usage("the query name is not a configured name")
	}
	return nil
}

// checkQueryHost refuses a host flag value that is not a host slug.
func checkQueryHost(host string) error {
	if host != "" && !hostSlugPattern.MatchString(host) {
		return usage("--host must be a host slug")
	}
	return nil
}

// firstArg names the first query argument, after validateQueryArgs accepted it.
func firstArg(args []string) string { return args[0] }

// grafanaCommand builds the grafana group and its health subcommand.
func grafanaCommand(ctx context.Context, globals *globalFlags, h Handlers) *cobra.Command {
	grafana := group("grafana", "Check the named Grafana backend")
	health := &cobra.Command{
		Use:   "health",
		Short: "Call the Grafana health endpoint (a source, never a verdict)",
		Args:  noArgs,
		RunE:  commandRun(ctx, globals.invocation, h.GrafanaHealth, nil, nil),
	}
	grafana.AddCommand(health)
	return grafana
}

// leafCommand builds a top-level command that uses the global flags only.
func leafCommand(ctx context.Context, globals *globalFlags, handler Handler, use, short string) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  noArgs,
		RunE:  commandRun(ctx, globals.invocation, handler, nil, nil),
	}
}

// group is a command that only holds subcommands.
func group(use, short string) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  noArgs,
		RunE:  func(*cobra.Command, []string) error { return usage("a subcommand is required") },
	}
}

// usage is a usage error with fixed message text.
func usage(msg string) *exitcode.Error { return exitcode.Newf(exitcode.Usage, "usage", msg) }

// noArgs refuses unexpected positional arguments with fixed usage text that
// never repeats the argument.
func noArgs(_ *cobra.Command, args []string) error {
	if len(args) > 0 {
		return usage("unknown command; see vigil --help")
	}
	return nil
}

// plainPath reports whether s looks like a file path and not a URL: no scheme
// separator and no characters a URL needs.
func plainPath(s string) bool {
	return !strings.Contains(s, "://") && !strings.ContainsAny(s, "?#\x00\r\n")
}

// flagUsage turns a pflag parse error into a usage error. The message is
// chosen from the error's type, never copied from the error: pflag echoes the
// argument, and an argument can be a URL.
func flagUsage(err error) error {
	if errors.Is(err, pflag.ErrHelp) {
		return err
	}
	return classifyUsage(err)
}

// classifyUsage turns a typed Cobra or pflag parse error into a usage error.
func classifyUsage(err error) *exitcode.Error {
	var notExist *pflag.NotExistError
	var valueRequired *pflag.ValueRequiredError
	var invalidValue *pflag.InvalidValueError
	switch {
	case errors.As(err, &notExist):
		return usage("unknown flag; see vigil --help")
	case errors.As(err, &valueRequired):
		return usage("a flag is missing its value")
	case errors.As(err, &invalidValue):
		return usage("a flag value is invalid")
	}
	return usage("usage error; see vigil --help")
}

// errorDoc is vigil.error/v0.
type errorDoc struct {
	APIVersion string    `json:"apiVersion"`
	Error      errorBody `json:"error"`
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message,omitempty"`
}

// writeError prints exactly one vigil.error/v0 line. A non-Vigil error never
// reaches here with its own text: callers pass an exitcode.Error.
func writeError(w io.Writer, e *exitcode.Error) *exitcode.Error {
	doc := errorDoc{APIVersion: "vigil.error/v0", Error: errorBody{Code: e.Code, Message: e.Message}}
	b, err := json.Marshal(doc)
	if err != nil {
		b = []byte(`{"apiVersion":"vigil.error/v0","error":{"code":"internal"}}`)
	}
	if _, err := w.Write(append(b, '\n')); err != nil {
		return exitcode.New(exitcode.Internal, "internal")
	}
	return e
}

package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/gate"
	"github.com/Hedronite/vigil/internal/httpx"
	"github.com/Hedronite/vigil/internal/jsonbound"
	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/render"
	"github.com/Hedronite/vigil/internal/server"
	"github.com/Hedronite/vigil/internal/summary"
)

// The one route a gate reads from a live Vigil.
const summaryPath = "/v0/summary"

// Bounds on the two files a gate reads. A saved summary is capped where a
// pushed document is; a URL file holds a base URL and nothing else.
const (
	savedSummaryMax = 4 << 20
	urlFileMax      = 4 << 10
)

// The two answers that mean the read token was refused.
const (
	statusUnauthorized = 401
	statusForbidden    = 403
)

// GateInvocation is what `vigil gate` hands its handler. Exactly one of the
// three sources is set: URLFile with TokenFile, ConfigPath with OverlayPath, or
// FromSummary.
type GateInvocation struct {
	// Needs are the subjects to decide, in the order they were named.
	Needs []gate.Subject
	// MaxSeverity is the worst colour accepted: green or yellow.
	MaxSeverity string
	// RequireFresh fails a subject whose source is stale.
	RequireFresh bool
	// URLFile and TokenFile name a live Vigil's base URL and read token. The
	// token comes from the file and from nowhere else: it is never an
	// argument and never an environment value.
	URLFile, TokenFile string
	// FromSummary names a saved vigil.summary/v0 document.
	FromSummary string
	// ConfigPath and OverlayPath are the config a local summary is built from.
	ConfigPath, OverlayPath string
	// JSON asks for the document alone instead of the human table.
	JSON bool
	// Now is the pinned clock from --now; the zero time means use the real one.
	Now time.Time
	// Stdout collects the output; it is flushed only if the handler succeeds.
	Stdout io.Writer
}

// GateHandler runs one gate. The document is written to Stdout and the handler
// returns nil for a pass, a verdictExit carrying exit 2 for a failed gate, or a
// coded error.
type GateHandler func(ctx context.Context, inv GateInvocation) error

// addGateCommand wires `vigil gate` into root. common reads the global flags, so
// a URL-shaped --config and a malformed --now are refused as they are for every
// other command.
func addGateCommand(root *cobra.Command, h GateHandler, common func() (Invocation, error)) {
	var (
		needs                                  []string
		maxSeverity, urlFile, tokenFile, saved string
		requireFresh                           bool
	)
	gateCmd := &cobra.Command{
		Use:   "gate",
		Short: "Decide whether the subjects you need are fit and fresh",
		Long: "Decide whether the subjects named by --needs may be used, and print one\n" +
			"vigil.gate/v0 document. A subject is kind:name, where kind is host, cluster,\n" +
			"authority or source. A subject the summary does not name fails, a colour\n" +
			"worse than --max-severity fails, and a stale source fails while\n" +
			"--require-fresh is set. The summary is read from a live Vigil (--url-file\n" +
			"with --token-file), built from the config (--config), or read from a saved\n" +
			"document (--from-summary): exactly one. The exit code is 0 when every\n" +
			"subject passes and 2 when one does not, and the document is printed either\n" +
			"way.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			base, err := common()
			if err != nil {
				return err
			}
			inv := GateInvocation{
				MaxSeverity: maxSeverity, RequireFresh: requireFresh,
				URLFile: urlFile, TokenFile: tokenFile, FromSummary: saved,
				ConfigPath: base.ConfigPath, OverlayPath: base.OverlayPath,
				JSON: base.JSON, Now: base.Now, Stdout: base.Stdout,
			}
			if inv.Needs, err = gate.ParseNeeds(needs); err != nil {
				return usage(err.Error())
			}
			if _, err := gate.ParseMaxSeverity(inv.MaxSeverity); err != nil {
				return usage(err.Error())
			}
			if err := oneSource(inv); err != nil {
				return err
			}
			if h == nil {
				return exitcode.New(exitcode.Internal, "internal")
			}
			return handlerError(h(cmd.Context(), inv))
		},
	}
	f := gateCmd.Flags()
	f.StringSliceVar(&needs, "needs", nil, "a subject to require, kind:name where kind is host, cluster, authority or source; repeatable and comma-separated")
	f.StringVar(&maxSeverity, "max-severity", gate.MaxGreen, "the worst colour a subject may carry: green or yellow")
	f.BoolVar(&requireFresh, "require-fresh", true, "fail a subject whose source is stale")
	f.StringVar(&urlFile, "url-file", "", "path to a file holding the base URL of a live Vigil")
	f.StringVar(&tokenFile, "token-file", "", "path to the read token file of a live Vigil")
	f.StringVar(&saved, "from-summary", "", "path to a saved vigil.summary/v0 document")
	root.AddCommand(gateCmd)
}

// oneSource holds the three ways to read a summary to exactly one. A flag that
// names a source without its partner is refused here, before any file is read.
func oneSource(inv GateInvocation) error {
	live := inv.URLFile != "" || inv.TokenFile != ""
	local := inv.ConfigPath != "" || inv.OverlayPath != ""
	saved := inv.FromSummary != ""
	sources := 0
	for _, named := range []bool{live, local, saved} {
		if named {
			sources++
		}
	}
	switch {
	case sources == 0:
		return usage("one source is required: --url-file with --token-file, --config, or --from-summary")
	case sources > 1:
		return usage("one source only: --url-file with --token-file, --config, or --from-summary")
	case live && (inv.URLFile == "" || inv.TokenFile == ""):
		return usage("--url-file and --token-file are given together")
	case inv.OverlayPath != "" && inv.ConfigPath == "":
		return usage("--overlay needs --config")
	}
	return nil
}

// gateRun is the binary's gate: read one summary, decide on it, print it.
func gateRun(ctx context.Context, inv GateInvocation) error {
	doc, err := gateSummary(ctx, inv)
	if err != nil {
		return err
	}
	req := gate.Request{Needs: inv.Needs, MaxSeverity: inv.MaxSeverity, RequireFresh: inv.RequireFresh}
	out := gate.Evaluate(doc, req, clock(Invocation{Now: inv.Now}))
	if err := printGate(inv, out); err != nil {
		return err
	}
	if out.Pass {
		return nil
	}
	return verdictExit(exitcode.Red)
}

// gateSummary reads the one summary the invocation's source names.
func gateSummary(ctx context.Context, inv GateInvocation) (*summary.Document, error) {
	switch {
	case inv.FromSummary != "":
		return readSavedSummary(inv.FromSummary)
	case inv.URLFile != "" || inv.TokenFile != "":
		return liveSummary(ctx, inv)
	}
	return localSummary(ctx, inv)
}

// localSummary builds the summary the config names, through the same reader
// `vigil summary` uses, so the gate and the summary cannot disagree.
func localSummary(ctx context.Context, inv GateInvocation) (*summary.Document, error) {
	base := Invocation{ConfigPath: inv.ConfigPath, OverlayPath: inv.OverlayPath, Now: inv.Now}
	cfg, err := loadSummaryConfig(base)
	if err != nil {
		return nil, err
	}
	return buildSummary(ctx, cfg, clock(base))
}

// readSavedSummary reads a vigil.summary/v0 document from a file.
func readSavedSummary(path string) (*summary.Document, error) {
	body, err := readSummaryFile(path)
	if err != nil {
		return nil, err
	}
	doc, err := decodeSummary(body)
	if err != nil {
		return nil, exitcode.Newf(exitcode.Unavailable, "invalid_summary", "the saved document is not vigil.summary/v0")
	}
	return doc, nil
}

// readSummaryFile reads a regular file of at most savedSummaryMax bytes. The
// path is opened once, without following a symlink and without blocking, and
// checked through that descriptor, so a symlink, a directory and a named pipe
// are refused rather than followed or waited on.
func readSummaryFile(path string) (body []byte, err error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, summaryUnreadable()
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil {
			body, err = nil, summaryUnreadable()
		}
	}()
	info, err := f.Stat()
	if err != nil {
		return nil, summaryUnreadable()
	}
	if !info.Mode().IsRegular() {
		return nil, summaryUnreadable()
	}
	raw, err := io.ReadAll(io.LimitReader(f, savedSummaryMax+1))
	if err != nil {
		return nil, summaryUnreadable()
	}
	if len(raw) > savedSummaryMax {
		return nil, summaryUnreadable()
	}
	return raw, nil
}

// summaryUnreadable is the one answer to a saved summary that cannot be read.
// It names no path: what was typed there may be anything.
func summaryUnreadable() error {
	return exitcode.Newf(exitcode.Unavailable, "summary_unreadable", "the saved document cannot be read")
}

// liveSummary gets GET /v0/summary once. Neither the URL nor the token appears
// in an error: the caller learns the exit code and a fixed code only.
func liveSummary(ctx context.Context, inv GateInvocation) (*summary.Document, error) {
	base, err := readURLFile(inv.URLFile)
	if err != nil {
		return nil, err
	}
	token, err := server.LoadReadToken(inv.TokenFile)
	if err != nil {
		return nil, exitcode.Newf(exitcode.Startup, "token_refused", "the token file cannot be used")
	}
	client, err := httpx.New(httpx.Config{Base: base})
	if err != nil {
		return nil, exitcode.Newf(exitcode.Unavailable, "invalid_url", "the url file does not hold an http or https URL")
	}
	answer, err := client.Get(ctx, httpx.Request{Path: summaryPath, Bearer: token})
	if err != nil {
		return nil, fetchFailure(err)
	}
	if answer.Status == statusUnauthorized || answer.Status == statusForbidden {
		return nil, exitcode.Newf(exitcode.Startup, "unauthorized", "the read token was not accepted")
	}
	if err := answer.Err(); err != nil {
		return nil, fetchFailure(err)
	}
	doc, err := decodeSummary(answer.Body)
	if err != nil {
		return nil, exitcode.Newf(exitcode.Unavailable, "invalid_summary", "the answer is not vigil.summary/v0")
	}
	return doc, nil
}

// fetchFailure maps a failed call to exit 4 with the detail code httpx chose,
// which is fixed vocabulary and never names the URL.
func fetchFailure(err error) error {
	code := httpx.Code(err)
	if code == "" {
		code = reasons.Unreachable
	}
	return exitcode.Newf(exitcode.Unavailable, code, "the live vigil could not be read")
}

// readURLFile reads the base URL of a live Vigil. The path is opened once,
// without following a symlink and without blocking. The URL is never printed.
func readURLFile(path string) (base string, err error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", urlRefused()
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil {
			base, err = "", urlRefused()
		}
	}()
	info, err := f.Stat()
	if err != nil {
		return "", urlRefused()
	}
	if !info.Mode().IsRegular() {
		return "", urlRefused()
	}
	raw, err := io.ReadAll(io.LimitReader(f, urlFileMax+1))
	if err != nil {
		return "", urlRefused()
	}
	if len(raw) > urlFileMax {
		return "", urlRefused()
	}
	base = strings.TrimSpace(string(raw))
	if base == "" {
		return "", urlRefused()
	}
	return base, nil
}

// urlRefused is the one answer to a URL file that cannot be read. It names no
// path and never the URL, which is the value the file exists to keep out of an
// argument.
func urlRefused() error {
	return exitcode.Newf(exitcode.Unavailable, "url_unreadable", "the url file cannot be read")
}

// errVersion is a document that names another contract.
var errVersion = errors.New("apiVersion is not " + summary.Version)

// decodeSummary reads one vigil.summary/v0 body strictly: exactly one value, no
// repeated member name, no member the schema does not name, the pinned
// apiVersion and members of the right type. The data blocks are carried as they
// arrived and are not read.
func decodeSummary(body []byte) (*summary.Document, error) {
	if err := jsonbound.Check(body); err != nil {
		return nil, err
	}
	head := new(struct {
		APIVersion string `json:"apiVersion"`
	})
	if err := json.Unmarshal(body, head); err != nil {
		return nil, err
	}
	if head.APIVersion != summary.Version {
		return nil, errVersion
	}
	doc := new(summary.Document)
	if err := json.Unmarshal(body, doc, jsonbound.Option(), json.RejectUnknownMembers(true)); err != nil {
		return nil, err
	}
	return doc, nil
}

// printGate writes the document as JSON alone or as the clause table.
func printGate(inv GateInvocation, doc gate.Document) error {
	if inv.JSON {
		return render.JSON(inv.Stdout, doc)
	}
	return render.Gate(inv.Stdout, &doc)
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/Hedronite/vigil/internal/augurdoc"
	"github.com/Hedronite/vigil/internal/config"
	"github.com/Hedronite/vigil/internal/cubitdoc"
	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/render"
	"github.com/Hedronite/vigil/internal/scrydoc"
	"github.com/Hedronite/vigil/internal/simplexdoc"
	"github.com/Hedronite/vigil/internal/summary"
)

// verdictExit is how a handler whose document was built asks for its code: the
// output is kept and nothing goes to stderr. It is not a failure, and only
// verdictOf makes one.
type verdictExit int

func (v verdictExit) Error() string { return "verdict exit " + strconv.Itoa(int(v)) }

// verdictOf maps a summary to the handler's answer: its colour as 0 to 2, or 4
// when it has none.
func verdictOf(doc *summary.Document) error {
	switch code := summary.ExitCode(doc); code {
	case exitcode.Green:
		return nil
	case exitcode.Yellow, exitcode.Red, exitcode.Unavailable:
		return verdictExit(code)
	}
	return exitcode.New(exitcode.Internal, "internal")
}

// summaryCommand is `summary`, under whichever parent it is added to.
func summaryCommand(runSummary func(*cobra.Command, []string) error) *cobra.Command {
	return &cobra.Command{
		Use:   "summary",
		Short: "Print vigil.summary/v0 from what the mesh published",
		Long: "Print vigil.summary/v0 for the configured authorities and informational\n" +
			"sources. Simplex's probe document and Augur's verdict combine into overall.\n" +
			"Scry's status file and each Cubit host add source rows and data blocks that\n" +
			"never colour it. This command reads files only, so a pushed authority or\n" +
			"Cubit host is unavailable here. The exit code is the verdict: 0 GREEN,\n" +
			"1 YELLOW, 2 RED, and 4 when no authority could be read.",
		Args: cobra.NoArgs,
		RunE: runSummary,
	}
}

// simplexCommand keeps `vigil simplex summary`, the command's name before it
// combined more than Simplex, working through v0. It runs the same handler, so
// it answers byte for byte as `vigil summary` does, and it is not listed.
func simplexCommand(runSummary func(*cobra.Command, []string) error) *cobra.Command {
	simplex := group("simplex", "Alias of vigil summary, kept through v0")
	simplex.Hidden = true
	simplex.AddCommand(summaryCommand(runSummary))
	return simplex
}

// simplexSummary reads one file and prints what it adds up to. No backend is
// contacted.
func simplexSummary(ctx context.Context, inv Invocation) error {
	cfg, err := loadSummaryConfig(inv)
	if err != nil {
		return err
	}
	doc, err := buildSummary(ctx, cfg, clock(inv))
	if err != nil {
		return err
	}
	if err := printSummary(inv, doc); err != nil {
		return err
	}
	return verdictOf(doc)
}

// loadSummaryConfig loads the config, checks an overlay if one is given, and
// requires a Simplex authority.
func loadSummaryConfig(inv Invocation) (*config.Config, error) {
	if inv.ConfigPath == "" {
		return nil, exitcode.Newf(exitcode.Usage, "missing_config", "--config is required")
	}
	cfg, err := config.Load(inv.ConfigPath)
	if err != nil {
		return nil, configFailure("config", err)
	}
	if inv.OverlayPath != "" {
		if _, err := loadOverlay(inv.OverlayPath, cfg); err != nil {
			return nil, err
		}
	}
	if !slices.ContainsFunc(cfg.Authorities, func(a config.Authority) bool { return a.ID == simplexdoc.Source }) {
		return nil, exitcode.Newf(exitcode.Usage, "missing_authority", "the config has no simplex authority")
	}
	return cfg, nil
}

// buildSummary combines every configured authority, in config order.
//
// A one-shot run remembers nothing, so it passes no time at which the
// declaration changed and drift has no grace window.
func buildSummary(ctx context.Context, cfg *config.Config, now time.Time) (*summary.Document, error) {
	skew, err := duration(cfg.Freshness.SkewBudget)
	if err != nil {
		return nil, err
	}
	in := summary.Input{
		SkewBudget:       skew,
		Declaration:      cfg.Declaration,
		DeclarationGrace: time.Duration(*cfg.Freshness.DeclarationGraceS) * time.Second,
	}
	for _, configured := range cfg.Authorities {
		authority, block, err := readAuthority(ctx, cfg.Freshness, configured, now)
		if err != nil {
			return nil, err
		}
		in.Authorities = append(in.Authorities, authority)
		if block != nil {
			in.Augur = block
		}
	}
	if err := appendOneShotSources(ctx, cfg, &in, skew, now); err != nil {
		return nil, err
	}
	return summary.Combine(in, now), nil
}

// appendOneShotSources adds what each configured informational source
// contributes to a one-shot summary: Cubit rows and block, or the Scry row.
func appendOneShotSources(ctx context.Context, cfg *config.Config, in *summary.Input, skew time.Duration, now time.Time) error {
	for _, configured := range cfg.Sources {
		if configured.ID == cubitdoc.Source && configured.ViaEffective() == "push" {
			rows, hosts := cubitRowsOneShot(&configured, now)
			in.Sources = append(in.Sources, rows...)
			in.Cubit = summary.CubitBlock(hosts)
			continue
		}
		if configured.ID != scrydoc.Source {
			// A file Cubit source has no reader yet and adds nothing, as before.
			continue
		}
		row, block, err := readSource(ctx, cfg.Freshness, configured, skew, now)
		if err != nil {
			return err
		}
		in.Sources = append(in.Sources, row)
		if block != nil {
			in.Scry = block
		}
	}
	return nil
}

// readSource is what one configured Scry source contributes: its row and its
// block. No source can colour a verdict.
func readSource(ctx context.Context, f *config.Freshness, configured config.Source, skew time.Duration, now time.Time) (summary.Source, json.RawMessage, error) {
	staleAfter, err := duration(f.StaleAfter)
	if err != nil {
		return summary.Source{}, nil, err
	}
	seen, readErr := scrydoc.Read(ctx, configured.PathRef, now)
	if err := interrupted(readErr); err != nil {
		return summary.Source{}, nil, err
	}
	row, block := summary.FromScry(seen, readErr, staleAfter, skew, now)
	return row, block, nil
}

// readAuthority is what one configured authority contributes: its entry, its
// row, and the data block it publishes. An authority with no reader is
// unavailable, never left out, so that configuring it cannot read as health.
//
// Why a document was refused stays here: the summary carries the detail code,
// and the cause, which can name a path, is never printed.
func readAuthority(ctx context.Context, f *config.Freshness, configured config.Authority, now time.Time) (summary.Authority, json.RawMessage, error) {
	if configured.ViaEffective() == "push" {
		if len(configured.Vantages) == 0 {
			return summary.Authority{ID: configured.ID, DetailCode: reasons.SourceUnavailable}, nil, nil
		}
		staleAfter, err := authorityStaleAfter(f, configured)
		if err != nil {
			return summary.Authority{}, nil, err
		}
		return vantageAuthorityUnavailable(configured.ID, staleAfter, configured.Vantages), nil, nil
	}
	staleAfter, err := authorityStaleAfter(f, configured)
	if err != nil {
		return summary.Authority{}, nil, err
	}
	switch configured.ID {
	case simplexdoc.Source:
		seen, readErr := simplexdoc.Read(ctx, configured.PathRef, now)
		if err := interrupted(readErr); err != nil {
			return summary.Authority{}, nil, err
		}
		return summary.FromSimplex(seen, readErr, staleAfter), nil, nil
	case augurdoc.Source:
		seen, readErr := augurdoc.Read(ctx, configured.PathRef, now)
		if err := interrupted(readErr); err != nil {
			return summary.Authority{}, nil, err
		}
		authority, block := summary.FromAugur(seen, readErr, staleAfter)
		return authority, block, nil
	}
	return summary.Authority{ID: configured.ID, DetailCode: reasons.SourceUnavailable}, nil, nil
}

// interrupted says the call ended for a reason that is not about the source. A
// reader's refusal is data; anything else means there is no verdict to print.
func interrupted(err error) error {
	if err == nil {
		return nil
	}
	var simplexRefused *simplexdoc.UnavailableError
	var augurRefused *augurdoc.UnavailableError
	var scryRefused *scrydoc.UnavailableError
	var cubitRefused *cubitdoc.UnavailableError
	if errors.As(err, &simplexRefused) || errors.As(err, &augurRefused) || errors.As(err, &scryRefused) || errors.As(err, &cubitRefused) {
		return nil
	}
	return exitcode.Newf(exitcode.Unavailable, "interrupted", "the command was interrupted before a verdict")
}

// authorityStaleAfter is the config's age bound for one authority, defaulted.
func authorityStaleAfter(f *config.Freshness, configured config.Authority) (time.Duration, error) {
	age := f.StaleAfter
	if configured.StaleAfter != "" {
		age = configured.StaleAfter
	}
	return duration(age)
}

// duration parses a bound whose shape the loader has checked and whose default
// it has filled.
func duration(value string) (time.Duration, error) {
	d, err := time.ParseDuration(value)
	if err != nil {
		return 0, exitcode.New(exitcode.Internal, "internal")
	}
	return d, nil
}

func printSummary(inv Invocation, doc *summary.Document) error {
	if inv.JSON {
		return render.JSON(inv.Stdout, doc)
	}
	return render.Summary(inv.Stdout, doc)
}

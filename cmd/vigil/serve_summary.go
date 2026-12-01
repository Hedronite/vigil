package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Hedronite/vigil/internal/augurdoc"
	"github.com/Hedronite/vigil/internal/config"
	"github.com/Hedronite/vigil/internal/cubitdoc"
	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/scrydoc"
	"github.com/Hedronite/vigil/internal/server"
	"github.com/Hedronite/vigil/internal/simplexdoc"
	"github.com/Hedronite/vigil/internal/summary"
)

// serveSummary loads config and builds vigil.summary/v0 with serve memory.
func serveSummary(ctx context.Context, cfg *config.Config, st *server.State, testimony *server.TestimonyStore, started, now time.Time) (*summary.Document, error) {
	skew, err := duration(cfg.Freshness.SkewBudget)
	if err != nil {
		return nil, err
	}
	// A grace window only means something for a declared reference; without one
	// no document can drift, and a serve run must match the one-shot document.
	var changedAt *time.Time
	if cfg.Declaration != nil {
		changedAt = &started
	}
	in := summary.Input{
		SkewBudget:         skew,
		Declaration:        cfg.Declaration,
		DeclarationGrace:   declarationGrace(cfg),
		VigilDeclChangedAt: changedAt,
	}
	for _, configured := range cfg.Authorities {
		authority, block, err := readAuthorityServe(ctx, cfg.Freshness, configured, st, testimony, now)
		if err != nil {
			return nil, err
		}
		in.Authorities = append(in.Authorities, authority)
		if block != nil {
			in.Augur = block
		}
	}
	if err := appendServeSources(ctx, cfg, &in, st, testimony, skew, now); err != nil {
		return nil, err
	}
	return summary.Combine(in, now), nil
}

// appendServeSources adds what each configured informational source contributes
// while serving: Cubit rows and block from the testimony store, or the Scry row.
func appendServeSources(ctx context.Context, cfg *config.Config, in *summary.Input, st *server.State, testimony *server.TestimonyStore, skew time.Duration, now time.Time) error {
	for _, configured := range cfg.Sources {
		if configured.ID == cubitdoc.Source && configured.ViaEffective() == "push" {
			rows, hosts, err := cubitRowsServe(&configured, st, testimony, time.Duration(configured.StaleAfterSeconds())*time.Second, skew, now)
			if err != nil {
				return err
			}
			in.Sources = append(in.Sources, rows...)
			in.Cubit = summary.CubitBlock(hosts)
			continue
		}
		if configured.ID != scrydoc.Source {
			// A file Cubit source has no reader yet and adds nothing, as in the
			// one-shot command.
			continue
		}
		row, block, err := scrySourceServe(ctx, cfg.Freshness, configured, st, skew, now)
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

// scrySourceServe reads an informational source's file with serve memory: the
// sighting is remembered per generated_at and body digest, as for a file
// authority.
func scrySourceServe(ctx context.Context, f *config.Freshness, configured config.Source, st *server.State, skew time.Duration, now time.Time) (summary.Source, json.RawMessage, error) {
	staleAfter, err := duration(f.StaleAfter)
	if err != nil {
		return summary.Source{}, nil, err
	}
	path, err := scrydoc.ResolvePath(configured.PathRef)
	if err != nil {
		row, block := summary.FromScry(nil, err, staleAfter, skew, now)
		return row, block, nil
	}
	body, modified, err := scrydoc.ReadFile(ctx, path)
	if err := interrupted(err); err != nil {
		return summary.Source{}, nil, err
	}
	if err != nil {
		row, block := summary.FromScry(nil, err, staleAfter, skew, now)
		return row, block, nil
	}
	doc, err := scrydoc.Decode(body)
	if err != nil {
		row, block := summary.FromScry(nil, err, staleAfter, skew, now)
		return row, block, nil
	}
	received := st.ReceivedAt(configured.ID, doc.GeneratedAt, body, scrydoc.ReceivedAt(modified, now))
	row, block := summary.FromScry(&scrydoc.Observation{Document: doc, ReceivedAt: received}, nil, staleAfter, skew, now)
	return row, block, nil
}

func readAuthorityServe(ctx context.Context, f *config.Freshness, configured config.Authority, st *server.State, testimony *server.TestimonyStore, now time.Time) (summary.Authority, json.RawMessage, error) {
	if configured.ViaEffective() == "push" {
		return pushAuthorityServe(ctx, f, configured, st, testimony, now)
	}
	switch configured.ID {
	case simplexdoc.Source:
		authority, err := simplexAuthorityServe(ctx, f, configured, st, now)
		return authority, nil, err
	case augurdoc.Source:
		return augurAuthorityServe(ctx, f, configured, st, now)
	}
	return summary.Authority{ID: configured.ID, DetailCode: reasons.SourceUnavailable}, nil, nil
}

// augurAuthorityServe reads Augur's file with serve memory: the sighting is
// remembered per generated_at and body digest, exactly as for Simplex.
func augurAuthorityServe(ctx context.Context, f *config.Freshness, configured config.Authority, st *server.State, now time.Time) (summary.Authority, json.RawMessage, error) {
	staleAfter, err := authorityStaleAfter(f, configured)
	if err != nil {
		return summary.Authority{}, nil, err
	}
	path, err := augurdoc.ResolvePath(configured.PathRef)
	if err != nil {
		authority, _ := summary.FromAugur(nil, err, staleAfter)
		return authority, nil, nil
	}
	body, modified, err := augurdoc.ReadFile(ctx, path)
	if err := interrupted(err); err != nil {
		return summary.Authority{}, nil, err
	}
	if err != nil {
		authority, _ := summary.FromAugur(nil, err, staleAfter)
		return authority, nil, nil
	}
	doc, err := augurdoc.Decode(body)
	if err != nil {
		authority, _ := summary.FromAugur(nil, err, staleAfter)
		return authority, nil, nil
	}
	received := st.ReceivedAt(configured.ID, doc.GeneratedAt, body, augurdoc.ReceivedAt(modified, now))
	authority, block := summary.FromAugur(&augurdoc.Observation{Document: doc, ReceivedAt: received}, nil, staleAfter)
	return authority, block, nil
}

// pushAuthorityServe reads a via: push authority from the testimony store: the
// newest document that authority's route accepted, aged by the usual rules. A
// source with no testimony yet is unavailable, never left out.
func pushAuthorityServe(ctx context.Context, f *config.Freshness, configured config.Authority, st *server.State, testimony *server.TestimonyStore, now time.Time) (summary.Authority, json.RawMessage, error) {
	staleAfter, err := authorityStaleAfter(f, configured)
	if err != nil {
		return summary.Authority{}, nil, err
	}
	if testimony == nil {
		return summary.Authority{ID: configured.ID, DetailCode: reasons.SourceUnavailable}, nil, nil
	}
	switch configured.ID {
	case simplexdoc.Source:
		seen, err := testimony.Observation(configured.ID, st, now)
		if err != nil {
			return summary.FromSimplex(nil, err, staleAfter), nil, nil
		}
		return summary.FromSimplex(seen, nil, staleAfter), nil, nil
	case augurdoc.Source:
		seen, err := testimony.AugurObservation(configured.ID, st, now)
		if err != nil {
			authority, _ := summary.FromAugur(nil, err, staleAfter)
			return authority, nil, nil
		}
		authority, block := summary.FromAugur(seen, nil, staleAfter)
		return authority, block, nil
	}
	return summary.Authority{ID: configured.ID, DetailCode: reasons.SourceUnavailable}, nil, nil
}

func simplexAuthorityServe(ctx context.Context, f *config.Freshness, configured config.Authority, st *server.State, now time.Time) (summary.Authority, error) {
	age := f.StaleAfter
	if configured.StaleAfter != "" {
		age = configured.StaleAfter
	}
	staleAfter, err := duration(age)
	if err != nil {
		return summary.Authority{}, err
	}
	path, err := simplexdoc.ResolvePath(configured.PathRef)
	if err != nil {
		return summary.FromSimplex(nil, err, staleAfter), nil
	}
	body, modified, err := simplexdoc.ReadFile(ctx, path)
	var refused *simplexdoc.UnavailableError
	if err != nil && !errors.As(err, &refused) {
		return summary.Authority{}, exitcode.Newf(exitcode.Unavailable, "interrupted", "the command was interrupted before a verdict")
	}
	if err != nil {
		return summary.FromSimplex(nil, err, staleAfter), nil
	}
	doc, err := simplexdoc.Decode(body)
	if err != nil {
		return summary.FromSimplex(nil, err, staleAfter), nil
	}
	received := st.ReceivedAt(configured.ID, doc.GeneratedAt, body, simplexdoc.ReceivedAt(modified, now))
	seen := &simplexdoc.Observation{Document: doc, ReceivedAt: received}
	return summary.FromSimplex(seen, nil, staleAfter), nil
}

func declarationGrace(cfg *config.Config) time.Duration {
	return time.Duration(*cfg.Freshness.DeclarationGraceS) * time.Second
}

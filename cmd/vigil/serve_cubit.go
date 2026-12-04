package main

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/Hedronite/vigil/internal/config"
	"github.com/Hedronite/vigil/internal/cubitdoc"
	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/server"
	"github.com/Hedronite/vigil/internal/simplexdoc"
	"github.com/Hedronite/vigil/internal/summary"
)

// cubitPushSource is the configured pushed Cubit source, or nil.
func cubitPushSource(cfg *config.Config) *config.Source {
	for i := range cfg.Sources {
		if cfg.Sources[i].ID == cubitdoc.Source && cfg.Sources[i].ViaEffective() == "push" {
			return &cfg.Sources[i]
		}
	}
	return nil
}

// cubitPushHosts is the configured hosts, sorted by slug.
func cubitPushHosts(s *config.Source) []config.SourceHost {
	hosts := append([]config.SourceHost{}, s.Hosts...)
	sort.SliceStable(hosts, func(i, j int) bool { return hosts[i].Slug < hosts[j].Slug })
	return hosts
}

// loadCubitTokenHashes reads each host's token file and hashes it. A missing
// file, one the token rules refuse or an empty token is a startup refusal; the
// token is never printed.
func loadCubitTokenHashes(cfg *config.Config) (map[string][32]byte, error) {
	s := cubitPushSource(cfg)
	if s == nil {
		return nil, nil
	}
	out := make(map[string][32]byte, len(s.Hosts))
	for _, host := range s.Hosts {
		// The host's own locator, resolved directly: the read-token environment
		// override is for the read token, and using it here would make every host
		// hash to the read token.
		path, err := simplexdoc.ResolvePath(host.TokenFile)
		if err != nil {
			return nil, cubitTokenStartup(err)
		}
		hash, err := server.LoadReadTokenHash(path)
		if err != nil {
			return nil, cubitTokenStartup(err)
		}
		out[host.Slug] = hash
	}
	return out, nil
}

func cubitTokenStartup(err error) error {
	if errors.Is(err, server.ErrTokenMissing) {
		return exitcode.Newf(exitcode.Startup, "missing_cubit_token", "a Cubit host token file is not configured")
	}
	return tokenUnusable("cubit_token_unusable", "a Cubit host token file cannot be used", err)
}

// distinctCubitTokens refuses a Cubit host token that is another token: one
// secret that opens two doors is not a separation. Each host's token must differ
// from every other host's and from the read, signal and testimony tokens.
func distinctCubitTokens(read, signal, testimony [32]byte, hosts map[string][32]byte) error {
	var zero [32]byte
	seen := map[[32]byte]string{}
	for _, token := range []struct {
		name string
		hash [32]byte
	}{{"read", read}, {"signal", signal}, {"testimony", testimony}} {
		if token.hash != zero {
			seen[token.hash] = token.name
		}
	}
	for slug, hash := range hosts {
		if other, shared := seen[hash]; shared {
			return exitcode.Newf(exitcode.Startup, "token_shared", fmt.Sprintf("the Cubit token for host %s must differ from the %s token", slug, other))
		}
		seen[hash] = "host " + slug
	}
	return nil
}

// cubitRowsOneShot is what a one-shot run reports for the configured Cubit
// hosts: one unavailable row per host and the no-testimony block. A one-shot run
// opens no listener, so it has no testimony to read.
func cubitRowsOneShot(s *config.Source, now time.Time) ([]summary.Source, []cubitdoc.Host) {
	hosts := cubitPushHosts(s)
	rows := make([]summary.Source, 0, len(hosts))
	entries := make([]cubitdoc.Host, 0, len(hosts))
	for _, host := range hosts {
		row, entry := summary.FromCubit(host.Slug, nil, time.Time{}, nil, summary.CubitStaleAfter, 0, now)
		rows = append(rows, row)
		entries = append(entries, entry)
	}
	return rows, entries
}

// cubitRowsServe is what a serving run reports: one row per configured host and
// the block from the same accepted documents. The store already holds the
// projection, so nothing is re-decoded; a body it cannot present is reported as
// unavailable by FromCubitEntry, never as a failure of the whole summary.
func cubitRowsServe(s *config.Source, st *server.State, testimony *server.TestimonyStore, staleAfter, skew time.Duration, now time.Time) ([]summary.Source, []cubitdoc.Host, error) {
	hosts := cubitPushHosts(s)
	rows := make([]summary.Source, 0, len(hosts))
	entries := make([]cubitdoc.Host, 0, len(hosts))
	for _, host := range hosts {
		stored, received, err := testimony.CubitObservation(host.Slug, st, now)
		if err := interrupted(err); err != nil {
			return nil, nil, err
		}
		// Nothing stored is the same no-testimony shape the one-shot uses: no
		// observed_at and no received_at, never a zero time.
		row, entry := summary.FromCubit(host.Slug, nil, time.Time{}, err, staleAfter, skew, now)
		if stored != nil {
			row, entry = summary.FromCubitEntry(host.Slug, stored.Observed, stored.Generated, stored.ValidFor, stored.Declaration, stored.Entry, nil, received, staleAfter, skew, now)
		}
		rows = append(rows, row)
		entries = append(entries, entry)
	}
	return rows, entries, nil
}

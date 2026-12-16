package main

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/Hedronite/vigil/internal/config"
	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/server"
	"github.com/Hedronite/vigil/internal/simplexdoc"
	"github.com/Hedronite/vigil/internal/summary"
)

// simplexVantageAuthority is the pushed Simplex authority carrying per-vantage
// tokens, or nil.
func simplexVantageAuthority(cfg *config.Config) *config.Authority {
	if cfg == nil {
		return nil
	}
	for i := range cfg.Authorities {
		a := &cfg.Authorities[i]
		if a.ID == simplexdoc.Source && a.ViaEffective() == "push" && len(a.Vantages) > 0 {
			return a
		}
	}
	return nil
}

// loadVantageTokenHashes reads each Simplex vantage's token file and hashes
// it. The vantage's own locator is resolved directly: the read-token
// environment override is for the read token only. A missing or refused file
// is a startup refusal, and the token is never printed.
func loadVantageTokenHashes(cfg *config.Config) (map[string][32]byte, error) {
	a := simplexVantageAuthority(cfg)
	if a == nil {
		return nil, nil
	}
	out := make(map[string][32]byte, len(a.Vantages))
	for _, v := range a.Vantages {
		path, err := simplexdoc.ResolvePath(v.TokenFile)
		if err != nil {
			return nil, vantageTokenStartup(err)
		}
		hash, err := server.LoadReadTokenHash(path)
		if err != nil {
			return nil, vantageTokenStartup(err)
		}
		out[v.Slug] = hash
	}
	return out, nil
}

func vantageTokenStartup(err error) error {
	if errors.Is(err, server.ErrTokenMissing) {
		return exitcode.Newf(exitcode.Startup, "missing_vantage_token", "a Simplex vantage token file is not configured")
	}
	return tokenUnusable("vantage_token_unusable", "a Simplex vantage token file cannot be used", err)
}

// distinctVantageTokens refuses a Simplex vantage token that is another token:
// one secret that opens two doors is not a separation. Each vantage's token
// must differ from every other vantage's, every Cubit host's, and the read,
// signal and testimony tokens.
func distinctVantageTokens(read, signal, testimony [32]byte, hosts, vantages map[string][32]byte) error {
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
	for _, slug := range sortedTokenKeys(hosts) {
		hash := hosts[slug]
		if other, shared := seen[hash]; shared {
			return exitcode.Newf(exitcode.Startup, "token_shared", fmt.Sprintf("the Cubit token for host %s must differ from the %s token", slug, other))
		}
		seen[hash] = "host " + slug
	}
	for _, slug := range sortedTokenKeys(vantages) {
		hash := vantages[slug]
		if other, shared := seen[hash]; shared {
			return exitcode.Newf(exitcode.Startup, "token_shared", fmt.Sprintf("the Simplex vantage token for vantage %s must differ from the %s token", slug, other))
		}
		seen[hash] = "vantage " + slug
	}
	return nil
}

func sortedTokenKeys(tokens map[string][32]byte) []string {
	keys := make([]string, 0, len(tokens))
	for key := range tokens {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// vantageAuthorityUnavailable is the authority shape for configured vantages
// none of which has testimony: one unavailable row per vantage, and no matrix.
func vantageAuthorityUnavailable(id string, staleAfter time.Duration, configured []config.AuthorityVantage) summary.Authority {
	authority := summary.Authority{ID: id, StaleAfter: staleAfter, Vantages: make([]summary.Vantage, 0, len(configured))}
	for _, v := range configured {
		authority.Vantages = append(authority.Vantages, summary.FromSimplexVantage(v.Slug, nil, nil, staleAfter))
	}
	return authority
}

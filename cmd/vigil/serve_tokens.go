package main

import (
	"errors"

	"github.com/Hedronite/vigil/internal/config"
	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/server"
)

func loadReadTokenHash(cfg *config.Config) ([32]byte, error) {
	if cfg.Tokens == nil || cfg.Tokens.ReadFile == "" {
		return [32]byte{}, exitcode.Newf(exitcode.Startup, "missing_read_token", "the read token file is not configured")
	}
	path, err := server.ReadTokenPath(cfg.Tokens.ReadFile)
	if err != nil {
		return [32]byte{}, readTokenStartup(err)
	}
	hash, err := server.LoadReadTokenHash(path)
	if err != nil {
		return [32]byte{}, readTokenStartup(err)
	}
	return hash, nil
}

func loadServeTokenHashes(cfg *config.Config) ([32]byte, [32]byte, error) {
	read, err := loadReadTokenHash(cfg)
	if err != nil {
		return [32]byte{}, [32]byte{}, err
	}
	if cfg.Tokens == nil {
		return read, [32]byte{}, exitcode.Newf(exitcode.Startup, "missing_signal_token", "the signal token file is not configured")
	}
	if cfg.Tokens.SignalFile == "" {
		return read, [32]byte{}, exitcode.Newf(exitcode.Startup, "missing_signal_token", "the signal token file is not configured")
	}
	sig, err := server.LoadSignalTokenHash(cfg.Tokens.SignalFile)
	if err != nil {
		return read, [32]byte{}, signalTokenStartup(err)
	}
	var zero [32]byte
	if sig == zero {
		return read, [32]byte{}, exitcode.Newf(exitcode.Startup, "token_unusable", "the signal token file cannot be used")
	}
	return read, sig, nil
}

// distinctTokenHashes refuses a token that is also another token. One secret
// that opens two doors is not a separation, and every route is meant to be
// separate. An absent testimony token is a zero hash and is skipped.
func distinctTokenHashes(read, signal, testimony [32]byte) error {
	var zero [32]byte
	if read == signal {
		return exitcode.Newf(exitcode.Startup, "token_shared", "the read and signal tokens must differ")
	}
	if testimony != zero && (testimony == read || testimony == signal) {
		return exitcode.Newf(exitcode.Startup, "token_shared", "the testimony token must differ from the read and signal tokens")
	}
	return nil
}

func anyPushAuthority(cfg *config.Config) bool {
	for _, a := range cfg.Authorities {
		if a.ViaEffective() == "push" {
			return true
		}
	}
	return false
}

func loadTestimonyTokenHash(cfg *config.Config) ([32]byte, error) {
	if !anyPushAuthority(cfg) {
		return [32]byte{}, nil
	}
	if cfg.Tokens == nil {
		return [32]byte{}, exitcode.Newf(exitcode.Startup, "missing_testimony_token", "the testimony token file is not configured")
	}
	if cfg.Tokens.TestimonyFile == "" {
		return [32]byte{}, exitcode.Newf(exitcode.Startup, "missing_testimony_token", "the testimony token file is not configured")
	}
	hash, err := server.LoadTestimonyTokenHash(cfg.Tokens.TestimonyFile)
	if err != nil {
		return [32]byte{}, testimonyTokenStartup(err)
	}
	var zero [32]byte
	if hash == zero {
		return [32]byte{}, exitcode.Newf(exitcode.Startup, "token_unusable", "the testimony token file cannot be used")
	}
	return hash, nil
}

// tokenUnusable is the startup refusal for a token file Vigil will not read.
// The refusal of a file that exists names its path and why; no refusal carries
// the content.
func tokenUnusable(code, message string, err error) error {
	if refused, ok := errors.AsType[*server.TokenFileError](err); ok {
		message += ": " + refused.Error()
	}
	return exitcode.Newf(exitcode.Startup, code, message)
}

func readTokenStartup(err error) error {
	if errors.Is(err, server.ErrTokenMissing) {
		return exitcode.Newf(exitcode.Startup, "missing_read_token", "the read token file is not configured")
	}
	return tokenUnusable("token_unusable", "the read token file cannot be used", err)
}

func signalTokenStartup(err error) error {
	if errors.Is(err, server.ErrTokenMissing) {
		return exitcode.Newf(exitcode.Startup, "missing_signal_token", "the signal token file is not configured")
	}
	return tokenUnusable("token_unusable", "the signal token file cannot be used", err)
}

func testimonyTokenStartup(err error) error {
	if errors.Is(err, server.ErrTokenMissing) {
		return exitcode.Newf(exitcode.Startup, "missing_testimony_token", "the testimony token file is not configured")
	}
	return tokenUnusable("token_unusable", "the testimony token file cannot be used", err)
}

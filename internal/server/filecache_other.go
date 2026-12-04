//go:build !unix

package server

// identify cannot tell one file from another here, so nothing is cached.
func identify(string) (identity, bool) { return identity{}, false }

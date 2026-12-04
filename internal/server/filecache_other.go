//go:build !linux && !darwin

package server

// identify cannot read a change time here, so nothing is trusted unread.
func identify(string) (identity, bool) { return identity{}, false }

//go:build !unix

package server

import "os"

// openToken opens a token file. Without O_NOFOLLOW the descriptor that is read
// is still the one that is checked.
func openToken(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY, 0)
}

// isSymlink cannot be told from the open error on this platform.
func isSymlink(error) bool { return false }

// ownedBy cannot be told on this platform, so no token file is accepted.
func ownedBy(os.FileInfo, int) bool { return false }

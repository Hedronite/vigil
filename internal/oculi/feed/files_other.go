//go:build !unix

package feed

import "os"

// openNoFollow opens a file. Without O_NOFOLLOW the descriptor that is read is
// still the one that is checked.
func openNoFollow(path string) (*os.File, error) { return os.Open(path) }

// isSymlink cannot be told from the open error on this platform.
func isSymlink(error) bool { return false }

// ownedBy cannot be told on this platform, so no file is accepted.
func ownedBy(os.FileInfo, int) bool { return false }

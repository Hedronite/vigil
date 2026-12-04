//go:build unix

package server

import (
	"os"
	"syscall"
)

// identify stats path, following a symlink as the document readers do. A path
// that cannot be stated is not cached.
func identify(path string) (identity, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return identity{}, false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return identity{}, false
	}
	return identity{
		device: uint64(stat.Dev), inode: uint64(stat.Ino), //nolint:unconvert // the field widths differ by platform
		size: info.Size(), modified: info.ModTime(),
	}, true
}

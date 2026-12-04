//go:build unix

package server

import (
	"errors"
	"os"
	"syscall"
)

// openToken opens a token file without following a symlink and without
// blocking on a FIFO, so what is not a regular file is refused by the check of
// the open descriptor rather than waited on.
func openToken(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

// isSymlink says whether the open was refused because the path is a symlink.
func isSymlink(err error) bool { return errors.Is(err, syscall.ELOOP) }

// ownedBy says whether the user owns the file.
func ownedBy(info os.FileInfo, uid int) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == uid
}

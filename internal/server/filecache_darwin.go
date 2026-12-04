package server

import "syscall"

// changeTime is the inode change time, under Darwin's name for it.
func changeTime(stat *syscall.Stat_t) (int64, int64) {
	return stat.Ctimespec.Sec, stat.Ctimespec.Nsec
}

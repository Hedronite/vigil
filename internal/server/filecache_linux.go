package server

import "syscall"

// changeTime is the inode change time, under Linux's name for it.
func changeTime(stat *syscall.Stat_t) (int64, int64) {
	return int64(stat.Ctim.Sec), int64(stat.Ctim.Nsec)
}

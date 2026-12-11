package seatfolder

import (
	"os"
	"syscall"
)

// inodeOf is the file's inode change time (ctime, nanoseconds: a write, a rename onto it, a chmod; only root sets it back)
// and its inode number; zero when the system does not say.
func inodeOf(fi os.FileInfo) (ctime int64, ino uint64) {
	s, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0
	}

	return int64(s.Ctimespec.Sec)*1e9 + int64(s.Ctimespec.Nsec), uint64(s.Ino) //nolint:unconvert // the fields are narrower on some arches
}

//go:build !darwin && !linux

package seatfolder

import "os"

// inodeOf says nothing where the system's stat is not read: size and modification time stand alone.
func inodeOf(os.FileInfo) (ctime int64, ino uint64) { return 0, 0 }

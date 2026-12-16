package host

// DiskSpace is what a filesystem has: the bytes free to an ordinary user and its whole size. ID names the filesystem
// (two paths with the same ID are one), empty when the system does not say.
type DiskSpace struct {
	Free, Total uint64
	ID          string
}

// DiskFree reads a path's filesystem; a test replaces it, so no check needs a disk of its own state.
var DiskFree = StatDisk

//go:build !darwin && !linux

package host

import "errors"

// StatDisk does not know the free space on this system: doctor says so, the beat says nothing.
func StatDisk(string) (DiskSpace, error) { return DiskSpace{}, errors.New("not known on this system") }

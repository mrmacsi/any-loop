//go:build !windows

package status

import "golang.org/x/sys/unix"

// ReadDisk reports the free space of the volume holding path.
func ReadDisk(path string) Disk {
	var s unix.Statfs_t
	if err := unix.Statfs(path, &s); err != nil {
		return Disk{}
	}
	bs := uint64(s.Bsize)
	return Disk{Free: uint64(s.Bavail) * bs, Total: uint64(s.Blocks) * bs, OK: true}
}

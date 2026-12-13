package status

import "golang.org/x/sys/windows"

// ReadDisk reports the free space of the volume holding path.
func ReadDisk(path string) Disk {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return Disk{}
	}
	var free, total, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &free, &total, &totalFree); err != nil {
		return Disk{}
	}
	return Disk{Free: free, Total: total, OK: true}
}

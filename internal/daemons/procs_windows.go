//go:build windows

package daemons

import (
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// nativeList lists processes through the Windows API (no PowerShell, no
// WMI): every process by name, with the full command line for tether's own.
func nativeList() map[int]string {
	out := map[int]string{}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return out
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		pid := int(e.ProcessID)
		name := windows.UTF16ToString(e.ExeFile[:])
		if strings.Contains(strings.ToLower(name), "tether") {
			if line := commandLine(pid); line != "" {
				name = line
			}
		}
		out[pid] = name
	}
	return out
}

// commandLine is a process's full command line, or "" when it cannot be read.
func commandLine(pid int) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]byte, 1024)
	for tries := 0; tries < 4; tries++ {
		var need uint32
		err := windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, unsafe.Pointer(&buf[0]), uint32(len(buf)), &need)
		if err == nil {
			return (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0])).String()
		}
		if err != windows.STATUS_INFO_LENGTH_MISMATCH || need <= uint32(len(buf)) {
			return ""
		}
		buf = make([]byte, need)
	}
	return ""
}

// nativeKill ends a process (TerminateProcess).
func nativeKill(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	defer p.Release()
	return p.Kill() == nil
}

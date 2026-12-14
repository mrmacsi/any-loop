//go:build !windows

package daemons

// nativeList and nativeKill are Windows-only.
func nativeList() map[int]string { return nil }
func nativeKill(pid int) bool    { return false }

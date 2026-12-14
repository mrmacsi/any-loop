//go:build !windows

package commands

import "errors"

// removeUserPath and deleteLater are only needed on Windows.
func removeUserPath(string) bool { return false }

func deleteLater([]string) error { return errors.New("only needed on Windows") }

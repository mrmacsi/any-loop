//go:build !windows

package autostart

import "errors"

// nativeRunKey only exists on Windows.
type nativeRunKey struct{}

var errNoRegistry = errors.New("the Windows registry is not available here")

func (nativeRunKey) Get(string) (string, bool) { return "", false }
func (nativeRunKey) Set(string, string) error  { return errNoRegistry }
func (nativeRunKey) Delete(string) error       { return errNoRegistry }

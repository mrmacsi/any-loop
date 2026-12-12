//go:build !windows && !linux && !(darwin && cgo)

package awake

import (
	"errors"
	"runtime"
)

func newPlatform() (platform, error) {
	if runtime.GOOS == "darwin" {
		return nil, errors.New("this macOS build has no mouse control: it was built without cgo (rebuild on a Mac with CGO_ENABLED=1)")
	}
	return nil, errors.New("awake does not support " + runtime.GOOS)
}

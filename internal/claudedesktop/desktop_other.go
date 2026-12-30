//go:build (!darwin && !windows) || (darwin && !cgo)

package claudedesktop

import (
	"context"
	"errors"
)

func submit(context.Context, string) error {
	return errors.New("desktop typing requires a macOS or Windows tether build with desktop support")
}

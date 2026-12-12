// Package logx appends timestamped lines to logs/listen.log, the same file and
// format the PHP CLI writes, optionally echoing them to stdout.
package logx

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Logger writes to <dir>/listen.log.
type Logger struct {
	Dir  string
	Echo io.Writer // nil: do not echo
	Now  func() time.Time
}

// Log appends "[YYYY-MM-DD HH:MM:SS] msg" (UTC) and echoes it when Echo is
// set. Logging never fails the caller; a write error is returned for tests.
func (l Logger) Log(msg string) error {
	now := time.Now
	if l.Now != nil {
		now = l.Now
	}
	line := fmt.Sprintf("[%s] %s\n", now().UTC().Format("2006-01-02 15:04:05"), msg)
	if l.Echo != nil {
		io.WriteString(l.Echo, line)
	}
	if err := os.MkdirAll(l.Dir, 0o775); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(l.Dir, "listen.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(line)
	return err
}

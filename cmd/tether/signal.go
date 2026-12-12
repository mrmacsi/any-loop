package main

import (
	"os"
	"os/signal"
)

// ignoreInterrupts keeps the launcher alive on Ctrl+C so the project's
// tether (which gets the same Ctrl+C) can stop cleanly and report its exit.
func ignoreInterrupts() { signal.Ignore(os.Interrupt) }

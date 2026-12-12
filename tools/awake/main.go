// Command awake keeps a computer from going idle. See README.md.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/mrmacsi/any-loop/internal/awake"
)

const logFile = "mouse.log"

const usage = `usage: awake [click] [interval=DURATION]

` + awake.Usage + `

Stops on Ctrl+C or when you move the mouse to the top left corner.
Logs to the console and mouse.log in the current folder.`

func main() {
	for _, a := range os.Args[1:] {
		if a == "help" || a == "-h" || a == "--help" || a == "-help" {
			fmt.Println(usage)
			return
		}
	}
	cfg, err := awake.ParseArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	f, err := os.OpenFile(logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot open "+logFile+":", err)
		os.Exit(1)
	}
	defer f.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if _, err := awake.Run(ctx, cfg, io.MultiWriter(os.Stdout, f)); err != nil {
		fmt.Fprintln(io.MultiWriter(os.Stderr, f), "error:", err)
		os.Exit(1)
	}
}

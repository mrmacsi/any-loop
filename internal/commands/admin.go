package commands

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/term"

	"github.com/mrmacsi/any-loop/internal/admin"
	"github.com/mrmacsi/any-loop/internal/app"
	"github.com/mrmacsi/any-loop/internal/cli"
	"github.com/mrmacsi/any-loop/internal/notifier"
	"github.com/mrmacsi/any-loop/internal/poll"
)

// AdminServe is admin:serve.
type AdminServe struct{ A *app.App }

func (AdminServe) Name() string { return "admin:serve" }
func (AdminServe) Description() string {
	return "Local admin page to view/edit prompts and the channel JSON (127.0.0.1 only)."
}
func (AdminServe) Usage() string {
	return "php .tether/tether admin:serve [--host=127.0.0.1] [--port=8787] [--notify]"
}

func (c AdminServe) Run(in cli.Input, o cli.IO) int {
	port := poll.PHPInt(in.Flag("port", ""))
	if port == 0 {
		port = 8787
	}
	if port < 1 || port > 65535 {
		o.Error("Invalid --port")
		return cli.Error
	}
	host := orDefault(in.Flag("host", ""), "127.0.0.1")
	link := "any-loop admin: http://127.0.0.1:" + strconv.Itoa(port) + "/"
	o.Line(link)
	if in.Has("notify") {
		if creds, err := c.A.Credentials(""); err != nil {
			o.Line("Warning: Telegram admin link not sent: " + err.Error())
		} else if ok, _, err := (notifier.Sender{Client: c.A.Telegram(creds.Token), ChatID: creds.ChatID}).SendTextChunks(context.Background(), link); err != nil || !ok {
			o.Line("Warning: Telegram admin link not sent.")
		}
	}
	lan, _ := c.A.Env.Get("TETHER_ADMIN_LAN")
	srv := admin.Server{
		Root:      c.A.Layout.StateDir,
		Store:     c.A.Store,
		CredsFile: filepath.Join(c.A.Layout.RuntimeDir(), "admin-credentials.json"),
		CSRF:      admin.NewCSRF(),
		LAN:       lan == "1",
		CLI:       c.A.Layout.CLI(),
	}
	if err := http.ListenAndServe(net.JoinHostPort(host, strconv.Itoa(port)), srv); err != nil {
		o.Error(err.Error())
		return cli.Error
	}
	return cli.OK
}

// AdminSetPassword is admin:set-password.
type AdminSetPassword struct{ A *app.App }

func (AdminSetPassword) Name() string { return "admin:set-password" }
func (AdminSetPassword) Description() string {
	return "Set the admin page login (needed for LAN access). Password is read from stdin."
}
func (AdminSetPassword) Usage() string {
	return "php .tether/tether admin:set-password <username>   (then type the password, or pipe it in)"
}

func (c AdminSetPassword) Run(in cli.Input, o cli.IO) int {
	user := ""
	if p := in.Positionals(); len(p) > 0 {
		user = strings.TrimSpace(p[0])
	}
	if user == "" {
		o.Error("Usage: " + c.Usage())
		return cli.Error
	}
	var pass string
	if f, ok := o.Stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		fmt.Fprint(o.Stderr, "Password: ")
		b, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(o.Stderr)
		if err != nil {
			o.Error("Could not read the password.")
			return cli.Error
		}
		pass = string(b)
	} else {
		line, _ := bufio.NewReader(o.Stdin).ReadString('\n')
		pass = strings.TrimRight(line, "\r\n")
	}
	if len(pass) < 8 {
		o.Error("Password must be at least 8 characters.")
		return cli.Error
	}
	hash, err := admin.HashPassword(pass)
	if err != nil {
		o.Error("Could not hash the password.")
		return cli.Error
	}
	file := filepath.Join(c.A.Layout.RuntimeDir(), "admin-credentials.json")
	body, _ := json.Marshal(map[string]string{"user": user, "hash": hash})
	os.MkdirAll(filepath.Dir(file), 0o775)
	if err := os.WriteFile(file, body, 0o600); err != nil {
		o.Error("Could not write " + file)
		return cli.Error
	}
	o.Line("Admin login set for '" + user + "'. It applies on the next page load.")
	return cli.OK
}

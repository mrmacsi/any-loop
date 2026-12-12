// Package admin is the local admin page: view and edit the boot prompts
// (docs/*.md|json) and the channel JSON in a browser. Loopback only by
// default; LAN access (TETHER_ADMIN_LAN=1) always requires the login set
// with admin:set-password.
package admin

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"github.com/mrmacsi/any-loop/internal/channel"
	"github.com/mrmacsi/any-loop/internal/jsonx"
)

//go:embed login.html
var loginPage string

//go:embed app.html
var appPage string

const channelID = "tether.json"

// Server serves the admin page for one install.
type Server struct {
	Root      string // folder holding docs/ (the state folder, as in PHP)
	Store     channel.Store
	CredsFile string
	CSRF      string
	LAN       bool   // allow private LAN Host headers (still needs login)
	CLI       string // how to run tether, for messages
}

// NewCSRF is a fresh per-run secret.
func NewCSRF() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

var (
	loopbackHost = regexp.MustCompile(`^(127\.0\.0\.1|localhost)(:\d+)?$`)
	lanHost      = regexp.MustCompile(`^(10\.\d+\.\d+\.\d+|192\.168\.\d+\.\d+|172\.(1[6-9]|2\d|3[01])\.\d+\.\d+)(:\d+)?$`)
)

type creds struct {
	User string `json:"user"`
	Hash string `json:"hash"`
}

func (s Server) creds() (creds, bool) {
	raw, err := os.ReadFile(s.CredsFile)
	if err != nil {
		return creds{}, false
	}
	var c creds
	if json.Unmarshal(raw, &c) != nil || c.User == "" || c.Hash == "" {
		return creds{}, false
	}
	return c, true
}

func (s Server) sessionValue() string {
	m := hmac.New(sha256.New, []byte(s.CSRF))
	m.Write([]byte("session"))
	return hex.EncodeToString(m.Sum(nil))
}

func respond(w http.ResponseWriter, status int, body map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func (s Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c, authOn := s.creds()
	cookie, _ := r.Cookie("tether_admin")
	loggedIn := authOn && cookie != nil && subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(s.sessionValue())) == 1

	// DNS-rebinding guard: loopback Host only, plus private LAN when allowed.
	loopback := loopbackHost.MatchString(r.Host)
	lan := s.LAN && lanHost.MatchString(r.Host)
	if !loopback && !lan {
		respond(w, 403, map[string]any{"error": "Bad host"})
		return
	}
	if lan && !authOn {
		respond(w, 403, map[string]any{"error": "LAN access needs a login: run " + s.CLI + " admin:set-password <user>"})
		return
	}

	api := r.URL.Query().Get("api")
	if api == "login" && r.Method == http.MethodPost {
		var req struct{ User, Pass string }
		json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req)
		okUser := authOn && subtle.ConstantTimeCompare([]byte(c.User), []byte(req.User)) == 1
		okPass := authOn && bcrypt.CompareHashAndPassword([]byte(c.Hash), []byte(req.Pass)) == nil
		if !okUser || !okPass {
			respond(w, 401, map[string]any{"error": "Wrong username or password"})
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "tether_admin", Value: s.sessionValue(), HttpOnly: true, SameSite: http.SameSiteStrictMode, Path: "/"})
		respond(w, 200, map[string]any{"ok": true})
		return
	}
	if api != "" && authOn && !loggedIn {
		respond(w, 401, map[string]any{"error": "Login required"})
		return
	}
	if api == "" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if authOn && !loggedIn {
			io.WriteString(w, loginPage)
			return
		}
		token, _ := json.Marshal(s.CSRF)
		io.WriteString(w, strings.Replace(appPage, "{{CSRF}}", string(token), 1))
		return
	}

	switch {
	case api == "list":
		respond(w, 200, map[string]any{"files": s.List()})
	case api == "read":
		content, err := s.Read(r.URL.Query().Get("file"))
		if err != nil {
			respond(w, 400, map[string]any{"error": err.Error()})
			return
		}
		respond(w, 200, map[string]any{"content": content})
	case api == "save" && r.Method == http.MethodPost:
		if subtle.ConstantTimeCompare([]byte(s.CSRF), []byte(r.Header.Get("X-CSRF-Token"))) != 1 {
			respond(w, 403, map[string]any{"error": "Bad CSRF token"})
			return
		}
		var req struct{ File, Content string }
		json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&req)
		if err := s.Save(req.File, req.Content); err != nil {
			respond(w, 400, map[string]any{"error": err.Error()})
			return
		}
		respond(w, 200, map[string]any{"ok": true})
	default:
		respond(w, 404, map[string]any{"error": "Unknown API"})
	}
}

// List is the editable files: the channel, then docs/*.md and docs/*.json.
func (s Server) List() []string {
	var ids []string
	for _, pattern := range []string{"*.md", "*.json"} {
		matches, _ := filepath.Glob(filepath.Join(s.Root, "docs", pattern))
		for _, m := range matches {
			ids = append(ids, "docs/"+filepath.Base(m))
		}
	}
	sort.Strings(ids)
	return append([]string{channelID}, ids...)
}

// Read returns a listed file's content.
func (s Server) Read(id string) (string, error) {
	path, err := s.resolve(id)
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(path)
	return string(b), err
}

// Save writes a listed file. JSON must parse; the channel is written under
// the channel lock, other files atomically.
func (s Server) Save(id, content string) error {
	path, err := s.resolve(id)
	if err != nil {
		return err
	}
	if strings.HasSuffix(id, ".json") {
		v, err := jsonx.Decode([]byte(content))
		if err != nil {
			return errors.New("Invalid JSON: " + err.Error())
		}
		if _, ok := v.([]any); !ok {
			if _, ok := v.(*jsonx.Object); !ok {
				return errors.New("Invalid JSON: not an object or array")
			}
		}
		if id == channelID {
			obj, ok := v.(*jsonx.Object)
			if !ok {
				obj = jsonx.NewObject()
			}
			return s.Store.Mutate(func(d *jsonx.Object) error {
				for _, k := range d.Keys() {
					d.Delete(k)
				}
				for _, k := range obj.Keys() {
					val, _ := obj.Get(k)
					d.Set(k, val)
				}
				return nil
			})
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return errors.New("Write failed")
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return errors.New("Write failed")
	}
	return nil
}

func (s Server) resolve(id string) (string, error) {
	allowed := false
	for _, f := range s.List() {
		if f == id {
			allowed = true
			break
		}
	}
	if !allowed {
		return "", errors.New("File not allowed")
	}
	if id == channelID {
		if _, err := os.Stat(s.Store.Path); err != nil {
			return "", errors.New("File not found")
		}
		return s.Store.Path, nil
	}
	path, err := filepath.EvalSymlinks(filepath.Join(s.Root, id))
	base, err2 := filepath.EvalSymlinks(filepath.Join(s.Root, "docs"))
	if err != nil || err2 != nil || !strings.HasPrefix(path, base+string(filepath.Separator)) {
		return "", errors.New("File not found")
	}
	if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() {
		return "", errors.New("File not found")
	}
	return path, nil
}

// HashPassword is a bcrypt hash compatible with PHP's password_hash.
func HashPassword(pass string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.DefaultCost)
	return string(h), err
}

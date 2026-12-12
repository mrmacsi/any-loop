// Package env reads tether settings from the process environment and the
// project's .env file. The process environment wins over .env, and an empty
// value counts as unset (matching the PHP tether_env).
package env

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"sync"
)

// Env is a settings source: the process environment layered over a .env file.
type Env struct {
	lookup  func(string) (string, bool)
	mu      sync.Mutex
	dotenv  map[string]string
	envFile string
	loaded  bool
}

// New returns settings that read .env from envFile on first use. An empty
// envFile means no .env file.
func New(envFile string) *Env {
	return &Env{lookup: os.LookupEnv, envFile: envFile}
}

// NewWithLookup is New with a custom process-environment lookup (for tests).
func NewWithLookup(envFile string, lookup func(string) (string, bool)) *Env {
	return &Env{lookup: lookup, envFile: envFile}
}

// Get returns the value of key, or "" and false when unset or empty.
func (e *Env) Get(key string) (string, bool) {
	if v, ok := e.lookup(key); ok && v != "" {
		return v, true
	}
	e.load()
	if v := e.dotenv[key]; v != "" {
		return v, true
	}
	return "", false
}

// String returns the value of key, or def when unset.
func (e *Env) String(key, def string) string {
	if v, ok := e.Get(key); ok {
		return v
	}
	return def
}

// Int returns a non-negative integer setting, clamped to at least min, or def
// when unset or not all digits.
func (e *Env) Int(key string, def, min int) int {
	v, ok := e.Get(key)
	if !ok || strings.TrimLeft(v, "0123456789") != "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	if n < min {
		return min
	}
	return n
}

// Bool reports whether key is set to 1, true or yes.
func (e *Env) Bool(key string) bool {
	v, _ := e.Get(key)
	return v == "1" || v == "true" || v == "yes"
}

func (e *Env) load() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.loaded {
		return
	}
	e.loaded = true
	e.dotenv = map[string]string{}
	if e.envFile == "" {
		return
	}
	f, err := os.Open(e.envFile)
	if err != nil {
		return
	}
	defer f.Close()
	parse(bufio.NewScanner(f), e.dotenv)
}

// parse reads KEY=VALUE lines. Blank lines, # comments and lines without '='
// are skipped; one pair of matching surrounding quotes is removed; the first
// occurrence of a key wins.
func parse(sc *bufio.Scanner, into map[string]string) {
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || !strings.Contains(line, "=") {
			continue
		}
		key, value, _ := strings.Cut(line, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		if _, exists := into[key]; key != "" && !exists {
			into[key] = value
		}
	}
}

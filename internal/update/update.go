// Package update replaces an installed tether with the latest GitHub
// release in place: program, docs and README; never .env, the channel,
// runtime state, logs or the inbox.
package update

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Source is where releases come from. The URLs can be pointed at a test
// server; the defaults are GitHub.
type Source struct {
	Repo     string // owner/name
	API      string // https://api.github.com
	Download string // https://github.com
	GOOS     string
	GOARCH   string
	Client   *http.Client
}

// Release is one downloaded and checked release, unpacked in memory.
type Release struct {
	Tag   string
	Files map[string][]byte // paths inside the archive's tether/ folder
}

func (s Source) client() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return &http.Client{Timeout: 2 * time.Minute}
}

func (s Source) get(url string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "tether-update")
	resp, err := s.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 256<<20))
}

// LatestTag asks GitHub for the newest release's tag.
func (s Source) LatestTag() (string, error) {
	body, err := s.get(strings.TrimRight(s.API, "/") + "/repos/" + s.Repo + "/releases/latest")
	if err != nil {
		return "", fmt.Errorf("cannot ask GitHub for the latest release: %w", err)
	}
	var r struct {
		TagName string `json:"tag_name"`
	}
	if err := json.Unmarshal(body, &r); err != nil || r.TagName == "" {
		return "", errors.New("GitHub's answer has no release tag")
	}
	return r.TagName, nil
}

// Asset is this computer's archive name, e.g. tether_windows_amd64.zip.
func (s Source) Asset() string {
	ext := ".tar.gz"
	if s.GOOS == "windows" {
		ext = ".zip"
	}
	return "tether_" + s.GOOS + "_" + s.GOARCH + ext
}

// Fetch downloads tag's archive, checks it against checksums.txt and
// unpacks it.
func (s Source) Fetch(tag string) (*Release, error) {
	base := strings.TrimRight(s.Download, "/") + "/" + s.Repo + "/releases/download/" + tag + "/"
	asset := s.Asset()
	archive, err := s.get(base + asset)
	if err != nil {
		return nil, fmt.Errorf("download failed: %w", err)
	}
	sums, err := s.get(base + "checksums.txt")
	if err != nil {
		return nil, fmt.Errorf("cannot download checksums.txt: %w", err)
	}
	want, ok := checksumFor(sums, asset)
	if !ok {
		return nil, fmt.Errorf("checksums.txt has no entry for %s", asset)
	}
	got := sha256.Sum256(archive)
	if hex.EncodeToString(got[:]) != want {
		return nil, fmt.Errorf("%s is damaged (checksum mismatch); nothing was changed", asset)
	}
	var files map[string][]byte
	if s.GOOS == "windows" {
		files, err = unzip(archive)
	} else {
		files, err = untar(archive)
	}
	if err != nil {
		return nil, fmt.Errorf("cannot unpack %s: %w", asset, err)
	}
	if _, ok := files[binaryName(s.GOOS)]; !ok {
		return nil, fmt.Errorf("%s has no %s", asset, binaryName(s.GOOS))
	}
	return &Release{Tag: tag, Files: files}, nil
}

func binaryName(goos string) string {
	if goos == "windows" {
		return "tether.exe"
	}
	return "tether"
}

// checksumFor reads "<sha256>  <file>" lines (sha256sum/shasum format).
func checksumFor(sums []byte, name string) (string, bool) {
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name {
			return strings.ToLower(fields[0]), true
		}
	}
	return "", false
}

// inside keeps entries under the archive's top tether/ folder, as paths
// relative to it; anything else (or trying to climb out) is dropped.
func inside(name string) (string, bool) {
	name = strings.ReplaceAll(name, `\`, "/")
	rel, ok := strings.CutPrefix(path.Clean(name), "tether/")
	if !ok || rel == "" || rel == "." || strings.HasPrefix(rel, "../") || path.IsAbs(rel) {
		return "", false
	}
	return rel, true
}

func untar(b []byte) (map[string][]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	files := map[string][]byte{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		rel, ok := inside(h.Name)
		if !ok {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(tr, 128<<20))
		if err != nil {
			return nil, err
		}
		files[rel] = data
	}
}

func unzip(b []byte) (map[string][]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		rel, ok := inside(f.Name)
		if !ok {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(rc, 128<<20))
		rc.Close()
		if err != nil {
			return nil, err
		}
		files[rel] = data
	}
	return files, nil
}

// Install writes the release into dir (the folder holding the tether
// program). The program is swapped by rename so a running copy keeps
// working: on Windows the old one is moved aside to tether.exe.old (removed
// by the next run, see CleanOld), elsewhere it is replaced atomically.
func (r *Release) Install(dir, goos string) error {
	bin := binaryName(goos)
	target := filepath.Join(dir, bin)
	fresh := target + ".new"
	if err := os.WriteFile(fresh, r.Files[bin], 0o755); err != nil {
		return fmt.Errorf("cannot write the new program: %w", err)
	}
	if goos == "windows" {
		old := target + ".old"
		os.Remove(old)
		if _, err := os.Stat(old); err == nil { // still locked by a running old copy
			old = fmt.Sprintf("%s.old-%d", target, time.Now().Unix())
		}
		if err := os.Rename(target, old); err != nil && !os.IsNotExist(err) {
			os.Remove(fresh)
			return fmt.Errorf("cannot move the old program aside: %w", err)
		}
	}
	if err := os.Rename(fresh, target); err != nil {
		return fmt.Errorf("cannot put the new program in place: %w", err)
	}

	// Docs: replace the folder so removed pages do not linger.
	docs := filepath.Join(dir, "docs")
	if err := os.RemoveAll(docs); err != nil {
		return fmt.Errorf("cannot replace docs: %w", err)
	}
	for rel, data := range r.Files {
		if rel == bin {
			continue
		}
		if !strings.HasPrefix(rel, "docs/") && rel != "README.md" && rel != ".env.example" && rel != ".gitignore" {
			continue
		}
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return fmt.Errorf("cannot write %s: %w", rel, err)
		}
	}
	return nil
}

// CleanOld removes programs a Windows update moved aside, once they are no
// longer running. Errors are ignored: a locked file is tried next time.
func CleanOld(exe string) {
	matches, _ := filepath.Glob(exe + ".old*")
	for _, m := range matches {
		os.Remove(m)
	}
}

// Newer reports whether tag a is a later version than b (vMAJOR.MINOR.PATCH;
// anything unparsable counts as older, so "dev" always updates).
func Newer(a, b string) bool {
	pa, okA := parse(a)
	pb, okB := parse(b)
	if !okA {
		return false
	}
	if !okB {
		return true
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func parse(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n := 0
		if p == "" {
			return out, false
		}
		for _, c := range p {
			if c < '0' || c > '9' {
				return out, false
			}
			n = n*10 + int(c-'0')
		}
		out[i] = n
	}
	return out, true
}

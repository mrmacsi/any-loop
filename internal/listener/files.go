package listener

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/mrmacsi/any-loop/internal/notifier"
)

// Files both ways: a file sent to the bot is saved to the inbox and handed
// to the agent with its path; "@file <path or name>" sends a project file
// back straight away, even while the agent is busy.

// Telegram bot limits: downloads up to 20 MB, uploads up to 50 MB.
const (
	MaxDownload = 20 << 20
	MaxUpload   = 50 << 20
)

var (
	fileCommand = regexp.MustCompile(`(?is)^@file\s+(.+?)\s*$`)
	unsafeName  = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

// FileCommand returns the path asked for by "@file <path>", or "".
func FileCommand(text string) string {
	m := fileCommand.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return ""
	}
	return strings.Trim(m[1], "\"'`")
}

// SafeName keeps a file name usable on every OS: base name only, odd
// characters as "_", at most 80 characters.
func SafeName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.Trim(unsafeName.ReplaceAllString(name, "_"), "._")
	if r := []rune(name); len(r) > 80 {
		ext := filepath.Ext(name)
		if len(ext) > 10 {
			ext = ""
		}
		name = string(r[:80-len(ext)]) + ext
	}
	if name == "" {
		name = "file"
	}
	return name
}

// incomingFile is a non-image file in a message: a document, video or
// animation (images and voice notes have their own handling).
func incomingFile(m map[string]any) (fileID, name string, size int64, ok bool) {
	for _, key := range []string{"document", "video", "animation"} {
		f, isMap := m[key].(map[string]any)
		if !isMap {
			continue
		}
		if key == "document" && strings.HasPrefix(strOf(f["mime_type"]), "image/") {
			return "", "", 0, false // saved as an image
		}
		name = strOf(f["file_name"])
		if name == "" {
			name = key
			if mime := strOf(f["mime_type"]); strings.Contains(mime, "/") {
				name += "." + strings.SplitN(mime, "/", 2)[1]
			}
		}
		if n, isNum := f["file_size"].(float64); isNum {
			size = int64(n)
		}
		return strOf(f["file_id"]), name, size, strOf(f["file_id"]) != ""
	}
	return "", "", 0, false
}

// extractFile saves a sent file into the inbox and returns its project
// path. Too-big files are refused with a message to the owner.
func (l Listener) extractFile(ctx context.Context, updateID int, message map[string]any) string {
	fileID, name, size, ok := incomingFile(message)
	if !ok {
		return ""
	}
	if size > MaxDownload {
		l.say(ctx, fmt.Sprintf("That file (%s, %d MB) is too big: Telegram lets bots download up to 20 MB. Put it in the project folder another way, or zip it smaller.", name, size>>20))
		l.Log(fmt.Sprintf("File too big for update %d: %s (%d bytes).", updateID, name, size))
		return ""
	}
	filePath, found := l.Client.FilePath(ctx, fileID)
	if !found {
		l.Log(fmt.Sprintf("getFile failed for update %d.", updateID))
		return ""
	}
	saved := fmt.Sprintf("%d-%s", updateID, SafeName(name))
	dest := filepath.Join(l.Layout.InboxDir(), saved)
	if err := l.Client.Download(ctx, filePath, dest); err != nil {
		l.Log(fmt.Sprintf("Download failed for update %d.", updateID))
		return ""
	}
	l.Log(fmt.Sprintf("Downloaded file for update %d -> %s", updateID, dest))
	return l.Layout.Path("inbox/" + saved)
}

// say sends a short message to the owner's chat.
func (l Listener) say(ctx context.Context, text string) {
	sender := notifier.Sender{Client: l.Client, ChatID: l.ChatID}
	sender.SendTextChunks(ctx, text)
}

// secret reports files that must never leave the computer.
func secret(rel string) bool {
	rel = filepath.ToSlash(rel)
	base := strings.ToLower(filepath.Base(rel))
	for _, part := range strings.Split(strings.ToLower(rel), "/") {
		if part == ".git" || part == ".ssh" || part == ".aws" || part == ".gnupg" {
			return true
		}
	}
	switch {
	case base == ".env", strings.HasPrefix(base, ".env."), strings.HasSuffix(base, ".env"):
		return !strings.HasSuffix(base, ".example") && !strings.HasSuffix(base, ".sample")
	case base == "admin-credentials.json", base == "credentials.json", base == ".netrc", base == ".npmrc", base == ".pypirc":
		return true
	case strings.HasPrefix(base, "id_rsa"), strings.HasPrefix(base, "id_ed25519"), strings.HasPrefix(base, "id_ecdsa"):
		return true
	}
	for _, ext := range []string{".pem", ".key", ".p12", ".pfx", ".keystore", ".jks"} {
		if strings.HasSuffix(base, ext) {
			return true
		}
	}
	return false
}

// ResolveProjectFile finds the file "@file" asked for: a path inside root,
// or else a file name searched for under root. It returns the file, or a
// reason for the owner when there is none (or several).
func ResolveProjectFile(root, asked string) (string, string) {
	asked = strings.TrimSpace(asked)
	clean := filepath.Clean(filepath.FromSlash(asked))
	if filepath.IsAbs(clean) {
		if rel, err := filepath.Rel(root, clean); err == nil && !strings.HasPrefix(rel, "..") {
			clean = rel
		} else {
			return "", "Only files inside the project folder can be sent."
		}
	}
	if strings.HasPrefix(clean, "..") {
		return "", "Only files inside the project folder can be sent."
	}
	full := filepath.Join(root, clean)
	if info, err := os.Stat(full); err == nil {
		if info.IsDir() {
			return "", asked + " is a folder; ask for one file."
		}
		return check(root, full)
	}

	// Not a path: look for the name anywhere in the project.
	want := strings.ToLower(filepath.Base(clean))
	var hits []string
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", ".venv", "__pycache__":
				return filepath.SkipDir
			}
			return nil
		}
		if strings.ToLower(d.Name()) == want {
			hits = append(hits, p)
		}
		if len(hits) > 20 {
			return filepath.SkipAll
		}
		return nil
	})
	switch len(hits) {
	case 0:
		return "", "No file called " + asked + " in the project."
	case 1:
		return check(root, hits[0])
	}
	sort.Strings(hits)
	var list []string
	for i, h := range hits {
		if i == 5 {
			list = append(list, fmt.Sprintf("...and %d more", len(hits)-5))
			break
		}
		rel, _ := filepath.Rel(root, h)
		list = append(list, filepath.ToSlash(rel))
	}
	return "", "Several files are called " + asked + "; ask for one by path:\n" + strings.Join(list, "\n")
}

// check refuses secrets, links out of the project and files over the limit.
func check(root, full string) (string, string) {
	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "", "Cannot read that file."
	}
	realRoot, _ := filepath.EvalSymlinks(root)
	rel, err := filepath.Rel(realRoot, real)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", "Only files inside the project folder can be sent."
	}
	if secret(rel) {
		return "", "That file holds secrets (keys, passwords or tokens), so it is never sent."
	}
	info, err := os.Stat(real)
	if err != nil {
		return "", "Cannot read that file."
	}
	if info.Size() > MaxUpload {
		return "", fmt.Sprintf("That file is %d MB; Telegram bots can send up to 50 MB.", info.Size()>>20)
	}
	return real, ""
}

// sendProjectFile answers "@file": the file as a document, or why not.
func (l Listener) sendProjectFile(ctx context.Context, updateID int, asked string) {
	path, why := ResolveProjectFile(l.Layout.Root, asked)
	if why != "" {
		l.say(ctx, why)
		l.Log(fmt.Sprintf("@file %q refused (update %d): %s", asked, updateID, strings.SplitN(why, "\n", 2)[0]))
		return
	}
	rel, _ := filepath.Rel(l.Layout.Root, path)
	resp, err := l.Client.Upload(ctx, "sendDocument", map[string]string{
		"chat_id": l.ChatID,
		"caption": filepath.ToSlash(rel),
	}, "document", path, 120*time.Second)
	if err != nil || !resp.OK {
		l.say(ctx, "Could not send "+filepath.ToSlash(rel)+".")
		l.Log(fmt.Sprintf("@file send failed (update %d): %v", updateID, err))
		return
	}
	l.Log(fmt.Sprintf("Sent file %s (update %d).", filepath.ToSlash(rel), updateID))
}

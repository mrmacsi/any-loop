package listener

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestFileCommand(t *testing.T) {
	cases := map[string]string{
		"@file README.md":      "README.md",
		"@File  docs/a b.md  ": "docs/a b.md",
		"@file \"x.txt\"":      "x.txt",
		"@file":                "",
		"please @file x":       "",
		"@files x":             "",
	}
	for in, want := range cases {
		if got := FileCommand(in); got != want {
			t.Errorf("FileCommand(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSafeName(t *testing.T) {
	cases := map[string]string{
		"report.pdf":             "report.pdf",
		"../../etc/passwd":       "passwd",
		`C:\Users\x\my file.txt`: "my_file.txt",
		"...":                    "file",
		"weird*name?.zip":        "weird_name_.zip",
	}
	for in, want := range cases {
		if got := SafeName(in); got != want {
			t.Errorf("SafeName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := SafeName(strings.Repeat("a", 200) + ".txt"); len(got) != 80 || !strings.HasSuffix(got, ".txt") {
		t.Errorf("long name = %q (%d)", got, len(got))
	}
}

func TestSecret(t *testing.T) {
	for _, p := range []string{".env", "tether/.env", ".env.local", "prod.env", "certs/server.key", "a/id_rsa", ".git/config", "runtime/admin-credentials.json", "x.pem"} {
		if !secret(p) {
			t.Errorf("%s not treated as secret", p)
		}
	}
	for _, p := range []string{".env.example", "README.md", "main.go", "docs/keys.md", "environment.txt"} {
		if secret(p) {
			t.Errorf("%s treated as secret", p)
		}
	}
}

func project(t *testing.T) string {
	root := t.TempDir()
	files := map[string]string{
		"README.md":         "hello",
		"docs/guide.md":     "guide",
		"a/notes.txt":       "a",
		"b/notes.txt":       "b",
		".env":              "TOKEN=x",
		"node_modules/x.js": "x",
	}
	for p, body := range files {
		full := filepath.Join(root, p)
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, []byte(body), 0o644)
	}
	return root
}

func TestResolveProjectFile(t *testing.T) {
	root := project(t)
	ok := func(asked, wantRel string) {
		t.Helper()
		got, why := ResolveProjectFile(root, asked)
		realRoot, _ := filepath.EvalSymlinks(root)
		if why != "" || got != filepath.Join(realRoot, filepath.FromSlash(wantRel)) {
			t.Errorf("%q -> %q, %q; want %s", asked, got, why, wantRel)
		}
	}
	refused := func(asked, wantWhy string) {
		t.Helper()
		got, why := ResolveProjectFile(root, asked)
		if got != "" || !strings.Contains(why, wantWhy) {
			t.Errorf("%q -> %q, %q; want refusal containing %q", asked, got, why, wantWhy)
		}
	}
	ok("README.md", "README.md")
	ok("docs/guide.md", "docs/guide.md")
	ok("guide.md", "docs/guide.md") // found by name
	ok(filepath.Join(root, "README.md"), "README.md")
	refused("notes.txt", "Several files")
	refused(".env", "secrets")
	refused("../outside.txt", "inside the project")
	if runtime.GOOS != "windows" {
		refused("/etc/hosts", "inside the project")
	}
	refused("docs", "folder")
	refused("missing.txt", "No file called")
	refused("x.js", "No file called") // node_modules is not searched

	if runtime.GOOS != "windows" {
		outside := filepath.Join(t.TempDir(), "secret.txt")
		os.WriteFile(outside, []byte("s"), 0o644)
		os.Symlink(outside, filepath.Join(root, "link.txt"))
		refused("link.txt", "inside the project")
	}
}

// fileBot serves getFile/download for incoming files and records sends.
type fileBot struct {
	mu      sync.Mutex
	updates []map[string]any
	sent    []string
	methods []string
}

func (b *fileBot) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	switch {
	case strings.Contains(r.URL.Path, "/file/"):
		w.Write([]byte("PDFDATA"))
		return
	case method == "getUpdates":
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": b.updates})
		b.updates = nil
		return
	case method == "getFile":
		r.ParseForm()
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"file_path": "documents/" + r.Form.Get("file_id")}})
		return
	case method == "sendMessage":
		r.ParseForm()
		b.sent = append(b.sent, r.Form.Get("text"))
	}
	b.methods = append(b.methods, method)
	json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"message_id": 1}})
}

func fileListener(t *testing.T, bot *fileBot) (Listener, func() []string) {
	srv := httptest.NewServer(bot)
	t.Cleanup(srv.Close)
	l, store := machineListener(t, srv.URL, "", 0)
	l.Owners = Owners("", "42")
	return l, func() []string { return unreadTexts(t, store) }
}

func msgWith(id int, extra map[string]any) map[string]any {
	m := map[string]any{"message_id": id, "chat": map[string]any{"id": 42, "type": "private"}, "from": map[string]any{"id": 42}}
	for k, v := range extra {
		m[k] = v
	}
	return map[string]any{"update_id": id, "message": m}
}

func TestIncomingFileGoesToInbox(t *testing.T) {
	bot := &fileBot{updates: []map[string]any{
		msgWith(1, map[string]any{"document": map[string]any{"file_id": "f1", "file_name": "My Report.pdf", "mime_type": "application/pdf", "file_size": 7}, "caption": "check this"}),
		msgWith(2, map[string]any{"document": map[string]any{"file_id": "f2", "file_name": "big.zip", "file_size": 30 << 20}}),
		msgWith(3, map[string]any{"video": map[string]any{"file_id": "v3", "mime_type": "video/mp4", "file_size": 9}}),
	}}
	l, unread := fileListener(t, bot)
	l.PollOnce(context.Background())
	got := unread()
	if len(got) != 2 {
		t.Fatalf("unread = %q", got)
	}
	if got[0] != "check this [file: inbox/1-My_Report.pdf]" || got[1] != "[file: inbox/3-video.mp4]" {
		t.Errorf("unread = %q", got)
	}
	b, err := os.ReadFile(filepath.Join(l.Layout.InboxDir(), "1-My_Report.pdf"))
	if err != nil || string(b) != "PDFDATA" {
		t.Errorf("saved file = %q, %v", b, err)
	}
	if len(bot.sent) != 1 || !strings.Contains(bot.sent[0], "too big") {
		t.Errorf("want one too-big notice, got %q", bot.sent)
	}
}

func TestFileCommandSendsDocument(t *testing.T) {
	bot := &fileBot{}
	l, unread := fileListener(t, bot)
	os.WriteFile(filepath.Join(l.Layout.Root, "notes.md"), []byte("n"), 0o644)
	os.WriteFile(filepath.Join(l.Layout.Root, ".env"), []byte("T=1"), 0o644)
	bot.updates = []map[string]any{
		msgWith(1, map[string]any{"text": "@file notes.md"}),
		msgWith(2, map[string]any{"text": "@file .env"}),
	}
	l.PollOnce(context.Background())
	if got := unread(); len(got) != 0 {
		t.Errorf("@file must not reach the agent: %q", got)
	}
	if strings.Join(bot.methods, ",") != "sendDocument,sendMessage" {
		t.Errorf("methods = %v", bot.methods)
	}
	if len(bot.sent) != 1 || !strings.Contains(bot.sent[0], "secrets") {
		t.Errorf("sent = %q", bot.sent)
	}
}

package contract

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
)

// fakeTelegram is a stand-in Bot API that answers every call with success
// (except texts containing FAILME) and records what was sent.
type fakeTelegram struct {
	*httptest.Server
	mu        sync.Mutex
	calls     []string
	messageID int
	updates   [][]byte // queued getUpdates batches (JSON arrays)
}

func newFakeTelegram() *fakeTelegram {
	f := &fakeTelegram{messageID: 100}
	f.Server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

// queue adds one getUpdates batch (a JSON array of updates).
func (f *fakeTelegram) queue(batch string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates = append(f.updates, []byte(batch))
}

func (f *fakeTelegram) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if strings.HasPrefix(r.URL.Path, "/file/") {
		file := r.URL.Path[strings.Index(r.URL.Path[1:], "/")+2:]
		file = file[strings.Index(file, "/")+1:]
		f.calls = append(f.calls, "-> download "+file)
		io.WriteString(w, "FILE:"+file)
		return
	}

	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	token := strings.TrimPrefix(strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")[0], "bot")
	params := map[string]string{}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		if err := r.ParseMultipartForm(10 << 20); err == nil {
			for k, v := range r.MultipartForm.Value {
				params[k] = v[0]
			}
			for k, files := range r.MultipartForm.File {
				fh := files[0]
				file, _ := fh.Open()
				body, _ := io.ReadAll(file)
				file.Close()
				params[k] = fmt.Sprintf("<file %s, %d bytes>", fh.Filename, len(body))
			}
		}
	} else {
		r.ParseForm()
		for k, v := range r.PostForm {
			params[k] = v[0]
		}
	}

	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%q", k, params[k]))
	}
	f.calls = append(f.calls, fmt.Sprintf("-> %s [%s] %s", method, token, strings.Join(parts, " ")))

	if strings.Contains(params["text"], "FAILME") {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`)
		return
	}
	switch method {
	case "getUpdates":
		batch := []byte("[]")
		if len(f.updates) > 0 {
			batch, f.updates = f.updates[0], f.updates[1:]
		}
		fmt.Fprintf(w, `{"ok":true,"result":%s}`, batch)
		return
	case "getFile":
		id := params["file_id"]
		ext := ".jpg"
		if strings.HasPrefix(id, "v") {
			ext = ".oga"
		}
		fmt.Fprintf(w, `{"ok":true,"result":{"file_path":"files/%s%s"}}`, id, ext)
		return
	}
	f.messageID++
	switch method {
	case "sendPoll":
		fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d,"poll":{"id":"poll-%d"}}}`, f.messageID, f.messageID)
	default:
		fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d}}`, f.messageID)
	}
}

// take returns and clears the calls recorded so far.
func (f *fakeTelegram) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	calls := f.calls
	f.calls = nil
	return calls
}

// withTelegram points env at the fake API with test credentials.
func withTelegram(env []string, url string) []string {
	var out []string
	for _, kv := range env {
		if !strings.HasPrefix(kv, "TETHER_NO_TELEGRAM=") {
			out = append(out, kv)
		}
	}
	return append(out,
		"TETHER_TELEGRAM_API="+url,
		"TELEGRAM_BOT_TOKEN=coder-token",
		"TELEGRAM_SUPERVISOR_BOT_TOKEN=supervisor-token",
		"TELEGRAM_CHAT_ID=42",
		"TETHER_WHISPER_BIN=/nonexistent/whisper-cli",
		"TETHER_WHISPER_MODEL=/nonexistent/ggml.bin",
		"TETHER_FFMPEG_BIN=/nonexistent/ffmpeg",
	)
}

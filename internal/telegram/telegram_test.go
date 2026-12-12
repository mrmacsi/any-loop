package telegram

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCallPostsFormAndDecodes(t *testing.T) {
	var gotPath, gotBody, gotType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotType = r.URL.Path, r.Header.Get("Content-Type")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Write([]byte(`{"ok":true,"result":{"message_id":42}}`))
	}))
	defer srv.Close()

	c := Client{Token: "123:abc", BaseURL: srv.URL}
	r, err := c.Call(context.Background(), "sendMessage", url.Values{"chat_id": {"9"}, "text": {"hi & bye"}}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK || r.Status != 200 {
		t.Errorf("response = %+v", r)
	}
	if res, _ := r.Result().(map[string]any); res["message_id"] != float64(42) {
		t.Errorf("result = %v", r.Result())
	}
	if gotPath != "/bot123:abc/sendMessage" || gotType != "application/x-www-form-urlencoded" {
		t.Errorf("path %q type %q", gotPath, gotType)
	}
	if q, _ := url.ParseQuery(gotBody); q.Get("text") != "hi & bye" || q.Get("chat_id") != "9" {
		t.Errorf("body = %q", gotBody)
	}
}

func TestHTTPErrorIsNotOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		w.Write([]byte(`{"ok":false,"description":"Conflict"}`))
	}))
	defer srv.Close()

	r, err := Client{Token: "t", BaseURL: srv.URL}.Call(context.Background(), "getUpdates", nil, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if r.OK || r.Status != 409 || r.Body["description"] != "Conflict" {
		t.Errorf("response = %+v", r)
	}
}

func TestDisabledSendsNothing(t *testing.T) {
	r, err := Client{Token: "t", BaseURL: "http://127.0.0.1:1", Disabled: true}.Call(context.Background(), "sendMessage", nil, time.Second)
	if err != nil || r.OK || r.Status != 0 {
		t.Errorf("disabled call = %+v, %v", r, err)
	}
}

func TestNetworkErrorHidesToken(t *testing.T) {
	_, err := Client{Token: "SECRET-TOKEN", BaseURL: "http://127.0.0.1:1"}.Call(context.Background(), "getMe", nil, time.Second)
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "SECRET-TOKEN") {
		t.Errorf("token leaked into error: %v", err)
	}
}

func TestFilePathAndDownload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getFile"):
			w.Write([]byte(`{"ok":true,"result":{"file_path":"photos/x.jpg"}}`))
		case r.URL.Path == "/file/bott/photos/x.jpg":
			w.Write([]byte("JPEGDATA"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	c := Client{Token: "t", BaseURL: srv.URL}

	p, ok := c.FilePath(context.Background(), "abc")
	if !ok || p != "photos/x.jpg" {
		t.Fatalf("FilePath = %q %v", p, ok)
	}
	dest := filepath.Join(t.TempDir(), "inbox", "1.jpg")
	if err := c.Download(context.Background(), p, dest); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dest); string(b) != "JPEGDATA" {
		t.Errorf("downloaded %q", b)
	}

	missing := filepath.Join(t.TempDir(), "2.jpg")
	if err := c.Download(context.Background(), "nope.jpg", missing); err == nil {
		t.Error("404 download should fail")
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Error("failed download left a file behind")
	}
}

func TestTagMarksOnlySentText(t *testing.T) {
	got := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseMultipartForm(1 << 20)
		method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		got[method] = r.FormValue("text") + r.FormValue("question") + r.FormValue("caption") + r.FormValue("offset")
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	c := Client{Token: "T", BaseURL: srv.URL, Tag: "alpha"}
	ctx := context.Background()
	params := url.Values{"text": {"hello"}}
	c.Call(ctx, "sendMessage", params, time.Second)
	if got["sendMessage"] != "[alpha] hello" {
		t.Errorf("text = %q, want [alpha] hello", got["sendMessage"])
	}
	c.Call(ctx, "sendMessage", url.Values{"text": {"[alpha] already"}}, time.Second)
	c.Call(ctx, "sendPoll", url.Values{"question": {strings.Repeat("q", 300)}}, time.Second)
	c.Call(ctx, "getUpdates", url.Values{"offset": {"5"}}, time.Second)
	photo := filepath.Join(t.TempDir(), "p.png")
	os.WriteFile(photo, []byte("x"), 0o644)
	c.Upload(ctx, "sendPhoto", map[string]string{"caption": "a screenshot"}, "photo", photo, time.Second)

	if got["sendMessage"] != "[alpha] already" {
		t.Errorf("no double tag: %q", got["sendMessage"])
	}
	if params.Get("text") != "hello" {
		t.Error("caller's params were changed")
	}
	if q := got["sendPoll"]; !strings.HasPrefix(q, "[alpha] ") || len([]rune(q)) != 300 {
		t.Errorf("poll question %d chars, prefix %q", len([]rune(q)), q[:6])
	}
	if got["getUpdates"] != "5" {
		t.Errorf("getUpdates changed: %q", got["getUpdates"])
	}
	if got["sendPhoto"] != "[alpha] a screenshot" {
		t.Errorf("caption = %q", got["sendPhoto"])
	}
}

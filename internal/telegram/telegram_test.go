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

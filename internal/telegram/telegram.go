// Package telegram is a minimal Telegram Bot API client: form-encoded POSTs,
// a result envelope like the PHP tether_telegram_call, and a kill switch so
// tests never reach the real API.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// DefaultBaseURL is the Telegram Bot API.
const DefaultBaseURL = "https://api.telegram.org"

// Response is the outcome of one API call: OK is a 2xx status, Status is the
// HTTP status (0 when disabled), Body is the decoded JSON (empty if none).
type Response struct {
	OK     bool
	Status int
	Body   map[string]any
}

// Result returns body["result"].
func (r Response) Result() any { return r.Body["result"] }

// Client calls one bot.
type Client struct {
	Token    string
	BaseURL  string       // DefaultBaseURL when empty
	HTTP     *http.Client // http.DefaultClient when nil
	Disabled bool         // TETHER_NO_TELEGRAM: report failure, send nothing
	// Tag (e.g. "alpha", from TETHER_MACHINE) marks everything sent as
	// "[alpha] ...", so a chat shared by several machines shows which one wrote.
	Tag string
}

// taggedField is the user-visible text parameter of each sending method.
var taggedField = map[string]string{
	"sendMessage":        "text",
	"editMessageText":    "text",
	"sendPoll":           "question",
	"sendPhoto":          "caption",
	"sendDocument":       "caption",
	"editMessageCaption": "caption",
}

// Prefix is what Tag puts in front of sent text ("" without a tag).
func (c Client) Prefix() string {
	if c.Tag == "" {
		return ""
	}
	return "[" + c.Tag + "] "
}

// tag adds the machine prefix to method's text field (a copy; params is
// left alone). Poll questions stay within Telegram's 300 characters.
func (c Client) tag(method string, get func(string) string, set func(string, string)) {
	field, ok := taggedField[method]
	if !ok || c.Tag == "" {
		return
	}
	v := get(field)
	if v == "" || strings.HasPrefix(v, c.Prefix()) {
		return
	}
	v = c.Prefix() + v
	if method == "sendPoll" {
		if r := []rune(v); len(r) > 300 {
			v = string(r[:300])
		}
	}
	set(field, v)
}

// Call POSTs params to method with the given timeout. Network failures return
// an error; HTTP errors return a Response with OK false.
func (c Client) Call(ctx context.Context, method string, params url.Values, timeout time.Duration) (Response, error) {
	if c.Disabled {
		return Response{Body: map[string]any{}}, nil
	}
	if c.Tag != "" {
		copied := url.Values{}
		for k, v := range params {
			copied[k] = append([]string(nil), v...)
		}
		params = copied
		c.tag(method, params.Get, params.Set)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base()+"/bot"+c.Token+"/"+method, strings.NewReader(params.Encode()))
	if err != nil {
		return Response{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http().Do(req)
	if err != nil {
		return Response{}, fmt.Errorf("telegram %s: %w", method, redact(err, c.Token))
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return Response{}, fmt.Errorf("telegram %s: read body: %w", method, err)
	}
	body := map[string]any{}
	_ = json.Unmarshal(raw, &body)
	return Response{OK: resp.StatusCode >= 200 && resp.StatusCode < 300, Status: resp.StatusCode, Body: body}, nil
}

// FilePath resolves a file_id to its download path via getFile.
func (c Client) FilePath(ctx context.Context, fileID string) (string, bool) {
	r, err := c.Call(ctx, "getFile", url.Values{"file_id": {fileID}}, 15*time.Second)
	if err != nil {
		return "", false
	}
	res, _ := r.Result().(map[string]any)
	p, _ := res["file_path"].(string)
	return p, p != ""
}

// Download saves a file (by its getFile path) to dest. A failed download
// leaves no partial file behind.
func (c Client) Download(ctx context.Context, filePath, dest string) error {
	if c.Disabled {
		return fmt.Errorf("telegram disabled")
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base()+"/file/bot"+c.Token+"/"+filePath, nil)
	if err != nil {
		return err
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return fmt.Errorf("download: %w", redact(err, c.Token))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download: HTTP %d", resp.StatusCode)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o775); err != nil {
		return err
	}
	tmp := dest + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		os.Remove(tmp)
		return fmt.Errorf("download: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dest)
}

func (c Client) base() string {
	if c.BaseURL != "" {
		return c.BaseURL
	}
	return DefaultBaseURL
}

func (c Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

// redact keeps the bot token out of error text (URLs in net errors carry it).
func redact(err error, token string) error {
	if token == "" {
		return err
	}
	return redactedError{err: err, token: token}
}

type redactedError struct {
	err   error
	token string
}

func (e redactedError) Error() string {
	return strings.ReplaceAll(e.err.Error(), e.token, "<token>")
}

func (e redactedError) Unwrap() error { return e.err }

// Upload POSTs a multipart form with one file (sendPhoto, sendDocument).
// A missing file is an error before any request is made.
func (c Client) Upload(ctx context.Context, method string, fields map[string]string, fileField, path string, timeout time.Duration) (Response, error) {
	f, err := os.Open(path)
	if err != nil {
		return Response{}, err
	}
	defer f.Close()
	if c.Disabled {
		return Response{Body: map[string]any{}}, nil
	}
	if c.Tag != "" {
		copied := make(map[string]string, len(fields))
		for k, v := range fields {
			copied[k] = v
		}
		fields = copied
		c.tag(method, func(k string) string { return fields[k] }, func(k, v string) { fields[k] = v })
	}

	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := w.WriteField(k, fields[k]); err != nil {
			return Response{}, err
		}
	}
	part, err := w.CreateFormFile(fileField, filepath.Base(path))
	if err != nil {
		return Response{}, err
	}
	if _, err := io.Copy(part, f); err != nil {
		return Response{}, err
	}
	if err := w.Close(); err != nil {
		return Response{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base()+"/bot"+c.Token+"/"+method, &body)
	if err != nil {
		return Response{}, err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := c.http().Do(req)
	if err != nil {
		return Response{}, fmt.Errorf("telegram %s: %w", method, redact(err, c.Token))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return Response{}, fmt.Errorf("telegram %s: read body: %w", method, err)
	}
	decoded := map[string]any{}
	_ = json.Unmarshal(raw, &decoded)
	return Response{OK: resp.StatusCode >= 200 && resp.StatusCode < 300, Status: resp.StatusCode, Body: decoded}, nil
}

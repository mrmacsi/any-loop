package admin

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mrmacsi/any-loop/internal/channel"
	"golang.org/x/crypto/bcrypt"
)

func server(t *testing.T) Server {
	t.Helper()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "docs"), 0o755)
	os.WriteFile(filepath.Join(root, "docs", "boot.coder.md"), []byte("# boot"), 0o644)
	os.WriteFile(filepath.Join(root, "docs", "schema.json"), []byte("{}"), 0o644)
	store := channel.Store{Path: filepath.Join(root, "tether.json")}
	channel.Ensure(store.Path)
	return Server{Root: root, Store: store, CredsFile: filepath.Join(root, "runtime", "admin-credentials.json"), CSRF: "csrf-token", CLI: "php tether/tether"}
}

func do(s Server, method, target, host, body string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Host = host
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestHostGuardAndPage(t *testing.T) {
	s := server(t)
	if r := do(s, "GET", "/", "evil.example:8787", "", nil); r.Code != 403 {
		t.Errorf("foreign host = %d", r.Code)
	}
	if r := do(s, "GET", "/", "192.168.1.5:8787", "", nil); r.Code != 403 {
		t.Errorf("LAN without TETHER_ADMIN_LAN = %d", r.Code)
	}
	s.LAN = true
	if r := do(s, "GET", "/", "192.168.1.5:8787", "", nil); r.Code != 403 || !strings.Contains(r.Body.String(), "admin:set-password") {
		t.Errorf("LAN without login = %d %s", r.Code, r.Body)
	}
	r := do(s, "GET", "/", "127.0.0.1:8787", "", nil)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `const csrf = "csrf-token";`) {
		t.Errorf("page = %d", r.Code)
	}
}

func TestListReadSave(t *testing.T) {
	s := server(t)
	r := do(s, "GET", "/?api=list", "localhost", "", nil)
	if !strings.Contains(r.Body.String(), `["tether.json","docs/boot.coder.md","docs/schema.json"]`) {
		t.Errorf("list = %s", r.Body)
	}
	if r := do(s, "GET", "/?api=read&file=../etc/passwd", "localhost", "", nil); r.Code != 400 {
		t.Errorf("traversal = %d", r.Code)
	}
	if r := do(s, "POST", "/?api=save", "localhost", `{"file":"docs/boot.coder.md","content":"new"}`, nil); r.Code != 403 {
		t.Errorf("save without CSRF = %d", r.Code)
	}
	csrf := map[string]string{"X-CSRF-Token": "csrf-token"}
	if r := do(s, "POST", "/?api=save", "localhost", `{"file":"docs/boot.coder.md","content":"new"}`, csrf); r.Code != 200 {
		t.Errorf("save = %d %s", r.Code, r.Body)
	}
	if b, _ := os.ReadFile(filepath.Join(s.Root, "docs", "boot.coder.md")); string(b) != "new" {
		t.Errorf("saved = %q", b)
	}
	if r := do(s, "POST", "/?api=save", "localhost", `{"file":"tether.json","content":"nope"}`, csrf); r.Code != 400 {
		t.Errorf("bad JSON = %d", r.Code)
	}
	if r := do(s, "POST", "/?api=save", "localhost", `{"file":"tether.json","content":"{\"status\":\"edited\"}"}`, csrf); r.Code != 200 {
		t.Errorf("channel save = %d", r.Code)
	}
	doc, _ := s.Store.Read()
	if doc.String("status") != "edited" || len(doc.Keys()) != 1 {
		t.Errorf("channel = %v", doc.Keys())
	}
}

func TestLoginWithPHPHash(t *testing.T) {
	s := server(t)
	os.MkdirAll(filepath.Dir(s.CredsFile), 0o755)
	// A hash made by PHP's password_hash("secret123").
	os.WriteFile(s.CredsFile, []byte(`{"user":"me","hash":"$2y$12$LReUU5\/Dg3oijUVD6rhbUuHqiwXyJOA.W7JwEta8s7hm5pJjqtviK"}`), 0o600)
	if r := do(s, "GET", "/", "localhost", "", nil); !strings.Contains(r.Body.String(), "Sign in") {
		t.Error("login page expected when credentials exist")
	}
	if r := do(s, "GET", "/?api=list", "localhost", "", nil); r.Code != 401 {
		t.Errorf("api without login = %d", r.Code)
	}
	if r := do(s, "POST", "/?api=login", "localhost", `{"user":"me","pass":"wrong"}`, nil); r.Code != 401 {
		t.Errorf("wrong password = %d", r.Code)
	}
	r := do(s, "POST", "/?api=login", "localhost", `{"user":"me","pass":"secret123"}`, nil)
	if r.Code != 200 {
		t.Fatalf("login = %d %s", r.Code, r.Body)
	}
	cookie := r.Result().Cookies()[0]
	req := httptest.NewRequest("GET", "/?api=list", nil)
	req.Host = "localhost"
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Errorf("api with session = %d", rec.Code)
	}
}

func TestHashPassword(t *testing.T) {
	h, err := HashPassword("longenough")
	if err != nil || bcrypt.CompareHashAndPassword([]byte(h), []byte("longenough")) != nil {
		t.Errorf("hash = %q %v", h, err)
	}
	_ = http.StatusOK
}

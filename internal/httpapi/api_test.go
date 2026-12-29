package httpapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/muchblack/lite-linear/internal/config"
	"github.com/muchblack/lite-linear/internal/httpapi"
	"github.com/muchblack/lite-linear/internal/store"
	"golang.org/x/crypto/bcrypt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type fixture struct {
	db  *sql.DB
	h   http.Handler
	now time.Time
	log bytes.Buffer
}

func setup(t *testing.T) *fixture {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err = store.Migrate(context.Background(), db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	f := &fixture{db: db, now: time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)}
	hash, err := bcrypt.GenerateFromPassword([]byte("secret"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	f.h = httpapi.New(db, httpapi.Options{Config: config.Config{PublicOrigin: origin, PasswordHash: string(hash), APITokens: []config.Token{{Name: "ci", Digest: fmt.Sprintf("%x", sha256.Sum256([]byte("api-secret")))}}}, Now: func() time.Time { return f.now }, Logger: slog.New(slog.NewTextHandler(&f.log, nil))})
	return f
}

func TestBearer(t *testing.T) {
	f := setup(t)
	c := f.login("secret").Result().Cookies()[0]
	expect(t, f.request("GET", "/api/me", "", "", "Bearer api-secret", "", "", nil), 200, `{"data":{"actor":"mcp:ci"}}`)
	for _, header := range []string{"Bearer unknown", "Basic xxx", "Bearer ", "Bearer api-secret extra"} {
		for _, cookie := range []*http.Cookie{nil, c} {
			expect(t, f.request("GET", "/api/me", "", "", header, "", "", cookie), 401, "UNAUTHENTICATED")
		}
	}
	r := httptest.NewRequest("GET", origin+"/api/me", nil)
	r.Header["Authorization"] = []string{""}
	r.AddCookie(c)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	expect(t, w, 401, "UNAUTHENTICATED")
	expect(t, f.request("GET", "/api/unknown", "", "", "", "", "", nil), 401, "UNAUTHENTICATED")
	expect(t, f.request("GET", "/api/unknown", "", "", "Bearer api-secret", "", "", nil), 404, "NOT_FOUND")
}

func TestRoutingErrors(t *testing.T) {
	f := setup(t)
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/unknown"}, {"POST", "/api/me"}, {"PATCH", "/api/workspaces"},
		{"HEAD", "/api/me"}, {"OPTIONS", "/api/workspaces"}, {"GET", "/api//me"},
	} {
		expect(t, f.request(tc.method, tc.path, "", origin, "", "", "", nil), 401, "UNAUTHENTICATED")
		expect(t, f.request(tc.method, tc.path, "", origin, "Bearer api-secret", "", "", nil), 404, "NOT_FOUND")
	}
	for _, path := range []string{"/api/unknown", "/auth/logout"} {
		r := httptest.NewRequest("POST", "https://evil.test"+path, nil)
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, r)
		expect(t, w, 403, "ORIGIN_REJECTED")
	}
}

func TestHostOrigin(t *testing.T) {
	f := setup(t)
	c := f.login("secret").Result().Cookies()[0]
	for _, path := range []string{"/auth/login", "/auth/logout"} {
		for _, o := range []string{"", "https://evil.test", origin + "/"} {
			expect(t, f.request("POST", path, `{"password":"secret"}`, o, "", "", "", c), 403, "ORIGIN_REJECTED")
		}
	}
	for _, header := range []string{"", "Bearer api-secret"} {
		expect(t, f.request("POST", "/api/unknown", "{}", "https://evil.test", header, "", "", c), 403, "ORIGIN_REJECTED")
		o := ""
		want := 403
		code := "ORIGIN_REJECTED"
		if header != "" {
			want = 404
			code = "NOT_FOUND"
		}
		expect(t, f.request("POST", "/api/unknown", "{}", o, header, "", "", c), want, code)
		expect(t, f.request("POST", "/api/unknown", "{}", origin, header, "", "", c), 404, "NOT_FOUND")
	}
	for _, tc := range []struct {
		host string
		want int
	}{{"LL.EXAMPLE.com:443", 200}, {"ll.example.com", 200}, {"ll.example.com:444", 403}, {"evil.test", 403}, {"ll.example.com:", 403}, {"ll.example.com:443:443", 403}} {
		for _, path := range []string{"/api/me", "/auth/login"} {
			method := "GET"
			want := tc.want
			if path == "/auth/login" {
				method = "POST"
				if want == 200 {
					want = 204
				}
			}
			r := httptest.NewRequest(method, origin+path, strings.NewReader(`{"password":"secret"}`))
			r.Host = tc.host
			r.Header.Set("Origin", origin)
			r.AddCookie(c)
			w := httptest.NewRecorder()
			f.h.ServeHTTP(w, r)
			if w.Code != want {
				t.Fatalf("%s host=%s: %d %s", path, tc.host, w.Code, w.Body.String())
			}
		}
	}
	r := httptest.NewRequest("GET", "https://evil.test/healthz", nil)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	expect(t, w, 200, `{"status":"ok"}`)
	// Explicit public-origin ports must match too.
	h := httpapi.New(f.db, httpapi.Options{Config: config.Config{PublicOrigin: "https://ll.example.com:8443"}})
	for _, host := range []string{"ll.example.com:8443", "ll.example.com"} {
		r := httptest.NewRequest("GET", origin+"/api/me", nil)
		r.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		want := 401
		if host == "ll.example.com" {
			want = 403
		}
		if w.Code != want {
			t.Fatalf("explicit port %s=%d", host, w.Code)
		}
	}
}

func TestLoginRateLimit(t *testing.T) {
	for _, peer := range []string{"127.0.0.1:1234", "[::1]:1234", "198.51.100.2:1234"} {
		f := setup(t)
		call := func(password, xff string) *httptest.ResponseRecorder {
			return f.request("POST", "/auth/login", fmt.Sprintf(`{"password":%q}`, password), origin, "", peer, xff, nil)
		}
		for i := 0; i < 5; i++ {
			expect(t, call("wrong", "203.0.113.1, 203.0.113.2"), 401, "UNAUTHENTICATED")
		}
		w := call("secret", "203.0.113.3, 203.0.113.2")
		expect(t, w, 429, "RATE_LIMITED")
		retry, err := strconv.Atoi(w.Header().Get("Retry-After"))
		if err != nil || retry != 900 {
			t.Fatalf("retry=%q", w.Header().Get("Retry-After"))
		}
		want := 204
		code := ""
		if strings.HasPrefix(peer, "198.") {
			want = 429
			code = "RATE_LIMITED"
		}
		expect(t, call("secret", "203.0.113.3, 203.0.113.4"), want, code)
		f.now = f.now.Add(899*time.Second + 500*time.Millisecond)
		w = call("secret", "203.0.113.2")
		expect(t, w, 429, "RATE_LIMITED")
		if w.Header().Get("Retry-After") != "1" {
			t.Fatal("retry must ceil")
		}
		f.now = f.now.Add(500 * time.Millisecond)
		expect(t, call("secret", "203.0.113.2"), 204, "")
		for i := 0; i < 4; i++ {
			expect(t, call("wrong", "203.0.113.2"), 401, "UNAUTHENTICATED")
		}
		expect(t, call("secret", "203.0.113.2"), 204, "")
		for i := 0; i < 5; i++ {
			expect(t, call("wrong", "203.0.113.2"), 401, "UNAUTHENTICATED")
		}
		expect(t, call("secret", "203.0.113.2"), 429, "RATE_LIMITED")
	}
	f := setup(t)
	for i := 0; i < 7; i++ {
		expect(t, f.request("POST", "/auth/login", "bad", origin, "", "127.0.0.1:9", "not-an-ip", nil), 400, "INVALID_ARGUMENT")
	}
	expect(t, f.login("secret"), 204, "")
}

func TestWorkspaceAPI(t *testing.T) {
	f := setup(t)
	call := func(method, body string) *httptest.ResponseRecorder {
		return f.request(method, "/api/workspaces", body, "", "Bearer api-secret", "", "", nil)
	}
	w := call("GET", "")
	expect(t, w, 200, `{"data":[],"next_cursor":null,"read_only":false}`)
	w = call("POST", `{"key":" Personal ","name":" 個人 "}`)
	expect(t, w, 201, `"key":"personal"`)
	var envelope struct {
		Data map[string]string `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Data["id"] != "1" || envelope.Data["name"] != "個人" || len(envelope.Data) != 4 {
		t.Fatalf("workspace shape: %s", w.Body.String())
	}
	if _, err := time.Parse(time.RFC3339, envelope.Data["created_at"]); err != nil || !strings.HasSuffix(envelope.Data["created_at"], "Z") {
		t.Fatalf("timestamp=%q", envelope.Data["created_at"])
	}
	if lines := strings.Split(strings.TrimSpace(f.log.String()), "\n"); len(lines) != 1 || !strings.Contains(lines[0], "actor=mcp:ci") || !strings.Contains(lines[0], "key=personal") || !strings.Contains(lines[0], "entity=workspace") || !strings.Contains(lines[0], "workspace_key=personal") || !strings.Contains(lines[0], "name=個人") {
		t.Fatalf("audit log=%s", f.log.String())
	}
	expect(t, call("POST", `{"key":"PERSONAL","name":"different"}`), 409, "KEY_EXISTS")
	for _, body := range []string{`{"key":"x","name":"ok"}`, `{"key":"1bad","name":"ok"}`, `{"key":"valid","name":""}`, `{"key":"valid","name":"` + strings.Repeat("中", 101) + `"}`} {
		expect(t, call("POST", body), 400, "INVALID_ARGUMENT")
	}
	c := f.login("secret").Result().Cookies()[0]
	for _, o := range []string{"", "https://evil.test"} {
		expect(t, f.request("POST", "/api/workspaces", `{"key":"company","name":"公司"}`, o, "", "", "", c), 403, "ORIGIN_REJECTED")
	}
	expect(t, f.request("POST", "/api/workspaces", `{"key":"company","name":"公司"}`, origin, "", "", "", c), 201, `"key":"company"`)
	if !strings.Contains(f.log.String(), "actor=user") {
		t.Fatal("session actor missing")
	}
	expect(t, f.request("POST", "/api/workspaces", `{"key":"other","name":"other"}`, "https://evil.test", "Bearer api-secret", "", "", nil), 403, "ORIGIN_REJECTED")
	if _, err := f.db.Exec("UPDATE workspaces SET created_at='2026-11-27 10:00:00'"); err != nil {
		t.Fatal(err)
	}
	w = call("GET", "")
	expect(t, w, 200, `"created_at":"2026-11-27T10:00:00Z"`)
	if strings.Index(w.Body.String(), `"key":"company"`) > strings.Index(w.Body.String(), `"key":"personal"`) {
		t.Fatal("workspaces not key ascending")
	}
}

func TestStrictJSON(t *testing.T) {
	f := setup(t)
	for _, path := range []string{"/auth/login", "/api/workspaces"} {
		valid := `{"password":"secret"}`
		field := "password"
		if path == "/api/workspaces" {
			valid = `{"key":"valid","name":"ok"}`
			field = "key"
		}
		for _, body := range []string{"", "null", "[]", "{", valid + ` {}`, valid + ` null`, strings.TrimSuffix(valid, "}") + `,"unknown":"x"}`, fmt.Sprintf(`{%q:1}`, field), fmt.Sprintf(`{%q:null}`, field)} {
			t.Run(path+"/"+body, func(t *testing.T) {
				expect(t, f.request("POST", path, body, origin, "Bearer api-secret", "", "", nil), 400, "INVALID_ARGUMENT")
			})
		}
		for _, body := range []string{`{"` + field + `":"` + strings.Repeat("x", 1<<20) + `"}`, valid + strings.Repeat(" ", 1<<20)} {
			expect(t, f.request("POST", path, body, origin, "Bearer api-secret", "", "", nil), 413, "PAYLOAD_TOO_LARGE")
		}
	}
	expect(t, f.login("secret"), 204, "")
}

func TestDatabaseErrors(t *testing.T) {
	f := setup(t)
	// Use the same database and production DSN; only shorten the busy wait for this test.
	var file string
	var seq int
	var name string
	if err := f.db.QueryRow("PRAGMA database_list").Scan(&seq, &name, &file); err != nil {
		t.Fatal(err)
	}
	other, err := store.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err = f.db.Exec("PRAGMA busy_timeout=1"); err != nil {
		t.Fatal(err)
	}
	if _, err = other.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	w := f.request("POST", "/api/workspaces", `{"key":"valid","name":"safe"}`, "", "Bearer api-secret", "", "", nil)
	expect(t, w, 503, "DATABASE_BUSY")
	if _, err = other.Exec("ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if err = f.db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GET", "POST"} {
		w = f.request(method, "/api/workspaces", `{"key":"valid","name":"safe"}`, "", "Bearer api-secret", "", "", nil)
		expect(t, w, 500, "INTERNAL_ERROR")
		var body map[string]map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if len(body) != 1 || len(body["error"]) != 2 || body["error"]["message"] != "Internal Server Error" {
			t.Fatalf("error envelope: %s", w.Body.String())
		}
	}
	if !strings.Contains(f.log.String(), "database is closed") {
		t.Fatal("internal detail not logged")
	}
	for _, secret := range []string{"api-secret", "password", "safe"} {
		if strings.Contains(f.log.String(), secret) {
			t.Fatalf("secret in log: %s", secret)
		}
	}
}
func (f *fixture) request(method, path, body, origin, authorization, peer, xff string, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://ll.example.com"+path, strings.NewReader(body))
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if authorization != "" {
		r.Header.Set("Authorization", authorization)
	}
	if peer != "" {
		r.RemoteAddr = peer
	}
	if xff != "" {
		r.Header.Set("X-Forwarded-For", xff)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}

const origin = "https://ll.example.com"

func (f *fixture) login(password string) *httptest.ResponseRecorder {
	return f.request("POST", "/auth/login", fmt.Sprintf(`{"password":%q}`, password), origin, "", "", "", nil)
}
func expect(t *testing.T, w *httptest.ResponseRecorder, status int, contains string) {
	t.Helper()
	if w.Code != status || !strings.Contains(w.Body.String(), contains) {
		t.Fatalf("response=%d %s; want %d %s", w.Code, w.Body.String(), status, contains)
	}
	if status != 204 && w.Header().Get("Content-Type") != "application/json" {
		t.Fatal("missing JSON content type")
	}
}
func TestLoginSession(t *testing.T) {
	f := setup(t)
	w := f.login("secret")
	expect(t, w, 204, "")
	cs := w.Result().Cookies()
	if len(cs) != 1 {
		t.Fatalf("cookies: %v", cs)
	}
	c := cs[0]
	if c.Name != "__Host-lite_linear_session" || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Domain != "" || c.MaxAge != 86400 || len(c.Value) != 43 {
		t.Fatalf("cookie attributes: %+v", c)
	}
	expect(t, f.request("GET", "/api/me", "", "", "", "", "", c), 200, `{"data":{"actor":"user"}}`)
}

func TestSessionLifecycle(t *testing.T) {
	f := setup(t)
	c := f.login("secret").Result().Cookies()[0]
	f.now = f.now.Add(23*time.Hour + 59*time.Minute)
	expect(t, f.request("GET", "/api/me", "", "", "", "", "", c), 200, `"actor":"user"`)
	f.now = f.now.Add(time.Minute)
	expect(t, f.request("GET", "/api/me", "", "", "", "", "", c), 401, "UNAUTHENTICATED")
	c = f.login("secret").Result().Cookies()[0]
	other := httpapi.New(f.db, httpapi.Options{Config: config.Config{PublicOrigin: origin}})
	r := httptest.NewRequest("GET", origin+"/api/me", nil)
	r.AddCookie(c)
	w := httptest.NewRecorder()
	other.ServeHTTP(w, r)
	expect(t, w, 401, "UNAUTHENTICATED")
	w = f.request("POST", "/auth/logout", "", origin, "", "", "", c)
	expect(t, w, 204, "")
	cleared := w.Result().Cookies()
	if len(cleared) != 1 || cleared[0].MaxAge != -1 || cleared[0].Value != "" || !cleared[0].Secure || !cleared[0].HttpOnly || cleared[0].Path != "/" || cleared[0].SameSite != http.SameSiteLaxMode || cleared[0].Domain != "" {
		t.Fatalf("clearing cookie: %v", cleared)
	}
	expect(t, f.request("GET", "/api/me", "", "", "", "", "", c), 401, "UNAUTHENTICATED")
	expect(t, f.request("POST", "/auth/logout", "", origin, "", "", "", nil), 204, "")
	expect(t, f.request("POST", "/auth/logout", "", origin, "", "", "", c), 204, "")
}

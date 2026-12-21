package httpapi_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/muchblack/lite-linear/web"
	"io/fs"
	"mime"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestWebAssetCache(t *testing.T) {
	f := setup(t)
	etags := make(map[string]bool)
	for _, file := range []struct {
		path, cache, contentType string
	}{
		{"app/main.js", "no-cache", "text/javascript; charset=utf-8"},
		{"app/style.css", "no-cache", "text/css; charset=utf-8"},
		{"vendor/htm-3.1.1/htm.module.js", "public, max-age=31536000, immutable", "text/javascript; charset=utf-8"},
		{"vendor/geist-1.9.2/Geist-Variable.woff2", "public, max-age=31536000, immutable", "font/woff2"},
	} {
		t.Run(file.path, func(t *testing.T) {
			data, err := web.FS.ReadFile("assets/" + file.path)
			if err != nil {
				t.Fatal(err)
			}
			etag := fmt.Sprintf(`"%x"`, sha256.Sum256(data))
			if etags[etag] {
				t.Fatal("different files share an ETag")
			}
			etags[etag] = true
			for _, validator := range []string{"", etag, "W/" + etag, `"different"`} {
				r := httptest.NewRequest("GET", origin+"/assets/"+file.path, nil)
				r.Header.Set("If-None-Match", validator)
				w := httptest.NewRecorder()
				f.h.ServeHTTP(w, r)
				status, body := 200, string(data)
				if validator == etag || validator == "W/"+etag {
					status, body = 304, ""
				}
				if w.Code != status || w.Body.String() != body {
					t.Fatalf("validator %q: status %d, body length %d; want %d, %d", validator, w.Code, w.Body.Len(), status, len(body))
				}
				if w.Header().Get("Cache-Control") != file.cache || w.Header().Get("ETag") != etag || w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Last-Modified") != "" {
					t.Fatalf("validator %q: headers %v; want cache %q, ETag %s", validator, w.Header(), file.cache, etag)
				}
				if status == 200 && w.Header().Get("Content-Type") != file.contentType {
					t.Fatal(w.Header())
				}
			}
		})
	}
}

func TestWebAssetHEAD(t *testing.T) {
	f := setup(t)
	for _, p := range []string{"/", "/login", "/w/personal", "/api/workspaces"} {
		expect(t, f.request("HEAD", p, "", "", "", "", "", nil), 401, "UNAUTHENTICATED")
		expect(t, f.request("HEAD", p, "", "", "Bearer api-secret", "", "", nil), 404, "NOT_FOUND")
	}
	get := f.request("GET", "/assets/app/main.js", "", "", "", "", "", nil)
	head := f.request("HEAD", "/assets/app/main.js", "", "", "", "", "", nil)
	if head.Code != 200 || head.Body.Len() != 0 {
		t.Fatalf("HEAD asset: status %d, body length %d", head.Code, head.Body.Len())
	}
	for _, header := range []string{"Cache-Control", "ETag", "Content-Type", "Content-Length", "X-Content-Type-Options"} {
		if head.Header().Get(header) != get.Header().Get(header) {
			t.Fatalf("HEAD %s = %q; GET = %q", header, head.Header().Get(header), get.Header().Get(header))
		}
	}
}

func TestWebFontMIME(t *testing.T) {
	previous := mime.TypeByExtension(".woff2")
	// 模擬沒有系統 mime.types 的主機，覆蓋主機可能提供的映射。
	if err := mime.AddExtensionType(".woff2", "application/octet-stream"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if previous != "" {
			_ = mime.AddExtensionType(".woff2", previous)
		}
	})
	f := setup(t)
	for _, font := range []string{"geist-1.9.2/Geist-Variable.woff2", "jetbrains-mono-5.3.0/JetBrainsMono-Variable-latin.woff2"} {
		w := f.request("GET", "/assets/vendor/"+font, "", "", "", "", "", nil)
		if w.Code != 200 || w.Header().Get("Content-Type") != "font/woff2" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s: status %d, headers %v", font, w.Code, w.Header())
		}
	}
}

func TestWebPages(t *testing.T) {
	f := setup(t)
	for _, p := range []string{"/", "/login", "/w/personal", "/w/personal/projects/WEB"} {
		w := f.request("GET", p, "", "", "", "", "", nil)
		if w.Code != 200 || w.Header().Get("Content-Type") != "text/html; charset=utf-8" || w.Header().Get("Cache-Control") != "no-cache" || !strings.Contains(w.Body.String(), `<script type="module" src="/assets/app/main.js">`) {
			t.Fatalf("%s: %d %s", p, w.Code, w.Body.String())
		}
	}
	expect(t, f.request("GET", "/api/workspaces", "", "", "", "", "", nil), 401, "UNAUTHENTICATED")
}

func TestWebLocalModules(t *testing.T) {
	remote := regexp.MustCompile(`(?i)(?:src\s*=\s*["']|href\s*=\s*["']|\bfrom\s*["']|\bimport\s*\(\s*["']|\bimport\s*["'])https?://`)
	if err := fs.WalkDir(web.FS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || (p != "index.html" && !strings.HasPrefix(p, "assets/app/")) {
			return nil
		}
		data, err := web.FS.ReadFile(p)
		if err != nil {
			return err
		}
		if remote.Match(data) {
			t.Errorf("remote dependency in %s", p)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	index, _ := web.FS.ReadFile("index.html")
	match := regexp.MustCompile(`(?s)<script type="importmap">(.*?)</script>`).FindSubmatch(index)
	if len(match) != 2 {
		t.Fatal("missing import map")
	}
	var m struct {
		Imports map[string]string `json:"imports"`
	}
	if err := json.Unmarshal(match[1], &m); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"preact", "preact/hooks", "htm"} {
		p := m.Imports[key]
		if !strings.HasPrefix(p, "/assets/vendor/") {
			t.Fatalf("non-local import %s", p)
		}
		if _, err := web.FS.ReadFile(strings.TrimPrefix(p, "/")); err != nil {
			t.Fatal(err)
		}
	}
	for _, ref := range regexp.MustCompile(`(?:src|href)="([^"]+)"`).FindAllSubmatch(index, -1) {
		if _, err := web.FS.ReadFile(strings.TrimPrefix(string(ref[1]), "/")); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWebAssets(t *testing.T) {
	f := setup(t)
	for _, p := range []string{"app/main.js", "vendor/preact-10.29.8/preact.module.js", "vendor/preact-10.29.8/hooks.module.js", "vendor/htm-3.1.1/htm.module.js", "vendor/preact-10.29.8/LICENSE", "vendor/htm-3.1.1/LICENSE"} {
		w := f.request("GET", "/assets/"+p, "", "", "", "", "", nil)
		if w.Code != 200 || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s: %d %s", p, w.Code, w.Body.String())
		}
		if strings.HasSuffix(p, ".js") && !strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") {
			t.Fatal(w.Header())
		}
	}
	for _, p := range []string{"/assets/app/nope.js", "/assets/nope.js", "/assets/", "/assets/vendor/"} {
		expect(t, f.request("GET", p, "", "", "", "", "", nil), 404, "NOT_FOUND")
	}
	expect(t, f.request("POST", "/", "", origin, "", "", "", nil), 401, "UNAUTHENTICATED")
	expect(t, f.request("POST", "/", "", origin, "Bearer api-secret", "", "", nil), 404, "NOT_FOUND")
	expect(t, f.request("POST", "/", "", origin, "", "", "", f.login("secret").Result().Cookies()[0]), 404, "NOT_FOUND")
	r := httptest.NewRequest("GET", "https://evil.test/", nil)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	expect(t, w, 403, "ORIGIN_REJECTED")
}

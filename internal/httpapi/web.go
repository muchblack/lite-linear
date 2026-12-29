package httpapi

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/muchblack/lite-linear/web"
)

var assetETags = func() map[string]string {
	etags := make(map[string]string)
	err := fs.WalkDir(web.FS, "assets", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := web.FS.ReadFile(name)
		if err != nil {
			return err
		}
		etags[name] = fmt.Sprintf(`"%x"`, sha256.Sum256(data))
		return nil
	})
	if err != nil {
		panic(err)
	}
	return etags
}()

func webPath(p string) bool {
	return p == "/" || p == "/login" || strings.HasPrefix(p, "/w/") || strings.HasPrefix(p, "/assets/")
}

func webAsset(w http.ResponseWriter, r *http.Request) {
	name := "assets/" + r.PathValue("path")
	data, err := web.FS.ReadFile(name)
	if err != nil {
		failure(w, 404, "NOT_FOUND")
		return
	}
	contentType := mime.TypeByExtension(path.Ext(name))
	if path.Ext(name) == ".js" {
		contentType = "text/javascript; charset=utf-8"
	}
	if path.Ext(name) == ".woff2" {
		contentType = "font/woff2"
	}
	if contentType == "" {
		contentType = "text/plain; charset=utf-8"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", assetETags[name])
	w.Header().Set("Cache-Control", "no-cache")
	if strings.HasPrefix(name, "assets/vendor/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

func webPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Robots-Tag", "noindex")
	data, _ := web.FS.ReadFile("index.html")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}

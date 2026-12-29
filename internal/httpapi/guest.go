package httpapi

import (
	"net/http"
	"path"
	"strings"
)

func guestHeaders(w http.ResponseWriter, r *http.Request, id identity) {
	if id.guest && strings.HasPrefix(r.URL.Path, "/api/") {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Read-Only", "true")
	}
}

// 只接受 mux 真正配對到的六條 GET；HEAD 與路徑正規化重新導向都不能放行。
func guestRoute(r *http.Request, pattern string) bool {
	if r.Method != "GET" || path.Clean(r.URL.Path) != r.URL.Path || strings.HasSuffix(r.URL.Path, "/") {
		return false
	}
	switch pattern {
	case "GET /api/workspaces", "GET /api/workspaces/{workspace_key}/projects", "GET /api/workspaces/{workspace_key}/labels", "GET /api/workspaces/{workspace_key}/issues", "GET /api/workspaces/{workspace_key}/issues/{ref}", "GET /api/workspaces/{workspace_key}/issues/{ref}/comments":
		return true
	}
	return false
}

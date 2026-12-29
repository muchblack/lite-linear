package httpapi_test

import (
	"encoding/base64"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// 同一份資料混合公開、私人與封存項目，避免只測到空列表。
func guestFixture(t *testing.T) *fixture {
	t.Helper()
	f := setup(t)
	expect(t, f.request("POST", "/api/workspaces", `{"key":"work","name":"Work"}`, "", "Bearer api-secret", "", "", nil), 201, "")
	expect(t, f.request("POST", "/api/workspaces/work/projects", `{"key":"ABC","name":"ABC"}`, "", "Bearer api-secret", "", "", nil), 201, "")
	for _, sql := range []string{
		`UPDATE projects SET public=1 WHERE key='ABC'`,
		`INSERT INTO workspaces(id,key,name) VALUES (90,'hidden','SECRET_WORKSPACE')`,
		`INSERT INTO projects(id,workspace_id,key,name) VALUES (90,90,'SECRET','SECRET_PROJECT'),(91,1,'PRIVATE','SECRET_PRIVATE')`,
		`INSERT INTO project_key_aliases(workspace_id,key,project_id) VALUES (1,'OLDPRIVATE',91),(1,'OLDPUBLIC',1)`,
		`INSERT INTO labels(id,workspace_id,name,color) VALUES (10,1,'visible','#123456'),(11,1,'SECRET_LABEL','#123456'),(12,1,'SECRET_ARCHIVED_LABEL','#123456'),(13,1,'SECRET_UNUSED','#123456')`,
		`INSERT INTO issues(id,project_id,seq,title,description,status,priority,archived_at) VALUES
		(10,91,1,'SECRET_ISSUE needle 中文','SECRET_DESCRIPTION needle 中文','todo',0,NULL),
		(11,1,1,'SECRET_ARCHIVED needle 中文','SECRET_ARCHIVED_DESCRIPTION needle 中文','todo',0,'2026-12-01 00:00:00'),
		(12,1,2,'needle 中文 alpha','needle 中文 body','todo',1,NULL),
		(13,1,3,'needle 中文 beta','','done',2,NULL),
		(14,1,4,'needle 中文 gamma','','todo',2,NULL)`,
		`UPDATE issues SET parent_id=10,estimate_hours=3,actual_hours=2,tokens_claude=10,tokens_codex=20,tokens_agy=30,started_on='2026-12-01',completed_on='2026-12-02' WHERE id=12`,
		`UPDATE issues SET parent_id=11 WHERE id=13`,
		`UPDATE issues SET parent_id=12 WHERE id=14`,
		`INSERT INTO issue_labels(issue_id,label_id) VALUES (10,11),(11,12),(12,10),(14,10)`,
	} {
		if _, err := f.db.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func guestGet(t *testing.T, f *fixture, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := f.request("GET", path, "", "", "", "", "", nil)
	if strings.Contains(w.Body.String(), "SECRET_") {
		t.Fatalf("資料外洩 %s: %s", path, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Read-Only") != "true" {
		t.Fatalf("訪客標頭 %s: %v", path, w.Header())
	}
	return w
}

func guestRows(t *testing.T, w *httptest.ResponseRecorder) ([]map[string]any, any) {
	t.Helper()
	expect(t, w, 200, "")
	var body struct {
		Data []map[string]any `json:"data"`
		Next any              `json:"next_cursor"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Data, body.Next
}

func TestGuestIdentity(t *testing.T) {
	f := guestFixture(t)
	c := f.login("secret").Result().Cookies()[0]
	for _, cookie := range []*http.Cookie{nil, {Name: c.Name, Value: "unknown"}} {
		w := f.request("GET", "/api/workspaces", "", "", "", "", "", cookie)
		expect(t, w, 200, `"read_only":true`)
	}
	for _, headers := range [][]string{{""}, {"Basic x"}, {"Bearer wrong"}, {"Bearer api-secret", "Bearer api-secret"}} {
		for _, cookie := range []*http.Cookie{nil, c} {
			r := httptest.NewRequest("GET", origin+"/api/workspaces", nil)
			r.Header["Authorization"] = headers
			if cookie != nil {
				r.AddCookie(cookie)
			}
			w := httptest.NewRecorder()
			f.h.ServeHTTP(w, r)
			expect(t, w, 401, "UNAUTHENTICATED")
		}
	}
	expect(t, f.request("GET", "/api/workspaces", "", "", "", "", "", c), 200, `"read_only":false`)
	expect(t, f.request("GET", "/api/workspaces", "", "", "Bearer api-secret", "", "", nil), 200, `"read_only":false`)
	f.now = f.now.Add(25 * time.Hour)
	expect(t, f.request("GET", "/api/workspaces", "", "", "", "", "", c), 200, `"read_only":true`)
}

func TestGuestErrorHeaders(t *testing.T) {
	f := guestFixture(t)
	r := httptest.NewRequest("GET", "https://evil.test/api/workspaces", nil)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	expect(t, w, 403, "ORIGIN_REJECTED")
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Read-Only") != "true" {
		t.Fatal(w.Header())
	}
	if _, err := f.db.Exec(`DROP TABLE issue_labels`); err != nil {
		t.Fatal(err)
	}
	expect(t, guestGet(t, f, "/api/workspaces/work/labels"), 500, "INTERNAL_ERROR")
}

func TestGuestLists(t *testing.T) {
	f := guestFixture(t)
	rows, _ := guestRows(t, guestGet(t, f, "/api/workspaces"))
	if len(rows) != 1 || rows[0]["key"] != "work" {
		t.Fatal(rows)
	}
	rows, _ = guestRows(t, guestGet(t, f, "/api/workspaces/work/projects"))
	if len(rows) != 1 || rows[0]["key"] != "ABC" {
		t.Fatal(rows)
	}
	rows, _ = guestRows(t, guestGet(t, f, "/api/workspaces/work/labels"))
	if len(rows) != 1 || rows[0]["name"] != "visible" {
		t.Fatal(rows)
	}
	rows, _ = guestRows(t, guestGet(t, f, "/api/workspaces/work/issues?include_archived=true"))
	if len(rows) != 3 {
		t.Fatal(rows)
	}
	for n, row := range rows {
		for _, key := range []string{"estimate_hours", "actual_hours", "tokens_claude", "tokens_codex", "tokens_agy"} {
			if value, ok := row[key]; !ok || value != nil {
				t.Fatalf("%s: %v", key, row)
			}
		}
		if n < 2 && row["parent_id"] != nil || n == 2 && row["parent_id"] != "12" {
			t.Fatal(row)
		}
	}
	if rows[0]["started_on"] != "2026-12-01" || rows[0]["completed_on"] != "2026-12-02" {
		t.Fatal(rows)
	}
	full, _ := guestRows(t, f.request("GET", "/api/workspaces/work/issues?include_archived=true", "", "", "Bearer api-secret", "", "", nil))
	if len(full) != 5 || len(full[0]) != len(rows[0]) {
		t.Fatal(full)
	}
	for key := range full[0] {
		if _, ok := rows[0][key]; !ok {
			t.Fatalf("缺少欄位 %s", key)
		}
	}
	for _, row := range full {
		if row["id"] == "12" && (row["estimate_hours"] != float64(3) || row["tokens_codex"] != float64(20) || row["parent_id"] != "10") {
			t.Fatal(row)
		}
	}
	for _, path := range []string{"/", "/login", "/w/work/projects/ABC"} {
		w := f.request("GET", path, "", "", "", "", "", nil)
		if w.Header().Get("X-Robots-Tag") != "noindex" {
			t.Fatal(w.Header())
		}
	}
}

func TestGuestVisibility(t *testing.T) {
	f := guestFixture(t)
	for _, tc := range []struct {
		name, path string
		count      int
	}{
		{"workspaces", "/api/workspaces", 1},
		{"projects", "/api/workspaces/work/projects", 1},
		{"labels", "/api/workspaces/work/labels", 1},
		{"issues", "/api/workspaces/work/issues?include_archived=true", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, _ := guestRows(t, guestGet(t, f, tc.path))
			if len(rows) != tc.count {
				t.Fatal(rows)
			}
		})
	}
}

func TestGuestParents(t *testing.T) {
	f := guestFixture(t)
	rows, _ := guestRows(t, guestGet(t, f, "/api/workspaces/work/issues?query=needle&project_key=ABC"))
	if len(rows) != 3 {
		t.Fatal(rows)
	}
	for _, row := range rows {
		if row["id"] == "12" || row["id"] == "13" {
			if row["parent_id"] != nil {
				t.Fatal("不可見父票券", row)
			}
		}
		if row["id"] == "14" && row["parent_id"] != "12" {
			t.Fatal("公開父票券遺失", row)
		}
	}
}

func TestGuestLiveVisibility(t *testing.T) {
	f := guestFixture(t)
	expect(t, f.request("POST", "/api/workspaces/work/projects", `{"key":"SECOND","name":"Second"}`, "", "Bearer api-secret", "", "", nil), 201, "")
	expect(t, f.request("PATCH", "/api/workspaces/work/projects/SECOND", `{"public":true}`, "", "Bearer api-secret", "", "", nil), 200, "")
	rows, _ := guestRows(t, guestGet(t, f, "/api/workspaces/work/projects"))
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	rows, _ = guestRows(t, guestGet(t, f, "/api/workspaces/work/issues?project_key=SECOND"))
	if len(rows) != 0 {
		t.Fatal(rows)
	}
	expect(t, f.request("PATCH", "/api/workspaces/work/projects/ABC", `{"public":false}`, "", "Bearer api-secret", "", "", nil), 200, "")
	rows, _ = guestRows(t, guestGet(t, f, "/api/workspaces/work/projects"))
	if len(rows) != 1 || rows[0]["key"] != "SECOND" {
		t.Fatal(rows)
	}
	for _, resource := range []string{"labels", "issues"} {
		rows, _ = guestRows(t, guestGet(t, f, "/api/workspaces/work/"+resource))
		if len(rows) != 0 {
			t.Fatal(rows)
		}
	}
	expect(t, guestGet(t, f, "/api/workspaces/work/issues?project_key=OLDPUBLIC"), 401, "UNAUTHENTICATED")
}

func TestGuestFilters(t *testing.T) {
	f := guestFixture(t)
	for query, count := range map[string]int{"status=todo": 2, "priority=2": 2, "label=visible": 2, "project_key=ABC": 3, "project_key=OLDPUBLIC": 3, "query=needle": 3, "query=中文": 3, "status=todo&priority=2&label=visible&project_key=ABC&query=needle": 1} {
		rows, _ := guestRows(t, guestGet(t, f, "/api/workspaces/work/issues?"+query))
		if len(rows) != count {
			t.Fatalf("%s: %v", query, rows)
		}
	}
	for _, query := range []string{"", "&query=needle", "&query=中文", "&label=visible"} {
		cursor := ""
		seen := map[any]bool{}
		for page := 0; page < 5; page++ {
			rows, next := guestRows(t, guestGet(t, f, "/api/workspaces/work/issues?limit=1"+query+cursor))
			if len(rows) != 1 || seen[rows[0]["id"]] {
				t.Fatal(rows, seen)
			}
			seen[rows[0]["id"]] = true
			if next == nil {
				break
			}
			cursor = "&cursor=" + next.(string)
		}
		want := 3
		if query == "&label=visible" {
			want = 2
		}
		if len(seen) != want {
			t.Fatal(seen)
		}
	}
	for _, query := range []string{"limit=0", "status=invalid", "cursor=garbage"} {
		expect(t, guestGet(t, f, "/api/workspaces/work/issues?"+query), 400, "")
	}
}

func TestGuestAuthenticatedCompatibility(t *testing.T) {
	f := guestFixture(t)
	c := f.login("secret").Result().Cookies()[0]
	for _, path := range []string{"/api/workspaces", "/api/workspaces/work/projects", "/api/workspaces/work/labels", "/api/workspaces/work/issues?include_archived=true", "/api/workspaces/work/issues?project_key=missing", "/api/workspaces/work/issues?label=missing", "/api/workspaces/missing/projects"} {
		session := f.request("GET", path, "", "", "", "", "", c)
		bearer := f.request("GET", path, "", "", "Bearer api-secret", "", "", nil)
		if session.Code != bearer.Code || session.Body.String() != bearer.Body.String() || !reflect.DeepEqual(session.Header(), bearer.Header()) {
			t.Fatalf("Session 與 Bearer 結果不一致：%s", path)
		}
		if session.Header().Get("X-Read-Only") != "" {
			t.Fatal(session.Header())
		}
	}
}

func TestGuestCursorScope(t *testing.T) {
	f := guestFixture(t)
	_, cursor := guestRows(t, guestGet(t, f, "/api/workspaces/work/issues?limit=1&include_archived=true"))
	// 訪客的有效封存條件固定為 false，改變參數仍能沿用游標。
	rows, _ := guestRows(t, guestGet(t, f, "/api/workspaces/work/issues?limit=1&cursor="+cursor.(string)))
	if len(rows) != 1 || rows[0]["id"] != "13" {
		t.Fatal(rows)
	}
	expect(t, f.request("GET", "/api/workspaces/work/issues?limit=1&cursor="+cursor.(string), "", "", "Bearer api-secret", "", "", nil), 400, "INVALID_CURSOR")
	_, fullCursor := guestRows(t, f.request("GET", "/api/workspaces/work/issues?limit=1", "", "", "Bearer api-secret", "", "", nil))
	expect(t, guestGet(t, f, "/api/workspaces/work/issues?limit=1&cursor="+fullCursor.(string)), 400, "INVALID_CURSOR")
}

func TestGuestFullCursorDigestCompatibility(t *testing.T) {
	f := guestFixture(t)
	if _, err := f.db.Exec(`UPDATE issues SET priority=2 WHERE id=12`); err != nil {
		t.Fatal(err)
	}
	// 固定重構前已發出的摘要；不能用被測函式重新計算預期值。
	for _, tc := range []struct{ query, digest string }{
		{"", "edefc778152ec2c917ce9c41c2aff5b980589644e404fef4dbe21148c5da928a"},
		{"&query=needle", "a79ddc46ae852726c69cca9851f0f4d62e50e8185308fa8f01debde8c142ca1e"},
		{"&query=中文", "700d0523d4cdbe955a7474dfb5ea4517d6dd9fe58b5c2603224aa0da07c829f3"},
		{"&project_key=%20abc%20&status=todo&priority=2&label=visible&include_archived=true&query=needle", "810aa14dc97a210b1c1098371a27bf154173eccca51e385054e29d84d2bd0879"},
	} {
		_, next := guestRows(t, f.request("GET", "/api/workspaces/work/issues?limit=1"+tc.query, "", "", "Bearer api-secret", "", "", nil))
		encoded, ok := next.(string)
		if !ok {
			t.Fatal("缺少下一頁游標", tc.query)
		}
		data, err := base64.RawURLEncoding.DecodeString(encoded)
		if err != nil {
			t.Fatal(err)
		}
		var cursor struct {
			Filter string `json:"f"`
		}
		if err := json.Unmarshal(data, &cursor); err != nil {
			t.Fatal(err)
		}
		if cursor.Filter != tc.digest {
			t.Fatalf("登入者游標摘要改變 %s: %s，預期 %s", tc.query, cursor.Filter, tc.digest)
		}
		expect(t, f.request("GET", "/api/workspaces/work/issues?limit=1"+tc.query+"&cursor="+encoded, "", "", "Bearer api-secret", "", "", nil), 200, "")
	}
}

func TestGuestUnavailable(t *testing.T) {
	f := guestFixture(t)
	base := guestGet(t, f, "/api/workspaces/missing/projects")
	expect(t, base, 401, "UNAUTHENTICATED")
	for _, path := range []string{
		"/api/workspaces/hidden/projects", "/api/workspaces/hidden/labels", "/api/workspaces/missing/labels", "/api/workspaces/hidden/issues", "/api/workspaces/missing/issues",
		"/api/workspaces/work/issues?project_key=PRIVATE", "/api/workspaces/work/issues?project_key=OLDPRIVATE", "/api/workspaces/work/issues?project_key=MISSING", "/api/workspaces/work/issues?project_key=",
		"/api/workspaces/work/issues?label=SECRET_LABEL", "/api/workspaces/work/issues?label=SECRET_ARCHIVED_LABEL", "/api/workspaces/work/issues?label=SECRET_UNUSED", "/api/workspaces/work/issues?label=missing", "/api/workspaces/work/issues?label=",
	} {
		w := guestGet(t, f, path)
		if w.Code != base.Code || w.Body.String() != base.Body.String() || !reflect.DeepEqual(w.Header(), base.Header()) {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	for _, query := range []string{"project_key=MISSING", "project_key=", "label=missing", "label="} {
		expect(t, f.request("GET", "/api/workspaces/work/issues?"+query, "", "", "Bearer api-secret", "", "", nil), 404, "NOT_FOUND")
	}
	if _, err := f.db.Exec(`UPDATE issues SET archived_at='2026-12-01 00:00:00' WHERE id=12`); err != nil {
		t.Fatal(err)
	}
	rows, _ := guestRows(t, guestGet(t, f, "/api/workspaces/work/issues"))
	if len(rows) != 2 || rows[1]["parent_id"] != nil {
		t.Fatal(rows)
	}
	if _, err := f.db.Exec(`UPDATE projects SET public=0`); err != nil {
		t.Fatal(err)
	}
	expect(t, guestGet(t, f, "/api/workspaces"), 401, "UNAUTHENTICATED")
	expect(t, guestGet(t, f, "/api/workspaces/work/issues"), 401, "UNAUTHENTICATED")
}

func TestGuestDefaultDeny(t *testing.T) {
	f := guestFixture(t)
	file, err := parser.ParseFile(token.NewFileSet(), "api.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{"GET /api/workspaces": true, "GET /api/workspaces/{workspace_key}/projects": true, "GET /api/workspaces/{workspace_key}/labels": true, "GET /api/workspaces/{workspace_key}/issues": true, "GET /api/workspaces/{workspace_key}/issues/{ref}": true, "GET /api/workspaces/{workspace_key}/issues/{ref}/comments": true}
	public := map[string]bool{"GET /.well-known/oauth-protected-resource": true, "GET /.well-known/oauth-authorization-server": true, "GET /authorize": true, "POST /authorize": true, "POST /token": true, "GET /{$}": true, "GET /login": true, "GET /w/{rest...}": true, "GET /assets/{path...}": true, "HEAD /assets/{path...}": true, "GET /healthz": true, "POST /auth/login": true, "POST /auth/logout": true}
	paths := [][2]string{{"GET", "/api/unknown"}, {"GET", "/api//workspaces"}, {"GET", "/api/workspaces/"}}
	registered := 0
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || (sel.Sel.Name != "HandleFunc" && sel.Sel.Name != "Handle") {
			return true
		}
		literal, ok := call.Args[0].(*ast.BasicLit)
		if !ok {
			// 唯一的動態路由是下方逐一驗證的 MCP 方法迴圈；新增動態路由要先分類。
			expr, ok := call.Args[0].(*ast.BinaryExpr)
			if !ok || expr.Op != token.ADD {
				t.Fatal("未分類的動態路由")
			}
			method, ok := expr.X.(*ast.Ident)
			if !ok || method.Name != "method" {
				t.Fatal("未分類的動態路由")
			}
			value, ok := expr.Y.(*ast.BasicLit)
			if !ok || value.Value != `" /mcp"` {
				t.Fatal("未分類的動態路由")
			}
			return true
		}
		pattern, e := strconv.Unquote(literal.Value)
		if e != nil {
			t.Fatal(e)
		}
		registered++
		if public[pattern] {
			return true
		}
		method, p, _ := strings.Cut(pattern, " ")
		p = strings.NewReplacer("{workspace_key}", "work", "{project_key}", "ABC", "{ref}", "ABC-2", "{id}", "1", "{version}", "1").Replace(p)
		if allowed[pattern] {
			paths = append(paths, [2]string{"HEAD", p}, [2]string{"OPTIONS", p}, [2]string{"GET", p + "/"})
			return true
		}
		paths = append(paths, [2]string{method, p})
		return true
	})
	if registered < 30 {
		t.Fatal("未涵蓋路由表", registered)
	}
	for _, method := range []string{"GET", "POST", "DELETE", "HEAD", "OPTIONS", "PUT", "PATCH"} {
		paths = append(paths, [2]string{method, "/mcp"})
	}
	var before int
	if err := f.db.QueryRow(`SELECT total_changes()`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		w := f.request(p[0], p[1], `{}`, origin, "", "", "", nil)
		expect(t, w, 401, "UNAUTHENTICATED")
		if strings.HasPrefix(p[1], "/api/") && w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(p, w.Header())
		}
		if p[1] == "/mcp" && w.Header().Get("WWW-Authenticate") == "" {
			t.Fatal(w.Header())
		}
	}
	var after int
	if err := f.db.QueryRow(`SELECT total_changes()`).Scan(&after); err != nil || before != after {
		t.Fatal(before, after, err)
	}
}

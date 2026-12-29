package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestProjectPublicAPI(t *testing.T) {
	f := setup(t)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		return f.request(method, path, body, "", "Bearer api-secret", "", "", nil)
	}
	expect(t, request("POST", "/api/workspaces", `{"key":"work","name":"Work"}`), 201, "")
	path := "/api/workspaces/work/projects"
	expect(t, request("POST", path, `{"key":"AA","name":"Original"}`), 201, `"public":false`)
	expect(t, request("GET", path, ""), 200, `"public":false`)
	expect(t, request("PATCH", path+"/AA", `{"public":true}`), 200, `"public":true`)
	expect(t, request("PATCH", path+"/AA", `{"key":"BB"}`), 200, `"public":true`)
	for _, value := range []string{"null", `"true"`, "0", "1", "{}", "[]"} {
		for _, extra := range []string{"", `,"name":"Changed","key":"CC","name_zh":"新"`} {
			expect(t, request("PATCH", path+"/AA", `{"public":`+value+extra+`}`), 400, "INVALID_ARGUMENT")
		}
	}
	for _, extra := range []string{`"name":" "`, `"key":"!"`, `"name_zh":" "`, `"name":null`} {
		expect(t, request("PATCH", path+"/AA", `{"public":false,`+extra+`}`), 400, "INVALID_ARGUMENT")
	}
	var key, name string
	var zh any
	var public bool
	if err := f.db.QueryRow(`SELECT key,name,name_zh,public FROM projects`).Scan(&key, &name, &zh, &public); err != nil || key != "BB" || name != "Original" || zh != nil || !public {
		t.Fatalf("invalid PATCH changed fields: %s %s %v %v %v", key, name, zh, public, err)
	}
	expect(t, request("GET", path, ""), 200, `"public":true`)
	expect(t, request("PATCH", path+"/AA", `{"public":false,"name":"New"}`), 200, `"public":false`)
	expect(t, request("PATCH", path+"/AA", `{"public":true}`), 200, `"public":true`)
}

func TestProjectPublicCreateGuard(t *testing.T) {
	f := agentFixture(t)
	for _, value := range []string{"true", "false"} {
		expect(t, f.request("POST", "/api/workspaces/work/projects", `{"key":"NEW","name":"New","public":`+value+`}`, "", "Bearer api-secret", "", "", nil), 400, "INVALID_ARGUMENT")
	}
	var count int
	if err := f.db.QueryRow(`SELECT count(*) FROM projects WHERE key='NEW'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("created: %d %v", count, err)
	}
}

func TestProjectPublicNoop(t *testing.T) {
	f := setup(t)
	request := func(body string) *httptest.ResponseRecorder {
		return f.request("PATCH", "/api/workspaces/work/projects/AA", body, "", "Bearer api-secret", "", "", nil)
	}
	expect(t, f.request("POST", "/api/workspaces", `{"key":"work","name":"Work"}`, "", "Bearer api-secret", "", "", nil), 201, "")
	expect(t, f.request("POST", "/api/workspaces/work/projects", `{"key":"AA","name":"Original"}`, "", "Bearer api-secret", "", "", nil), 201, "")
	f.log.Reset()
	expect(t, request(`{"public":true}`), 200, `"public":true`)
	for _, text := range []string{"level=INFO", "Project 已更新", "actor=mcp:ci", "workspace_key=work", "key=AA", "public=true"} {
		if !strings.Contains(f.log.String(), text) {
			t.Fatalf("log missing %s: %s", text, f.log.String())
		}
	}
	if strings.Count(f.log.String(), "Project 已更新") != 1 {
		t.Fatal(f.log.String())
	}
	f.log.Reset()
	if _, err := f.db.Exec(`CREATE TRIGGER reject_public_update BEFORE UPDATE ON projects BEGIN SELECT RAISE(FAIL, 'unexpected UPDATE'); END`); err != nil {
		t.Fatal(err)
	}
	expect(t, request(`{"public":true}`), 200, `"public":true`)
	if f.log.Len() != 0 {
		t.Fatalf("same-value PATCH logged: %s", f.log.String())
	}
	if _, err := f.db.Exec(`DROP TRIGGER reject_public_update`); err != nil {
		t.Fatal(err)
	}
	expect(t, request(`{"public":false}`), 200, `"public":false`)
	if strings.Count(f.log.String(), "Project 已更新") != 1 || !strings.Contains(f.log.String(), "public=false") {
		t.Fatal(f.log.String())
	}
}

func TestProjectPublicAuthGuard(t *testing.T) {
	f := agentFixture(t)
	expect(t, f.request("POST", "/api/workspaces/work/issues", `{"project_key":"ABC","title":"Private issue"}`, "", "Bearer api-secret", "", "", nil), 201, "")
	expect(t, f.request("POST", "/api/workspaces/work/issues/ABC-1/comments", `{"body":"Private comment"}`, "", "Bearer api-secret", "", "", nil), 201, "")
	expect(t, f.request("POST", "/api/workspaces/work/documents", `{"project_key":"ABC","title":"Private document"}`, "", "Bearer api-secret", "", "", nil), 201, "")
	if _, err := f.db.Exec(`UPDATE projects SET public=1`); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/workspaces", "/api/workspaces/work/projects", "/api/workspaces/work/labels", "/api/workspaces/work/issues", "/api/workspaces/work/issues/ABC-1", "/api/workspaces/work/issues/ABC-1/comments", "/api/workspaces/work/issues/ABC-1/activity", "/api/workspaces/work/documents", "/api/workspaces/work/export", "/api/me", "/mcp"} {
		expect(t, f.request("GET", path, "", "", "", "", "", nil), 401, "UNAUTHENTICATED")
	}
	expect(t, f.request("PATCH", "/api/workspaces/work/projects/ABC", `{"public":false}`, "", "", "", "", nil), 401, "UNAUTHENTICATED")
	expect(t, f.request("GET", "/api/workspaces/work/documents/1", "", "", "", "", "", nil), 401, "UNAUTHENTICATED")
	expect(t, f.request("POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, "", "", "", "", nil), 401, "UNAUTHENTICATED")
}

func TestProjectAPI(t *testing.T) {
	f := setup(t)
	for _, workspace := range []string{"personal", "company"} {
		expect(t, f.request("POST", "/api/workspaces", fmt.Sprintf(`{"key":%q,"name":%q}`, workspace, workspace), "", "Bearer api-secret", "", "", nil), 201, "")
		path := "/api/workspaces/" + workspace + "/projects"
		expect(t, f.request("GET", path, "", "", "Bearer api-secret", "", "", nil), 200, `{"data":[],"next_cursor":null}`)
		for _, key := range []string{" web ", "APP"} {
			w := f.request("POST", path, fmt.Sprintf(`{"key":%q,"name":" 網站 "}`, key), "", "Bearer api-secret", "", "", nil)
			expect(t, w, 201, `"name":"網站"`)
			var result struct {
				Data map[string]any `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			d := result.Data
			if len(d) != 8 || d["public"] != false || d["id"] == "" || d["workspace_id"] == "" || d["workspace_key"] != workspace || d["key"] != strings.ToUpper(strings.TrimSpace(key)) {
				t.Fatalf("project shape: %s", w.Body.String())
			}
			if stamp, err := time.Parse("2006-01-02T15:04:05Z", d["created_at"].(string)); err != nil || stamp.IsZero() {
				t.Fatalf("timestamp: %s", w.Body.String())
			}
		}
		expect(t, f.request("POST", path, `{"key":"WEB","name":"duplicate"}`, "", "Bearer api-secret", "", "", nil), 409, "KEY_EXISTS")
		w := f.request("GET", path, "", "", "Bearer api-secret", "", "", nil)
		expect(t, w, 200, `"next_cursor":null`)
		var list struct {
			Data []map[string]any `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		if len(list.Data) != 2 || list.Data[0]["key"] != "APP" || list.Data[1]["key"] != "WEB" {
			t.Fatalf("project ordering/isolation: %s", w.Body.String())
		}
		for _, row := range list.Data {
			if row["workspace_key"] != workspace {
				t.Fatal("workspace leaked")
			}
		}
	}
	for _, workspace := range []string{"missing", "PERSONAL", "personal%20"} {
		path := "/api/workspaces/" + workspace + "/projects"
		for _, method := range []string{"GET", "POST"} {
			expect(t, f.request(method, path, `{"key":"WEB","name":"ok"}`, "", "Bearer api-secret", "", "", nil), 404, "NOT_FOUND")
		}
	}
	for _, body := range []string{
		`{}`, `null`, `[]`, `{"key":null,"name":"ok"}`, `{"key":"OK","name":null}`, `{"key":5,"name":"ok"}`, `{"key":"OK","name":5}`,
		`{"key":"OK","name":"ok","workspace":"company"}`, `{"key":"OK","name":"ok"} {}`, `{"key":"OK","name":"ok"} null`,
		`{"key":"A","name":"ok"}`, `{"key":"1A","name":"ok"}`, `{"key":"A_B","name":"ok"}`, `{"key":"ABCDEFGHIJK","name":"ok"}`, `{"key":"OK","name":" "}`, `{"key":"OK","name":"` + strings.Repeat("中", 101) + `"}`,
	} {
		for _, workspace := range []string{"personal", "missing"} {
			expect(t, f.request("POST", "/api/workspaces/"+workspace+"/projects", body, "", "Bearer api-secret", "", "", nil), 400, "INVALID_ARGUMENT")
		}
	}
	expect(t, f.request("POST", "/api/workspaces/missing/projects", strings.Repeat(" ", 1<<20)+`{}`, "", "Bearer api-secret", "", "", nil), 413, "PAYLOAD_TOO_LARGE")
	c := f.login("secret").Result().Cookies()[0]
	path := "/api/workspaces/personal/projects"
	for _, method := range []string{"GET", "POST"} {
		expect(t, f.request(method, path, `{"key":"OK","name":"ok"}`, "", "", "", "", nil), 401, "UNAUTHENTICATED")
	}
	for _, origin := range []string{"", "https://evil.test"} {
		expect(t, f.request("POST", path, `{"key":"OK","name":"ok"}`, origin, "", "", "", c), 403, "ORIGIN_REJECTED")
	}
	expect(t, f.request("POST", path, `{"key":"OK","name":"ok"}`, origin, "", "", "", c), 201, `"key":"OK"`)
	if strings.Count(f.log.String(), "Project 已建立") != 5 || !strings.Contains(f.log.String(), "actor=user") || !strings.Contains(f.log.String(), "workspace_key=personal") || !strings.Contains(f.log.String(), "actor=mcp:ci") {
		t.Fatalf("creation logs: %s", f.log.String())
	}
	var projects, activity int
	if err := f.db.QueryRow("SELECT count(*) FROM projects").Scan(&projects); err != nil || projects != 5 {
		t.Fatalf("invalid request wrote rows: %d %v", projects, err)
	}
	if err := f.db.QueryRow("SELECT count(*) FROM activity").Scan(&activity); err != nil || activity != 0 {
		t.Fatalf("activity=%d %v", activity, err)
	}
}

func TestProjectChineseAPI(t *testing.T) {
	f := setup(t)
	expect(t, f.request("POST", "/api/workspaces", `{"key":"work","name":"Work"}`, "", "Bearer api-secret", "", "", nil), 201, "")
	path := "/api/workspaces/work/projects"
	for i, tc := range []struct {
		field  string
		want   any
		status int
	}{
		{"", nil, 201}, {`,"name_zh":null`, nil, 201},
		{`,"name_zh":"  收銀台 "`, "收銀台", 201},
		{`,"name_zh":""`, nil, 400}, {`,"name_zh":"   "`, nil, 400},
		{`,"name_zh":` + fmt.Sprintf("%q", strings.Repeat("中", 101)), nil, 400},
		{`,"name_zh":` + fmt.Sprintf("%q", strings.Repeat("中", 100)), strings.Repeat("中", 100), 201},
		{`,"name_zh":5`, nil, 400},
	} {
		key := fmt.Sprintf("P%d", i)
		w := f.request("POST", path, fmt.Sprintf(`{"key":%q,"name":"original"%s}`, key, tc.field), "", "Bearer api-secret", "", "", nil)
		expect(t, w, tc.status, "")
		if tc.status == 400 {
			expect(t, w, 400, "INVALID_ARGUMENT")
			continue
		}
		var body struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if v, ok := body.Data["name_zh"]; !ok || v != tc.want {
			t.Fatalf("create: %s", w.Body.String())
		}
		var stored *string
		if err := f.db.QueryRow(`SELECT name_zh FROM projects WHERE key=?`, key).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		if (stored == nil) != (tc.want == nil) || stored != nil && *stored != tc.want {
			t.Fatalf("stored: %v", stored)
		}
	}
	w := f.request("GET", path, "", "", "Bearer api-secret", "", "", nil)
	expect(t, w, 200, "")
	var body struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data) != 4 {
		t.Fatalf("insert count: %s", w.Body.String())
	}
	for _, p := range body.Data {
		v, ok := p["name_zh"]
		if !ok || (p["key"] == "P2" && v != "收銀台") || (p["key"] == "P0" || p["key"] == "P1") && v != nil {
			t.Fatalf("list: %v", p)
		}
	}
}

func TestProjectUpdateNameAPI(t *testing.T) {
	f := setup(t)
	expect(t, f.request("POST", "/api/workspaces", `{"key":"work","name":"Work"}`, "", "Bearer api-secret", "", "", nil), 201, "")
	expect(t, f.request("POST", "/api/workspaces/work/projects", `{"key":"WEB","name":"original","name_zh":"中文"}`, "", "Bearer api-secret", "", "", nil), 201, "")
	w := f.request("PATCH", "/api/workspaces/work/projects/WEB", `{"name":" new "}`, "", "Bearer api-secret", "", "", nil)
	expect(t, w, 200, `"name":"new"`)
	expect(t, w, 200, `"name_zh":"中文"`)
	var name, zh string
	if err := f.db.QueryRow(`SELECT name,name_zh FROM projects`).Scan(&name, &zh); err != nil || name != "new" || zh != "中文" {
		t.Fatalf("stored: %q %q %v", name, zh, err)
	}
	for _, body := range []string{
		`{"name":""}`, `{"name":"　 "}`, fmt.Sprintf(`{"name":%q}`, strings.Repeat("中", 101)),
		`{"name":null}`, `{"name":1}`, `{"name":true}`, `{"name":{}}`,
		`{"name":"changed","name_zh":""}`, `{"name":" ","name_zh":"changed"}`,
		`{}`, `null`, `[]`, `{"key":null}`, `{"unknown":null}`,
	} {
		expect(t, f.request("PATCH", "/api/workspaces/work/projects/WEB", body, "", "Bearer api-secret", "", "", nil), 400, "INVALID_ARGUMENT")
		if err := f.db.QueryRow(`SELECT name,name_zh FROM projects`).Scan(&name, &zh); err != nil || name != "new" || zh != "中文" {
			t.Fatalf("invalid %s changed DB: %q %q %v", body, name, zh, err)
		}
	}
	for _, tc := range []struct {
		body, name, zh string
		cleared        bool
	}{
		{`{"name":"new"}`, "new", "中文", false},
		{`{"name_zh":null,"name":"new"}`, "new", "", true},
		{fmt.Sprintf(`{"name":%q,"name_zh":" 更新 "}`, " "+strings.Repeat("中", 100)+" "), strings.Repeat("中", 100), "更新", false},
	} {
		w := f.request("PATCH", "/api/workspaces/work/projects/WEB", tc.body, "", "Bearer api-secret", "", "", nil)
		expect(t, w, 200, "")
		var response struct {
			Data struct {
				Name   string
				NameZh *string `json:"name_zh"`
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if response.Data.Name != tc.name || (response.Data.NameZh == nil) != tc.cleared || response.Data.NameZh != nil && *response.Data.NameZh != tc.zh {
			t.Fatalf("updated values: %s", w.Body.String())
		}
		var storedZh *string
		if err := f.db.QueryRow(`SELECT name,name_zh FROM projects`).Scan(&name, &storedZh); err != nil || name != response.Data.Name || (storedZh == nil) != (response.Data.NameZh == nil) || storedZh != nil && *storedZh != *response.Data.NameZh {
			t.Fatalf("response/DB mismatch: %s %v", w.Body.String(), err)
		}
	}
}

func TestProjectUpdateChineseAPI(t *testing.T) {
	f := setup(t)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		return f.request(method, path, body, "", "Bearer api-secret", "", "", nil)
	}
	for _, ws := range []string{"work", "other"} {
		expect(t, request("POST", "/api/workspaces", fmt.Sprintf(`{"key":%q,"name":"Work"}`, ws)), 201, "")
		expect(t, request("POST", "/api/workspaces/"+ws+"/projects", `{"key":"WEB","name":"original"}`), 201, "")
	}
	expect(t, request("POST", "/api/workspaces/other/projects", `{"key":"ONLY","name":"other"}`), 201, "")
	path := "/api/workspaces/work/projects"
	patch := path + "/%20web%20"
	check := func(w *httptest.ResponseRecorder, want any) {
		t.Helper()
		expect(t, w, 200, "")
		var body struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if v, ok := body.Data["name_zh"]; !ok || v != want || body.Data["key"] != "WEB" || body.Data["name"] != "original" {
			t.Fatalf("updated project: %s", w.Body.String())
		}
		list := request("GET", path, "")
		var rows struct {
			Data []map[string]any `json:"data"`
		}
		if err := json.Unmarshal(list.Body.Bytes(), &rows); err != nil {
			t.Fatal(err)
		}
		if len(rows.Data) != 1 || rows.Data[0]["name_zh"] != want {
			t.Fatalf("list: %s", list.Body.String())
		}
	}
	f.log.Reset()
	check(request("PATCH", patch, `{"name_zh":"  收銀台 "}`), "收銀台")
	if strings.Count(f.log.String(), "Project 已更新") != 1 || !strings.Contains(f.log.String(), "actor=mcp:ci") {
		t.Fatalf("update log: %s", f.log.String())
	}
	f.log.Reset()
	check(request("PATCH", patch, `{"name_zh":" 收銀台 "}`), "收銀台")
	if f.log.Len() != 0 {
		t.Fatalf("no-op logged: %s", f.log.String())
	}
	check(request("PATCH", patch, `{"name_zh":"新名稱"}`), "新名稱")
	check(request("PATCH", patch, `{"name_zh":null}`), nil)
	f.log.Reset()
	check(request("PATCH", patch, `{"name_zh":null}`), nil)
	if f.log.Len() != 0 {
		t.Fatal("null no-op logged")
	}
	long := strings.Repeat("中", 100)
	check(request("PATCH", patch, fmt.Sprintf(`{"name_zh":%q}`, long)), long)
	f.log.Reset()
	for _, body := range []string{`{"name_zh":""}`, `{"name_zh":"   "}`, fmt.Sprintf(`{"name_zh":%q}`, long+"中"), `{"name_zh":1}`, `{"name_zh":true}`, `{"name_zh":{}}`, `{}`, `null`, `[]`, `{"key":null}`, `{"unknown":null}`} {
		expect(t, request("PATCH", patch, body), 400, "INVALID_ARGUMENT")
		check(request("PATCH", patch, fmt.Sprintf(`{"name_zh":%q}`, long)), long)
	}
	for _, missing := range []string{"missing/projects/WEB", "work/projects/MISSING", "work/projects/ONLY"} {
		expect(t, request("PATCH", "/api/workspaces/"+missing, `{"name_zh":"不應寫入"}`), 404, "NOT_FOUND")
	}
	if f.log.Len() != 0 {
		t.Fatalf("failed/no-op requests logged: %s", f.log.String())
	}
	other := request("GET", "/api/workspaces/other/projects", "")
	if strings.Contains(other.Body.String(), "不應寫入") || strings.Count(other.Body.String(), `"name_zh":null`) != 2 {
		t.Fatalf("workspace isolation: %s", other.Body.String())
	}
	expect(t, f.request("PATCH", patch, `{"name_zh":null}`, "", "", "", "", nil), 401, "UNAUTHENTICATED")
}

func TestProjectUpdateKeyAPI(t *testing.T) {
	f := setup(t)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		return f.request(method, path, body, "", "Bearer api-secret", "", "", nil)
	}
	for _, ws := range []string{"work", "other"} {
		expect(t, request("POST", "/api/workspaces", fmt.Sprintf(`{"key":%q,"name":"Work"}`, ws)), 201, "")
		expect(t, request("POST", "/api/workspaces/"+ws+"/projects", `{"key":"AA","name":"Original"}`), 201, "")
	}
	path := "/api/workspaces/work/projects"
	expect(t, request("POST", "/api/workspaces/work/issues", `{"project_key":"AA","title":"Issue"}`), 201, "")
	expect(t, request("PATCH", path+"/AA", `{"key":" cc ","name":" New ","name_zh":" 新 "}`), 200, `"key":"CC"`)
	for _, key := range []string{"aa", "CC"} {
		expect(t, request("GET", "/api/workspaces/work/issues/"+key+"-1", ""), 200, `"identifier":"CC-1"`)
	}
	expect(t, request("PATCH", path+"/AA", `{"name":"via alias"}`), 200, `"key":"CC"`)
	expect(t, request("POST", path, `{"key":"AA","name":"reuse"}`), 409, "KEY_EXISTS")
	expect(t, request("POST", path, `{"key":"BB","name":"Other"}`), 201, "")
	expect(t, request("PATCH", path+"/BB", `{"key":"DD"}`), 200, `"key":"DD"`)
	for _, key := range []string{"BB", "DD"} {
		expect(t, request("PATCH", path+"/AA", fmt.Sprintf(`{"key":%q,"name":"conflict"}`, key)), 409, "KEY_EXISTS")
	}
	for _, body := range []string{
		`{"key":null}`, `{"key":1}`, `{"key":true}`, `{"key":{}}`, `{"key":[]}`,
		`{"key":""}`, `{"key":"A"}`, `{"key":"1A"}`, `{"key":"A_B"}`, `{"key":"ABCDEFGHIJK"}`,
		`{"key":"EE","name":" "}`, `{"key":"EE","name_zh":" "}`,
	} {
		expect(t, request("PATCH", path+"/AA", body), 400, "INVALID_ARGUMENT")
	}
	var key, name, zh string
	if err := f.db.QueryRow(`SELECT key,name,name_zh FROM projects WHERE workspace_id=(SELECT id FROM workspaces WHERE key='work') AND key='CC'`).Scan(&key, &name, &zh); err != nil || name != "via alias" || zh != "新" {
		t.Fatalf("failed requests changed project: %q %q %q %v", key, name, zh, err)
	}
	var count int
	if err := f.db.QueryRow(`SELECT count(*) FROM project_key_aliases`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("failed requests changed aliases: %d %v", count, err)
	}
	// Both another workspace's alias and its current key remain available.
	expect(t, request("PATCH", "/api/workspaces/other/projects/AA", `{"key":"BB"}`), 200, `"key":"BB"`)
	expect(t, request("POST", "/api/workspaces/other/projects", `{"key":"CC","name":"allowed"}`), 201, "")
	expect(t, request("PATCH", path+"/AA", `{"key":"AA"}`), 200, `"key":"AA"`)
	expect(t, request("PATCH", path+"/CC", `{"key":" aa "}`), 200, `"key":"AA"`)
	expect(t, request("PATCH", path+"/MISSING", `{"key":"FF"}`), 404, "NOT_FOUND")
}

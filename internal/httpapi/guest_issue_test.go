package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"testing"
)

func guestDetail(t *testing.T, f *fixture, ref string) map[string]any {
	t.Helper()
	w := guestGet(t, f, "/api/workspaces/work/issues/"+ref)
	expect(t, w, 200, "")
	var body struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Data
}

func TestGuestIssueDeniedRoutes(t *testing.T) {
	f := guestFixture(t)
	var before int
	if err := f.db.QueryRow(`SELECT total_changes()`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "/comments"} {
		path := "/api/workspaces/work/issues/12" + suffix
		for _, method := range []string{"HEAD", "OPTIONS", "PATCH", "POST"} {
			w := f.request(method, path, `{"version":1,"title":"changed","body":"changed"}`, "", "", "", "", nil)
			expect(t, w, 401, "UNAUTHENTICATED")
			if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Read-Only") != "true" {
				t.Fatal(w.Header())
			}
		}
		expect(t, guestGet(t, f, path+"/"), 401, "UNAUTHENTICATED")
	}
	var after int
	if err := f.db.QueryRow(`SELECT total_changes()`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatal("拒絕路由修改了資料庫", before, after)
	}
}

func TestGuestIssueRowScope(t *testing.T) {
	f := guestFixture(t)
	for _, ref := range []string{"10", "PRIVATE-1", "OLDPRIVATE-1", "11", "ABC-1", "OLDPUBLIC-1", "999", "garbage"} {
		for _, suffix := range []string{"", "/comments"} {
			expect(t, guestGet(t, f, "/api/workspaces/work/issues/"+ref+suffix), 401, "UNAUTHENTICATED")
		}
	}
}

func TestGuestIssueParentScope(t *testing.T) {
	f := guestFixture(t)
	for _, ref := range []string{"12", "13"} {
		if guestDetail(t, f, ref)["parent_id"] != nil {
			t.Fatal("不可見父票洩漏", ref)
		}
	}
	if guestDetail(t, f, "14")["parent_id"] != "12" {
		t.Fatal("可見父票遺失")
	}
}

func TestGuestIssueRead(t *testing.T) {
	f := guestFixture(t)
	for n := 1; n <= 53; n++ {
		if _, err := f.db.Exec(`INSERT INTO comments(issue_id,author,body) VALUES (12,'stored author',?)`, fmt.Sprintf("comment %02d", n)); err != nil {
			t.Fatal(err)
		}
	}
	d := guestDetail(t, f, "ABC-2")
	for _, ref := range []string{"abc-2", "12", "OLDPUBLIC-2"} {
		if !reflect.DeepEqual(d, guestDetail(t, f, ref)) {
			t.Fatal("識別碼結果不同", ref)
		}
	}
	for _, key := range []string{"estimate_hours", "actual_hours", "tokens_claude", "tokens_codex", "tokens_agy", "parent_id"} {
		if d[key] != nil {
			t.Fatal(key, d[key])
		}
	}
	if d["title"] != "needle 中文 alpha" || d["description"] != "needle 中文 body" || d["status"] != "todo" || d["priority"] != float64(1) || d["started_on"] != "2026-12-01" || d["completed_on"] != "2026-12-02" || len(d["labels"].([]any)) != 1 {
		t.Fatal(d)
	}
	full := f.request("GET", "/api/workspaces/work/issues/12", "", "", "Bearer api-secret", "", "", nil)
	var authenticated struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(full.Body.Bytes(), &authenticated); err != nil {
		t.Fatal(err)
	}
	if len(d) != len(authenticated.Data) {
		t.Fatal("欄位集合不同")
	}
	for key := range authenticated.Data {
		if _, ok := d[key]; !ok {
			t.Fatal(key)
		}
	}
	if authenticated.Data["parent_id"] != "10" || authenticated.Data["tokens_codex"] != float64(20) || authenticated.Data["estimate_hours"] != float64(3) {
		t.Fatal(authenticated.Data)
	}
	comments := d["comments"].([]any)
	if len(comments) != 50 || comments[0].(map[string]any)["author"] != "stored author" {
		t.Fatal(comments)
	}
	for _, fromDetail := range []bool{false, true} {
		seen := []string{}
		cursor := any(nil)
		if fromDetail {
			for _, c := range comments {
				seen = append(seen, c.(map[string]any)["body"].(string))
			}
			cursor = d["comments_next_cursor"]
		}
		for {
			path := "/api/workspaces/work/issues/12/comments?limit=2"
			if cursor != nil {
				path += "&cursor=" + url.QueryEscape(cursor.(string))
			}
			rows, next := guestRows(t, guestGet(t, f, path))
			for _, row := range rows {
				seen = append(seen, row["body"].(string))
			}
			cursor = next
			if cursor == nil {
				break
			}
		}
		if len(seen) != 53 {
			t.Fatal(len(seen))
		}
		for n, body := range seen {
			if body != fmt.Sprintf("comment %02d", n+1) {
				t.Fatal(seen)
			}
		}
	}
}

// 共用跨專案關聯與隱藏資料，讓各項可見性測試獨立執行。
func guestIssueFixture(t *testing.T) *fixture {
	t.Helper()
	f := guestFixture(t)
	for _, sql := range []string{
		`INSERT INTO projects(id,workspace_id,key,name,public) VALUES (92,1,'SECOND','Second',1)`,
		`INSERT INTO issues(id,project_id,seq,title,parent_id) VALUES (20,92,1,'cross public',12),(21,90,1,'SECRET_OTHER',NULL)`,
		`UPDATE issues SET parent_id=12 WHERE id IN (10,11)`,
		`INSERT INTO comments(issue_id,author,body) VALUES (10,'SECRET_AUTHOR','SECRET_COMMENT'),(11,'SECRET_ARCHIVED_AUTHOR','SECRET_ARCHIVED_COMMENT')`,
		`INSERT INTO issue_relations(issue_id,related_issue_id,type) VALUES (12,10,'blocks'),(12,11,'blocks'),(12,20,'blocks'),(10,12,'blocks'),(11,12,'blocks'),(20,12,'blocks'),(12,10,'relates'),(11,12,'relates'),(12,14,'relates'),(20,12,'relates')`,
	} {
		if _, err := f.db.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func TestGuestIssueRelationsAndParents(t *testing.T) {
	f := guestIssueFixture(t)
	d := guestDetail(t, f, "12")
	for _, key := range []string{"children", "blocks", "blocked_by", "relates"} {
		want := []string{"20"}
		if key == "children" || key == "relates" {
			want = []string{"14", "20"}
		}
		ids := []string{}
		for _, row := range d[key].([]any) {
			ids = append(ids, row.(map[string]any)["id"].(string))
		}
		if !reflect.DeepEqual(ids, want) {
			t.Fatal(key, ids)
		}
	}
	if guestDetail(t, f, "14")["parent_id"] != "12" || guestDetail(t, f, "20")["parent_id"] != "12" || guestDetail(t, f, "13")["parent_id"] != nil {
		t.Fatal("父票範圍錯誤")
	}
}

func TestGuestIssueUnavailable(t *testing.T) {
	f := guestIssueFixture(t)
	base := guestGet(t, f, "/api/workspaces/work/issues/999")
	expect(t, base, 401, "UNAUTHENTICATED")
	for _, ref := range []string{"10", "PRIVATE-1", "oldprivate-1", "11", "ABC-1", "OLDPUBLIC-1", "21", "SECRET-1", "999", "ABC-999", "garbage", "0", "ABC-0"} {
		for _, suffix := range []string{"", "/comments", "/comments?cursor=bad"} {
			w := guestGet(t, f, "/api/workspaces/work/issues/"+ref+suffix)
			if w.Code != base.Code || w.Body.String() != base.Body.String() || !reflect.DeepEqual(w.Header(), base.Header()) {
				t.Fatal(ref, suffix, w.Code, w.Body.String())
			}
		}
		expect(t, guestGet(t, f, "/api/workspaces/work/issues/"+ref+"/comments?limit=0"), 400, "INVALID_ARGUMENT")
	}
	for _, workspace := range []string{"hidden", "missing"} {
		for _, suffix := range []string{"", "/comments"} {
			w := guestGet(t, f, "/api/workspaces/"+workspace+"/issues/21"+suffix)
			if w.Code != base.Code || w.Body.String() != base.Body.String() || !reflect.DeepEqual(w.Header(), base.Header()) {
				t.Fatal(workspace, w.Body.String())
			}
		}
	}
}

func TestGuestIssueAuthenticatedCompatibility(t *testing.T) {
	f := guestIssueFixture(t)
	cookie := f.login("secret").Result().Cookies()[0]
	for _, ref := range []string{"12", "10", "11", "999", "garbage"} {
		for _, suffix := range []string{"", "/comments"} {
			path := "/api/workspaces/work/issues/" + ref + suffix
			a := f.request("GET", path, "", "", "Bearer api-secret", "", "", nil)
			b := f.request("GET", path, "", "", "", "", "", cookie)
			want := 200
			if ref == "999" || ref == "garbage" {
				want = 404
			}
			expect(t, a, want, "")
			if a.Code != b.Code || a.Body.String() != b.Body.String() || !reflect.DeepEqual(a.Header(), b.Header()) {
				t.Fatal(path)
			}
			if a.Header().Get("X-Read-Only") != "" {
				t.Fatal(a.Header())
			}
			if ref == "12" && suffix == "" {
				var full struct {
					Data map[string]any `json:"data"`
				}
				if err := json.Unmarshal(a.Body.Bytes(), &full); err != nil {
					t.Fatal(err)
				}
				for _, key := range []string{"blocks", "blocked_by"} {
					if len(full.Data[key].([]any)) != 3 {
						t.Fatal(full.Data)
					}
				}
				if len(full.Data["children"].([]any)) != 4 || len(full.Data["relates"].([]any)) != 4 || full.Data["parent_id"] != "10" {
					t.Fatal(full.Data)
				}
			}
		}
	}
}

func TestGuestIssueVisibilityChanges(t *testing.T) {
	f := guestIssueFixture(t)
	if _, err := f.db.Exec(`UPDATE issues SET archived_at='2026-12-01' WHERE id=20`); err != nil {
		t.Fatal(err)
	}
	d := guestDetail(t, f, "12")
	if len(d["blocks"].([]any)) != 0 || len(d["blocked_by"].([]any)) != 0 || len(d["children"].([]any)) != 1 || len(d["relates"].([]any)) != 1 {
		t.Fatal(d)
	}
	if _, err := f.db.Exec(`UPDATE issues SET archived_at=NULL WHERE id=20`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`UPDATE projects SET public=0 WHERE id=92`); err != nil {
		t.Fatal(err)
	}
	d = guestDetail(t, f, "12")
	if len(d["blocks"].([]any)) != 0 || len(d["blocked_by"].([]any)) != 0 || len(d["children"].([]any)) != 1 || len(d["relates"].([]any)) != 1 {
		t.Fatal(d)
	}
	if _, err := f.db.Exec(`UPDATE issues SET archived_at='2026-12-01' WHERE id=12`); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "/comments"} {
		expect(t, guestGet(t, f, "/api/workspaces/work/issues/12"+suffix), 401, "UNAUTHENTICATED")
	}
	if _, err := f.db.Exec(`UPDATE issues SET archived_at=NULL WHERE id=12`); err != nil {
		t.Fatal(err)
	}
	guestDetail(t, f, "12")
	if _, err := f.db.Exec(`UPDATE projects SET public=0 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "/comments"} {
		expect(t, guestGet(t, f, "/api/workspaces/work/issues/12"+suffix), 401, "UNAUTHENTICATED")
	}
}

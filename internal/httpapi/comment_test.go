package httpapi_test

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func commentSetup(t *testing.T) *fixture {
	t.Helper()
	f := issueSetup(t)
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"old"}`), 201, "")
	return f
}

func TestCommentValidation(t *testing.T) {
	f := commentSetup(t)
	before := updateSnapshot(t, f)
	bodies := []string{`{}`, `null`, `[]`, `{"body":null}`, `{"body":1}`, `{"body":"  "}`, `{"body":"` + strings.Repeat("中", 6667) + `"}`, `{"body":"ok"} {}`, "{\"body\":\"" + string([]byte{0xff}) + "\"}"}
	for _, key := range []string{"author", "actor", "issue_id", "created_at", "version"} {
		bodies = append(bodies, fmt.Sprintf(`{"body":"ok",%q:"forged"}`, key))
	}
	for _, body := range bodies {
		expect(t, issueCall(f, "POST", "personal", "/1/comments", body), 400, "INVALID_ARGUMENT")
		if updateSnapshot(t, f) != before {
			t.Fatal("rejection wrote issue/activity")
		}
		var n int
		if err := f.db.QueryRow(`SELECT count(*) FROM comments`).Scan(&n); err != nil || n != 0 {
			t.Fatalf("comments=%d %v", n, err)
		}
	}
	expect(t, issueCall(f, "POST", "personal", "/1/comments", `{"body":"`+strings.Repeat("x", 1<<20)+`"}`), 413, "PAYLOAD_TOO_LARGE")
	expect(t, issueCall(f, "POST", "personal", "/1/comments", `{"body":"  `+strings.Repeat("中", 6666)+`xx  "}`), 201, "")
}

func TestCommentAuthorGuard(t *testing.T) {
	f := commentSetup(t)
	expect(t, issueCall(f, "POST", "personal", "/1/comments", `{"body":"ok","author":"forged"}`), 400, "INVALID_ARGUMENT")
	var n int
	if err := f.db.QueryRow(`SELECT count(*) FROM comments`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("comments=%d %v", n, err)
	}
}

func TestCommentPages(t *testing.T) {
	f := commentSetup(t)
	data, next := commentPage(t, f, "/1/comments")
	if len(data) != 0 || next != nil {
		t.Fatal("empty page")
	}
	if _, err := f.db.Exec(`DELETE FROM activity`); err != nil {
		t.Fatal(err)
	}
	data, next = commentPage(t, f, "/1/activity")
	if len(data) != 0 || next != nil {
		t.Fatal("empty activity")
	}
	for n := 0; n < 53; n++ {
		expect(t, issueCall(f, "POST", "personal", "/1/comments", `{"body":"ok"}`), 201, "")
	}
	for _, kind := range []string{"comments", "activity"} {
		data, next = commentPage(t, f, "/1/"+kind)
		if len(data) != 50 || next == nil {
			t.Fatalf("default=%d %v", len(data), next)
		}
		suffix := "/1/" + kind + "?limit=7"
		count := 0
		var last int
		for {
			data, next = commentPage(t, f, suffix)
			for _, d := range data {
				id, err := strconv.Atoi(d["id"].(string))
				if err != nil || id <= last || d["issue_id"] != "1" {
					t.Fatalf("order=%v", d)
				}
				last = id
				count++
			}
			if next == nil {
				break
			}
			suffix = "/1/" + kind + "?limit=7&cursor=" + url.QueryEscape(*next)
		}
		if count != 53 {
			t.Fatalf("count=%d", count)
		}
		for _, q := range []string{"limit=0", "limit=101", "limit=1.5", "limit=x", "limit=", "limit=1&limit=2", "cursor=a&cursor=b", "unknown=x"} {
			expect(t, issueCall(f, "GET", "personal", "/1/"+kind+"?"+q, ""), 400, "INVALID_ARGUMENT")
		}
	}
}

func TestCommentCursorGuard(t *testing.T) {
	f := commentSetup(t)
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"second"}`), 201, "")
	expect(t, issueCall(f, "POST", "company", "", `{"project_key":"WEB","title":"foreign"}`), 201, "")
	for _, wsref := range []struct{ ws, ref string }{{"personal", "1"}, {"personal", "2"}, {"company", "3"}} {
		for n := 0; n < 2; n++ {
			expect(t, issueCall(f, "POST", wsref.ws, "/"+wsref.ref+"/comments", `{"body":"ok"}`), 201, "")
		}
	}
	_, comments := commentPage(t, f, "/1/comments?limit=1")
	_, activity := commentPage(t, f, "/1/activity?limit=1")
	if comments == nil || activity == nil {
		t.Fatal("missing cursor")
	}
	for _, tc := range []struct{ ws, ref, kind, cursor string }{
		{"personal", "2", "comments", *comments}, {"company", "3", "comments", *comments}, {"personal", "1", "activity", *comments},
		{"personal", "2", "activity", *activity}, {"company", "3", "activity", *activity}, {"personal", "1", "comments", *activity},
	} {
		expect(t, issueCall(f, "GET", tc.ws, "/"+tc.ref+"/"+tc.kind+"?cursor="+url.QueryEscape(tc.cursor), ""), 400, "INVALID_CURSOR")
	}
	issues := page(t, f, "personal", "?limit=1")
	if issues.Next == nil {
		t.Fatal("missing issues cursor")
	}
	for _, kind := range []string{"comments", "activity"} {
		for _, cursor := range []string{"", "%%%", base64.RawURLEncoding.EncodeToString([]byte("bad")), *issues.Next} {
			expect(t, issueCall(f, "GET", "personal", "/1/"+kind+"?cursor="+url.QueryEscape(cursor), ""), 400, "INVALID_CURSOR")
		}
		valid := *comments
		if kind == "activity" {
			valid = *activity
		}
		raw, _ := base64.RawURLEncoding.DecodeString(valid)
		var c map[string]any
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"v", "id"} {
			saved := c[key]
			c[key] = 0
			b, _ := json.Marshal(c)
			expect(t, issueCall(f, "GET", "personal", "/1/"+kind+"?cursor="+base64.RawURLEncoding.EncodeToString(b), ""), 400, "INVALID_CURSOR")
			c[key] = saved
		}
	}
}

func TestCommentScope(t *testing.T) {
	f := commentSetup(t)
	for n := 0; n < 2; n++ {
		expect(t, issueCall(f, "POST", "company", "", `{"project_key":"WEB","title":"foreign"}`), 201, "")
	}
	expect(t, issueCall(f, "POST", "company", "/3/comments", `{"body":"secret"}`), 201, "")
	before := updateSnapshot(t, f)
	for _, ref := range []string{"2", "3", "WEB-2", "web-2", "0", "01", "WEB-0", "missing", "999"} {
		for _, kind := range []string{"comments", "activity"} {
			expect(t, issueCall(f, "GET", "personal", "/"+ref+"/"+kind, ""), 404, "NOT_FOUND")
		}
		expect(t, issueCall(f, "POST", "personal", "/"+ref+"/comments", `{"body":"forbidden"}`), 404, "NOT_FOUND")
	}
	if before != updateSnapshot(t, f) {
		t.Fatal("scope wrote issue/activity")
	}
	var n int
	if err := f.db.QueryRow(`SELECT count(*) FROM comments`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("comments=%d %v", n, err)
	}
}

func TestCommentRollback(t *testing.T) {
	f := commentSetup(t)
	if _, err := f.db.Exec(`UPDATE issues SET updated_at='2000-01-01 00:00:00'; CREATE TRIGGER fail_comment_activity BEFORE INSERT ON activity BEGIN SELECT RAISE(ABORT,'test failure'); END`); err != nil {
		t.Fatal(err)
	}
	before := updateSnapshot(t, f)
	expect(t, issueCall(f, "POST", "personal", "/1/comments", `{"body":"rollback"}`), 500, "INTERNAL_ERROR")
	if before != updateSnapshot(t, f) {
		t.Fatal("rollback changed issue/activity")
	}
	var n int
	if err := f.db.QueryRow(`SELECT count(*) FROM comments`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("comments=%d %v", n, err)
	}
}

func TestCommentDetail(t *testing.T) {
	f := issueSetup(t)
	body := `{"project_key":"WEB","title":"old","request_id":"detail"}`
	for n := 0; n < 2; n++ {
		w := issueCall(f, "POST", "personal", "", body)
		want := 201
		if n == 1 {
			want = 200
		}
		expect(t, w, want, "")
		d := issueData(t, w)
		comments, ok := d["comments"].([]any)
		if !ok || len(comments) != 0 {
			t.Fatalf("create comments=%v", d)
		}
		if v, ok := d["comments_next_cursor"]; !ok || v != nil {
			t.Fatalf("create cursor=%v", d)
		}
	}
	for _, n := range []int{0, 1, 50, 51} {
		if _, err := f.db.Exec(`DELETE FROM comments`); err != nil {
			t.Fatal(err)
		}
		for k := 0; k < n; k++ {
			if _, err := f.db.Exec(`INSERT INTO comments(issue_id,author,body) VALUES (1,'user','seed')`); err != nil {
				t.Fatal(err)
			}
		}
		for _, method := range []string{"GET", "PATCH"} {
			request := ""
			if method == "PATCH" {
				request = `{"version":1}`
			}
			w := issueCall(f, method, "personal", "/1", request)
			expect(t, w, 200, "")
			d := issueData(t, w)
			comments, ok := d["comments"].([]any)
			want := n
			if want > 50 {
				want = 50
			}
			if !ok || len(comments) != want {
				t.Fatalf("%s comments=%v", method, d)
			}
			v, ok := d["comments_next_cursor"]
			if !ok {
				t.Fatal("missing cursor")
			}
			if n <= 50 {
				if v != nil {
					t.Fatal("unexpected cursor")
				}
			} else {
				data, next := commentPage(t, f, "/1/comments?cursor="+url.QueryEscape(v.(string)))
				if len(data) != 1 || next != nil {
					t.Fatal("continuation")
				}
				last, _ := strconv.Atoi(comments[49].(map[string]any)["id"].(string))
				id, _ := strconv.Atoi(data[0]["id"].(string))
				if id <= last {
					t.Fatal("cursor repeats rows")
				}
			}
		}
	}
	p := page(t, f, "personal", "")
	for _, key := range []string{"comments", "comments_next_cursor"} {
		if _, ok := p.Data[0][key]; ok {
			t.Fatal("list gained detail key")
		}
	}
	// A real update must also read the page on the transaction connection.
	expect(t, issueCall(f, "PATCH", "personal", "/1", `{"version":1,"title":"changed"}`), 200, `"comments_next_cursor":"`)
}

func TestActivityValues(t *testing.T) {
	f := commentSetup(t)
	if _, err := f.db.Exec(`INSERT INTO labels(id,workspace_id,name) VALUES (3,1,'a'),(10,1,'b')`); err != nil {
		t.Fatal(err)
	}
	expect(t, issueCall(f, "PATCH", "personal", "/1", `{"version":1,"title":"new","label_ids":["10","3"]}`), 200, "")
	c := issueData(t, issueCall(f, "POST", "personal", "/1/comments", `{"body":"ok"}`))
	data, next := commentPage(t, f, "/1/activity")
	if next != nil || len(data) != 4 {
		t.Fatalf("activity=%v %v", data, next)
	}
	for _, d := range data {
		if d["actor"] != "mcp:ci" {
			t.Fatalf("actor=%v", d)
		}
		if _, err := time.Parse(time.RFC3339, d["created_at"].(string)); err != nil {
			t.Fatal(err)
		}
		switch d["field"] {
		case "created":
			if d["old_value"] != nil || d["new_value"] != "WEB-1" {
				t.Fatal(d)
			}
		case "title":
			if d["old_value"] != "old" || d["new_value"] != "new" {
				t.Fatal(d)
			}
		case "labels":
			b, _ := json.Marshal(d["new_value"])
			if string(b) != `["3","10"]` {
				t.Fatal(d)
			}
		case "comment_added":
			if d["old_value"] != nil || d["new_value"] != c["id"] {
				t.Fatal(d)
			}
		default:
			t.Fatal(d)
		}
	}
}

func TestCommentAuth(t *testing.T) {
	f := commentSetup(t)
	for _, tc := range []struct{ method, kind string }{{"POST", "comments"}, {"GET", "comments"}, {"GET", "activity"}} {
		expect(t, f.request(tc.method, "/api/workspaces/personal/issues/1/"+tc.kind, `{"body":"ok"}`, origin, "", "", "", nil), 401, "UNAUTHENTICATED")
	}
}

func TestCommentOrigin(t *testing.T) {
	f := commentSetup(t)
	before := updateSnapshot(t, f)
	cookie := f.login("secret").Result().Cookies()[0]
	for _, o := range []string{"https://evil.test", ""} {
		expect(t, f.request("POST", "/api/workspaces/personal/issues/1/comments", `{"body":"ok"}`, o, "", "", "", cookie), 403, "ORIGIN_REJECTED")
	}
	if before != updateSnapshot(t, f) {
		t.Fatal("origin rejection wrote issue/activity")
	}
	var n int
	if err := f.db.QueryRow(`SELECT count(*) FROM comments`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("comments=%d %v", n, err)
	}
}

func TestCommentArchived(t *testing.T) {
	f := commentSetup(t)
	expect(t, issueCall(f, "PATCH", "personal", "/1", `{"version":1,"archived":true}`), 200, "")
	expect(t, issueCall(f, "POST", "personal", "/1/comments", `{"body":"still allowed"}`), 201, "")
	data, _ := commentPage(t, f, "/1/comments")
	if len(data) != 1 {
		t.Fatal("archived comments")
	}
}

func TestCommentCreate(t *testing.T) {
	f := commentSetup(t)
	if _, err := f.db.Exec(`UPDATE issues SET updated_at='2000-01-01 00:00:00'`); err != nil {
		t.Fatal(err)
	}
	cookie := f.login("secret").Result().Cookies()[0]
	for n, actor := range []string{"mcp:ci", "user"} {
		var w *httptest.ResponseRecorder
		if n == 1 {
			w = f.request("POST", "/api/workspaces/personal/issues/1/comments", `{"body":"  hello 世界  "}`, origin, "", "", "", cookie)
		} else {
			w = issueCall(f, "POST", "personal", "/WEB-1/comments", `{"body":"  hello 世界  "}`)
		}
		expect(t, w, 201, "")
		d := issueData(t, w)
		if d["issue_id"] != "1" || d["author"] != actor || d["body"] != "hello 世界" {
			t.Fatalf("comment=%v", d)
		}
		if _, err := time.Parse(time.RFC3339, d["created_at"].(string)); err != nil {
			t.Fatal(err)
		}
		var a, newValue string
		var oldValue sql.NullString
		if err := f.db.QueryRow(`SELECT actor,old_value,new_value FROM activity WHERE field='comment_added' AND new_value=?`, `"`+d["id"].(string)+`"`).Scan(&a, &oldValue, &newValue); err != nil || oldValue.Valid || a != actor {
			t.Fatalf("activity=%s %v %s %v", a, oldValue, newValue, err)
		}
	}
	var count int
	if err := f.db.QueryRow(`SELECT count(*) FROM activity WHERE field='comment_added'`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("activity count=%d %v", count, err)
	}
	var version int
	var updated string
	if err := f.db.QueryRow(`SELECT version,updated_at FROM issues WHERE id=1`).Scan(&version, &updated); err != nil || version != 1 || updated == "2000-01-01 00:00:00" {
		t.Fatalf("issue=%d %s %v", version, updated, err)
	}
	expect(t, issueCall(f, "PATCH", "personal", "/1", `{"version":1,"title":"new"}`), 200, "")
}

func commentPage(t *testing.T, f *fixture, suffix string) ([]map[string]any, *string) {
	t.Helper()
	w := issueCall(f, "GET", "personal", suffix, "")
	expect(t, w, 200, "")
	var p struct {
		Data []map[string]any
		Next *string `json:"next_cursor"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if p.Data == nil {
		t.Fatal("data must be []")
	}
	return p.Data, p.Next
}

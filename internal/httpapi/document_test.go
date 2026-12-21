package httpapi_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

func documentCall(f *fixture, method, ws, suffix, body string) *httptest.ResponseRecorder {
	return f.request(method, "/api/workspaces/"+ws+"/documents"+suffix, body, "", "Bearer api-secret", "", "", nil)
}

func TestDocumentUpdateFields(t *testing.T) {
	f := issueSetup(t)
	expect(t, documentCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"oldterm","body":"oldbody"}`), 201, "")
	w := documentCall(f, "PATCH", "personal", "/1", `{"version":1,"title":" newterm ","body":"newbody"}`)
	expect(t, w, 200, "")
	d := issueData(t, w)
	if d["title"] != "newterm" || d["body"] != "newbody" || d["version"] != float64(2) {
		t.Fatalf("document=%v", d)
	}
	if !reflect.DeepEqual(d, issueData(t, documentCall(f, "GET", "personal", "/1", ""))) {
		t.Fatal("GET differs from PATCH")
	}
	var version int
	var title, body, actor string
	if err := f.db.QueryRow(`SELECT version,title,body,actor FROM document_revisions WHERE document_id=1`).Scan(&version, &title, &body, &actor); err != nil || version != 1 || title != "oldterm" || body != "oldbody" || actor != "mcp:ci" {
		t.Fatalf("revision=%d %s %s %s %v", version, title, body, actor, err)
	}
	cookie := f.login("secret").Result().Cookies()[0]
	w = f.request("PATCH", "/api/workspaces/personal/documents/1", `{"version":2,"body":"thirdbody"}`, origin, "", "", "", cookie)
	expect(t, w, 200, `"version":3`)
	if issueData(t, w)["updated_at"].(string) < d["updated_at"].(string) {
		t.Fatal("updated_at moved backwards")
	}
	if err := f.db.QueryRow(`SELECT version,title,body,actor FROM document_revisions WHERE document_id=1 AND version=2`).Scan(&version, &title, &body, &actor); err != nil || title != "newterm" || body != "newbody" || actor != "user" {
		t.Fatalf("second revision=%d %s %s %s %v", version, title, body, actor, err)
	}
	var count int
	if err := f.db.QueryRow(`SELECT count(*) FROM document_revisions`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("revisions=%d %v", count, err)
	}
	for term, want := range map[string]int{"oldterm": 0, "oldbody": 0, "newbody": 0, "newterm": 1, "thirdbody": 1} {
		if err := f.db.QueryRow(`SELECT count(*) FROM documents_fts WHERE documents_fts MATCH ?`, term).Scan(&count); err != nil || count != want {
			t.Fatalf("FTS %s=%d %v", term, count, err)
		}
	}
}

func documentSnapshot(t *testing.T, f *fixture) string {
	t.Helper()
	var all []any
	for _, table := range []string{"documents", "document_revisions", "documents_fts"} {
		rows, err := f.db.Query("SELECT * FROM " + table + " ORDER BY 1")
		if err != nil {
			t.Fatal(err)
		}
		cols, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			values := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for n := range values {
				ptrs[n] = &values[n]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			all = append(all, values)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
	}
	b, err := json.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDocumentUpdateArchiveAndVersion(t *testing.T) {
	f := issueSetup(t)
	expect(t, documentCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"old","body":"body"}`), 201, "")
	for _, payload := range []string{`{"version":1}`, `{"version":1,"title":" old ","body":"body"}`} {
		before := documentSnapshot(t, f)
		expect(t, documentCall(f, "PATCH", "personal", "/1", payload), 200, `"version":1`)
		if documentSnapshot(t, f) != before {
			t.Fatal("no-op changed data")
		}
	}
	for n, archived := range []bool{true, false} {
		v := n + 1
		payload := fmt.Sprintf(`{"version":%d,"archived":%t}`, v, archived)
		w := documentCall(f, "PATCH", "personal", "/1", payload)
		expect(t, w, 200, fmt.Sprintf(`"version":%d`, v+1))
		d := issueData(t, w)
		if archived {
			if _, err := time.Parse(time.RFC3339, d["archived_at"].(string)); err != nil {
				t.Fatal(err)
			}
		} else if d["archived_at"] != nil {
			t.Fatal("not restored")
		}
		want := 1
		if archived {
			want = 0
		}
		if len(documentPage(t, f, "personal", "").Data) != want || len(documentPage(t, f, "personal", "?include_archived=true").Data) != 1 {
			t.Fatal("archive list visibility")
		}
		expect(t, documentCall(f, "GET", "personal", "/1", ""), 200, "")
		before := documentSnapshot(t, f)
		expect(t, documentCall(f, "PATCH", "personal", "/1", fmt.Sprintf(`{"version":%d,"archived":%t}`, v+1, archived)), 200, "")
		if documentSnapshot(t, f) != before {
			t.Fatal("repeated archive changed data")
		}
		expect(t, documentCall(f, "PATCH", "personal", "/1", payload), 409, `VERSION_CONFLICT`)
		expect(t, documentCall(f, "PATCH", "personal", "/1", fmt.Sprintf(`{"version":%d}`, v)), 409, fmt.Sprintf(`"current_version":%d`, v+1))
		if documentSnapshot(t, f) != before {
			t.Fatal("conflict changed data")
		}
		var count int
		if err := f.db.QueryRow(`SELECT count(*) FROM document_revisions WHERE title='old' AND body='body' AND actor='mcp:ci'`).Scan(&count); err != nil || count != v {
			t.Fatalf("archive revisions=%d %v", count, err)
		}
	}
	expect(t, documentCall(f, "PATCH", "personal", "/1", `{"version":3,"archived":true}`), 200, "")
	expect(t, documentCall(f, "PATCH", "personal", "/1", `{"version":4,"title":"edited while archived"}`), 200, `"version":5`)
}

func TestDocumentUpdateValidationScopeRollback(t *testing.T) {
	f := issueSetup(t)
	for _, ws := range []string{"personal", "company"} {
		expect(t, documentCall(f, "POST", ws, "", `{"project_key":"WEB","title":"old"}`), 201, "")
	}
	before := documentSnapshot(t, f)
	bodies := []string{`{}`, `null`, `[]`, `{"version":0}`, `{"version":-1}`, `{"version":1.5}`, `{"version":"1"}`}
	for _, field := range []string{"version", "title", "body", "archived"} {
		bodies = append(bodies, fmt.Sprintf(`{"version":1,%q:null}`, field))
	}
	for _, extra := range []string{`"title":" "`, `"title":1`, `"body":false`, `"archived":"true"`, `"title":"` + strings.Repeat("中", 201) + `"`, `"body":"` + strings.Repeat("x", 100001) + `"`, `"project_key":"WEB"`, `"request_id":"id"`} {
		bodies = append(bodies, `{"version":1,`+extra+`}`)
	}
	bodies = append(bodies, "{\"version\":1,\"body\":\""+string([]byte{0xff})+"\"}")
	for n, body := range bodies {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			expect(t, documentCall(f, "PATCH", "personal", "/1", body), 400, "INVALID_ARGUMENT")
			if documentSnapshot(t, f) != before {
				t.Fatal("invalid input changed data")
			}
		})
	}
	for _, ref := range []string{"2", "999", "WEB-1", "01", "0", "-1", "1.0"} {
		expect(t, documentCall(f, "PATCH", "personal", "/"+ref, `{"version":1,"title":"changed"}`), 404, "NOT_FOUND")
	}
	expect(t, documentCall(f, "PATCH", "missing", "/1", `{"version":1}`), 404, "NOT_FOUND")
	if documentSnapshot(t, f) != before {
		t.Fatal("scope changed data")
	}
	if _, err := f.db.Exec(`CREATE TRIGGER fail_document_revision BEFORE INSERT ON document_revisions BEGIN SELECT RAISE(ABORT,'test revision failure'); END`); err != nil {
		t.Fatal(err)
	}
	expect(t, documentCall(f, "PATCH", "personal", "/1", `{"version":1,"title":"changed","body":"new","archived":true}`), 500, "INTERNAL_ERROR")
	if documentSnapshot(t, f) != before {
		t.Fatal("rollback changed data or FTS")
	}
	if _, err := f.db.Exec(`DROP TRIGGER fail_document_revision`); err != nil {
		t.Fatal(err)
	}
	expect(t, documentCall(f, "PATCH", "personal", "/1", `{"version":1,"title":"`+strings.Repeat("中", 200)+`","body":"`+strings.Repeat("x", 100000)+`"}`), 200, `"version":2`)
}

func documentPage(t *testing.T, f *fixture, ws, query string) issuePage {
	t.Helper()
	w := documentCall(f, "GET", ws, query, "")
	expect(t, w, 200, "")
	var p issuePage
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDocumentList(t *testing.T) {
	f := issueSetup(t)
	for n := 1; n <= 7; n++ {
		project := "WEB"
		if n == 7 {
			project = "APP"
		}
		expect(t, documentCall(f, "POST", "personal", "", fmt.Sprintf(`{"project_key":%q,"title":"doc%d","body":"hidden"}`, project, n)), 201, "")
	}
	expect(t, documentCall(f, "POST", "company", "", `{"project_key":"WEB","title":"foreign"}`), 201, "")
	for _, query := range []string{`UPDATE documents SET updated_at='2026-11-30 01:02:03' WHERE id<=7`, `UPDATE documents SET updated_at='2026-11-30 02:00:00' WHERE id=1`, `UPDATE documents SET archived_at='2026-11-30 01:02:03' WHERE id=3`} {
		if _, err := f.db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"1", "7", "6", "5", "4", "2"}
	var got []string
	query := "?limit=2"
	var firstCursor string
	for {
		p := documentPage(t, f, "personal", query)
		for _, d := range p.Data {
			if _, ok := d["body"]; ok {
				t.Fatal("body in list")
			}
			if d["workspace_key"] != "personal" {
				t.Fatal("workspace leak")
			}
			got = append(got, d["id"].(string))
		}
		if p.Next == nil {
			break
		}
		if firstCursor == "" {
			firstCursor = *p.Next
		}
		query = "?limit=2&cursor=" + url.QueryEscape(*p.Next)
		if len(got) > len(want) {
			t.Fatal("pagination repeated rows")
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order=%v want=%v", got, want)
	}
	if p := documentPage(t, f, "personal", "?include_archived=true"); len(p.Data) != 7 {
		t.Fatalf("archived=%v", p)
	}
	if p := documentPage(t, f, "personal", "?project_key=app"); len(p.Data) != 1 || p.Data[0]["id"] != "7" {
		t.Fatalf("project=%v", p)
	}
	for _, query := range []string{"?project_key=", "?project_key=%20", "?project_key=NO"} {
		expect(t, documentCall(f, "GET", "personal", query, ""), 404, "NOT_FOUND")
	}
	for _, query := range []string{"?limit=0", "?limit=101", "?limit=x", "?include_archived=1", "?include_archived=", "?unknown=1", "?limit=2&limit=2", "?project_key=WEB&project_key=APP", "?cursor=x&cursor=y"} {
		expect(t, documentCall(f, "GET", "personal", query, ""), 400, "INVALID_ARGUMENT")
	}
	for _, query := range []string{"?cursor=bad", "?cursor=", "?project_key=WEB&cursor=" + firstCursor, "?include_archived=true&cursor=" + firstCursor} {
		expect(t, documentCall(f, "GET", "personal", query, ""), 400, "INVALID_CURSOR")
	}
	expect(t, documentCall(f, "GET", "company", "?cursor="+firstCursor, ""), 400, "INVALID_CURSOR")
	raw, err := base64.RawURLEncoding.DecodeString(firstCursor)
	if err != nil {
		t.Fatal(err)
	}
	var c map[string]any
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	c["id"] = 0
	raw, _ = json.Marshal(c)
	expect(t, documentCall(f, "GET", "personal", "?cursor="+base64.RawURLEncoding.EncodeToString(raw), ""), 400, "INVALID_CURSOR")
	expect(t, documentCall(f, "GET", "missing", "", ""), 404, "NOT_FOUND")
}

func TestDocumentValidation(t *testing.T) {
	f := issueSetup(t)
	bodies := []string{`{}`, `null`, `[]`, `{"title":"ok"}`, `{"project_key":"WEB"}`, `{"project_key":"WEB","title":"  "}`, `{"project_key":"WEB","title":"` + strings.Repeat("中", 201) + `"}`, `{"project_key":"WEB","title":"ok","body":"` + strings.Repeat("x", 100001) + `"}`}
	for _, field := range []string{"project_key", "title", "body", "request_id"} {
		for _, value := range []string{"null", "123", "[]", "{}"} {
			bodies = append(bodies, fmt.Sprintf(`{"project_key":"WEB","title":"ok",%q:%s}`, field, value))
		}
	}
	for _, extra := range []string{`"unknown":1`, `"request_id":""`, `"request_id":"\n"`, `"request_id":"é"`, `"request_id":"` + strings.Repeat("x", 129) + `"`} {
		bodies = append(bodies, `{"project_key":"WEB","title":"ok",`+extra+`}`)
	}
	bodies = append(bodies, "{\"project_key\":\"WEB\",\"title\":\"ok\",\"body\":\""+string([]byte{0xff})+"\"}")
	for n, body := range bodies {
		t.Run(fmt.Sprint(n), func(t *testing.T) { expect(t, documentCall(f, "POST", "personal", "", body), 400, "INVALID_ARGUMENT") })
	}
	w := documentCall(f, "POST", "personal", "", `{"project_key":" web ","title":" `+strings.Repeat("中", 200)+` ","body":"`+strings.Repeat("x", 100000)+`","request_id":"`+strings.Repeat("~", 128)+`"}`)
	expect(t, w, 201, "")
	if issueData(t, w)["title"] != strings.Repeat("中", 200) {
		t.Fatal("title not normalized")
	}
	expect(t, documentCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"ok"}`), 201, `"body":""`)
	var count int
	if err := f.db.QueryRow(`SELECT count(*) FROM documents`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("rows=%d %v", count, err)
	}
}

func TestDocumentCreateGet(t *testing.T) {
	f := issueSetup(t)
	w := documentCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"標題","body":" # 內容 "}`)
	expect(t, w, 201, `"replayed":false`)
	d := issueData(t, w)
	if len(d) != 9 || d["id"] != "1" || d["workspace_key"] != "personal" || d["project_key"] != "WEB" || d["title"] != "標題" || d["body"] != " # 內容 " || d["version"] != float64(1) || d["archived_at"] != nil {
		t.Fatalf("wire=%v", d)
	}
	for _, key := range []string{"created_at", "updated_at"} {
		if _, err := time.Parse(time.RFC3339, d[key].(string)); err != nil {
			t.Fatal(err)
		}
	}
	w = documentCall(f, "GET", "personal", "/"+d["id"].(string), "")
	expect(t, w, 200, "")
	if !reflect.DeepEqual(d, issueData(t, w)) {
		t.Fatalf("get=%s", w.Body.String())
	}
	var seq, revisions int
	if err := f.db.QueryRow(`SELECT next_seq FROM projects WHERE id=1`).Scan(&seq); err != nil || seq != 1 {
		t.Fatalf("sequence=%d %v", seq, err)
	}
	if err := f.db.QueryRow(`SELECT count(*) FROM document_revisions`).Scan(&revisions); err != nil || revisions != 0 {
		t.Fatalf("revisions=%d %v", revisions, err)
	}
}

func TestDocumentIdempotency(t *testing.T) {
	f := issueSetup(t)
	body := `{"project_key":" web ","title":" 標題 ","body":"原文","request_id":"request-1"}`
	w := documentCall(f, "POST", "personal", "", body)
	expect(t, w, 201, `"replayed":false`)
	original := issueData(t, w)
	w = documentCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"標題","body":"原文","request_id":"request-1"}`)
	expect(t, w, 200, `"replayed":true`)
	if !reflect.DeepEqual(original, issueData(t, w)) {
		t.Fatalf("replay=%s", w.Body.String())
	}
	expect(t, documentCall(f, "POST", "personal", "", strings.Replace(body, "原文", "不同", 1)), 409, "IDEMPOTENCY_CONFLICT")
	expect(t, documentCall(f, "POST", "company", "", body), 409, "IDEMPOTENCY_CONFLICT")
	var count int
	if err := f.db.QueryRow(`SELECT count(*) FROM documents`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("count=%d %v", count, err)
	}
}

func TestDocumentScope(t *testing.T) {
	f := issueSetup(t)
	w := documentCall(f, "POST", "company", "", `{"project_key":"WEB","title":"foreign"}`)
	expect(t, w, 201, "")
	id := issueData(t, w)["id"].(string)
	for _, ref := range []string{id, "9999", "WEB-1", "0", "01", "-1", "1.0", "9223372036854775808"} {
		expect(t, documentCall(f, "GET", "personal", "/"+ref, ""), 404, "NOT_FOUND")
	}
	expect(t, documentCall(f, "POST", "personal", "", `{"project_key":"MISSING","title":"ok"}`), 404, "NOT_FOUND")
	expect(t, documentCall(f, "POST", "missing", "", `{"project_key":"WEB","title":"ok"}`), 404, "NOT_FOUND")
	expect(t, documentCall(f, "GET", "missing", "/"+id, ""), 404, "NOT_FOUND")
	if _, err := f.db.Exec(`UPDATE documents SET archived_at='2026-11-30 01:02:03' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	expect(t, documentCall(f, "GET", "company", "/"+id, ""), 200, `"archived_at":"2026-11-30T01:02:03Z"`)
}

func TestDocumentActor(t *testing.T) {
	f := issueSetup(t)
	f.log.Reset()
	body := `{"project_key":"WEB","title":"規格","body":"secret-body","request_id":"actor-test"}`
	expect(t, documentCall(f, "POST", "personal", "", body), 201, "")
	expect(t, documentCall(f, "POST", "personal", "", body), 200, "")
	cookie := f.login("secret").Result().Cookies()[0]
	expect(t, f.request("POST", "/api/workspaces/personal/documents", `{"project_key":"WEB","title":"網頁"}`, origin, "", "", "", cookie), 201, "")
	lines := strings.Split(strings.TrimSpace(f.log.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("logs=%s", f.log.String())
	}
	for n, actor := range []string{"mcp:ci", "user"} {
		for _, value := range []string{"actor=" + actor, "entity=document", "workspace_key=personal", fmt.Sprintf("key=%d", n+1)} {
			if !strings.Contains(lines[n], value) {
				t.Fatalf("missing %s: %s", value, lines[n])
			}
		}
	}
	if strings.Contains(f.log.String(), "secret-body") {
		t.Fatal("body leaked to log")
	}
}

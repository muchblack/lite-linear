package httpapi_test

import (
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

func issueSetup(t *testing.T) *fixture {
	t.Helper()
	f := setup(t)
	for _, ws := range []string{"personal", "company"} {
		expect(t, f.request("POST", "/api/workspaces", fmt.Sprintf(`{"key":%q,"name":%q}`, ws, ws), "", "Bearer api-secret", "", "", nil), 201, "")
		for _, key := range []string{"WEB", "APP"} {
			expect(t, f.request("POST", "/api/workspaces/"+ws+"/projects", fmt.Sprintf(`{"key":%q,"name":"project"}`, key), "", "Bearer api-secret", "", "", nil), 201, "")
		}
	}
	return f
}

func TestIssuePaused(t *testing.T) {
	f := issueSetup(t)
	w := issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"paused","status":"paused","started_on":"2026-01-01"}`)
	expect(t, w, 201, `"status":"paused"`)
	id := issueData(t, w)["id"].(string)
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"other"}`), 201, "")
	p := page(t, f, "personal", "?status=paused")
	if len(p.Data) != 1 || p.Data[0]["id"] != id {
		t.Fatalf("paused filter=%v", p.Data)
	}
	version := 1
	for _, status := range []string{"backlog", "todo", "in_progress", "done", "canceled"} {
		for _, next := range []string{status, "paused"} {
			w = issueCall(f, "PATCH", "personal", "/"+id, fmt.Sprintf(`{"version":%d,"status":%q}`, version, next))
			expect(t, w, 200, `"status":"`+next+`"`)
			d := issueData(t, w)
			if d["started_on"] != "2026-01-01" {
				t.Fatalf("start overwritten: %v", d)
			}
			if status != "done" && status != "canceled" && d["completed_on"] != nil {
				t.Fatalf("premature completion: %v", d)
			}
			version++
		}
	}
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"bad","status":"paused2"}`), 400, "INVALID_ARGUMENT")
	expect(t, issueCall(f, "PATCH", "personal", "/"+id, fmt.Sprintf(`{"version":%d,"status":"paused2"}`, version)), 400, "INVALID_ARGUMENT")
	expect(t, issueCall(f, "GET", "personal", "?status=paused2", ""), 400, "INVALID_ARGUMENT")
}
func TestIssueValidation(t *testing.T) {
	f := issueSetup(t)
	t.Run("missing project_key", func(t *testing.T) {
		expect(t, issueCall(f, "POST", "personal", "", `{"title":"ok"}`), 400, "INVALID_ARGUMENT")
	})
	bodies := []string{`{}`, `null`, `[]`, `{"project_key":"WEB"}`, `{"project_key":"WEB","title":" "}`, `{"project_key":"WEB","title":"` + strings.Repeat("中", 201) + `"}`, `{"project_key":"WEB","title":"ok","description":"` + strings.Repeat("x", 100001) + `"}`}
	for _, extra := range []string{`"status":"bad"`, `"status":""`, `"priority":-1`, `"priority":5`, `"priority":1.5`, `"priority":"1"`, `"parent_id":"0"`, `"parent_id":"01"`, `"parent_id":"-1"`, `"parent_id":"9223372036854775808"`, `"label_ids":["x"]`, `"label_ids":[1]`, `"label_ids":[null]`, `"request_id":""`, `"request_id":"` + strings.Repeat("x", 129) + `"`, `"request_id":"é"`, `"request_id":"\n"`, `"workspace":"company"`, `"unknown":1`} {
		bodies = append(bodies, `{"project_key":"WEB","title":"ok",`+extra+`}`)
	}
	for _, key := range []string{"project_key", "title", "description", "status", "priority", "parent_id", "label_ids", "request_id"} {
		bodies = append(bodies, fmt.Sprintf(`{"project_key":"WEB","title":"ok",%q:null}`, key))
	}
	bodies = append(bodies, "{\"project_key\":\"WEB\",\"title\":\""+string([]byte{0xff})+"\"}")
	for n, body := range bodies {
		t.Run(fmt.Sprint(n), func(t *testing.T) { expect(t, issueCall(f, "POST", "personal", "", body), 400, "INVALID_ARGUMENT") })
	}
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"MISSING","title":"ok"}`), 404, "NOT_FOUND")
	expect(t, issueCall(f, "POST", "missing", "", `{"project_key":"WEB","title":"ok"}`), 404, "NOT_FOUND")
	var count, next int
	if err := f.db.QueryRow("SELECT count(*) FROM issues").Scan(&count); err != nil || count != 0 {
		t.Fatalf("rows=%d %v", count, err)
	}
	if err := f.db.QueryRow("SELECT next_seq FROM projects WHERE id=1").Scan(&next); err != nil || next != 1 {
		t.Fatalf("next=%d %v", next, err)
	}
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"`+strings.Repeat("中", 200)+`","description":"`+strings.Repeat("x", 100000)+`","request_id":"`+strings.Repeat("~", 128)+`"}`), 201, "")
}
func issueCall(f *fixture, method, ws, suffix, body string) *httptest.ResponseRecorder {
	return f.request(method, "/api/workspaces/"+ws+"/issues"+suffix, body, "", "Bearer api-secret", "", "", nil)
}
func issueData(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var e struct{ Data map[string]any }
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatal(err)
	}
	return e.Data
}
func TestIssueCreateWireActivity(t *testing.T) {
	f := issueSetup(t)
	w := issueCall(f, "POST", "personal", "", `{"project_key":" web ","title":" 標題 ","description":" 保留空白 "}`)
	expect(t, w, 201, `"replayed":false`)
	d := issueData(t, w)
	for _, key := range []string{"id", "workspace_id", "project_id"} {
		if _, ok := d[key].(string); !ok {
			t.Fatalf("%s is not string: %v", key, d)
		}
	}
	for _, key := range []string{"seq", "version", "priority"} {
		if _, ok := d[key].(float64); !ok {
			t.Fatalf("%s is not integer: %v", key, d)
		}
	}
	for _, key := range []string{"created_at", "updated_at"} {
		if _, err := time.Parse("2006-01-02T15:04:05Z", d[key].(string)); err != nil {
			t.Fatal(err)
		}
	}
	if len(d) != 30 || d["title"] != "標題" || d["description"] != " 保留空白 " || d["identifier"] != "WEB-1" || d["status"] != "todo" || d["parent_id"] != nil || d["archived_at"] != nil || len(d["labels"].([]any)) != 0 {
		t.Fatalf("wire=%v", d)
	}
	var field, actor, newValue string
	var old any
	if err := f.db.QueryRow("SELECT field,actor,old_value,new_value FROM activity").Scan(&field, &actor, &old, &newValue); err != nil {
		t.Fatal(err)
	}
	if field != "created" || actor != "mcp:ci" || old != nil || newValue != `"WEB-1"` {
		t.Fatalf("activity=%s %s %v %s", field, actor, old, newValue)
	}
	c := f.login("secret").Result().Cookies()[0]
	expect(t, f.request("POST", "/api/workspaces/personal/issues", `{"project_key":"WEB","title":"cookie"}`, origin, "", "", "", c), 201, "")
	if err := f.db.QueryRow("SELECT actor FROM activity ORDER BY id DESC LIMIT 1").Scan(&actor); err != nil || actor != "user" {
		t.Fatalf("cookie actor=%s %v", actor, err)
	}
}
func TestIssueParentLabelsScope(t *testing.T) {
	f := issueSetup(t)
	ids := make([]string, 0)
	for _, v := range []struct{ ws, key string }{{"personal", "WEB"}, {"personal", "APP"}, {"company", "WEB"}} {
		w := issueCall(f, "POST", v.ws, "", fmt.Sprintf(`{"project_key":%q,"title":"parent"}`, v.key))
		expect(t, w, 201, "")
		ids = append(ids, issueData(t, w)["id"].(string))
	}
	for _, sql := range []string{`INSERT INTO labels(workspace_id,name) VALUES (1,'zeta'),(1,'alpha'),(2,'foreign')`} {
		if _, err := f.db.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		extra  string
		status int
	}{{`"parent_id":"` + ids[1] + `"`, 400}, {`"parent_id":"` + ids[2] + `"`, 404}, {`"parent_id":"9999"`, 404}, {`"label_ids":["3"]`, 404}, {`"label_ids":["9999"]`, 404}} {
		t.Run(tc.extra, func(t *testing.T) {
			expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"child",`+tc.extra+`}`), tc.status, "")
		})
	}
	var count, next int
	if err := f.db.QueryRow("SELECT count(*) FROM issues").Scan(&count); err != nil || count != 3 {
		t.Fatalf("issues=%d %v", count, err)
	}
	if err := f.db.QueryRow("SELECT next_seq FROM projects WHERE id=1").Scan(&next); err != nil || next != 2 {
		t.Fatalf("next=%d %v", next, err)
	}
	w := issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"child","parent_id":"`+ids[0]+`","label_ids":["1","2","1"]}`)
	expect(t, w, 201, "")
	d := issueData(t, w)
	labels := d["labels"].([]any)
	if d["parent_id"] != ids[0] || len(labels) != 2 || labels[0].(map[string]any)["name"] != "alpha" || labels[1].(map[string]any)["id"] != "1" {
		t.Fatalf("parent/labels=%v", d)
	}
}
func TestIssueIdempotency(t *testing.T) {
	for _, mode := range []string{"replay", "conflict", "workspace"} {
		t.Run(mode, func(t *testing.T) {
			f := issueSetup(t)
			if _, err := f.db.Exec(`INSERT INTO labels(workspace_id,name) VALUES (1,'first'),(1,'second')`); err != nil {
				t.Fatal(err)
			}
			body := `{"project_key":" web ","title":" secret-title ","label_ids":["2","1","2"],"request_id":"global-key"}`
			w := issueCall(f, "POST", "personal", "", body)
			expect(t, w, 201, `"replayed":false`)
			id := issueData(t, w)["id"].(string)
			switch mode {
			case "replay":
				if _, err := f.db.Exec(`UPDATE issues SET title='current',version=3 WHERE id=?`, id); err != nil {
					t.Fatal(err)
				}
				if _, err := f.db.Exec(`DELETE FROM labels WHERE id=2`); err != nil {
					t.Fatal(err)
				}
				w = issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"secret-title","status":"todo","priority":0,"description":"","label_ids":["1","2"],"request_id":"global-key"}`)
				expect(t, w, 200, `"replayed":true`)
				d := issueData(t, w)
				if d["id"] != id || d["title"] != "current" || d["version"] != float64(3) || len(d["labels"].([]any)) != 1 {
					t.Fatalf("replay=%v", d)
				}
			case "conflict":
				w = issueCall(f, "POST", "personal", "", strings.Replace(body, "secret-title", "different", 1))
				expect(t, w, 409, "IDEMPOTENCY_CONFLICT")
			case "workspace":
				w = issueCall(f, "POST", "company", "", `{"project_key":"WEB","title":"other","request_id":"global-key"}`)
				expect(t, w, 409, "IDEMPOTENCY_CONFLICT")
				for _, secret := range []string{`"` + id + `"`, "WEB-1", "secret-title"} {
					if strings.Contains(w.Body.String(), secret) {
						t.Fatalf("leaked %s: %s", secret, w.Body.String())
					}
				}
			}
			var count, next, activities int
			if err := f.db.QueryRow("SELECT count(*) FROM issues").Scan(&count); err != nil || count != 1 {
				t.Fatalf("count=%d %v", count, err)
			}
			if err := f.db.QueryRow("SELECT next_seq FROM projects WHERE id=1").Scan(&next); err != nil || next != 2 {
				t.Fatalf("next=%d %v", next, err)
			}
			if err := f.db.QueryRow("SELECT next_seq FROM projects WHERE id=3").Scan(&next); err != nil || next != 1 {
				t.Fatalf("foreign next=%d %v", next, err)
			}
			if err := f.db.QueryRow("SELECT count(*) FROM activity").Scan(&activities); err != nil || activities != 1 {
				t.Fatalf("activities=%d %v", activities, err)
			}
			expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"next"}`), 201, `"seq":2`)
		})
	}
}
func TestIssueGet(t *testing.T) {
	f := issueSetup(t)
	for _, ws := range []string{"personal", "company"} {
		w := issueCall(f, "POST", ws, "", fmt.Sprintf(`{"project_key":"WEB","title":%q,"description":"detail"}`, ws))
		expect(t, w, 201, "")
		id := issueData(t, w)["id"].(string)
		if _, err := f.db.Exec("UPDATE issues SET archived_at='2026-11-30 01:02:03' WHERE id=?", id); err != nil {
			t.Fatal(err)
		}
		for _, ref := range []string{id, "WEB-1", "web-1"} {
			w = issueCall(f, "GET", ws, "/"+ref, "")
			expect(t, w, 200, `"description":"detail"`)
			d := issueData(t, w)
			if d["id"] != id || d["title"] != ws || d["archived_at"] != "2026-11-30T01:02:03Z" {
				t.Fatalf("detail=%v", d)
			}
		}
	}
}
func TestIssueGetScope(t *testing.T) {
	f := issueSetup(t)
	w := issueCall(f, "POST", "company", "", `{"project_key":"WEB","title":"foreign"}`)
	expect(t, w, 201, "")
	id := issueData(t, w)["id"].(string)
	for _, ref := range []string{id, "WEB-1", "0", "01", "WEB-0", "WEB-01", "WEB--1", "WEB-9223372036854775808", "missing", "NO-1"} {
		expect(t, issueCall(f, "GET", "personal", "/"+ref, ""), 404, "NOT_FOUND")
	}
	expect(t, issueCall(f, "GET", "missing", "/"+id, ""), 404, "NOT_FOUND")
}

type issuePage struct {
	Data []map[string]any `json:"data"`
	Next *string          `json:"next_cursor"`
}

func page(t *testing.T, f *fixture, ws, query string) issuePage {
	t.Helper()
	w := issueCall(f, "GET", ws, query, "")
	expect(t, w, 200, "")
	var p issuePage
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	return p
}
func listSetup(t *testing.T) *fixture {
	t.Helper()
	f := issueSetup(t)
	if _, err := f.db.Exec(`INSERT INTO labels(workspace_id,name) VALUES (1,'bug'),(2,'bug')`); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 13; n++ {
		priority := 2
		if n == 0 {
			priority = 0
		}
		if n == 12 {
			priority = 4
		}
		key, status, labels := "WEB", "todo", "[]"
		if n%2 == 0 {
			key = "APP"
			status = "done"
			labels = `["1"]`
		}
		expect(t, issueCall(f, "POST", "personal", "", fmt.Sprintf(`{"project_key":%q,"title":"issue-%d","status":%q,"priority":%d,"label_ids":%s}`, key, n, status, priority, labels)), 201, "")
	}
	expect(t, issueCall(f, "POST", "company", "", `{"project_key":"WEB","title":"foreign"}`), 201, "")
	if _, err := f.db.Exec(`UPDATE issues SET archived_at='2026-11-30 01:02:03' WHERE id=3`); err != nil {
		t.Fatal(err)
	}
	return f
}
func TestIssueListPagesFilters(t *testing.T) {
	f := listSetup(t)
	seen := map[string]bool{}
	query := "?limit=2"
	lastP, lastID := -1, int64(0)
	pages := 0
	for {
		p := page(t, f, "personal", query)
		pages++
		for _, d := range p.Data {
			id := d["id"].(string)
			n, _ := strconv.ParseInt(id, 10, 64)
			priority := int(d["priority"].(float64))
			if seen[id] || priority < lastP || priority == lastP && n <= lastID || d["workspace_key"] != "personal" || d["archived_at"] != nil {
				t.Fatalf("bad page=%v", d)
			}
			if _, ok := d["description"]; ok {
				t.Fatal("list has description")
			}
			if _, ok := d["request_id"]; ok {
				t.Fatal("request_id leaked")
			}
			if _, ok := d["request_hash"]; ok {
				t.Fatal("hash leaked")
			}
			if len(d) != 23 {
				t.Fatalf("list shape=%v", d)
			}
			seen[id] = true
			lastP, lastID = priority, n
		}
		if p.Next == nil {
			break
		}
		if pages > 10 {
			t.Fatal("pagination loop")
		}
		query = "?limit=3&cursor=" + url.QueryEscape(*p.Next)
	}
	if len(seen) != 12 || pages < 3 {
		t.Fatalf("seen=%v pages=%d", seen, pages)
	}
	for _, tc := range []struct {
		query string
		count int
		check func(map[string]any) bool
	}{
		{"?project_key=%20web%20", 6, func(d map[string]any) bool { return d["project_key"] == "WEB" }},
		{"?status=done", 6, func(d map[string]any) bool { return d["status"] == "done" }},
		{"?priority=2", 10, func(d map[string]any) bool { return d["priority"] == float64(2) }},
		{"?label=bug", 6, func(d map[string]any) bool { return len(d["labels"].([]any)) == 1 }},
		{"?include_archived=true", 13, func(d map[string]any) bool { return d["workspace_key"] == "personal" }},
		{"?project_key=APP&status=done&priority=2&label=bug", 4, func(d map[string]any) bool {
			return d["project_key"] == "APP" && d["status"] == "done" && d["priority"] == float64(2)
		}},
	} {
		t.Run(tc.query, func(t *testing.T) {
			p := page(t, f, "personal", tc.query)
			if len(p.Data) != tc.count || p.Next != nil {
				t.Fatalf("count=%d want=%d next=%v", len(p.Data), tc.count, p.Next)
			}
			for _, d := range p.Data {
				if !tc.check(d) {
					t.Fatalf("filter=%v", d)
				}
			}
		})
	}
}
func TestIssueListLabelBatch(t *testing.T) {
	f := issueSetup(t)
	if _, err := f.db.Exec(`INSERT INTO labels(workspace_id,name) VALUES (1,'zeta'),(1,'alpha'),(1,'middle')`); err != nil {
		t.Fatal(err)
	}
	for n, labels := range []string{`["1","2"]`, `[]`, `["3","2"]`} {
		expect(t, issueCall(f, "POST", "personal", "", fmt.Sprintf(`{"project_key":"WEB","title":"issue-%d","label_ids":%s}`, n, labels)), 201, "")
	}
	want := map[string][]string{"1": {"alpha", "zeta"}, "2": {}, "3": {"alpha", "middle"}}
	for _, limit := range []int{1, 2, 100} {
		query := fmt.Sprintf("?limit=%d", limit)
		seen := 0
		for {
			p := page(t, f, "personal", query)
			for _, d := range p.Data {
				labels, ok := d["labels"].([]any)
				names := want[d["id"].(string)]
				if !ok || len(labels) != len(names) {
					t.Fatalf("labels shape: %v", d)
				}
				for n, label := range labels {
					if label.(map[string]any)["name"] != names[n] {
						t.Fatalf("labels order/distribution: %v", d)
					}
				}
				seen++
			}
			if p.Next == nil {
				break
			}
			if seen >= 3 {
				t.Fatal("unexpected extra page")
			}
			query = fmt.Sprintf("?limit=%d&cursor=%s", limit, url.QueryEscape(*p.Next))
		}
		if seen != 3 {
			t.Fatalf("seen=%d", seen)
		}
	}
}

func TestIssueCursorRejection(t *testing.T) {
	f := listSetup(t)
	p := page(t, f, "personal", "?limit=2")
	if p.Next == nil {
		t.Fatal("no cursor")
	}
	cursor := url.QueryEscape(*p.Next)
	for _, tc := range []struct{ ws, query string }{
		{"personal", "?cursor="}, {"personal", "?cursor=garbage"}, {"company", "?cursor=" + cursor},
		{"personal", "?status=done&cursor=" + cursor}, {"personal", "?project_key=WEB&cursor=" + cursor},
		{"personal", "?priority=2&cursor=" + cursor}, {"personal", "?label=bug&cursor=" + cursor}, {"personal", "?include_archived=true&cursor=" + cursor},
		{"personal", "?cursor=" + base64.RawURLEncoding.EncodeToString([]byte(`{"p":0,"id":1}`))},
	} {
		t.Run(tc.ws+tc.query, func(t *testing.T) { expect(t, issueCall(f, "GET", tc.ws, tc.query, ""), 400, "INVALID_CURSOR") })
	}
	p = page(t, f, "personal", "?project_key=%20web%20&limit=1")
	if p.Next == nil {
		t.Fatal("no normalized cursor")
	}
	page(t, f, "personal", "?project_key=WEB&limit=3&cursor="+url.QueryEscape(*p.Next))
}
func TestIssueListValidation(t *testing.T) {
	f := issueSetup(t)
	for _, query := range []string{"limit=0", "limit=101", "limit=-1", "limit=1.5", "limit=", "status=bad", "status=", "priority=-1", "priority=5", "priority=x", "priority=1.5", "include_archived=1", "include_archived=TRUE", "include_archived=", "unknown=x", "status=todo&status=done", "project_key=WEB&project_key=WEB", "priority=0&priority=0", "label=x&label=x", "limit=1&limit=2", "cursor=x&cursor=y", "include_archived=true&include_archived=false"} {
		t.Run(query, func(t *testing.T) { expect(t, issueCall(f, "GET", "personal", "?"+query, ""), 400, "INVALID_ARGUMENT") })
	}
	for _, query := range []string{"project_key=UNKNOWN", "project_key=", "label=unknown", "label="} {
		t.Run(query, func(t *testing.T) { expect(t, issueCall(f, "GET", "personal", "?"+query, ""), 404, "NOT_FOUND") })
	}
	expect(t, issueCall(f, "GET", "missing", "", ""), 404, "NOT_FOUND")
	p := page(t, f, "personal", "")
	if len(p.Data) != 0 || p.Next != nil {
		t.Fatalf("empty=%v", p)
	}
}
func TestIssueListWorkspaceScope(t *testing.T) {
	f := listSetup(t)
	for _, ws := range []string{"personal", "company"} {
		t.Run(ws, func(t *testing.T) {
			p := page(t, f, ws, "")
			for _, d := range p.Data {
				if d["workspace_key"] != ws {
					t.Fatalf("workspace leak: %v", d)
				}
			}
		})
	}
}
func TestIssueConcurrentCreates(t *testing.T) {
	for _, retries := range []bool{false, true} {
		t.Run(fmt.Sprintf("retries=%t", retries), func(t *testing.T) {
			f := issueSetup(t)
			n := 50
			if retries {
				n = 12
			}
			responses := make(chan *httptest.ResponseRecorder, n)
			start := make(chan struct{})
			for k := 0; k < n; k++ {
				go func(k int) {
					<-start
					body := fmt.Sprintf(`{"project_key":"WEB","title":"issue-%d"}`, k)
					if retries {
						body = `{"project_key":"WEB","title":"same","request_id":"concurrent"}`
					}
					responses <- issueCall(f, "POST", "personal", "", body)
				}(k)
			}
			close(start)
			seqs := map[int]bool{}
			created, replayed := 0, 0
			var firstID any
			for k := 0; k < n; k++ {
				w := <-responses
				if w.Code != 201 && !(retries && w.Code == 200) {
					t.Fatalf("concurrent=%d %s", w.Code, w.Body.String())
				}
				d := issueData(t, w)
				seq := int(d["seq"].(float64))
				seqs[seq] = true
				if d["version"] != float64(1) {
					t.Fatalf("version=%v", d)
				}
				if w.Code == 201 {
					created++
					expect(t, w, 201, `"replayed":false`)
				} else {
					replayed++
					expect(t, w, 200, `"replayed":true`)
				}
				if retries {
					if seq != 1 || firstID != nil && firstID != d["id"] {
						t.Fatalf("replay=%v", d)
					}
					firstID = d["id"]
				}
			}
			want := n
			if retries {
				want = 1
			}
			if created != want || replayed != n-want {
				t.Fatalf("created=%d replayed=%d", created, replayed)
			}
			if !retries {
				for seq := 1; seq <= 50; seq++ {
					if !seqs[seq] {
						t.Fatalf("missing seq %d: %v", seq, seqs)
					}
				}
			}
			for _, table := range []string{"issues", "activity"} {
				var count int
				if err := f.db.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil || count != want {
					t.Fatalf("%s=%d %v", table, count, err)
				}
			}
			var next int
			if err := f.db.QueryRow("SELECT next_seq FROM projects WHERE id=1").Scan(&next); err != nil || next != want+1 {
				t.Fatalf("next=%d %v", next, err)
			}
		})
	}
}
func TestIssueActivityRollback(t *testing.T) {
	f := issueSetup(t)
	if _, err := f.db.Exec(`INSERT INTO labels(workspace_id,name) VALUES (1,'bug')`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`CREATE TRIGGER fail_activity BEFORE INSERT ON activity BEGIN SELECT RAISE(ABORT,'test activity failure'); END`); err != nil {
		t.Fatal(err)
	}
	body := `{"project_key":"WEB","title":"rollback","label_ids":["1"],"request_id":"rollback-key"}`
	w := issueCall(f, "POST", "personal", "", body)
	expect(t, w, 500, "INTERNAL_ERROR")
	for _, table := range []string{"issues", "issue_labels", "activity"} {
		var n int
		if err := f.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s=%d %v", table, n, err)
		}
	}
	var next int
	if err := f.db.QueryRow("SELECT next_seq FROM projects WHERE id=1").Scan(&next); err != nil || next != 1 {
		t.Fatalf("next=%d %v", next, err)
	}
	if _, err := f.db.Exec("DROP TRIGGER fail_activity"); err != nil {
		t.Fatal(err)
	}
	expect(t, issueCall(f, "POST", "personal", "", body), 201, `"seq":1`)
}
func TestIssueAuthentication(t *testing.T) {
	f := issueSetup(t)
	for _, tc := range []struct{ method, suffix string }{{"GET", ""}, {"GET", "/WEB-1"}, {"POST", ""}} {
		expect(t, f.request(tc.method, "/api/workspaces/personal/issues"+tc.suffix, `{"project_key":"WEB","title":"auth"}`, origin, "", "", "", nil), 401, "UNAUTHENTICATED")
	}
}
func TestIssueOrigin(t *testing.T) {
	f := issueSetup(t)
	c := f.login("secret").Result().Cookies()[0]
	for _, o := range []string{"https://evil.test", ""} {
		expect(t, f.request("POST", "/api/workspaces/personal/issues", `{"project_key":"WEB","title":"origin"}`, o, "", "", "", c), 403, "ORIGIN_REJECTED")
	}
	var n int
	if err := f.db.QueryRow("SELECT count(*) FROM issues").Scan(&n); err != nil || n != 0 {
		t.Fatalf("issues=%d %v", n, err)
	}
}

package httpapi_test

import (
	"fmt"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func relationSetup(t *testing.T) *fixture {
	t.Helper()
	f := issueSetup(t)
	for _, key := range []string{"WEB", "APP", "WEB", "WEB"} {
		expect(t, issueCall(f, "POST", "personal", "", fmt.Sprintf(`{"project_key":%q,"title":"issue"}`, key)), 201, "")
	}
	return f
}
func relationCall(f *fixture, method, ws, a, b, kind string) *httptest.ResponseRecorder {
	return f.request(method, "/api/workspaces/"+ws+"/relations", fmt.Sprintf(`{"issue_id":%q,"related_issue_id":%q,"type":%q}`, a, b, kind), "", "Bearer api-secret", "", "", nil)
}
func relationSQL(t *testing.T, f *fixture, query string, args ...any) {
	t.Helper()
	if _, err := f.db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}
func relationCount(t *testing.T, f *fixture, query string, want int) {
	t.Helper()
	var n int
	if err := f.db.QueryRow(query).Scan(&n); err != nil || n != want {
		t.Fatalf("%s: got %d want %d err=%v", query, n, want, err)
	}
}
func TestRelationAdd(t *testing.T) {
	f := relationSetup(t)
	relationSQL(t, f, `UPDATE issues SET updated_at='2000-01-01 00:00:00'`)
	expect(t, relationCall(f, "POST", "personal", "web-1", "APP-1", "blocks"), 200, `"changed":true`)
	relationCount(t, f, `SELECT count(*) FROM issue_relations WHERE issue_id=1 AND related_issue_id=2 AND type='blocks'`, 1)
	relationCount(t, f, `SELECT count(*) FROM issues WHERE id IN (1,2) AND version=1 AND updated_at!='2000-01-01 00:00:00'`, 2)
	for _, id := range []string{"1", "2"} {
		data, _ := commentPage(t, f, "/"+id+"/activity")
		if len(data) != 2 {
			t.Fatalf("activity=%v", data)
		}
		a := data[1]
		v, ok := a["new_value"].(map[string]any)
		if !ok || len(v) != 3 || v["type"] != "blocks" || v["from"] != "1" || v["to"] != "2" || a["field"] != "relation_added" || a["actor"] != "mcp:ci" || a["old_value"] != nil {
			t.Fatalf("activity=%v", a)
		}
	}
	expect(t, issueCall(f, "PATCH", "personal", "/1", `{"version":1,"title":"changed"}`), 200, "")
}

func TestRelationNoopDelete(t *testing.T) {
	f := relationSetup(t)
	expect(t, relationCall(f, "POST", "personal", "1", "2", "blocks"), 200, `"changed":true`)
	relationSQL(t, f, `UPDATE issues SET updated_at='2000-01-01 00:00:00'`)
	before := updateSnapshot(t, f)
	for _, tc := range []struct{ method, a, b string }{{"POST", "1", "2"}, {"DELETE", "2", "1"}, {"DELETE", "1", "3"}} {
		expect(t, relationCall(f, tc.method, "personal", tc.a, tc.b, "blocks"), 200, `"changed":false`)
		if before != updateSnapshot(t, f) {
			t.Fatal("no-op changed activity/timestamps")
		}
	}
	c := f.login("secret").Result().Cookies()[0]
	expect(t, f.request("DELETE", "/api/workspaces/personal/relations", `{"issue_id":"1","related_issue_id":"2","type":"blocks"}`, origin, "", "", "", c), 200, `"changed":true`)
	relationCount(t, f, `SELECT count(*) FROM issue_relations`, 0)
	relationCount(t, f, `SELECT count(*) FROM issues WHERE id IN (1,2) AND version=1 AND updated_at!='2000-01-01 00:00:00'`, 2)
	for _, id := range []string{"1", "2"} {
		data, _ := commentPage(t, f, "/"+id+"/activity")
		a := data[len(data)-1]
		v := a["new_value"].(map[string]any)
		if len(data) != 3 || a["field"] != "relation_removed" || a["actor"] != "user" || a["old_value"] != nil || len(v) != 3 || v["type"] != "blocks" || v["from"] != "1" || v["to"] != "2" {
			t.Fatalf("activity=%v", data)
		}
	}
	relationSQL(t, f, `UPDATE issues SET updated_at='2000-01-01 00:00:00'`)
	before = updateSnapshot(t, f)
	expect(t, relationCall(f, "DELETE", "personal", "1", "2", "blocks"), 200, `"changed":false`)
	if before != updateSnapshot(t, f) {
		t.Fatal("missing delete changed state")
	}
}

func TestRelationNormalize(t *testing.T) {
	f := relationSetup(t)
	expect(t, relationCall(f, "POST", "personal", "2", "1", "relates"), 200, `"changed":true`)
	relationCount(t, f, `SELECT count(*) FROM issue_relations WHERE issue_id=1 AND related_issue_id=2 AND type='relates'`, 1)
	before := updateSnapshot(t, f)
	expect(t, relationCall(f, "POST", "personal", "1", "2", "relates"), 200, `"changed":false`)
	if before != updateSnapshot(t, f) {
		t.Fatal("normalized no-op wrote state")
	}
	for _, id := range []string{"1", "2"} {
		data, _ := commentPage(t, f, "/"+id+"/activity")
		v := data[1]["new_value"].(map[string]any)
		if v["from"] != "1" || v["to"] != "2" || v["type"] != "relates" {
			t.Fatalf("value=%v", v)
		}
	}
	expect(t, relationCall(f, "POST", "personal", "1", "2", "blocks"), 200, `"changed":true`)
	expect(t, relationCall(f, "DELETE", "personal", "2", "1", "relates"), 200, `"changed":true`)
	relationCount(t, f, `SELECT count(*) FROM issue_relations WHERE type='blocks'`, 1)
	relationCount(t, f, `SELECT count(*) FROM issue_relations WHERE type='relates'`, 0)
}

func TestRelationCycles(t *testing.T) {
	f := relationSetup(t)
	for _, edge := range [][2]string{{"1", "2"}, {"2", "3"}} {
		expect(t, relationCall(f, "POST", "personal", edge[0], edge[1], "blocks"), 200, `"changed":true`)
	}
	for _, edge := range [][2]string{{"2", "1"}, {"3", "1"}} {
		before := updateSnapshot(t, f)
		expect(t, relationCall(f, "POST", "personal", edge[0], edge[1], "blocks"), 409, "CYCLE_DETECTED")
		relationCount(t, f, `SELECT count(*) FROM issue_relations`, 2)
		if before != updateSnapshot(t, f) {
			t.Fatal("cycle wrote state")
		}
	}
	for _, edge := range [][2]string{{"1", "3"}, {"2", "4"}, {"3", "4"}} {
		expect(t, relationCall(f, "POST", "personal", edge[0], edge[1], "blocks"), 200, `"changed":true`)
	}
	relationCount(t, f, `SELECT count(*) FROM issue_relations`, 5)
	// Relates edges do not participate in the blocks graph.
	expect(t, relationCall(f, "POST", "personal", "4", "1", "relates"), 200, `"changed":true`)
}

func TestRelationSelf(t *testing.T) {
	f := relationSetup(t)
	before := updateSnapshot(t, f)
	for _, method := range []string{"POST", "DELETE"} {
		for _, kind := range []string{"blocks", "relates"} {
			for _, b := range []string{"1", "web-1"} {
				t.Run(method+kind+b, func(t *testing.T) {
					expect(t, relationCall(f, method, "personal", "1", b, kind), 400, "INVALID_ARGUMENT")
					if before != updateSnapshot(t, f) {
						t.Fatal("self wrote state")
					}
					relationCount(t, f, `SELECT count(*) FROM issue_relations`, 0)
				})
			}
		}
	}
}

func TestRelationValidation(t *testing.T) {
	f := relationSetup(t)
	before := updateSnapshot(t, f)
	bodies := []string{`null`, `[]`, `{};{}`, `{"issue_id":"1","related_issue_id":"2","type":"blocks","actor":"fake"}`, `{"issue_id":"1","related_issue_id":"2","type":"blocks"} {}`}
	for _, key := range []string{"issue_id", "related_issue_id", "type"} {
		for _, value := range []string{"", `null`, `12`, `true`, `[]`, `{}`} {
			fields := []string{}
			for _, k := range []string{"issue_id", "related_issue_id", "type"} {
				v := map[string]string{"issue_id": `"1"`, "related_issue_id": `"2"`, "type": `"blocks"`}[k]
				if k == key {
					v = value
				}
				if v != "" {
					fields = append(fields, fmt.Sprintf(`%q:%s`, k, v))
				}
			}
			bodies = append(bodies, "{"+strings.Join(fields, ",")+"}")
		}
	}
	for _, kind := range []string{"duplicates", "", "BLOCKS"} {
		bodies = append(bodies, fmt.Sprintf(`{"issue_id":"1","related_issue_id":"2","type":%q}`, kind))
	}
	bodies = append(bodies, "{\"issue_id\":\""+string([]byte{255})+"\",\"related_issue_id\":\"2\",\"type\":\"blocks\"}")
	for _, method := range []string{"POST", "DELETE"} {
		for n, body := range bodies {
			t.Run(fmt.Sprintf("%s%d", method, n), func(t *testing.T) {
				expect(t, f.request(method, "/api/workspaces/personal/relations", body, "", "Bearer api-secret", "", "", nil), 400, "INVALID_ARGUMENT")
			})
		}
		expect(t, f.request(method, "/api/workspaces/personal/relations", strings.Repeat(" ", 1<<20)+"{}", "", "Bearer api-secret", "", "", nil), 413, "PAYLOAD_TOO_LARGE")
	}
	if before != updateSnapshot(t, f) {
		t.Fatal("invalid request wrote state")
	}
	relationCount(t, f, `SELECT count(*) FROM issue_relations`, 0)
}

func TestRelationScope(t *testing.T) {
	f := relationSetup(t)
	for n := 0; n < 2; n++ {
		expect(t, issueCall(f, "POST", "company", "", `{"project_key":"APP","title":"foreign"}`), 201, "")
	}
	before := updateSnapshot(t, f)
	for _, method := range []string{"POST", "DELETE"} {
		for _, kind := range []string{"blocks", "relates"} {
			for _, ref := range []string{"5", "6", "APP-2", "app-2", "999", "bad", "0", "01", "WEB-0"} {
				for _, ends := range [][2]string{{"1", ref}, {ref, "1"}} {
					t.Run(method+kind+ends[0]+"-"+ends[1], func(t *testing.T) {
						expect(t, relationCall(f, method, "personal", ends[0], ends[1], kind), 404, "NOT_FOUND")
						if before != updateSnapshot(t, f) {
							t.Fatal("scope wrote state")
						}
						relationCount(t, f, `SELECT count(*) FROM issue_relations`, 0)
					})
				}
			}
		}
	}
	for _, method := range []string{"POST", "DELETE"} {
		expect(t, relationCall(f, method, "missing", "1", "2", "blocks"), 404, "NOT_FOUND")
	}
	expect(t, relationCall(f, "POST", "personal", "1", "2", "relates"), 200, `"changed":true`)
	expect(t, relationCall(f, "DELETE", "personal", "web-1", "app-1", "relates"), 200, `"changed":true`)
}

func TestRelationRollback(t *testing.T) {
	for _, method := range []string{"POST", "DELETE"} {
		t.Run(method, func(t *testing.T) {
			f := relationSetup(t)
			if method == "DELETE" {
				expect(t, relationCall(f, "POST", "personal", "1", "2", "blocks"), 200, `"changed":true`)
			}
			relationSQL(t, f, `UPDATE issues SET updated_at='2000-01-01 00:00:00'`)
			relationSQL(t, f, `CREATE TRIGGER fail_relation_activity BEFORE INSERT ON activity WHEN NEW.issue_id=2 BEGIN SELECT RAISE(ABORT,'test activity failure'); END`)
			before := updateSnapshot(t, f)
			expect(t, relationCall(f, method, "personal", "1", "2", "blocks"), 500, "INTERNAL_ERROR")
			if before != updateSnapshot(t, f) {
				t.Fatal("rollback changed timestamps/activity")
			}
			want := 0
			if method == "DELETE" {
				want = 1
			}
			relationCount(t, f, `SELECT count(*) FROM issue_relations`, want)
		})
	}
}

func relationArrays(t *testing.T, d map[string]any) {
	t.Helper()
	for _, key := range []string{"children", "blocks", "blocked_by", "relates"} {
		if a, ok := d[key].([]any); !ok || a == nil {
			t.Fatalf("%s must be array: %v", key, d)
		}
	}
}
func TestRelationDetails(t *testing.T) {
	f := relationSetup(t)
	body := `{"project_key":"WEB","title":"fresh","request_id":"relation-detail"}`
	for n := 0; n < 2; n++ {
		w := issueCall(f, "POST", "personal", "", body)
		status := 201
		if n == 1 {
			status = 200
		}
		expect(t, w, status, "")
		d := issueData(t, w)
		relationArrays(t, d)
		for _, key := range []string{"children", "blocks", "blocked_by", "relates"} {
			if len(d[key].([]any)) != 0 {
				t.Fatalf("fresh=%v", d)
			}
		}
	}
	relationSQL(t, f, `UPDATE issues SET parent_id=1 WHERE id IN (3,4)`)
	relationSQL(t, f, `UPDATE issues SET parent_id=3 WHERE id=5`)
	relationSQL(t, f, `UPDATE issues SET archived_at='2026-11-30 01:02:03' WHERE id IN (2,4)`)
	for _, edge := range []struct{ a, b, kind string }{{"1", "2", "blocks"}, {"1", "4", "blocks"}, {"3", "1", "blocks"}, {"2", "1", "relates"}, {"1", "4", "relates"}} {
		expect(t, relationCall(f, "POST", "personal", edge.a, edge.b, edge.kind), 200, `"changed":true`)
	}
	check := func(d map[string]any) {
		relationArrays(t, d)
		for key, ids := range map[string][]string{"children": {"3", "4"}, "blocks": {"2", "4"}, "blocked_by": {"3"}, "relates": {"2", "4"}} {
			a := d[key].([]any)
			if len(a) != len(ids) {
				t.Fatalf("%s=%v", key, a)
			}
			for n, id := range ids {
				summary := a[n].(map[string]any)
				archived := any(nil)
				if id == "2" || id == "4" {
					archived = "2026-11-30T01:02:03Z"
				}
				identifier := map[string]string{"2": "APP-1", "3": "WEB-2", "4": "WEB-3"}[id]
				want := map[string]any{"id": id, "identifier": identifier, "title": "issue", "status": "todo", "archived_at": archived}
				if !reflect.DeepEqual(summary, want) {
					t.Fatalf("summary=%v want=%v", summary, want)
				}
			}
		}
	}
	w := issueCall(f, "GET", "personal", "/1", "")
	expect(t, w, 200, "")
	check(issueData(t, w))
	w = issueCall(f, "PATCH", "personal", "/1", `{"version":1,"title":"changed"}`)
	expect(t, w, 200, "")
	check(issueData(t, w))
	for _, id := range []string{"2", "4"} {
		d := issueData(t, issueCall(f, "GET", "personal", "/"+id, ""))
		relationArrays(t, d)
		if d["blocked_by"].([]any)[0].(map[string]any)["id"] != "1" || d["relates"].([]any)[0].(map[string]any)["id"] != "1" {
			t.Fatalf("reverse detail=%v", d)
		}
	}
	for _, d := range page(t, f, "personal", "?include_archived=true").Data {
		for _, key := range []string{"children", "blocks", "blocked_by", "relates"} {
			if _, ok := d[key]; ok {
				t.Fatalf("list gained %s", key)
			}
		}
	}
	expect(t, relationCall(f, "DELETE", "personal", "1", "2", "blocks"), 200, `"changed":true`)
	d := issueData(t, issueCall(f, "GET", "personal", "/2", ""))
	if len(d["blocked_by"].([]any)) != 0 {
		t.Fatal("deleted edge visible")
	}
	expect(t, relationCall(f, "DELETE", "personal", "1", "4", "blocks"), 200, `"changed":true`)
	d = issueData(t, issueCall(f, "GET", "personal", "/1", ""))
	if len(d["blocks"].([]any)) != 0 {
		t.Fatal("deleted blocks visible")
	}
	expect(t, relationCall(f, "DELETE", "personal", "4", "1", "relates"), 200, `"changed":true`)
}

func TestRelationAuthOrigin(t *testing.T) {
	f := relationSetup(t)
	before := updateSnapshot(t, f)
	cookie := f.login("secret").Result().Cookies()[0]
	for _, method := range []string{"POST", "DELETE"} {
		t.Run(method+"auth", func(t *testing.T) {
			expect(t, f.request(method, "/api/workspaces/personal/relations", `{"issue_id":"1","related_issue_id":"2","type":"blocks"}`, origin, "", "", "", nil), 401, "UNAUTHENTICATED")
		})
		for _, o := range []string{"https://evil.test", ""} {
			t.Run(method+"origin"+o, func(t *testing.T) {
				expect(t, f.request(method, "/api/workspaces/personal/relations", `{"issue_id":"1","related_issue_id":"2","type":"blocks"}`, o, "", "", "", cookie), 403, "ORIGIN_REJECTED")
			})
		}
	}
	if before != updateSnapshot(t, f) {
		t.Fatal("auth rejection wrote state")
	}
	relationCount(t, f, `SELECT count(*) FROM issue_relations`, 0)
}

// 送出與現況相同的值時不寫入，但回傳內容仍須與 GET 一致，不能漏掉關聯。
func TestNoopUpdateKeepsRelations(t *testing.T) {
	f := relationSetup(t)
	expect(t, relationCall(f, "POST", "personal", "1", "2", "blocks"), 200, `"changed":true`)
	expect(t, relationCall(f, "POST", "personal", "3", "1", "blocks"), 200, `"changed":true`)
	expect(t, relationCall(f, "POST", "personal", "1", "4", "relates"), 200, `"changed":true`)
	expect(t, issueCall(f, "PATCH", "personal", "/3", `{"version":1,"parent_id":"1"}`), 200, "")
	want := issueData(t, issueCall(f, "GET", "personal", "/1", ""))
	for _, key := range []string{"children", "blocks", "blocked_by", "relates"} {
		if rows, _ := want[key].([]any); len(rows) != 1 {
			t.Fatalf("fixture %s=%v", key, want[key])
		}
	}
	got := issueData(t, issueCall(f, "PATCH", "personal", "/1", `{"version":1,"title":"issue"}`))
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("no-op update\n got=%v\nwant=%v", got, want)
	}
}

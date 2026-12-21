package httpapi_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestIssueUpdateFields(t *testing.T) {
	f := issueSetup(t)
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"old"}`), 201, "")
	w := issueCall(f, "PATCH", "personal", "/web-1", `{"version":1,"title":" new ","description":" detail ","status":"done","priority":4}`)
	expect(t, w, 200, "")
	d := issueData(t, w)
	if d["title"] != "new" || d["description"] != " detail " || d["status"] != "done" || d["priority"] != float64(4) || d["version"] != float64(2) {
		t.Fatalf("detail=%v", d)
	}
	rows, err := f.db.Query(`SELECT field,old_value,new_value,actor FROM activity WHERE field!='created' ORDER BY field`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	want := map[string][2]string{"title": {`"old"`, `"new"`}, "description": {`""`, `" detail "`}, "status": {`"todo"`, `"done"`}, "priority": {`0`, `4`}}
	dateJSON, err := json.Marshal(d["completed_on"])
	if err != nil {
		t.Fatal(err)
	}
	if d["completed_on"] == nil {
		t.Fatal("missing completed_on")
	}
	want["completed_on"] = [2]string{"", string(dateJSON)}
	n := 0
	for rows.Next() {
		var field, new, actor string
		var old sql.NullString
		if err := rows.Scan(&field, &old, &new, &actor); err != nil {
			t.Fatal(err)
		}
		if want[field] != [2]string{old.String, new} || actor != "mcp:ci" || (field == "completed_on" && old.Valid) {
			t.Fatalf("activity %s %v %s %s", field, old, new, actor)
		}
		n++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if n != 5 {
		t.Fatalf("activities=%d", n)
	}
}

func updateSnapshot(t *testing.T, f *fixture) string {
	t.Helper()
	var all []any
	for _, table := range []string{"issues", "issue_labels", "activity"} {
		rows, err := f.db.Query("SELECT * FROM " + table + " ORDER BY 1,2")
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

func TestIssueUpdateParentGuards(t *testing.T) {
	for _, tc := range []struct {
		name, parent string
		code         int
		errorCode    string
	}{
		{"self", "1", 409, "CYCLE_DETECTED"}, {"direct", "2", 409, "CYCLE_DETECTED"}, {"indirect", "3", 409, "CYCLE_DETECTED"}, {"project", "4", 400, "INVALID_ARGUMENT"}, {"workspace", "5", 404, "NOT_FOUND"}, {"missing", "999", 404, "NOT_FOUND"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := issueSetup(t)
			for _, body := range []string{`{"project_key":"WEB","title":"A"}`, `{"project_key":"WEB","title":"B","parent_id":"1"}`, `{"project_key":"WEB","title":"C","parent_id":"2"}`, `{"project_key":"APP","title":"other project"}`} {
				expect(t, issueCall(f, "POST", "personal", "", body), 201, "")
			}
			expect(t, issueCall(f, "POST", "company", "", `{"project_key":"WEB","title":"foreign"}`), 201, "")
			if _, err := f.db.Exec(`INSERT INTO labels(workspace_id,name) VALUES (1,'label')`); err != nil {
				t.Fatal(err)
			}
			before := updateSnapshot(t, f)
			expect(t, issueCall(f, "PATCH", "personal", "/1", fmt.Sprintf(`{"version":1,"title":"changed","parent_id":%q,"label_ids":["1"]}`, tc.parent)), tc.code, tc.errorCode)
			if after := updateSnapshot(t, f); after != before {
				t.Fatalf("partial write: %s", after)
			}
		})
	}
}

func TestIssueUpdateScope(t *testing.T) {
	f := issueSetup(t)
	for _, ws := range []string{"personal", "company"} {
		expect(t, issueCall(f, "POST", ws, "", `{"project_key":"WEB","title":"original"}`), 201, "")
	}
	expect(t, issueCall(f, "POST", "company", "", `{"project_key":"WEB","title":"foreign second"}`), 201, "")
	if _, err := f.db.Exec(`INSERT INTO labels(workspace_id,name) VALUES (1,'local'),(2,'foreign')`); err != nil {
		t.Fatal(err)
	}
	before := updateSnapshot(t, f)
	for _, labels := range []string{`["1","2"]`, `["1","999"]`} {
		expect(t, issueCall(f, "PATCH", "personal", "/1", `{"version":1,"title":"changed","label_ids":`+labels+`}`), 404, "NOT_FOUND")
		if updateSnapshot(t, f) != before {
			t.Fatal("label scope wrote data")
		}
	}
	for _, ref := range []string{"2", "3", "WEB-2", "web-2", "0", "01", "WEB-0", "WEB-01", "missing", "NO-1", "WEB-9223372036854775808"} {
		expect(t, issueCall(f, "PATCH", "personal", "/"+ref, `{"version":1}`), 404, "NOT_FOUND")
		expect(t, issueCall(f, "PATCH", "personal", "/"+ref, `{"version":1,"title":"changed"}`), 404, "NOT_FOUND")
		if updateSnapshot(t, f) != before {
			t.Fatal("issue scope wrote data")
		}
	}
	expect(t, issueCall(f, "PATCH", "missing", "/1", `{"version":1}`), 404, "NOT_FOUND")
}

func TestIssueUpdateArchive(t *testing.T) {
	f := issueSetup(t)
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"parent"}`), 201, "")
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"child","parent_id":"1"}`), 201, "")
	c := f.login("secret").Result().Cookies()[0]
	w := f.request("PATCH", "/api/workspaces/personal/issues/2", `{"version":1,"archived":true}`, origin, "", "", "", c)
	expect(t, w, 200, `"version":2`)
	d := issueData(t, w)
	if d["parent_id"] != "1" || d["status"] != "todo" {
		t.Fatalf("archive changed fields %v", d)
	}
	if _, err := time.Parse("2006-01-02T15:04:05Z", d["archived_at"].(string)); err != nil {
		t.Fatal(err)
	}
	if len(page(t, f, "personal", "").Data) != 1 || len(page(t, f, "personal", "?include_archived=true").Data) != 2 {
		t.Fatal("archive list visibility")
	}
	before := updateSnapshot(t, f)
	expect(t, issueCall(f, "PATCH", "personal", "/2", `{"version":2,"archived":true}`), 200, `"version":2`)
	if updateSnapshot(t, f) != before {
		t.Fatal("archive no-op changed data")
	}
	expect(t, issueCall(f, "PATCH", "personal", "/2", `{"version":2,"archived":false}`), 200, `"archived_at":null`)
	before = updateSnapshot(t, f)
	expect(t, issueCall(f, "PATCH", "personal", "/2", `{"version":3,"archived":false}`), 200, `"version":3`)
	if updateSnapshot(t, f) != before {
		t.Fatal("restore no-op changed data")
	}
	rows, err := f.db.Query(`SELECT actor,old_value,new_value FROM activity WHERE field='archived' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	want := [][3]string{{"user", "false", "true"}, {"mcp:ci", "true", "false"}}
	n := 0
	for rows.Next() {
		var actor, old, new string
		if err := rows.Scan(&actor, &old, &new); err != nil {
			t.Fatal(err)
		}
		if n >= len(want) || want[n] != [3]string{actor, old, new} {
			t.Fatalf("archive audit %s %s %s", actor, old, new)
		}
		n++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("audit rows=%d", n)
	}
}

func TestIssueUpdateRollback(t *testing.T) {
	f := issueSetup(t)
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"parent"}`), 201, "")
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"original","parent_id":"1","label_ids":[]}`), 201, "")
	if _, err := f.db.Exec(`INSERT INTO labels(workspace_id,name) VALUES (1,'old'),(1,'new'); INSERT INTO issue_labels(issue_id,label_id) VALUES (2,1); CREATE TRIGGER fail_update_activity BEFORE INSERT ON activity BEGIN SELECT RAISE(ABORT,'test activity failure'); END`); err != nil {
		t.Fatal(err)
	}
	before := updateSnapshot(t, f)
	expect(t, issueCall(f, "PATCH", "personal", "/2", `{"version":1,"title":"changed","description":"changed","status":"done","priority":4,"parent_id":null,"label_ids":["2"],"archived":true}`), 500, "INTERNAL_ERROR")
	if after := updateSnapshot(t, f); after != before {
		t.Fatalf("failed rollback: %s", after)
	}
}

func TestIssueUpdateAuth(t *testing.T) {
	f := issueSetup(t)
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"original"}`), 201, "")
	before := updateSnapshot(t, f)
	expect(t, f.request("PATCH", "/api/workspaces/personal/issues/1", `{"version":1,"title":"changed"}`, origin, "", "", "", nil), 401, "UNAUTHENTICATED")
	c := f.login("secret").Result().Cookies()[0]
	for _, o := range []string{"https://evil.test", ""} {
		expect(t, f.request("PATCH", "/api/workspaces/personal/issues/1", `{"version":1,"title":"changed"}`, o, "", "", "", c), 403, "ORIGIN_REJECTED")
	}
	if updateSnapshot(t, f) != before {
		t.Fatal("unauthorized write")
	}
}

func TestIssueUpdateParentLabels(t *testing.T) {
	f := issueSetup(t)
	for _, title := range []string{"parent", "child"} {
		expect(t, issueCall(f, "POST", "personal", "", fmt.Sprintf(`{"project_key":"WEB","title":%q,"description":"clear me"}`, title)), 201, "")
	}
	if _, err := f.db.Exec(`INSERT INTO labels(id,workspace_id,name) VALUES (3,1,'zeta'),(10,1,'alpha'),(20,1,'third')`); err != nil {
		t.Fatal(err)
	}
	expect(t, issueCall(f, "PATCH", "personal", "/2", `{"version":1,"parent_id":"1","label_ids":["10","3","10"]}`), 200, `"parent_id":"1"`)
	expect(t, issueCall(f, "PATCH", "personal", "/2", `{"version":2,"parent_id":"1","label_ids":["3","10","3"]}`), 200, `"version":2`)
	expect(t, issueCall(f, "PATCH", "personal", "/2", `{"version":2,"label_ids":["10","20","20"]}`), 200, `"version":3`)
	d := issueData(t, issueCall(f, "GET", "personal", "/2", ""))
	labels := d["labels"].([]any)
	if len(labels) != 2 || labels[0].(map[string]any)["id"] != "10" || labels[1].(map[string]any)["id"] != "20" {
		t.Fatalf("replacement=%v", labels)
	}
	expect(t, issueCall(f, "PATCH", "personal", "/2", `{"version":3,"parent_id":null,"label_ids":[],"description":""}`), 200, `"version":4`)
	d = issueData(t, issueCall(f, "GET", "personal", "/2", ""))
	if d["parent_id"] != nil || d["description"] != "" || len(d["labels"].([]any)) != 0 {
		t.Fatalf("clear=%v", d)
	}
	rows, err := f.db.Query(`SELECT field,old_value,new_value FROM activity WHERE field!='created' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	want := map[string][][2]sql.NullString{
		"parent_id":   {{{}, {String: `"1"`, Valid: true}}, {{String: `"1"`, Valid: true}, {}}},
		"labels":      {{{String: `[]`, Valid: true}, {String: `["3","10"]`, Valid: true}}, {{String: `["3","10"]`, Valid: true}, {String: `["10","20"]`, Valid: true}}, {{String: `["10","20"]`, Valid: true}, {String: `[]`, Valid: true}}},
		"description": {{{String: `"clear me"`, Valid: true}, {String: `""`, Valid: true}}},
	}
	for rows.Next() {
		var field string
		var old, new sql.NullString
		if err := rows.Scan(&field, &old, &new); err != nil {
			t.Fatal(err)
		}
		v := want[field]
		if len(v) == 0 || v[0] != [2]sql.NullString{old, new} {
			t.Fatalf("activity %s %#v %#v", field, old, new)
		}
		want[field] = v[1:]
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for field, v := range want {
		if len(v) != 0 {
			t.Fatalf("missing %s", field)
		}
	}
}

func TestIssueUpdateValidation(t *testing.T) {
	f := issueSetup(t)
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"old"}`), 201, "")
	before := issueCall(f, "GET", "personal", "/1", "").Body.String()
	bodies := []string{`{}`, `null`, `[]`, `{"version":0}`, `{"version":-1}`, `{"version":1.5}`, `{"version":"1"}`}
	for _, field := range []string{"version", "title", "description", "status", "priority", "label_ids", "archived"} {
		bodies = append(bodies, fmt.Sprintf(`{"version":1,%q:null}`, field))
	}
	for _, extra := range []string{`"title":" "`, `"title":1`, `"title":"` + strings.Repeat("中", 201) + `"`, `"description":"` + strings.Repeat("x", 100001) + `"`, `"status":"bad"`, `"status":""`, `"priority":-1`, `"priority":5`, `"priority":1.5`, `"priority":"1"`, `"parent_id":"0"`, `"parent_id":"01"`, `"parent_id":1`, `"label_ids":[null]`, `"label_ids":[1]`, `"label_ids":["bad"]`, `"archived":1`} {
		bodies = append(bodies, `{"version":1,`+extra+`}`)
	}
	for _, field := range []string{"workspace_id", "workspace_key", "project_id", "project_key", "seq", "identifier", "request_id", "created_at", "updated_at", "archived_at", "id", "actor", "author", "unknown"} {
		bodies = append(bodies, fmt.Sprintf(`{"version":1,%q:"forbidden"}`, field))
	}
	bodies = append(bodies, "{\"version\":1,\"title\":\""+string([]byte{0xff})+"\"}")
	for n, body := range bodies {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			expect(t, issueCall(f, "PATCH", "personal", "/1", body), 400, "INVALID_ARGUMENT")
			if after := issueCall(f, "GET", "personal", "/1", "").Body.String(); after != before {
				t.Fatalf("mutation: %s", after)
			}
		})
	}
	expect(t, issueCall(f, "PATCH", "personal", "/1", `{"version":1,"description":"`+strings.Repeat("x", 1<<20)+`"}`), 413, "PAYLOAD_TOO_LARGE")
	var count int
	if err := f.db.QueryRow(`SELECT count(*) FROM activity`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("activities=%d %v", count, err)
	}
}

func TestIssueUpdateVersion(t *testing.T) {
	f := issueSetup(t)
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"old"}`), 201, "")
	before := issueCall(f, "GET", "personal", "/1", "").Body.String()
	expect(t, issueCall(f, "PATCH", "personal", "/1", `{"version":1}`), 200, "")
	if after := issueCall(f, "GET", "personal", "/1", "").Body.String(); after != before {
		t.Fatalf("no-op changed: %s", after)
	}
	expect(t, issueCall(f, "PATCH", "personal", "/1", `{"version":2}`), 409, `"current_version":1`)
	const n = 12
	responses := make(chan *httptest.ResponseRecorder, n)
	start := make(chan struct{})
	for k := 0; k < n; k++ {
		go func(k int) {
			<-start
			responses <- issueCall(f, "PATCH", "personal", "/1", fmt.Sprintf(`{"version":1,"title":"winner-%d"}`, k))
		}(k)
	}
	close(start)
	wins := 0
	var title any
	for k := 0; k < n; k++ {
		w := <-responses
		if w.Code == 200 {
			wins++
			title = issueData(t, w)["title"]
		} else {
			expect(t, w, 409, `"current_version":2`)
		}
	}
	if wins != 1 {
		t.Fatalf("winners=%d", wins)
	}
	d := issueData(t, issueCall(f, "GET", "personal", "/1", ""))
	if d["title"] != title || d["version"] != float64(2) {
		t.Fatalf("winner=%v detail=%v", title, d)
	}
	expect(t, issueCall(f, "PATCH", "personal", "/1", `{"version":1}`), 409, "VERSION_CONFLICT")
	expect(t, issueCall(f, "PATCH", "personal", "/1", fmt.Sprintf(`{"version":2,"title":" %s "}`, title)), 200, "")
	var count int
	if err := f.db.QueryRow(`SELECT count(*) FROM activity WHERE field!='created'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("activities=%d %v", count, err)
	}
}

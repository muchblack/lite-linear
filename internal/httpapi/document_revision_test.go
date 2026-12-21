package httpapi_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDocumentRevisionList(t *testing.T) {
	f := issueSetup(t)
	expect(t, documentCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"one","body":"body1"}`), 201, "")
	expect(t, documentCall(f, "PATCH", "personal", "/1", `{"version":1,"title":"two","body":"body2"}`), 200, "")
	cookie := f.login("secret").Result().Cookies()[0]
	expect(t, f.request("PATCH", "/api/workspaces/personal/documents/1", `{"version":2,"body":"body3"}`, origin, "", "", "", cookie), 200, "")
	expect(t, documentCall(f, "PATCH", "personal", "/1", `{"version":3,"archived":true}`), 200, "")
	before := documentSnapshot(t, f)
	p := documentPage(t, f, "personal", "/1/revisions")
	if len(p.Data) != 3 || p.Next != nil {
		t.Fatalf("page=%+v", p)
	}
	for i, row := range p.Data {
		if row["version"] != float64(3-i) || len(row) != 4 {
			t.Fatalf("row=%v", row)
		}
		if row["title"] != []string{"two", "two", "one"}[i] || row["actor"] != []string{"mcp:ci", "user", "mcp:ci"}[i] {
			t.Fatalf("row=%v", row)
		}
		if _, err := time.Parse(time.RFC3339, row["created_at"].(string)); err != nil {
			t.Fatal(err)
		}
		single := documentCall(f, "GET", "personal", fmt.Sprintf("/1/revisions/%d", 3-i), "")
		expect(t, single, 200, "")
		if issueData(t, single)["actor"] != row["actor"] {
			t.Fatal("single actor differs from list")
		}
	}
	p = documentPage(t, f, "personal", "/1/revisions?limit=2")
	if len(p.Data) != 2 || p.Next == nil {
		t.Fatalf("page=%+v", p)
	}
	last := documentPage(t, f, "personal", "/1/revisions?cursor="+url.QueryEscape(*p.Next))
	if len(last.Data) != 1 || last.Data[0]["version"] != float64(1) || last.Next != nil {
		t.Fatalf("last=%+v", last)
	}
	for _, q := range []string{"limit=0", "limit=101", "limit=x", "unknown=x", "limit=2&limit=2", "cursor=x&cursor=y"} {
		expect(t, documentCall(f, "GET", "personal", "/1/revisions?"+q, ""), 400, "INVALID_ARGUMENT")
	}
	if before != documentSnapshot(t, f) {
		t.Fatal("history read changed data")
	}
	if strings.Contains(f.log.String(), "body1") || strings.Contains(f.log.String(), "body2") {
		t.Fatal("body leaked to logs")
	}
}

func TestDocumentRevisionCursorBinding(t *testing.T) {
	f := commentSetup(t)
	for _, ws := range []string{"personal", "personal", "company"} {
		id := issueData(t, documentCall(f, "POST", ws, "", `{"project_key":"WEB","title":"old"}`))["id"].(string)
		for v := 1; v <= 2; v++ {
			expect(t, documentCall(f, "PATCH", ws, "/"+id, fmt.Sprintf(`{"version":%d,"body":"body%d"}`, v, v)), 200, "")
		}
	}
	p := documentPage(t, f, "personal", "/1/revisions?limit=1")
	if p.Next == nil {
		t.Fatal("missing revision cursor")
	}
	for _, target := range []struct{ ws, id string }{{"personal", "2"}, {"company", "3"}} {
		expect(t, documentCall(f, "GET", target.ws, "/"+target.id+"/revisions?cursor="+url.QueryEscape(*p.Next), ""), 400, "INVALID_CURSOR")
	}
	for n := 0; n < 2; n++ {
		expect(t, issueCall(f, "POST", "personal", "/1/comments", `{"body":"comment"}`), 201, "")
	}
	_, comments := commentPage(t, f, "/1/comments?limit=1")
	_, activity := commentPage(t, f, "/1/activity?limit=1")
	if comments == nil || activity == nil {
		t.Fatal("missing issue cursors")
	}
	for _, cursor := range []string{*comments, *activity, "garbage", ""} {
		expect(t, documentCall(f, "GET", "personal", "/1/revisions?cursor="+url.QueryEscape(cursor), ""), 400, "INVALID_CURSOR")
	}
	raw, _ := base64.RawURLEncoding.DecodeString(*p.Next)
	var c map[string]any
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"v", "kind", "w", "issue", "id"} {
		saved := c[key]
		delete(c, key)
		b, _ := json.Marshal(c)
		expect(t, documentCall(f, "GET", "personal", "/1/revisions?cursor="+base64.RawURLEncoding.EncodeToString(b), ""), 400, "INVALID_CURSOR")
		c[key] = saved
	}
}

func TestDocumentRevisionSingleAndScope(t *testing.T) {
	f := issueSetup(t)
	for _, ws := range []string{"personal", "company"} {
		id := issueData(t, documentCall(f, "POST", ws, "", `{"project_key":"WEB","title":"one","body":"body1"}`))["id"].(string)
		for v := 1; v <= 3; v++ {
			expect(t, documentCall(f, "PATCH", ws, "/"+id, fmt.Sprintf(`{"version":%d,"title":"title%d","body":"body%d"}`, v, v+1, v+1)), 200, "")
		}
		for v := 1; v <= 3; v++ {
			row := issueData(t, documentCall(f, "GET", ws, fmt.Sprintf("/%s/revisions/%d", id, v), ""))
			title := fmt.Sprintf("title%d", v)
			if v == 1 {
				title = "one"
			}
			if row["document_id"] != id || row["version"] != float64(v) || row["title"] != title || row["body"] != fmt.Sprintf("body%d", v) || row["actor"] != "mcp:ci" || len(row) != 6 {
				t.Fatalf("revision=%v", row)
			}
		}
		other := "company"
		if ws == "company" {
			other = "personal"
		}
		for _, suffix := range []string{"/revisions", "/revisions/1"} {
			for _, foreign := range []string{other, "missing"} {
				expect(t, documentCall(f, "GET", foreign, "/"+id+suffix, ""), 404, "NOT_FOUND")
			}
		}
		for _, version := range []string{"4", "0", "-1", "x", "1.5"} {
			expect(t, documentCall(f, "GET", ws, "/"+id+"/revisions/"+version, ""), 404, "NOT_FOUND")
		}
	}
	for _, id := range []string{"999", "x", "0", "01"} {
		for _, suffix := range []string{"/revisions", "/revisions/1"} {
			expect(t, documentCall(f, "GET", "personal", "/"+id+suffix, ""), 404, "NOT_FOUND")
		}
	}
	expect(t, documentCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"empty"}`), 201, "")
	p := documentPage(t, f, "personal", "/3/revisions")
	if !reflect.DeepEqual(p.Data, []map[string]any{}) || p.Next != nil {
		t.Fatalf("empty=%+v", p)
	}
	expect(t, documentCall(f, "GET", "personal", "/3/revisions/1", ""), 404, "NOT_FOUND")
}

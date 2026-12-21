package httpapi_test

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func searchCreate(t *testing.T, f *fixture, ws, title, description string) string {
	t.Helper()
	w := issueCall(f, "POST", ws, "", fmt.Sprintf(`{"project_key":"WEB","title":%q,"description":%q}`, title, description))
	expect(t, w, 201, "")
	return issueData(t, w)["id"].(string)
}

func searchIDs(t *testing.T, f *fixture, ws, query string, want ...string) {
	t.Helper()
	p := page(t, f, ws, "?"+url.Values{"query": {query}}.Encode())
	got := make([]string, 0, len(p.Data))
	for _, d := range p.Data {
		got = append(got, d["id"].(string))
	}
	if len(got) != len(want) || len(got) > 0 && !reflect.DeepEqual(got, want) {
		t.Fatalf("query=%q ids=%v want=%v", query, got, want)
	}
}

func TestIssueSearchLifecycle(t *testing.T) {
	f := issueSetup(t)
	title := searchCreate(t, f, "personal", "alpha report", "")
	description := searchCreate(t, f, "personal", "other", "alpha obsolete")
	searchCreate(t, f, "personal", "unrelated", "")
	searchIDs(t, f, "personal", "alpha", title, description)
	expect(t, issueCall(f, "PATCH", "personal", "/"+title, `{"version":1,"title":"beta report"}`), 200, "")
	searchIDs(t, f, "personal", "alpha", description)
	searchIDs(t, f, "personal", "beta", title)
	expect(t, issueCall(f, "PATCH", "personal", "/"+description, `{"version":1,"description":"alpha"}`), 200, "")
	searchIDs(t, f, "personal", "obsolete")
	expect(t, issueCall(f, "PATCH", "personal", "/"+description, `{"version":2,"description":""}`), 200, "")
	searchIDs(t, f, "personal", "alpha")
	expect(t, issueCall(f, "PATCH", "personal", "/"+title, `{"version":2,"status":"done","priority":2}`), 200, "")
	searchIDs(t, f, "personal", "beta", title)
	for _, command := range []string{"rebuild", "integrity-check"} {
		if _, err := f.db.Exec("INSERT INTO issues_fts(issues_fts) VALUES(?)", command); err != nil {
			t.Fatal(err)
		}
	}
	searchIDs(t, f, "personal", "alpha")
	searchIDs(t, f, "personal", "obsolete")
	searchIDs(t, f, "personal", "beta", title)
}

func TestIssueSearchCJK(t *testing.T) {
	f := issueSetup(t)
	title := searchCreate(t, f, "personal", "修正登入頁面錯誤", "bug")
	description := searchCreate(t, f, "personal", "other", "登入")
	searchIDs(t, f, "personal", "登入", title, description)
	searchIDs(t, f, "personal", "頁面錯", title)
	searchIDs(t, f, "personal", "登出")
	searchIDs(t, f, "personal", "登入 bug", title)
	searchIDs(t, f, "personal", "  登入\t bug\u3000", title)
	for _, word := range []string{"ひらがな", "カタカナ", "한글"} {
		id := searchCreate(t, f, "personal", "prefix"+word+"suffix", "")
		searchIDs(t, f, "personal", word, id)
	}
}

func TestIssueSearchSpecialCharacters(t *testing.T) {
	for _, tc := range []struct {
		query string
		match string
		miss  string
	}{
		{`"`, `literal " quote`, "alpha"},
		{`alpha"`, "alpha", "alphabet"},
		{"100%", "100", "1000"},
		{"%", "100%", "1000"},
		{"_", "a_b", "axb"},
		{"a_b", "a b", "a x b"},
		{`\`, `a\b`, "ab"},
		{"*", "a*b", "ab"},
		{"alpha*", "alpha", "alphabet"},
		{"alpha OR beta", "alpha or beta", "alpha beta"},
		{"NOT alpha", "not alpha", "alpha"},
		{"alpha AND", "alpha and", "alpha"},
		{"NEAR(alpha beta)", "near alpha beta", "alpha beta"},
		{"title:alpha", "title alpha", "alpha"},
		{"-alpha", "alpha", "alphabet"},
		{"^alpha", "alpha", "alphabet"},
		{"(alpha", "alpha", "alphabet"},
		{"user-login", "user login", "user random login"},
		{`foo"bar`, "foo bar", "foo random bar"},
		{"登入%", "登入%失敗", "登入失敗"},
		{"登入_", "登入_失敗", "登入a失敗"},
		{`登入\`, `登入\失敗`, "登入失敗"},
		{"alpha %", "alpha 100%", "alpha 1000"},
	} {
		t.Run(tc.query, func(t *testing.T) {
			f := issueSetup(t)
			id := searchCreate(t, f, "personal", tc.match, "")
			searchCreate(t, f, "personal", tc.miss, "")
			searchIDs(t, f, "personal", tc.query, id)
		})
	}
}

func TestIssueSearchValidation(t *testing.T) {
	f := issueSetup(t)
	for _, query := range []string{
		strings.Repeat("a", 201), strings.Repeat("中", 201),
		" " + strings.Repeat("a", 200), strings.Repeat(" ", 201),
		string([]byte{0xff}),
	} {
		expect(t, issueCall(f, "GET", "personal", "?"+url.Values{"query": {query}}.Encode(), ""), 400, "INVALID_ARGUMENT")
	}
	for _, query := range []string{strings.Repeat("a", 200), strings.Repeat("中", 200)} {
		page(t, f, "personal", "?"+url.Values{"query": {query}}.Encode())
	}
	expect(t, issueCall(f, "GET", "personal", "?query=a&query=a", ""), 400, "INVALID_ARGUMENT")
	expect(t, f.request("GET", "/api/workspaces/personal/issues?query=alpha", "", "", "", "", "", nil), 401, "UNAUTHENTICATED")
}

func TestIssueSearchCursorAndTerms(t *testing.T) {
	f := issueSetup(t)
	first := searchCreate(t, f, "personal", "alpha", "beta")
	second := searchCreate(t, f, "personal", "beta", "alpha")
	searchCreate(t, f, "personal", "alpha", "")
	searchCreate(t, f, "personal", "beta", "")
	searchIDs(t, f, "personal", "alpha beta", first, second)
	searchIDs(t, f, "personal", " \talpha\u3000 beta  ", first, second)
	withQuery := page(t, f, "personal", "?query=alpha&limit=1")
	without := page(t, f, "personal", "?limit=1")
	if withQuery.Next == nil || without.Next == nil {
		t.Fatal("missing cursor")
	}
	for _, tc := range []struct{ query, cursor string }{
		{"beta", *withQuery.Next}, {"", *withQuery.Next}, {"alpha", *without.Next},
	} {
		q := url.Values{"cursor": {tc.cursor}}
		if tc.query != "" {
			q.Set("query", tc.query)
		}
		expect(t, issueCall(f, "GET", "personal", "?"+q.Encode(), ""), 400, "INVALID_CURSOR")
	}
	both := page(t, f, "personal", "?query=alpha+beta&limit=1")
	if both.Next == nil {
		t.Fatal("missing multi-term cursor")
	}
	p := page(t, f, "personal", "?"+url.Values{"query": {" alpha\t beta "}, "cursor": {*both.Next}}.Encode())
	if len(p.Data) != 1 || p.Data[0]["id"] != second {
		t.Fatalf("normalized cursor: %v", p)
	}
	legacyFilter := fmt.Sprintf("%x", sha256.Sum256([]byte(`["","",null,"",false]`)))
	legacy := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"v":1,"w":1,"f":%q,"p":0,"id":%s}`, legacyFilter, first)))
	if *without.Next != legacy {
		t.Fatalf("no-query cursor changed: %s", *without.Next)
	}
	for _, query := range []string{"", " \t\u3000"} {
		plain := issueCall(f, "GET", "personal", "?limit=1", "").Body.String()
		blank := issueCall(f, "GET", "personal", "?"+url.Values{"limit": {"1"}, "query": {query}}.Encode(), "").Body.String()
		if blank != plain {
			t.Fatalf("blank query changed response: %s != %s", blank, plain)
		}
		q := url.Values{"cursor": {legacy}, "query": {query}}
		page(t, f, "personal", "?"+q.Encode())
	}
}

func TestIssueSearchWorkspaceScope(t *testing.T) {
	f := issueSetup(t)
	want := map[string]string{}
	for _, ws := range []string{"personal", "company"} {
		want[ws] = searchCreate(t, f, ws, "alpha 登入", "")
	}
	for _, ws := range []string{"personal", "company"} {
		for _, query := range []string{"alpha", "登入"} {
			for _, key := range []string{"", "WEB"} {
				t.Run(ws+"/"+query+"/"+key, func(t *testing.T) {
					q := url.Values{"query": {query}}
					if key != "" {
						q.Set("project_key", key)
					}
					p := page(t, f, ws, "?"+q.Encode())
					if len(p.Data) != 1 || p.Data[0]["id"] != want[ws] || p.Data[0]["workspace_key"] != ws {
						t.Fatalf("workspace leak: %v", p.Data)
					}
				})
			}
		}
	}
}

func TestIssueSearchFiltersAndPages(t *testing.T) {
	f := listSetup(t)
	for id := 1; id <= 14; id++ {
		ws := "personal"
		if id == 14 {
			ws = "company"
		}
		expect(t, issueCall(f, "PATCH", ws, fmt.Sprintf("/%d", id), `{"version":1,"title":"alpha 登入"}`), 200, "")
	}
	expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"APP","title":"unrelated","status":"done","priority":2,"label_ids":["1"]}`), 201, "")
	for _, query := range []string{"alpha", "登入"} {
		t.Run(query, func(t *testing.T) {
			for _, tc := range []struct {
				filter string
				value  string
				count  int
			}{
				{"project_key", "WEB", 6},
				{"status", "done", 6},
				{"priority", "2", 10},
				{"label", "bug", 6},
				{"include_archived", "true", 13},
			} {
				q := url.Values{"query": {query}, tc.filter: {tc.value}}
				p := page(t, f, "personal", "?"+q.Encode())
				if len(p.Data) != tc.count {
					t.Fatalf("%s count=%d want=%d", tc.filter, len(p.Data), tc.count)
				}
			}
			q := url.Values{"query": {query}, "project_key": {"APP"}, "status": {"done"}, "priority": {"2"}, "label": {"bug"}, "limit": {"1"}}
			var ids []string
			for {
				p := page(t, f, "personal", "?"+q.Encode())
				for _, d := range p.Data {
					ids = append(ids, d["id"].(string))
				}
				if p.Next == nil {
					break
				}
				if len(ids) > 4 {
					t.Fatal("filtered pagination loop")
				}
				q.Set("cursor", *p.Next)
			}
			if !reflect.DeepEqual(ids, []string{"5", "7", "9", "11"}) {
				t.Fatalf("combined filters ids=%v", ids)
			}
			q = url.Values{"query": {query}, "limit": {"1"}}
			seen := map[string]bool{}
			lastPriority, lastID := -1, int64(0)
			for {
				p := page(t, f, "personal", "?"+q.Encode())
				for _, d := range p.Data {
					id := d["id"].(string)
					n, _ := strconv.ParseInt(id, 10, 64)
					priority := int(d["priority"].(float64))
					if seen[id] || priority < lastPriority || priority == lastPriority && n <= lastID || d["archived_at"] != nil || d["workspace_key"] != "personal" || d["title"] != "alpha 登入" {
						t.Fatalf("bad page=%v", d)
					}
					seen[id] = true
					lastPriority, lastID = priority, n
				}
				if p.Next == nil {
					break
				}
				if len(seen) > 12 {
					t.Fatal("pagination loop")
				}
				q.Set("cursor", *p.Next)
			}
			if len(seen) != 12 {
				t.Fatalf("paged count=%d want=12", len(seen))
			}
		})
	}
}

package httpapi_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestDocumentSearchCursor(t *testing.T) {
	f := issueSetup(t)
	first := documentSearchCreate(t, f, "personal", "WEB", "alpha beta", "")
	second := documentSearchCreate(t, f, "personal", "WEB", "alpha beta", "")
	third := documentSearchCreate(t, f, "personal", "WEB", "alpha beta", "")
	documentSearchCreate(t, f, "personal", "WEB", "unrelated", "")
	// 明確固定時間，驗證 updated_at 優先於 id，並涵蓋同時間的 id 排序。
	if _, err := f.db.Exec(`UPDATE documents SET updated_at=CASE WHEN id=? THEN '2026-12-01 02:00:00' ELSE '2026-12-01 01:00:00' END`, first); err != nil {
		t.Fatal(err)
	}
	q := url.Values{"query": {"alpha beta"}, "limit": {"1"}}
	p := documentPage(t, f, "personal", "?"+q.Encode())
	if p.Next == nil || len(p.Data) != 1 || p.Data[0]["id"] != first {
		t.Fatalf("first page=%v", p)
	}
	cursor := *p.Next
	for _, query := range []string{"beta", ""} {
		expect(t, documentCall(f, "GET", "personal", "?"+url.Values{"query": {query}, "cursor": {cursor}}.Encode(), ""), 400, "INVALID_CURSOR")
	}
	for _, field := range []string{"f", "w", "v"} {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			t.Fatal(err)
		}
		var c map[string]any
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatal(err)
		}
		delete(c, field)
		raw, _ = json.Marshal(c)
		bad := base64.RawURLEncoding.EncodeToString(raw)
		expect(t, documentCall(f, "GET", "personal", "?"+url.Values{"query": {"alpha beta"}, "cursor": {bad}}.Encode(), ""), 400, "INVALID_CURSOR")
	}
	got := []string{first}
	for p.Next != nil {
		q.Set("cursor", *p.Next)
		q.Set("query", " alpha\t beta\u3000")
		p = documentPage(t, f, "personal", "?"+q.Encode())
		for _, d := range p.Data {
			got = append(got, d["id"].(string))
		}
		if len(got) > 3 {
			t.Fatal("pagination repeats rows")
		}
	}
	if !reflect.DeepEqual(got, []string{first, third, second}) {
		t.Fatalf("order=%v", got)
	}
	plain := documentPage(t, f, "personal", "?limit=1")
	legacyFilter := fmt.Sprintf("%x", sha256.Sum256([]byte(`["",false]`)))
	legacy := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"v":1,"w":1,"f":%q,"t":"2026-12-01 02:00:00","id":%s}`, legacyFilter, first)))
	if plain.Next == nil || *plain.Next != legacy {
		t.Fatalf("legacy cursor changed: %v", plain.Next)
	}
	expect(t, documentCall(f, "GET", "personal", "?"+url.Values{"query": {"alpha beta"}, "cursor": {legacy}}.Encode(), ""), 400, "INVALID_CURSOR")
	for _, query := range []string{"", " \t\u3000"} {
		blank := documentPage(t, f, "personal", "?"+url.Values{"query": {query}, "limit": {"1"}}.Encode())
		if !reflect.DeepEqual(blank, plain) {
			t.Fatal("blank query changed response")
		}
		documentPage(t, f, "personal", "?"+url.Values{"query": {query}, "cursor": {legacy}}.Encode())
	}
}

func documentSearchCreate(t *testing.T, f *fixture, ws, project, title, body string) string {
	t.Helper()
	w := documentCall(f, "POST", ws, "", fmt.Sprintf(`{"project_key":%q,"title":%q,"body":%q}`, project, title, body))
	expect(t, w, 201, "")
	return issueData(t, w)["id"].(string)
}

func TestDocumentSearchValidation(t *testing.T) {
	f := issueSetup(t)
	for _, query := range []string{strings.Repeat("a", 201), strings.Repeat("中", 201), strings.Repeat(" ", 201), string([]byte{0xff})} {
		expect(t, documentCall(f, "GET", "personal", "?"+url.Values{"query": {query}}.Encode(), ""), 400, "INVALID_ARGUMENT")
	}
	for _, query := range []string{strings.Repeat("a", 200), strings.Repeat("中", 200)} {
		documentPage(t, f, "personal", "?"+url.Values{"query": {query}}.Encode())
	}
	expect(t, documentCall(f, "GET", "personal", "?query=a&query=a", ""), 400, "INVALID_ARGUMENT")
}

func TestDocumentSearchSpecialCharacters(t *testing.T) {
	for _, tc := range []struct{ query, match, miss string }{
		{`%`, `100%`, `1000`},
		{`_`, `a_b`, `axb`},
		{`\`, `a\b`, `ab`},
		{`規格%`, `規格%書`, `規格書`},
		{`規格_`, `規格_書`, `規格a書`},
		{`規格\`, `規格\書`, `規格書`},
		{`alpha %`, `alpha 100%`, `alpha 1000`},
		{`"`, `literal " quote`, `alpha`},
		{`alpha"`, `alpha`, `alphabet`},
		{`alpha AND`, `alpha and`, `alpha`},
		{`NEAR(alpha beta)`, `near alpha beta`, `alpha beta`},
		{`alpha*`, `alpha`, `alphabet`},
		{`-alpha`, `alpha`, `alphabet`},
		{`foo"bar`, `foo bar`, `foo random bar`},
		{`ひらがな`, `prefixひらがなsuffix`, `other`},
		{`カタカナ`, `prefixカタカナsuffix`, `other`},
		{`한글`, `prefix한글suffix`, `other`},
	} {
		t.Run(tc.query, func(t *testing.T) {
			f := issueSetup(t)
			id := documentSearchCreate(t, f, "personal", "WEB", "title", tc.match)
			documentSearchCreate(t, f, "personal", "WEB", "title", tc.miss)
			documentSearchIDs(t, f, "personal", url.Values{"query": {tc.query}}, id)
		})
	}
}

func documentSearchIDs(t *testing.T, f *fixture, ws string, q url.Values, want ...string) {
	t.Helper()
	p := documentPage(t, f, ws, "?"+q.Encode())
	got := make([]string, 0, len(p.Data))
	for _, d := range p.Data {
		if _, ok := d["body"]; ok {
			t.Fatal("list exposes body")
		}
		got = append(got, d["id"].(string))
	}
	if len(got) != len(want) || len(got) > 0 && !reflect.DeepEqual(got, want) {
		t.Fatalf("query=%v ids=%v want=%v", q, got, want)
	}
}

func TestDocumentSearchFTS(t *testing.T) {
	f := issueSetup(t)
	title := documentSearchCreate(t, f, "personal", "WEB", "alpha 規格書", "beta")
	body := documentSearchCreate(t, f, "personal", "APP", "other", "alpha beta 規格")
	documentSearchCreate(t, f, "personal", "WEB", "alphabet", "unrelated")
	documentSearchCreate(t, f, "company", "WEB", "alpha beta 規格", "")
	for _, query := range []string{"alpha", "alpha beta", "規格", "規格 alpha", " \talpha\u3000beta "} {
		documentSearchIDs(t, f, "personal", url.Values{"query": {query}}, body, title)
		documentSearchIDs(t, f, "personal", url.Values{"query": {query}, "project_key": {"WEB"}}, title)
	}
	expect(t, documentCall(f, "PATCH", "personal", "/"+title, `{"version":1,"title":"gamma"}`), 200, "")
	documentSearchIDs(t, f, "personal", url.Values{"query": {"alpha"}}, body)
	documentSearchIDs(t, f, "personal", url.Values{"query": {"gamma"}}, title)
	expect(t, documentCall(f, "PATCH", "personal", "/"+body, `{"version":1,"body":"delta"}`), 200, "")
	documentSearchIDs(t, f, "personal", url.Values{"query": {"alpha"}})
	documentSearchIDs(t, f, "personal", url.Values{"query": {"delta"}}, body)
	expect(t, documentCall(f, "PATCH", "personal", "/"+body, `{"version":2,"archived":true}`), 200, "")
	documentSearchIDs(t, f, "personal", url.Values{"query": {"delta"}})
	documentSearchIDs(t, f, "personal", url.Values{"query": {"delta"}, "include_archived": {"true"}}, body)
	expect(t, documentCall(f, "PATCH", "personal", "/"+body, `{"version":3,"archived":false}`), 200, "")
	documentSearchIDs(t, f, "personal", url.Values{"query": {"delta"}}, body)
}

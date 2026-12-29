package httpapi_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/muchblack/lite-linear/internal/config"
	"github.com/muchblack/lite-linear/internal/httpapi"
	"github.com/muchblack/lite-linear/internal/store"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"testing"
)

type mcpTransport struct{}

func (mcpTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = "ll.example.com"
	r.Header.Set("Authorization", "Bearer api-secret")
	return http.DefaultTransport.RoundTrip(r)
}
func mcpSession(t *testing.T, f *fixture) *mcp.ClientSession {
	t.Helper()
	srv := httptest.NewServer(f.h)
	t.Cleanup(srv.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: mcpTransport{}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}
func TestMCPListDocuments(t *testing.T) {
	f := agentFixture(t)
	for _, title := range []string{"one", "two", "archived"} {
		d := restMCP(t, f, "POST", "/api/workspaces/work/documents", `{"project_key":"ABC","title":"`+title+`","body":"full text"}`)["data"].(map[string]any)
		if title == "archived" {
			restMCP(t, f, "PATCH", "/api/workspaces/work/documents/"+d["id"].(string), `{"version":1,"archived":true}`)
		}
	}
	session := mcpSession(t, f)
	for _, args := range []string{`{}`, `{"workspace_key":null}`, `{"workspace_key":1}`, `{"workspace_key":"work","unknown":1}`} {
		callMCP(t, session, "list_documents", args, "INVALID_ARGUMENT")
	}
	callMCP(t, session, "list_documents", `{"workspace_key":"missing"}`, "NOT_FOUND")
	for _, bad := range []string{`"limit":0`, `"limit":101`, `"limit":null`, `"limit":1.5`, `"limit":"1"`, `"include_archived":1`, `"query":1`, `"query":"` + strings.Repeat("中", 201) + `"`} {
		callMCP(t, session, "list_documents", `{"workspace_key":"work",`+bad+`}`, "INVALID_ARGUMENT")
	}
	for _, project := range []string{"", "   ", "missing"} {
		callMCP(t, session, "list_documents", `{"workspace_key":"work","project_key":"`+project+`"}`, "NOT_FOUND")
	}
	for _, archived := range []bool{false, true} {
		args := fmt.Sprintf(`{"workspace_key":"work","project_key":"ABC","include_archived":%t}`, archived)
		got := callMCP(t, session, "list_documents", args, "")
		want := restMCP(t, f, "GET", fmt.Sprintf("/api/workspaces/work/documents?project_key=ABC&include_archived=%t", archived), "")
		count := 2
		if archived {
			count = 3
		}
		if !reflect.DeepEqual(got, want) || len(got["data"].([]any)) != count {
			t.Fatalf("list differs: %v %v", got, want)
		}
		for _, item := range got["data"].([]any) {
			if _, hasBody := item.(map[string]any)["body"]; hasBody {
				t.Fatal("list exposes body")
			}
		}
	}
	defaultList := callMCP(t, session, "list_documents", `{"workspace_key":"work"}`, "")
	if !reflect.DeepEqual(defaultList, restMCP(t, f, "GET", "/api/workspaces/work/documents", "")) || len(defaultList["data"].([]any)) != 2 {
		t.Fatal(defaultList)
	}
	args := `{"workspace_key":"work","project_key":"ABC","include_archived":true,"limit":1}`
	page := callMCP(t, session, "list_documents", args, "")
	if !reflect.DeepEqual(page, restMCP(t, f, "GET", "/api/workspaces/work/documents?project_key=ABC&include_archived=true&limit=1", "")) {
		t.Fatal(page)
	}
	cursor := page["next_cursor"].(string)
	for _, bad := range []string{`{"workspace_key":"other","project_key":"ABC","include_archived":true`, `{"workspace_key":"work","include_archived":true`, `{"workspace_key":"work","project_key":"ABC"`} {
		callMCP(t, session, "list_documents", bad+`,"cursor":"`+cursor+`"}`, "INVALID_CURSOR")
	}
	next := callMCP(t, session, "list_documents", strings.TrimSuffix(args, "}")+`,"cursor":"`+cursor+`"}`, "")
	want := restMCP(t, f, "GET", "/api/workspaces/work/documents?project_key=ABC&include_archived=true&limit=1&cursor="+url.QueryEscape(cursor), "")
	if !reflect.DeepEqual(next, want) || reflect.DeepEqual(page["data"], next["data"]) {
		t.Fatalf("page did not advance: %v %v", page, next)
	}
}

func TestMCPDocumentSearch(t *testing.T) {
	f := agentFixture(t)
	for _, doc := range []struct{ title, body string }{{"alpha", "規格"}, {"規格", "beta"}, {"unrelated", ""}} {
		restMCP(t, f, "POST", "/api/workspaces/work/documents", fmt.Sprintf(`{"project_key":"ABC","title":%q,"body":%q}`, doc.title, doc.body))
	}
	session := mcpSession(t, f)
	for _, tc := range []struct {
		query string
		count int
	}{{"alpha", 1}, {"規格", 2}, {"規格 alpha", 1}, {" \t\u3000", 3}, {"AND", 0}, {`"`, 0}} {
		args, _ := json.Marshal(map[string]any{"workspace_key": "work", "query": tc.query})
		got := callMCP(t, session, "list_documents", string(args), "")
		want := restMCP(t, f, "GET", "/api/workspaces/work/documents?"+url.Values{"query": {tc.query}}.Encode(), "")
		if !reflect.DeepEqual(got, want) || len(got["data"].([]any)) != tc.count {
			t.Fatalf("query=%q MCP=%v REST=%v", tc.query, got, want)
		}
	}
	callMCP(t, session, "list_documents", `{"workspace_key":"work","query":"`+strings.Repeat("中", 201)+`"}`, "INVALID_ARGUMENT")
	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "list_documents" {
			raw, _ := json.Marshal(tool.InputSchema)
			var schema struct {
				Properties map[string]struct{ Type string }
			}
			if json.Unmarshal(raw, &schema) != nil || schema.Properties["query"].Type != "string" {
				t.Fatalf("query schema=%s", raw)
			}
			for _, word := range []string{"query", "keyword", "Chinese"} {
				if !strings.Contains(tool.Description, word) {
					t.Fatalf("description missing %q", word)
				}
			}
			return
		}
	}
	t.Fatal("list_documents schema missing")
}

func TestMCPGetDocument(t *testing.T) {
	f := agentFixture(t)
	d := restMCP(t, f, "POST", "/api/workspaces/work/documents", `{"project_key":"ABC","title":"read","body":"full text"}`)["data"].(map[string]any)
	id := d["id"].(string)
	session := mcpSession(t, f)
	for _, args := range []string{`{}`, `{"workspace_key":null}`, `{"workspace_key":1}`, `{"workspace_key":"work","id":"1","unknown":1}`, `{"workspace_key":"work","id":null}`, `{"workspace_key":"work"}`} {
		callMCP(t, session, "get_document", args, "INVALID_ARGUMENT")
	}
	for _, args := range []string{`{"workspace_key":"missing","id":"` + id + `"}`, `{"workspace_key":"other","id":"` + id + `"}`, `{"workspace_key":"work","id":"ABC-1"}`, `{"workspace_key":"work","id":"99999"}`} {
		callMCP(t, session, "get_document", args, "NOT_FOUND")
	}
	got := callMCP(t, session, "get_document", `{"workspace_key":"work","id":"`+id+`"}`, "")
	want := restMCP(t, f, "GET", "/api/workspaces/work/documents/"+id, "")
	if !reflect.DeepEqual(got, want) || got["data"].(map[string]any)["body"] != "full text" {
		t.Fatalf("get differs: %v %v", got, want)
	}
}

func TestMCPCreateDocument(t *testing.T) {
	f := setup(t)
	for _, ws := range []string{"work", "other"} {
		restMCP(t, f, "POST", "/api/workspaces", `{"key":"`+ws+`","name":"Work"}`)
		restMCP(t, f, "POST", "/api/workspaces/"+ws+"/projects", `{"key":"ABC","name":"ABC"}`)
	}
	session := mcpSession(t, f)
	for _, args := range []string{`{}`, `{"workspace_key":null}`, `{"workspace_key":1}`, `{"workspace_key":"work","unknown":1}`, `{"workspace_key":"work","title":"missing project"}`, `{"workspace_key":"work","project_key":"ABC"}`} {
		callMCP(t, session, "save_document", args, "INVALID_ARGUMENT")
	}
	callMCP(t, session, "save_document", `{"workspace_key":"missing","project_key":"ABC","title":"x"}`, "NOT_FOUND")
	for _, field := range []string{"workspace_key", "id", "project_key", "title", "body", "request_id", "version", "archived"} {
		callMCP(t, session, "save_document", `{"workspace_key":"work","project_key":"ABC","title":"valid","`+field+`":null}`, "INVALID_ARGUMENT")
	}
	for _, bad := range []string{`"version":1`, `"archived":false`, `"actor":"forged"`} {
		callMCP(t, session, "save_document", `{"workspace_key":"work","project_key":"ABC","title":"valid",`+bad+`}`, "INVALID_ARGUMENT")
	}
	args := `{"workspace_key":"work","project_key":"ABC","title":"created","body":"private-mcp-document-body","request_id":"doc-retry"}`
	first := callMCP(t, session, "save_document", args, "")
	d := first["data"].(map[string]any)
	id := d["id"].(string)
	if first["replayed"] != false || !reflect.DeepEqual(d, restMCP(t, f, "GET", "/api/workspaces/work/documents/"+id, "")["data"]) {
		t.Fatal(first)
	}
	seen := false
	for _, line := range strings.Split(f.log.String(), "\n") {
		if strings.Contains(line, "Document 已建立") && strings.Contains(line, "actor=mcp:ci") && strings.Contains(line, "entity=document") {
			seen = true
		}
	}
	if !seen || strings.Contains(f.log.String(), "private-mcp-document-body") {
		t.Fatalf("unsafe or missing creation log: %s", f.log.String())
	}
	replay := callMCP(t, session, "save_document", args, "")
	if replay["replayed"] != true || !reflect.DeepEqual(replay["data"], d) {
		t.Fatal(replay)
	}
	list := restMCP(t, f, "GET", "/api/workspaces/work/documents", "")
	if len(list["data"].([]any)) != 1 {
		t.Fatal("replay created another document", list)
	}
	callMCP(t, session, "save_document", strings.Replace(args, "created", "changed", 1), "IDEMPOTENCY_CONFLICT")
	callMCP(t, session, "save_document", strings.Replace(args, `"work"`, `"other"`, 1), "IDEMPOTENCY_CONFLICT")
	empty := callMCP(t, session, "save_document", `{"workspace_key":"work","project_key":"ABC","title":"empty body"}`, "")
	if empty["data"].(map[string]any)["body"] != "" || empty["replayed"] != false {
		t.Fatal(empty)
	}
}

func TestMCPUpdateDocument(t *testing.T) {
	f := agentFixture(t)
	d := restMCP(t, f, "POST", "/api/workspaces/work/documents", `{"project_key":"ABC","title":"old","body":"old body"}`)["data"].(map[string]any)
	id := d["id"].(string)
	path := "/api/workspaces/work/documents/" + id
	session := mcpSession(t, f)
	args := `{"workspace_key":"work","id":"` + id + `","version":1,"title":"updated","body":"new body"}`
	got := callMCP(t, session, "save_document", args, "")
	data := got["data"].(map[string]any)
	if got["replayed"] != false || data["version"] != float64(2) || data["title"] != "updated" || data["body"] != "new body" || !reflect.DeepEqual(data, restMCP(t, f, "GET", path, "")["data"]) {
		t.Fatal(got)
	}
	var actor string
	if err := f.db.QueryRow(`SELECT actor FROM document_revisions WHERE document_id=? AND version=1`, id).Scan(&actor); err != nil || actor != "mcp:agent1" {
		t.Fatalf("revision actor=%q: %v", actor, err)
	}
	conflict := callMCP(t, session, "save_document", args, "VERSION_CONFLICT")["error"].(map[string]any)
	w := f.request("PATCH", path, `{"version":1,"title":"updated","body":"new body"}`, "", "Bearer api-secret", "", "", nil)
	expect(t, w, 409, "VERSION_CONFLICT")
	var rest map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &rest); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(conflict["details"], rest["error"].(map[string]any)["details"]) || conflict["details"].(map[string]any)["current_version"] != float64(2) {
		t.Fatal(conflict, rest)
	}
	for _, change := range []struct {
		version  int
		archived bool
	}{{2, true}, {3, false}} {
		got = callMCP(t, session, "save_document", fmt.Sprintf(`{"workspace_key":"work","id":"%s","version":%d,"archived":%t}`, id, change.version, change.archived), "")
		data = got["data"].(map[string]any)
		if (data["archived_at"] != nil) != change.archived || data["version"] != float64(change.version+1) || !reflect.DeepEqual(data, restMCP(t, f, "GET", path, "")["data"]) {
			t.Fatal(got)
		}
	}
	noop := callMCP(t, session, "save_document", `{"workspace_key":"work","id":"`+id+`","version":4}`, "")
	if !reflect.DeepEqual(noop, got) {
		t.Fatal("no-op changed document", noop, got)
	}
	callMCP(t, session, "save_document", `{"workspace_key":"other","id":"`+id+`","version":4}`, "NOT_FOUND")
	callMCP(t, session, "save_document", `{"workspace_key":"work","id":"`+id+`"}`, "INVALID_ARGUMENT")
	for _, bad := range []string{`"project_key":"ABC"`, `"request_id":"retry"`, `"actor":"forged"`, `"version":1.5`} {
		callMCP(t, session, "save_document", `{"workspace_key":"work","id":"`+id+`","version":4,`+bad+`}`, "INVALID_ARGUMENT")
	}
	for _, field := range []string{"workspace_key", "id", "project_key", "title", "body", "request_id", "version", "archived"} {
		callMCP(t, session, "save_document", `{"workspace_key":"work","id":"`+id+`","version":4,"`+field+`":null}`, "INVALID_ARGUMENT")
	}
}

func TestIssueTimeMCP(t *testing.T) {
	f := agentFixture(t)
	session := mcpSession(t, f)
	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name != "save_issue" {
			continue
		}
		raw, _ := json.Marshal(tool.InputSchema)
		// 只解碼新欄位，其他欄位的 type 仍是字串。
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			t.Fatal(err)
		}
		var props map[string]json.RawMessage
		if err := json.Unmarshal(obj["properties"], &props); err != nil {
			t.Fatal(err)
		}
		for key, kind := range map[string]string{"estimate_hours": "number", "actual_hours": "number", "started_on": "string", "completed_on": "string"} {
			var field struct{ Type []string }
			if err := json.Unmarshal(props[key], &field); err != nil || !reflect.DeepEqual(field.Type, []string{kind, "null"}) {
				t.Fatalf("schema %s: %s (%v)", key, props[key], err)
			}
		}
	}
	const values = `"estimate_hours":1.5,"actual_hours":0.25,"started_on":"2026-12-01","completed_on":"2026-12-07"`
	created := callMCP(t, session, "save_issue", `{"workspace_key":"work","project_key":"ABC","title":"time",`+values+`}`, "")["data"].(map[string]any)
	want := map[string]any{"estimate_hours": 1.5, "actual_hours": 0.25, "started_on": "2026-12-01", "completed_on": "2026-12-07"}
	check := func(d map[string]any) {
		t.Helper()
		for k, v := range want {
			got, ok := d[k]
			if !ok || got != v {
				t.Fatalf("%s=%v want %v", k, got, v)
			}
		}
	}
	check(created)
	check(callMCP(t, session, "get_issue", `{"workspace_key":"work","id":"ABC-1"}`, "")["data"].(map[string]any))
	check(callMCP(t, session, "list_issues", `{"workspace_key":"work"}`, "")["data"].([]any)[0].(map[string]any))
	callMCP(t, session, "save_issue", `{"workspace_key":"work","id":"ABC-1","version":1,"estimate_hours":2,"actual_hours":3,"started_on":"2026-12-02","completed_on":"2026-12-08"}`, "")
	want["estimate_hours"], want["actual_hours"], want["started_on"], want["completed_on"] = float64(2), float64(3), "2026-12-02", "2026-12-08"
	check(callMCP(t, session, "get_issue", `{"workspace_key":"work","id":"ABC-1"}`, "")["data"].(map[string]any))
	const nulls = `"estimate_hours":null,"actual_hours":null,"started_on":null,"completed_on":null`
	for k := range want {
		want[k] = nil
	}
	check(callMCP(t, session, "save_issue", `{"workspace_key":"work","id":"ABC-1","version":2,`+nulls+`}`, "")["data"].(map[string]any))
	check(callMCP(t, session, "save_issue", `{"workspace_key":"work","project_key":"ABC","title":"null",`+nulls+`}`, "")["data"].(map[string]any))
	callMCP(t, session, "save_issue", `{"workspace_key":"work","project_key":"ABC","title":"parent","parent_id":null}`, "INVALID_ARGUMENT")
	for _, extra := range []string{`"estimate_hours":1.3`, `"actual_hours":-1`, `"estimate_hours":"2"`, `"started_on":"2026-02-30"`, `"completed_on":1`, `"started_on":"2026-12-08","completed_on":"2026-12-07"`} {
		callMCP(t, session, "save_issue", `{"workspace_key":"work","project_key":"ABC","title":"bad",`+extra+`}`, "INVALID_ARGUMENT")
		callMCP(t, session, "save_issue", `{"workspace_key":"work","id":"ABC-1","version":3,`+extra+`}`, "INVALID_ARGUMENT")
	}
}

func TestIssueTokensMCP(t *testing.T) {
	f := agentFixture(t)
	session := mcpSession(t, f)
	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name != "save_issue" {
			continue
		}
		raw, _ := json.Marshal(tool.InputSchema)
		// 只解碼新欄位，其他欄位的 type 仍是字串。
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			t.Fatal(err)
		}
		var props map[string]json.RawMessage
		if err := json.Unmarshal(obj["properties"], &props); err != nil {
			t.Fatal(err)
		}
		for key, kind := range map[string]string{"tokens_claude": "integer", "tokens_codex": "integer", "tokens_agy": "integer"} {
			var field struct{ Type []string }
			if err := json.Unmarshal(props[key], &field); err != nil || !reflect.DeepEqual(field.Type, []string{kind, "null"}) {
				t.Fatalf("schema %s: %s (%v)", key, props[key], err)
			}
		}
	}
	const values = `"tokens_claude":100,"tokens_codex":0,"tokens_agy":9007199254740991`
	created := callMCP(t, session, "save_issue", `{"workspace_key":"work","project_key":"ABC","title":"time",`+values+`}`, "")["data"].(map[string]any)
	want := map[string]any{"tokens_claude": float64(100), "tokens_codex": float64(0), "tokens_agy": float64(9007199254740991)}
	check := func(d map[string]any) {
		t.Helper()
		for k, v := range want {
			got, ok := d[k]
			if !ok || got != v {
				t.Fatalf("%s=%v want %v", k, got, v)
			}
		}
	}
	check(created)
	check(callMCP(t, session, "get_issue", `{"workspace_key":"work","id":"ABC-1"}`, "")["data"].(map[string]any))
	check(callMCP(t, session, "list_issues", `{"workspace_key":"work"}`, "")["data"].([]any)[0].(map[string]any))
	callMCP(t, session, "save_issue", `{"workspace_key":"work","id":"ABC-1","version":1,"tokens_claude":200,"tokens_codex":300,"tokens_agy":400}`, "")
	want["tokens_claude"], want["tokens_codex"], want["tokens_agy"] = float64(200), float64(300), float64(400)
	check(callMCP(t, session, "get_issue", `{"workspace_key":"work","id":"ABC-1"}`, "")["data"].(map[string]any))
	const nulls = `"tokens_claude":null,"tokens_codex":null,"tokens_agy":null`
	for k := range want {
		want[k] = nil
	}
	check(callMCP(t, session, "save_issue", `{"workspace_key":"work","id":"ABC-1","version":2,`+nulls+`}`, "")["data"].(map[string]any))
	check(callMCP(t, session, "save_issue", `{"workspace_key":"work","project_key":"ABC","title":"null",`+nulls+`}`, "")["data"].(map[string]any))
	callMCP(t, session, "save_issue", `{"workspace_key":"work","project_key":"ABC","title":"parent","parent_id":null}`, "INVALID_ARGUMENT")
	for _, extra := range []string{`"tokens_claude":1.5`, `"tokens_codex":-1`, `"tokens_agy":"100"`, `"tokens_agy":true`, `"tokens_claude":9007199254740992`} {
		callMCP(t, session, "save_issue", `{"workspace_key":"work","project_key":"ABC","title":"bad",`+extra+`}`, "INVALID_ARGUMENT")
		callMCP(t, session, "save_issue", `{"workspace_key":"work","id":"ABC-1","version":3,`+extra+`}`, "INVALID_ARGUMENT")
	}
}

func TestMCPTools(t *testing.T) {
	session := mcpSession(t, setup(t))
	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, tool := range tools.Tools {
		if tool.Name == "list_projects" && !strings.Contains(tool.Description, "name_zh") {
			t.Fatalf("Chinese name missing from description: %s", tool.Description)
		}
		names = append(names, tool.Name)
		b, _ := json.Marshal(tool.InputSchema)
		var schema struct{ Required []string }
		if json.Unmarshal(b, &schema) != nil || !strings.Contains(strings.Join(schema.Required, ","), "workspace_key") {
			t.Fatalf("schema %s", b)
		}
		read := tool.Name == "list_issues" || tool.Name == "get_issue" || tool.Name == "list_projects" || tool.Name == "list_labels" || tool.Name == "list_documents" || tool.Name == "get_document"
		if tool.Annotations == nil || tool.Annotations.ReadOnlyHint != read || tool.Name == "save_comment" && tool.Annotations.IdempotentHint {
			t.Fatalf("annotations: %+v", tool)
		}
		words := []string{}
		switch tool.Name {
		case "list_issues", "save_issue":
			words = []string{"backlog", "todo", "in_progress", "paused", "done", "canceled", "0", "none", "1", "urgent", "2", "high", "3", "medium", "4", "low", "0 sorts first"}
		case "save_comment":
			words = []string{"not idempotent", "uncertain", "read comments", "resending"}
		case "save_project":
			words = []string{"Create without id", "Update with id", "numeric", "name_zh: null", "unchanged", "at least one", "alias", "KEY_EXISTS", "[A-Z][A-Z0-9]{1,9}", "uncertain", "list_projects", "resend"}
			if !reflect.DeepEqual(schema.Required, []string{"workspace_key"}) {
				t.Fatalf("create fields must not be schema-required: %s", b)
			}
		case "list_documents":
			words = []string{"include_archived", "omits body", "get_document", "full text"}
		case "get_document":
			words = []string{"full body", "version"}
		case "save_document":
			words = []string{"version", "VERSION_CONFLICT", "get_document", "current version", "archived", "request_id", "uncertain create", "same request_id", "different content", "IDEMPOTENCY_CONFLICT"}
		}
		if tool.Name == "save_issue" {
			words = append(words, "version", "VERSION_CONFLICT", "get_issue", "current version", "archived", "request_id", "uncertain create", "same request_id", "different content", "IDEMPOTENCY_CONFLICT")
		}
		if tool.Name == "list_issues" {
			words = append(words, "include_archived")
		}
		for _, word := range words {
			if !strings.Contains(tool.Description, word) {
				t.Fatalf("%s missing %q", tool.Name, word)
			}
		}
	}
	sort.Strings(names)
	if !reflect.DeepEqual(names, []string{"get_document", "get_issue", "list_documents", "list_issues", "list_labels", "list_projects", "manage_relation", "save_comment", "save_document", "save_issue", "save_project"}) {
		t.Fatalf("tools=%v", names)
	}
}

func TestMCPPaused(t *testing.T) {
	session := mcpSession(t, agentFixture(t))
	created := callMCP(t, session, "save_issue", `{"workspace_key":"work","project_key":"ABC","title":"paused","status":"paused"}`, "")["data"].(map[string]any)
	if created["status"] != "paused" {
		t.Fatal(created)
	}
	id := created["id"].(string)
	callMCP(t, session, "save_issue", `{"workspace_key":"work","project_key":"ABC","title":"other"}`, "")
	listed := callMCP(t, session, "list_issues", `{"workspace_key":"work","status":"paused"}`, "")["data"].([]any)
	if len(listed) != 1 || listed[0].(map[string]any)["id"] != id {
		t.Fatalf("paused filter=%v", listed)
	}
	version := 1
	for _, status := range []string{"backlog", "todo", "in_progress", "done", "canceled"} {
		for _, next := range []string{status, "paused"} {
			updated := callMCP(t, session, "save_issue", fmt.Sprintf(`{"workspace_key":"work","id":%q,"version":%d,"status":%q}`, id, version, next), "")["data"].(map[string]any)
			if updated["status"] != next {
				t.Fatal(updated)
			}
			version++
		}
	}
	callMCP(t, session, "save_issue", `{"workspace_key":"work","project_key":"ABC","title":"bad","status":"paused2"}`, "INVALID_ARGUMENT")
	callMCP(t, session, "save_issue", fmt.Sprintf(`{"workspace_key":"work","id":%q,"version":%d,"status":"paused2"}`, id, version), "INVALID_ARGUMENT")
	callMCP(t, session, "list_issues", `{"workspace_key":"work","status":"paused2"}`, "INVALID_ARGUMENT")
}

func TestMCPProjectPublicDescription(t *testing.T) {
	session := mcpSession(t, agentFixture(t))
	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tool := range tools.Tools {
		if tool.Name == "list_projects" && !strings.Contains(tool.Description, "public") {
			t.Errorf("list description missing public: %s", tool.Description)
		}
		if tool.Name != "save_project" {
			continue
		}
		found = true
		if !strings.Contains(tool.Description, "public setting cannot be changed over MCP") {
			t.Errorf("missing public restriction: %s", tool.Description)
		}
		body, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var schema struct {
			Properties           map[string]any
			AdditionalProperties bool
		}
		if err := json.Unmarshal(body, &schema); err != nil {
			t.Fatal(err)
		}
		if _, ok := schema.Properties["public"]; ok || schema.AdditionalProperties {
			t.Fatalf("public accepted: %s", body)
		}
	}
	if !found {
		t.Fatal("save_project missing")
	}
}

func TestMCPProjectPublicGuard(t *testing.T) {
	f := agentFixture(t)
	if _, err := f.db.Exec(`UPDATE projects SET public=1 WHERE key='ABC'`); err != nil {
		t.Fatal(err)
	}
	session := mcpSession(t, f)
	before := callMCP(t, session, "list_projects", `{"workspace_key":"work"}`, "")["data"].([]any)
	id := before[0].(map[string]any)["id"].(string)
	for _, value := range []string{"true", "false"} {
		callMCP(t, session, "save_project", `{"workspace_key":"work","key":"NEW","name":"New","public":`+value+`}`, "INVALID_ARGUMENT")
		callMCP(t, session, "save_project", `{"workspace_key":"work","id":"`+id+`","name":"Changed","public":`+value+`}`, "INVALID_ARGUMENT")
	}
	after := callMCP(t, session, "list_projects", `{"workspace_key":"work"}`, "")["data"].([]any)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("rejection changed projects: %v", after)
	}
}

func TestMCPProjectPublicDefault(t *testing.T) {
	session := mcpSession(t, agentFixture(t))
	created := callMCP(t, session, "save_project", `{"workspace_key":"other","key":"NEW","name":"New"}`, "")["data"].(map[string]any)
	if created["public"] != false {
		t.Fatal(created)
	}
}

func TestMCPSaveProjectCreate(t *testing.T) {
	session := mcpSession(t, agentFixture(t))
	created := callMCP(t, session, "save_project", `{"workspace_key":"other","key":"NEW","name":"New"}`, "")["data"].(map[string]any)
	listed := callMCP(t, session, "list_projects", `{"workspace_key":"other"}`, "")["data"].([]any)
	if len(listed) != 1 || !reflect.DeepEqual(created, listed[0]) || created["key"] != "NEW" {
		t.Fatalf("created=%v listed=%v", created, listed)
	}
	if zh, ok := created["name_zh"]; !ok || zh != nil {
		t.Fatal(created)
	}
	issue := callMCP(t, session, "save_issue", `{"workspace_key":"other","project_key":"NEW","title":"First"}`, "")["data"].(map[string]any)
	if issue["identifier"] != "NEW-1" {
		t.Fatal(issue)
	}
	for _, tc := range []struct {
		args string
		key  string
		zh   any
	}{
		{`{"workspace_key":"other","key":"ZH","name":"Chinese","name_zh":"新專案"}`, "ZH", "新專案"},
		{`{"workspace_key":"other","key":"NULL","name":"Null","name_zh":null}`, "NULL", nil},
		{`{"workspace_key":"other","key":" abc2 ","name":"Normalized"}`, "ABC2", nil},
	} {
		p := callMCP(t, session, "save_project", tc.args, "")["data"].(map[string]any)
		if p["key"] != tc.key || p["name_zh"] != tc.zh {
			t.Fatal(p)
		}
		rows := callMCP(t, session, "list_projects", `{"workspace_key":"other"}`, "")["data"].([]any)
		found := false
		for _, row := range rows {
			if reflect.DeepEqual(p, row) {
				found = true
			}
		}
		if !found {
			t.Fatalf("created project missing from list: %v", p)
		}
	}
	callMCP(t, session, "save_project", `{"workspace_key":"work","key":"ABC","name":"Duplicate"}`, "KEY_EXISTS")
	if rows := callMCP(t, session, "list_projects", `{"workspace_key":"work"}`, "")["data"].([]any); len(rows) != 1 {
		t.Fatal(rows)
	}
	callMCP(t, session, "save_project", `{"workspace_key":"missing","key":"NEW","name":"New"}`, "NOT_FOUND")
}

func TestMCPSaveProjectUpdate(t *testing.T) {
	session := mcpSession(t, agentFixture(t))
	before := callMCP(t, session, "list_projects", `{"workspace_key":"work"}`, "")["data"].([]any)[0].(map[string]any)
	args := fmt.Sprintf(`{"workspace_key":"work","id":%q,"name":" Updated "}`, before["id"])
	updated := callMCP(t, session, "save_project", args, "")["data"].(map[string]any)
	before["name"] = "Updated"
	if !reflect.DeepEqual(updated, before) {
		t.Fatalf("updated=%v want=%v", updated, before)
	}
	listed := callMCP(t, session, "list_projects", `{"workspace_key":"work"}`, "")["data"].([]any)
	if len(listed) != 1 || !reflect.DeepEqual(updated, listed[0]) {
		t.Fatalf("updated=%v listed=%v", updated, listed)
	}
	callMCP(t, session, "save_issue", `{"workspace_key":"work","project_key":"ABC","title":"First"}`, "")
	for _, tc := range []struct {
		fields string
		key    string
		name   string
		zh     any
	}{
		{`"name_zh":" 中文 "`, "ABC", "Updated", "中文"},
		{`"key":" xyz "`, "XYZ", "Updated", "中文"},
		{`"name_zh":null`, "XYZ", "Updated", nil},
		{`"key":"XYZ","name":"Updated","name_zh":null`, "XYZ", "Updated", nil},
		{`"key":"NEXT","name":" Next ","name_zh":" 新 "`, "NEXT", "Next", "新"},
	} {
		args := fmt.Sprintf(`{"workspace_key":"work","id":%q,%s}`, before["id"], tc.fields)
		p := callMCP(t, session, "save_project", args, "")["data"].(map[string]any)
		before["key"], before["name"], before["name_zh"] = tc.key, tc.name, tc.zh
		if !reflect.DeepEqual(p, before) {
			t.Fatalf("updated=%v want=%v", p, before)
		}
		listed := callMCP(t, session, "list_projects", `{"workspace_key":"work"}`, "")["data"].([]any)
		if len(listed) != 1 || !reflect.DeepEqual(p, listed[0]) {
			t.Fatalf("updated=%v listed=%v", p, listed)
		}
		issue := callMCP(t, session, "get_issue", `{"workspace_key":"work","id":"ABC-1"}`, "")["data"].(map[string]any)
		if issue["identifier"] != tc.key+"-1" {
			t.Fatal(issue)
		}
	}
}

func TestMCPSaveProjectUpdateErrors(t *testing.T) {
	session := mcpSession(t, agentFixture(t))
	project := callMCP(t, session, "list_projects", `{"workspace_key":"work"}`, "")["data"].([]any)[0].(map[string]any)
	other := callMCP(t, session, "save_project", `{"workspace_key":"other","key":"ABC","name":"Other"}`, "")["data"].(map[string]any)
	conflict := callMCP(t, session, "save_project", `{"workspace_key":"work","key":"TAKEN","name":"Taken"}`, "")["data"].(map[string]any)
	callMCP(t, session, "save_project", fmt.Sprintf(`{"workspace_key":"work","id":%q,"key":"RENAMED"}`, conflict["id"]), "")
	before := callMCP(t, session, "list_projects", `{"workspace_key":"work"}`, "")
	for _, id := range []string{"", "abc", "ABC", "TAKEN", "0", "01", "-1", "999999", "9223372036854775808", other["id"].(string)} {
		callMCP(t, session, "save_project", fmt.Sprintf(`{"workspace_key":"work","id":%q,"name":"Wrong"}`, id), "NOT_FOUND")
		callMCP(t, session, "save_project", fmt.Sprintf(`{"workspace_key":"work","id":%q}`, id), "INVALID_ARGUMENT")
	}
	for _, fields := range []string{"", `,"key":"1X"`, `,"key":"A"`, `,"name":" "`, `,"name_zh":""`, `,"key":null`, `,"name":null`} {
		callMCP(t, session, "save_project", fmt.Sprintf(`{"workspace_key":"work","id":%q%s}`, project["id"], fields), "INVALID_ARGUMENT")
	}
	for _, key := range []string{"RENAMED", "TAKEN"} {
		callMCP(t, session, "save_project", fmt.Sprintf(`{"workspace_key":"work","id":%q,"key":%q,"name":"Wrong"}`, project["id"], key), "KEY_EXISTS")
	}
	if after := callMCP(t, session, "list_projects", `{"workspace_key":"work"}`, ""); !reflect.DeepEqual(before, after) {
		t.Fatalf("failed updates changed projects: before=%v after=%v", before, after)
	}
	listed := callMCP(t, session, "list_projects", `{"workspace_key":"other"}`, "")["data"].([]any)
	if len(listed) != 1 || !reflect.DeepEqual(other, listed[0]) {
		t.Fatalf("other workspace changed: %v", listed)
	}
}

func TestMCPSaveProjectInvalid(t *testing.T) {
	session := mcpSession(t, agentFixture(t))
	for _, args := range []string{
		`{"workspace_key":"other","id":null,"key":"NEW","name":"New"}`,
		`{"workspace_key":"other","id":1,"key":"NEW","name":"New"}`,
		`{"workspace_key":"other","key":"1X","name":"New"}`,
		`{"workspace_key":"other","key":"A","name":"New"}`,
		`{"workspace_key":"other","name":"New"}`,
		`{"workspace_key":"other","key":"NEW"}`,
		`{"workspace_key":"other","key":"NEW","name":" "}`,
		`{"workspace_key":"other","key":"NEW","name":"New","name_zh":""}`,
	} {
		callMCP(t, session, "save_project", args, "INVALID_ARGUMENT")
	}
	for _, id := range []string{"1", ""} {
		callMCP(t, session, "save_project", fmt.Sprintf(`{"workspace_key":"other","id":%q,"key":"NEW","name":"New"}`, id), "NOT_FOUND")
	}
	if rows := callMCP(t, session, "list_projects", `{"workspace_key":"other"}`, "")["data"].([]any); len(rows) != 0 {
		t.Fatal(rows)
	}
}

func TestMCPProjectChinese(t *testing.T) {
	f := agentFixture(t)
	restMCP(t, f, "POST", "/api/workspaces/work/projects", `{"key":"ZH","name":"Cashier","name_zh":"收銀台"}`)
	got := callMCP(t, mcpSession(t, f), "list_projects", `{"workspace_key":"work"}`, "")
	rows := got["data"].([]any)
	if len(rows) != 2 {
		t.Fatal(got)
	}
	for _, row := range rows {
		p := row.(map[string]any)
		v, ok := p["name_zh"]
		if !ok || p["key"] == "ZH" && v != "收銀台" || p["key"] == "ABC" && v != nil {
			t.Fatal(p)
		}
	}
}

func callMCP(t *testing.T, session *mcp.ClientSession, tool, args, code string) map[string]any {
	t.Helper()
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: json.RawMessage(args)})
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError != (code != "") {
		t.Fatalf("%s %s: %+v", tool, args, result)
	}
	text := result.Content[0].(*mcp.TextContent).Text
	var body map[string]any
	if err := json.Unmarshal([]byte(text), &body); err != nil {
		t.Fatal(err)
	}
	if code != "" && body["error"].(map[string]any)["code"] != code {
		t.Fatalf("%s: %s; want %s", tool, text, code)
	}
	return body
}
func restMCP(t *testing.T, f *fixture, method, path, body string) map[string]any {
	t.Helper()
	w := f.request(method, path, body, "", "Bearer api-secret", "", "", nil)
	if w.Code >= 400 {
		t.Fatalf("REST %s %s: %s", method, path, w.Body.String())
	}
	var value map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
		t.Fatal(err)
	}
	return value
}
func TestMCPList(t *testing.T) {
	f := setup(t)
	restMCP(t, f, "POST", "/api/workspaces", `{"key":"work","name":"Work"}`)
	restMCP(t, f, "POST", "/api/workspaces", `{"key":"other","name":"Other"}`)
	restMCP(t, f, "POST", "/api/workspaces/work/projects", `{"key":"ABC","name":"ABC"}`)
	for _, title := range []string{"one", "one two", "one three"} {
		restMCP(t, f, "POST", "/api/workspaces/work/issues", `{"project_key":"ABC","title":"`+title+`"}`)
	}
	session := mcpSession(t, f)
	callMCP(t, session, "list_issues", `{"workspace_key":"missing"}`, "NOT_FOUND")
	for _, tool := range []string{"list_issues", "get_issue", "save_issue", "save_comment", "manage_relation", "list_projects", "list_labels"} {
		for _, args := range []string{`{}`, `{"workspace_key":null}`, `{"workspace_key":1}`, `{"workspace_key":"work","unknown":1}`} {
			callMCP(t, session, tool, args, "INVALID_ARGUMENT")
		}
	}
	for _, args := range []string{`"limit":0`, `"limit":101`, `"limit":null`, `"limit":"1"`, `"include_archived":1`, `"priority":1.5`, `"status":"invalid"`, `"status":""`, `"label":null`} {
		callMCP(t, session, "list_issues", `{"workspace_key":"work",`+args+`}`, "INVALID_ARGUMENT")
	}
	for _, args := range []string{`"project_key":" "`, `"project_key":""`, `"label":""`} {
		callMCP(t, session, "list_issues", `{"workspace_key":"work",`+args+`}`, "NOT_FOUND")
	}
	args := `{"workspace_key":"work","project_key":"ABC","status":"todo","priority":0,"query":"one","include_archived":false,"limit":1}`
	page := callMCP(t, session, "list_issues", args, "")
	rest := restMCP(t, f, "GET", "/api/workspaces/work/issues?project_key=ABC&status=todo&priority=0&query=one&include_archived=false&limit=1", "")
	if !reflect.DeepEqual(page, rest) {
		t.Fatalf("list differs: %v %v", page, rest)
	}
	cursor := page["next_cursor"].(string)
	callMCP(t, session, "list_issues", `{"workspace_key":"other","cursor":"`+cursor+`"}`, "INVALID_CURSOR")
	callMCP(t, session, "list_issues", `{"workspace_key":"work","cursor":"`+cursor+`"}`, "INVALID_CURSOR")
	next := callMCP(t, session, "list_issues", strings.TrimSuffix(args, "}")+`,"cursor":"`+cursor+`"}`, "")
	if reflect.DeepEqual(page["data"], next["data"]) {
		t.Fatal("page did not advance")
	}
	restMCP(t, f, "POST", "/api/workspaces/work/labels", `{"name":"ready-for-agent","color":"#5e6ad2"}`)
	for tool, path := range map[string]string{"list_projects": "projects", "list_labels": "labels"} {
		got := callMCP(t, session, tool, `{"workspace_key":"work"}`, "")
		want := restMCP(t, f, "GET", "/api/workspaces/work/"+path, "")
		if !reflect.DeepEqual(got, want) || len(got["data"].([]any)) != 1 {
			t.Fatalf("%s differs: %v %v", tool, got, want)
		}
		callMCP(t, session, tool, `{"workspace_key":"missing"}`, "NOT_FOUND")
	}
}

func TestMCPSaveIssue(t *testing.T) {
	f := setup(t)
	for _, w := range []string{"work", "other"} {
		restMCP(t, f, "POST", "/api/workspaces", `{"key":"`+w+`","name":"Work"}`)
		restMCP(t, f, "POST", "/api/workspaces/"+w+"/projects", `{"key":"ABC","name":"ABC"}`)
	}
	session := mcpSession(t, f)
	callMCP(t, session, "save_issue", `{"project_key":"ABC","title":"must not write"}`, "INVALID_ARGUMENT")
	callMCP(t, session, "save_issue", `{"workspace_key":"work","project_key":"ABC","title":"must not write","unknown":true}`, "INVALID_ARGUMENT")
	args := `{"workspace_key":"work","project_key":"ABC","title":"first","request_id":"retry-1"}`
	first := callMCP(t, session, "save_issue", args, "")
	issue := first["data"].(map[string]any)
	id := issue["id"].(string)
	if first["replayed"] != false || issue["seq"] != float64(1) {
		t.Fatal(first)
	}
	replay := callMCP(t, session, "save_issue", args, "")
	if replay["replayed"] != true || replay["data"].(map[string]any)["id"] != id {
		t.Fatal(replay)
	}
	callMCP(t, session, "save_issue", strings.Replace(args, "first", "different", 1), "IDEMPOTENCY_CONFLICT")
	callMCP(t, session, "save_issue", strings.Replace(args, `"work"`, `"other"`, 1), "IDEMPOTENCY_CONFLICT")
	child := callMCP(t, session, "save_issue", `{"workspace_key":"work","project_key":"ABC","title":"child","parent_id":"`+id+`"}`, "")
	childID := child["data"].(map[string]any)["id"].(string)
	if child["data"].(map[string]any)["seq"] != float64(2) {
		t.Fatal("replay consumed seq")
	}
	updated := callMCP(t, session, "save_issue", `{"workspace_key":"work","id":"ABC-2","version":1,"archived":true,"parent_id":null,"description":"","title":"updated","status":"done","priority":2,"label_ids":[]}`, "")
	data := updated["data"].(map[string]any)
	if updated["replayed"] != false || data["parent_id"] != nil || data["archived_at"] == nil || data["title"] != "updated" {
		t.Fatal(updated)
	}
	conflict := callMCP(t, session, "save_issue", `{"workspace_key":"work","id":"`+childID+`","version":1,"title":"stale"}`, "VERSION_CONFLICT")
	if conflict["error"].(map[string]any)["details"].(map[string]any)["current_version"] != float64(2) {
		t.Fatal(conflict)
	}
	callMCP(t, session, "save_issue", `{"workspace_key":"other","id":"`+id+`","version":1,"title":"wrong"}`, "NOT_FOUND")
	for _, bad := range []string{`"version":1`, `"archived":false`, `"description":null`, `"status":""`, `"parent_id":null`, `"label_ids":[null]`, `"title":2`, `"actor":"forged"`} {
		callMCP(t, session, "save_issue", `{"workspace_key":"work","project_key":"ABC","title":"valid",`+bad+`}`, "INVALID_ARGUMENT")
	}
	for _, bad := range []string{`"project_key":"ABC"`, `"request_id":"retry"`, `"description":null`, `"version":null`} {
		callMCP(t, session, "save_issue", `{"workspace_key":"work","id":"`+id+`","version":1,`+bad+`}`, "INVALID_ARGUMENT")
	}
	callMCP(t, session, "save_issue", `{"workspace_key":"work","id":"`+id+`","title":"no version"}`, "INVALID_ARGUMENT")
	callMCP(t, session, "save_issue", `{"workspace_key":"missing","project_key":"ABC","title":"x"}`, "NOT_FOUND")
}

func TestMCPGetIssue(t *testing.T) {
	f := setup(t)
	restMCP(t, f, "POST", "/api/workspaces", `{"key":"work","name":"Work"}`)
	restMCP(t, f, "POST", "/api/workspaces", `{"key":"other","name":"Other"}`)
	restMCP(t, f, "POST", "/api/workspaces/work/projects", `{"key":"ABC","name":"ABC"}`)
	restMCP(t, f, "POST", "/api/workspaces/other/projects", `{"key":"DEF","name":"DEF"}`)
	for _, title := range []string{"first", "second"} {
		restMCP(t, f, "POST", "/api/workspaces/work/issues", `{"project_key":"ABC","title":"`+title+`"}`)
	}
	restMCP(t, f, "POST", "/api/workspaces/other/issues", `{"project_key":"DEF","title":"other"}`)
	for _, body := range []string{"first", "second", "third"} {
		restMCP(t, f, "POST", "/api/workspaces/work/issues/ABC-1/comments", `{"body":"`+body+`"}`)
	}
	session := mcpSession(t, f)
	for _, id := range []string{"1", "ABC-1"} {
		got := callMCP(t, session, "get_issue", `{"workspace_key":"work","id":"`+id+`"}`, "")
		want := restMCP(t, f, "GET", "/api/workspaces/work/issues/ABC-1", "")
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("get differs: %v %v", got, want)
		}
	}
	page := callMCP(t, session, "get_issue", `{"workspace_key":"work","id":"ABC-1","comments_limit":1}`, "")["data"].(map[string]any)
	cursor := page["comments_next_cursor"].(string)
	callMCP(t, session, "get_issue", `{"workspace_key":"other","id":"DEF-1","comments_cursor":"`+cursor+`"}`, "INVALID_CURSOR")
	next := callMCP(t, session, "get_issue", `{"workspace_key":"work","id":"ABC-1","comments_limit":1,"comments_cursor":"`+cursor+`"}`, "")["data"].(map[string]any)
	rest := restMCP(t, f, "GET", "/api/workspaces/work/issues/ABC-1/comments?limit=1&cursor="+url.QueryEscape(cursor), "")
	if !reflect.DeepEqual(next["comments"], rest["data"]) || next["comments_next_cursor"] != rest["next_cursor"] {
		t.Fatal("comments page differs")
	}
	callMCP(t, session, "get_issue", `{"workspace_key":"work","id":"ABC-2","comments_cursor":"`+cursor+`"}`, "INVALID_CURSOR")
	callMCP(t, session, "get_issue", `{"workspace_key":"other","id":"1"}`, "NOT_FOUND")
	callMCP(t, session, "get_issue", `{"workspace_key":"missing","id":"1"}`, "NOT_FOUND")
	activity := restMCP(t, f, "GET", "/api/workspaces/work/issues/ABC-1/activity?limit=1", "")
	callMCP(t, session, "get_issue", `{"workspace_key":"work","id":"ABC-1","comments_cursor":"`+activity["next_cursor"].(string)+`"}`, "INVALID_CURSOR")
	for _, bad := range []string{`"comments_limit":0`, `"comments_limit":101`, `"comments_limit":null`, `"comments_cursor":null`, `"id":null`} {
		callMCP(t, session, "get_issue", `{"workspace_key":"work","id":"1",`+bad+`}`, "INVALID_ARGUMENT")
	}
}

func agentFixture(t *testing.T) *fixture {
	f := setup(t)
	f.h = httpapi.New(f.db, httpapi.Options{Config: config.Config{PublicOrigin: origin, APITokens: []config.Token{{Name: "agent1", Digest: fmt.Sprintf("%x", sha256.Sum256([]byte("api-secret")))}}}})
	restMCP(t, f, "POST", "/api/workspaces", `{"key":"work","name":"Work"}`)
	restMCP(t, f, "POST", "/api/workspaces", `{"key":"other","name":"Other"}`)
	restMCP(t, f, "POST", "/api/workspaces/work/projects", `{"key":"ABC","name":"ABC"}`)
	return f
}
func TestMCPComment(t *testing.T) {
	f := agentFixture(t)
	session := mcpSession(t, f)
	callMCP(t, session, "save_issue", `{"workspace_key":"work","project_key":"ABC","title":"first"}`, "")
	callMCP(t, session, "save_issue", `{"workspace_key":"work","id":"ABC-1","version":1,"title":"updated"}`, "")
	comment := callMCP(t, session, "save_comment", `{"workspace_key":"work","issue_id":"ABC-1","body":"hello"}`, "")["data"].(map[string]any)
	if comment["author"] != "mcp:agent1" || comment["body"] != "hello" {
		t.Fatal(comment)
	}
	comments := restMCP(t, f, "GET", "/api/workspaces/work/issues/ABC-1/comments", "")["data"].([]any)
	if !reflect.DeepEqual(comment, comments[0]) {
		t.Fatal("comment DTO differs")
	}
	for _, row := range restMCP(t, f, "GET", "/api/workspaces/work/issues/ABC-1/activity", "")["data"].([]any) {
		if row.(map[string]any)["actor"] != "mcp:agent1" {
			t.Fatal(row)
		}
	}
	for _, args := range []string{`{"workspace_key":"work","issue_id":"1"}`, `{"workspace_key":"work","issue_id":"1","body":null}`, `{"workspace_key":"work","issue_id":"1","body":"x","author":"forged"}`, `{"workspace_key":"work","issue_id":"1","body":""}`} {
		callMCP(t, session, "save_comment", args, "INVALID_ARGUMENT")
	}
	callMCP(t, session, "save_comment", `{"workspace_key":"other","issue_id":"1","body":"x"}`, "NOT_FOUND")
	callMCP(t, session, "save_comment", `{"workspace_key":"missing","issue_id":"1","body":"x"}`, "NOT_FOUND")
}

func TestMCPRelation(t *testing.T) {
	f := agentFixture(t)
	session := mcpSession(t, f)
	for _, title := range []string{"one", "two", "three"} {
		callMCP(t, session, "save_issue", `{"workspace_key":"work","project_key":"ABC","title":"`+title+`"}`, "")
	}
	relation := func(action, from, to, typ, code string) map[string]any {
		return callMCP(t, session, "manage_relation", `{"workspace_key":"work","action":"`+action+`","issue_id":"`+from+`","related_issue_id":"`+to+`","type":"`+typ+`"}`, code)
	}
	for _, typ := range []string{"blocks", "relates"} {
		for _, action := range []string{"add", "remove"} {
			for _, changed := range []bool{true, false} {
				got := relation(action, "ABC-1", "2", typ, "")
				if got["data"].(map[string]any)["changed"] != changed {
					t.Fatal(got)
				}
			}
		}
	}
	relation("add", "1", "2", "blocks", "")
	relation("add", "2", "3", "blocks", "")
	relation("add", "3", "1", "blocks", "CYCLE_DETECTED")
	relation("invalid", "1", "2", "blocks", "INVALID_ARGUMENT")
	relation("add", "1", "2", "invalid", "INVALID_ARGUMENT")
	callMCP(t, session, "manage_relation", `{"workspace_key":"other","action":"add","issue_id":"1","related_issue_id":"2","type":"blocks"}`, "NOT_FOUND")
	callMCP(t, session, "manage_relation", `{"workspace_key":"missing","action":"add","issue_id":"1","related_issue_id":"2","type":"blocks"}`, "NOT_FOUND")
	activity := restMCP(t, f, "GET", "/api/workspaces/work/issues/ABC-1/activity", "")["data"].([]any)
	relationSeen := false
	for _, row := range activity {
		a := row.(map[string]any)
		if a["actor"] != "mcp:agent1" {
			t.Fatal(row)
		}
		if strings.Contains(a["field"].(string), "relation") {
			relationSeen = true
		}
	}
	if !relationSeen {
		t.Fatalf("relation activity missing: %v", activity)
	}
}

func TestMCPDatabaseErrors(t *testing.T) {
	f := setup(t)
	restMCP(t, f, "POST", "/api/workspaces", `{"key":"work","name":"Work"}`)
	restMCP(t, f, "POST", "/api/workspaces/work/projects", `{"key":"ABC","name":"ABC"}`)
	session := mcpSession(t, f)
	var seq int
	var name, file string
	if err := f.db.QueryRow("PRAGMA database_list").Scan(&seq, &name, &file); err != nil {
		t.Fatal(err)
	}
	other, err := store.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err = f.db.Exec("PRAGMA busy_timeout=1"); err != nil {
		t.Fatal(err)
	}
	if _, err = other.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	callMCP(t, session, "save_issue", `{"workspace_key":"work","project_key":"ABC","title":"safe"}`, "DATABASE_BUSY")
	if _, err = other.Exec("ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if err = f.db.Close(); err != nil {
		t.Fatal(err)
	}
	body := callMCP(t, session, "list_issues", `{"workspace_key":"work"}`, "INTERNAL_ERROR")
	if len(body["error"].(map[string]any)) != 2 {
		t.Fatal(body)
	}
	if !strings.Contains(f.log.String(), "database is closed") {
		t.Fatal("internal error was not logged")
	}
}

func TestMCPTransport(t *testing.T) {
	f := setup(t)
	c := f.login("secret").Result().Cookies()[0]
	for _, auth := range []string{"", "Bearer invalid"} {
		expect(t, f.request("POST", "/mcp", `{}`, "", auth, "", "", c), 401, "UNAUTHENTICATED")
	}
	w := f.request("GET", "/mcp", "", "", "Bearer api-secret", "", "", nil)
	if w.Code != 405 {
		t.Fatalf("GET /mcp = %d %s; want 405", w.Code, w.Body.String())
	}
	expect(t, f.request("POST", "/mcp", `{}`, "", "", "", "", nil), 401, "UNAUTHENTICATED")
	for _, method := range []string{"POST", "GET"} {
		expect(t, f.request(method, "/mcp", `{}`, "https://evil.test", "Bearer api-secret", "", "", nil), 403, "ORIGIN_REJECTED")
		r := httptest.NewRequest(method, "https://evil.test/mcp", strings.NewReader(`{}`))
		r.Header.Set("Authorization", "Bearer api-secret")
		response := httptest.NewRecorder()
		f.h.ServeHTTP(response, r)
		expect(t, response, 403, "ORIGIN_REJECTED")
	}
	r := httptest.NewRequest("POST", origin+"/mcp", strings.NewReader(strings.Repeat(" ", (1<<20)+1)))
	r.Header.Set("Authorization", "Bearer api-secret")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	response := httptest.NewRecorder()
	f.h.ServeHTTP(response, r)
	if response.Code != 413 {
		t.Fatalf("oversized MCP: %d %s", response.Code, response.Body.String())
	}
}

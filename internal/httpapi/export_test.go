package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/muchblack/lite-linear/internal/service"
)

func TestIssueTokensExport(t *testing.T) {
	f := issueSetup(t)
	for _, extra := range []string{``, `,"tokens_claude":0,"tokens_codex":123,"tokens_agy":9007199254740991`} {
		expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"export"`+extra+`}`), 201, "")
	}
	w := f.request("GET", "/api/workspaces/personal/export", "", "", "Bearer api-secret", "", "", nil)
	expect(t, w, 200, `"export_version":1`)
	var doc struct{ Issues []map[string]any }
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{"tokens_claude": float64(0), "tokens_codex": float64(123), "tokens_agy": float64(9007199254740991)} {
		v, ok := doc.Issues[0][key]
		if !ok || v != nil {
			t.Fatalf("unset %s=%v", key, v)
		}
		if doc.Issues[1][key] != want {
			t.Fatalf("value %s=%v", key, doc.Issues[1][key])
		}
	}
}

func TestIssueTimeExport(t *testing.T) {
	f := issueSetup(t)
	for _, extra := range []string{``, `,"estimate_hours":1.5,"actual_hours":2,"started_on":"2026-12-01","completed_on":"2026-12-07"`} {
		expect(t, issueCall(f, "POST", "personal", "", `{"project_key":"WEB","title":"export"`+extra+`}`), 201, "")
	}
	w := f.request("GET", "/api/workspaces/personal/export", "", "", "Bearer api-secret", "", "", nil)
	expect(t, w, 200, `"export_version":1`)
	var doc struct{ Issues []map[string]any }
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{"estimate_hours": 1.5, "actual_hours": float64(2), "started_on": "2026-12-01", "completed_on": "2026-12-07"} {
		v, ok := doc.Issues[0][key]
		if !ok || v != nil {
			t.Fatalf("unset %s=%v", key, v)
		}
		if doc.Issues[1][key] != want {
			t.Fatalf("value %s=%v", key, doc.Issues[1][key])
		}
	}
}

func TestExportProjectChinese(t *testing.T) {
	f := setup(t)
	expect(t, f.request("POST", "/api/workspaces", `{"key":"work","name":"Work"}`, "", "Bearer api-secret", "", "", nil), 201, "")
	for _, field := range []string{``, `,"name_zh":"收銀台"`} {
		key := "AA"
		if field != "" {
			key = "ZH"
		}
		w := f.request("POST", "/api/workspaces/work/projects", `{"key":"`+key+`","name":"Cashier"`+field+`}`, "", "Bearer api-secret", "", "", nil)
		expect(t, w, 201, "")
		var created struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.Exec(`UPDATE projects SET public=1 WHERE key=?`, key); err != nil {
			t.Fatal(err)
		}
		w = f.request("GET", "/api/workspaces/work/export", "", "", "Bearer api-secret", "", "", nil)
		expect(t, w, 200, `"export_version":1`)
		var doc struct {
			Projects []map[string]any `json:"projects"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		p := doc.Projects[len(doc.Projects)-1]
		want := map[string]any{"id": created.Data["id"], "workspace_id": created.Data["workspace_id"], "key": key, "name": "Cashier", "next_seq": float64(1), "created_at": created.Data["created_at"], "name_zh": created.Data["name_zh"]}
		if !reflect.DeepEqual(p, want) {
			t.Fatalf("export project: got %v want %v", p, want)
		}
	}
}

func TestExportHTTP(t *testing.T) {
	f := setup(t)
	expect(t, f.request("POST", "/api/workspaces", `{"key":"aa","name":"Export"}`, "", "Bearer api-secret", "", "", nil), 201, "")
	path := "/api/workspaces/aa/export"
	expect(t, f.request("GET", path, "", "", "", "", "", nil), 401, "UNAUTHENTICATED")
	f.now = time.Date(2026, 11, 27, 18, 0, 0, 0, time.FixedZone("TW", 8*3600))
	s := service.New(f.db, nil)
	_, err := s.CreateProject(context.Background(), "tester", "aa", "AA", "Project", nil)
	if err != nil {
		t.Fatal(err)
	}
	requestID := "business-request"
	i, _, err := s.CreateIssue(context.Background(), "tester", "aa", service.CreateIssueInput{ProjectKey: "AA", Title: "Issue", RequestID: &requestID})
	if err != nil {
		t.Fatal(err)
	}
	cookie := f.login("secret").Result().Cookies()[0]
	for _, bearer := range []bool{true, false} {
		auth := ""
		c := cookie
		if bearer {
			auth = "Bearer api-secret"
			c = nil
		}
		w := f.request("GET", path, "", "", auth, "", "", c)
		expect(t, w, 200, `"export_version":1`)
		if w.Header().Get("Content-Type") != "application/json" || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Disposition") != `attachment; filename="lite-linear-aa-20261127T100000Z.json"` {
			t.Fatalf("headers: %v", w.Header())
		}
		var d map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
			t.Fatal(err)
		}
		if len(d) != 12 || d["exported_at"] != "2026-11-27T10:00:00Z" {
			t.Fatalf("shape: %v", d)
		}
		issue := d["issues"].([]any)[0].(map[string]any)
		if documents, ok := d["documents"].([]any); !ok || len(documents) != 0 {
			t.Fatalf("empty documents: %v", d["documents"])
		}
		if len(issue) != 22 || issue["id"] != strconv.FormatInt(i.ID, 10) || issue["parent_id"] != nil || issue["archived_at"] != nil || issue["request_id"] != requestID {
			t.Fatalf("issue shape: %v", issue)
		}
		for _, key := range []string{"projects", "issues", "comments", "activity", "labels", "issue_labels", "relations", "documents"} {
			checkExportRows(t, d[key].([]any))
		}
		workspace := d["workspace"].(map[string]any)
		if _, err := time.Parse(time.RFC3339, workspace["created_at"].(string)); err != nil {
			t.Fatal(err)
		}
		for _, excluded := range []string{"request_hash", "secret", "api-secret", cookie.Value, "issues_fts", "documents_fts", "schema_migrations", "database_path", "backup_dir", "api_tokens", "password_hash"} {
			if strings.Contains(w.Body.String(), excluded) {
				t.Fatalf("leaked %s", excluded)
			}
		}
	}
	expect(t, f.request("GET", "/api/workspaces/missing/export", "", "", "Bearer api-secret", "", "", nil), 404, "NOT_FOUND")
	logs := f.log.String()
	for _, part := range []string{"Workspace 已匯出", "workspace_key=aa", "actor=mcp:ci", "actor=user", "bytes=", "duration="} {
		if !strings.Contains(logs, part) {
			t.Fatalf("missing log %q: %s", part, logs)
		}
	}
	for _, secret := range []string{"api-secret", cookie.Value} {
		if strings.Contains(logs, secret) {
			t.Fatal("secret in log")
		}
	}
}

func TestExportHTTPDocuments(t *testing.T) {
	f := setup(t)
	s := service.New(f.db, nil)
	ctx := context.Background()
	if _, err := s.CreateWorkspace(ctx, "tester", "aa", "AA"); err != nil {
		t.Fatal(err)
	}
	p, err := s.CreateProject(ctx, "tester", "aa", "AA", "Project", nil)
	if err != nil {
		t.Fatal(err)
	}
	rid := "document-request"
	doc, _, err := s.CreateDocument(ctx, "tester", "aa", service.CreateDocumentInput{ProjectKey: "AA", Title: "old", Body: "old body", RequestID: &rid})
	if err != nil {
		t.Fatal(err)
	}
	title, body, archived := "new", "new body", true
	if _, err := s.UpdateDocument(ctx, "editor", "aa", strconv.FormatInt(doc.ID, 10), service.UpdateDocumentInput{Version: 1, Title: &title, Body: &body, Archived: &archived}); err != nil {
		t.Fatal(err)
	}
	plain, _, err := s.CreateDocument(ctx, "tester", "aa", service.CreateDocumentInput{ProjectKey: "AA", Title: "plain"})
	if err != nil {
		t.Fatal(err)
	}
	w := f.request("GET", "/api/workspaces/aa/export", "", "", "Bearer api-secret", "", "", nil)
	expect(t, w, 200, `"export_version":1`)
	var snapshot map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	documents := snapshot["documents"].([]any)
	if len(documents) != 2 {
		t.Fatalf("documents: %v", documents)
	}
	for n, value := range documents {
		row := value.(map[string]any)
		if len(row) != 11 || row["project_id"] != strconv.FormatInt(p.ID, 10) || row["project_key"] != "AA" {
			t.Fatalf("document shape: %v", row)
		}
		revisions, ok := row["revisions"].([]any)
		if !ok {
			t.Fatalf("revisions must be array: %v", row)
		}
		if n == 0 {
			if row["id"] != strconv.FormatInt(doc.ID, 10) || row["title"] != title || row["body"] != body || row["version"] != float64(2) || row["request_id"] != rid || row["archived_at"] == nil || len(revisions) != 1 {
				t.Fatalf("edited document: %v", row)
			}
			r := revisions[0].(map[string]any)
			if len(r) != 6 || r["version"] != float64(1) || r["title"] != "old" || r["body"] != "old body" || r["actor"] != "editor" {
				t.Fatalf("revision shape: %v", r)
			}
		} else if row["id"] != strconv.FormatInt(plain.ID, 10) || row["title"] != "plain" || row["body"] != "" || row["version"] != float64(1) || row["request_id"] != nil || row["archived_at"] != nil || len(revisions) != 0 {
			t.Fatalf("plain document: %v", row)
		}
		rows := []any{row}
		rows = append(rows, revisions...)
		checkExportRows(t, rows)
	}
	for _, excluded := range []string{"request_hash", "documents_fts"} {
		if strings.Contains(w.Body.String(), excluded) {
			t.Fatalf("leaked %s", excluded)
		}
	}
}

func checkExportRows(t *testing.T, rows []any) {
	t.Helper()
	for _, row := range rows {
		for field, value := range row.(map[string]any) {
			if value == nil {
				continue
			}
			if field == "id" || strings.HasSuffix(field, "_id") {
				if _, ok := value.(string); !ok {
					t.Fatalf("id %s=%v", field, value)
				}
			}
			if strings.HasSuffix(field, "_at") {
				stamp, ok := value.(string)
				if !ok {
					t.Fatalf("timestamp %s=%v", field, value)
				}
				if _, err := time.Parse("2006-01-02T15:04:05Z", stamp); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

type blockedExportWriter struct {
	*httptest.ResponseRecorder
	entered, release chan struct{}
}

func (w *blockedExportWriter) Write(p []byte) (int, error) {
	close(w.entered)
	<-w.release
	return w.ResponseRecorder.Write(p)
}

func TestExportReleasesTransactionBeforeWrite(t *testing.T) {
	f := setup(t)
	s := service.New(f.db, nil)
	ctx := context.Background()
	if _, err := s.CreateWorkspace(ctx, "tester", "aa", "AA"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(ctx, "tester", "aa", "AA", "AA", nil); err != nil {
		t.Fatal(err)
	}
	w := &blockedExportWriter{httptest.NewRecorder(), make(chan struct{}), make(chan struct{})}
	r := httptest.NewRequest(http.MethodGet, origin+"/api/workspaces/aa/export", nil)
	r.Header.Set("Authorization", "Bearer api-secret")
	done := make(chan struct{})
	go func() { defer close(done); f.h.ServeHTTP(w, r) }()
	defer func() {
		close(w.release)
		<-done
		expect(t, w.ResponseRecorder, 200, `"issues":[]`)
		if strings.Contains(w.Body.String(), "created-while-blocked") {
			t.Error("snapshot included later issue")
		}
	}()
	select {
	case <-w.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not write")
	}
	deadline, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if _, _, err := s.CreateIssue(deadline, "tester", "aa", service.CreateIssueInput{ProjectKey: "AA", Title: "created-while-blocked"}); err != nil {
		t.Fatalf("write blocked by export: %v", err)
	}
}

func TestExportErrors(t *testing.T) {
	f := setup(t)
	s := service.New(f.db, nil)
	ctx := context.Background()
	if _, err := s.CreateWorkspace(ctx, "tester", "aa", "AA"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(ctx, "tester", "aa", "AA", "AA", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CreateIssue(ctx, "tester", "aa", service.CreateIssueInput{ProjectKey: "AA", Title: "AA"}); err != nil {
		t.Fatal(err)
	}
	// Malformed stored JSON is deliberately unreachable through the Service.
	if _, err := f.db.Exec("UPDATE activity SET new_value='broken-json'"); err != nil {
		t.Fatal(err)
	}
	w := f.request("GET", "/api/workspaces/aa/export", "", "", "Bearer api-secret", "", "", nil)
	expect(t, w, 500, "INTERNAL_ERROR")
	if w.Header().Get("Content-Disposition") != "" {
		t.Fatal("partial download on encode failure")
	}
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	expect(t, f.request("GET", "/api/workspaces/aa/export", "", "", "Bearer api-secret", "", "", nil), 500, "INTERNAL_ERROR")
}

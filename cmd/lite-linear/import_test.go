package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/muchblack/lite-linear/internal/service"
	"github.com/muchblack/lite-linear/internal/store"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

type importTransport func(*http.Request) (*http.Response, error)

func (f importTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestImportLinearEndToEnd(t *testing.T) {
	t.Setenv("LINEAR_API_KEY", "test-secret")
	dir := t.TempDir()
	path := filepath.Join(dir, "db")
	cfg := writeConfig(t, dir, map[string]any{"database_path": path})
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err = store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	s := service.New(db, nil)
	s.CreateWorkspace(ctx, "cli", "work", "Work")
	s.CreateProject(ctx, "cli", "work", "PR", "Project", nil)
	s.CreateIssue(ctx, "cli", "work", service.CreateIssueInput{ProjectKey: "PR", Title: "existing"})
	color := "#000000"
	s.CreateLabel(ctx, "cli", "work", "reuse", &color)
	// The default HTTP transport is the existing injection seam, without opening sockets.
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	broken := true
	changed := false
	http.DefaultTransport = importTransport(func(r *http.Request) (*http.Response, error) {
		var req struct {
			Query     string
			Variables map[string]any
		}
		json.NewDecoder(r.Body).Decode(&req)
		q := req.Query
		body := fmt.Sprintf(`{"data":{"projects":{"nodes":[{"id":"p","name":"Source","public":%t}],"pageInfo":{"hasNextPage":false}}}}`, broken)
		if strings.Contains(q, "query Issues") {
			nodes := []map[string]any{}
			states := []string{"backlog", "unstarted", "started", "completed", "canceled", "triage"}
			for n := 6; n >= 1; n-- {
				title := fmt.Sprint("title", n)
				if changed {
					title = "changed"
				}
				node := map[string]any{"id": fmt.Sprint(n), "identifier": fmt.Sprintf("OLD-%d", n), "title": title, "description": "desc", "url": "https://linear.app/old", "createdAt": fmt.Sprintf("2020-01-%02dT03:04:05.123Z", n), "state": map[string]string{"type": states[n-1]}, "priority": n % 5}
				if n == 2 {
					node["parent"] = map[string]string{"id": "1"}
				}
				if n == 3 {
					node["parent"] = map[string]string{"id": "outside"}
				}
				if n == 4 {
					node["archivedAt"] = "2020-02-01T01:02:03Z"
				}
				text := "body"
				if broken && n == 2 {
					text = strings.Repeat("x", 20001)
				}
				connection := func(nodes any) map[string]any {
					return map[string]any{"nodes": nodes, "pageInfo": map[string]bool{"hasNextPage": false}}
				}
				node["comments"] = connection([]map[string]any{{"body": text, "createdAt": "2020-01-02T00:00:00Z", "user": map[string]string{"name": "Alice"}}, {"body": "first", "createdAt": "2020-01-01T00:00:00Z", "user": nil}})
				relations := json.RawMessage(`[]`)
				if n == 1 {
					relations = json.RawMessage(`[{"type":"blocks","relatedIssue":{"id":"2"}},{"type":"related","relatedIssue":{"id":"3"}},{"type":"duplicate","relatedIssue":{"id":"4"}},{"type":"blocks","relatedIssue":{"id":"outside"}}]`)
				}
				node["relations"] = connection(relations)
				node["labels"] = connection([]map[string]string{{"name": "reuse", "color": "#abcdef"}, {"name": "new", "color": "#AbC"}})
				nodes = append(nodes, node)
			}
			raw, _ := json.Marshal(nodes)
			body = `{"data":{"issues":{"nodes":` + string(raw) + `,"pageInfo":{"hasNextPage":false}}}}`
		}
		if !json.Valid([]byte(body)) {
			t.Fatal("invalid fixture JSON")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	var out, stderr bytes.Buffer
	call := func() int {
		out.Reset()
		stderr.Reset()
		return run([]string{"import", "linear", "--config", cfg, "--workspace", "work", "--project", "PR", "--linear-project", "source"}, &out, &stderr)
	}
	if code := call(); code != 1 || !strings.Contains(out.String(), "imported: 5") || !strings.Contains(out.String(), "failed:") {
		t.Fatalf("first run %d %s %s", code, &out, &stderr)
	}
	broken = false
	var public bool
	if err := db.QueryRow(`SELECT public FROM projects WHERE key='PR'`).Scan(&public); err != nil || public {
		t.Fatalf("import made project public: %v %v", public, err)
	}
	if _, err := db.Exec(`UPDATE projects SET public=1 WHERE key='PR'`); err != nil {
		t.Fatal(err)
	}
	if code := call(); code != 0 || !strings.Contains(out.String(), "imported: 1") || !strings.Contains(out.String(), "already imported") {
		t.Fatalf("recovery %d %s %s", code, &out, &stderr)
	}
	var activity, next int
	if err := db.QueryRow(`SELECT public FROM projects WHERE key='PR'`).Scan(&public); err != nil || !public {
		t.Fatalf("import cleared public setting: %v %v", public, err)
	}
	db.QueryRow("SELECT count(*) FROM activity").Scan(&activity)
	db.QueryRow("SELECT next_seq FROM projects").Scan(&next)
	if code := call(); code != 0 || !strings.Contains(out.String(), "imported: 0") {
		t.Fatalf("identical replay %d %s %s", code, &out, &stderr)
	}
	changed = true
	if code := call(); code != 0 || !strings.Contains(out.String(), "imported: 0") {
		t.Fatalf("replay %d %s %s", code, &out, &stderr)
	}
	var count int
	db.QueryRow("SELECT count(*) FROM activity").Scan(&count)
	if count != activity {
		t.Fatal("replay activity")
	}
	db.QueryRow("SELECT next_seq FROM projects").Scan(&count)
	if count != next {
		t.Fatal("replay seq")
	}
	for table, want := range map[string]int{"issues": 7, "comments": 12, "labels": 2, "issue_relations": 2} {
		db.QueryRow("SELECT count(*) FROM " + table).Scan(&count)
		if count != want {
			t.Fatalf("%s %d", table, count)
		}
	}
	first, _ := s.ImportedIssue(ctx, "work", "linear:1")
	if first.TokensClaude != nil || first.TokensCodex != nil || first.TokensAgy != nil {
		t.Fatalf("import token fields: %+v", first)
	}
	if first.EstimateHours != nil || first.ActualHours != nil || first.StartedOn != nil || first.CompletedOn != nil {
		t.Fatalf("import time fields: %+v", first)
	}
	if first.Seq != 2 || first.Status != "backlog" || first.CreatedAt != "2020-01-01 03:04:05" || !strings.HasSuffix(first.Description, "OLD-1\nhttps://linear.app/old") {
		t.Fatalf("mapping %+v", first)
	}
	labels, err := s.ListLabels(ctx, "work")
	if err != nil || len(labels) != 2 || labels[0].Name != "new" || labels[0].Color != "#aabbcc" || labels[1].Color != "#000000" {
		t.Fatalf("label mapping %+v %v", labels, err)
	}
	detail, err := s.GetIssue(ctx, "work", first.Identifier())
	if err != nil || len(detail.Blocks) != 1 || detail.Blocks[0].Identifier() != "PR-7" || len(detail.BlockedBy) != 0 || len(detail.Relates) != 1 {
		t.Fatalf("relation direction %+v %v", detail, err)
	}
	for _, reason := range []string{"parent: 目標不在", "relation: 目標不在", "relation: 不支援 duplicate"} {
		if !strings.Contains(out.String(), reason) {
			t.Fatalf("missing report item %q: %s", reason, &out)
		}
	}
	for n, status := range []string{"backlog", "todo", "in_progress", "done", "canceled", "backlog"} {
		i, err := s.ImportedIssue(ctx, "work", fmt.Sprintf("linear:%d", n+1))
		if err != nil || i.Status != status || i.Priority != (n+1)%5 {
			t.Fatalf("state %+v %v", i, err)
		}
		if n == 3 && (i.ArchivedAt == nil || *i.ArchivedAt != "2020-02-01 01:02:03") {
			t.Fatal("archive")
		}
	}
	child, _ := s.GetIssue(ctx, "work", "PR-7")
	if child.ParentID == nil || *child.ParentID != first.ID {
		t.Fatalf("parent %+v", child)
	}
	comments, _, _ := s.ListComments(ctx, "work", first.Identifier(), 50, nil)
	if !strings.HasPrefix(comments[0].Body, "unknown — 2020-01-01T00:00:00Z") || comments[0].Author != "cli" || !strings.HasPrefix(comments[1].Body, "Alice — 2020-01-02T00:00:00Z") {
		t.Fatalf("comments %+v", comments)
	}
	db.QueryRow("SELECT count(*) FROM activity WHERE field='created' AND actor='cli'").Scan(&count)
	if count != 7 {
		t.Fatal("created activity")
	}
	db.QueryRow("SELECT count(*) FROM activity WHERE field='comment_added' AND actor='cli'").Scan(&count)
	if count != 12 {
		t.Fatal("comment activity")
	}
	if strings.Contains(out.String()+stderr.String(), "test-secret") {
		t.Fatal("secret leaked")
	}
}

func TestImportLinearPreflight(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "db")
	cfg := writeConfig(t, dir, map[string]any{"database_path": path})
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err = store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	svc := service.New(db, nil)
	svc.CreateWorkspace(ctx, "cli", "work", "Work")
	svc.CreateProject(ctx, "cli", "work", "PR", "Project", nil)
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	for _, tc := range []struct {
		name, key, workspace, project, body, want string
		status                                    int
		network                                   bool
		extra                                     []string
	}{
		{name: "missing key", workspace: "work", project: "PR", want: "LINEAR_API_KEY"},
		{name: "missing workspace", key: "test-secret", workspace: "missing", project: "PR", want: "not found"},
		{name: "missing project", key: "test-secret", workspace: "work", project: "XX", want: "not found"},
		{name: "unauthorized", key: "test-secret", workspace: "work", project: "PR", status: 401, body: "test-secret", want: "API key 無效"},
		{name: "forbidden", key: "test-secret", workspace: "work", project: "PR", status: 403, body: "test-secret", want: "API key 無效"},
		{name: "graphql auth", key: "test-secret", workspace: "work", project: "PR", status: 200, body: `{"errors":[{"message":"test-secret","extensions":{"code":"AUTHENTICATION_ERROR"}}]}`, want: "API key 無效"},
		{name: "rate limit", key: "test-secret", workspace: "work", project: "PR", status: 429, body: "test-secret", want: "速率限制"},
		{name: "network", key: "test-secret", workspace: "work", project: "PR", network: true, want: "網路"},
		{name: "malformed", key: "test-secret", workspace: "work", project: "PR", status: 200, body: "test-secret", want: "格式錯誤"},
		{name: "ambiguous", key: "test-secret", workspace: "work", project: "PR", status: 200, body: `{"data":{"projects":{"nodes":[{"id":"p1","name":"source"},{"id":"p2","name":"SOURCE"}],"pageInfo":{"hasNextPage":false}}}}`, want: "p1, p2"},
		{name: "no project match", key: "test-secret", workspace: "work", project: "PR", status: 200, body: `{"data":{"projects":{"nodes":[],"pageInfo":{"hasNextPage":false}}}}`, want: "找不到"},
		{name: "no api key flag", key: "test-secret", workspace: "work", project: "PR", extra: []string{"--api-key", "test-secret"}, want: "flag provided but not defined"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LINEAR_API_KEY", tc.key)
			http.DefaultTransport = importTransport(func(*http.Request) (*http.Response, error) {
				if tc.network {
					return nil, errors.New("test-secret")
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body)), Header: make(http.Header)}, nil
			})
			args := append([]string{"import", "linear", "--config", cfg, "--workspace", tc.workspace, "--project", tc.project, "--linear-project", "source"}, tc.extra...)
			var out, stderr bytes.Buffer
			code := run(args, &out, &stderr)
			if code != 1 || !strings.Contains(stderr.String(), tc.want) || strings.Contains(out.String()+stderr.String(), "test-secret") {
				t.Fatalf("exit %d out %s err %s", code, &out, &stderr)
			}
			for _, table := range []string{"issues", "labels", "activity"} {
				var count int
				if err := db.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil || count != 0 {
					t.Fatalf("%s wrote %d: %v", table, count, err)
				}
			}
		})
	}
	var out, stderr bytes.Buffer
	run(nil, &out, &stderr)
	if !strings.Contains(stderr.String(), "import linear") {
		t.Fatal("CLI usage must list import linear")
	}
}

func TestLinearStatusCoversEveryStateType(t *testing.T) {
	// Every Linear workflow state type must map; an unmapped one fails the whole issue.
	want := map[string]string{
		"triage":    "backlog",
		"backlog":   "backlog",
		"unstarted": "todo",
		"started":   "in_progress",
		"completed": "done",
		"canceled":  "canceled",
		"duplicate": "canceled",
	}
	for stateType, status := range want {
		if got := linearStatus[stateType]; got != status {
			t.Errorf("linearStatus[%q] = %q, want %q", stateType, got, status)
		}
	}
}

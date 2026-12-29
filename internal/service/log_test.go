package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muchblack/lite-linear/internal/service"
	"github.com/muchblack/lite-linear/internal/store"
)

func TestCreationLogs(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "log.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	svc := service.New(db, logger)
	if _, err := svc.CreateWorkspace(ctx, "operator", " Personal ", " 個人 "); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateProject(ctx, "operator", "personal", " web ", " 網站 ", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateLabel(ctx, "operator", "personal", " 緊急 ", nil); err != nil {
		t.Fatal(err)
	}
	for _, create := range []func() error{
		func() error { _, err := svc.CreateWorkspace(ctx, "operator", "personal", "duplicate"); return err },
		func() error {
			_, err := svc.CreateProject(ctx, "operator", "personal", "WEB", "duplicate", nil)
			return err
		},
		func() error { _, err := svc.CreateLabel(ctx, "operator", "personal", "緊急", nil); return err },
		func() error { _, err := svc.CreateWorkspace(ctx, "operator", "invalid_", "bad"); return err },
		func() error {
			_, err := svc.CreateProject(ctx, "operator", "missing", "OK", "missing", nil)
			return err
		},
		func() error { _, err := svc.CreateLabel(ctx, "operator", "missing", "missing", nil); return err },
	} {
		if err := create(); err == nil {
			t.Fatal("failed creation succeeded")
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateWorkspace(ctx, "operator", "company", "公司"); err == nil {
		t.Fatal("closed database accepted write")
	}
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("creation records=%d: %s", len(lines), logs.String())
	}
	for i, want := range []map[string]string{
		{"entity": "workspace", "workspace_key": "personal", "key": "personal", "name": "個人"},
		{"entity": "project", "workspace_key": "personal", "key": "WEB", "name": "網站"},
		{"entity": "label", "workspace_key": "personal", "name": "緊急"},
	} {
		var record map[string]any
		if err := json.Unmarshal([]byte(lines[i]), &record); err != nil {
			t.Fatal(err)
		}
		want["level"] = "INFO"
		want["actor"] = "operator"
		for key, value := range want {
			if record[key] != value {
				t.Fatalf("%s: %v want %s=%s", want["entity"], record, key, value)
			}
		}
		if want["entity"] == "label" {
			if _, exists := record["key"]; exists {
				t.Fatal("label must use name, not key")
			}
		}
		if len(record) != len(want)+2 {
			t.Fatalf("unexpected log fields: %v", record)
		}
	}
}

func TestProjectUpdateTextLogs(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "project.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	svc := service.New(db, slog.New(slog.NewTextHandler(&logs, nil)))
	if _, err := svc.CreateWorkspace(ctx, "cli", "work", "Work"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateProject(ctx, "cli", "work", "WEB", "Web", nil); err != nil {
		t.Fatal(err)
	}
	name := "  收銀台 "
	for _, tc := range []struct {
		name *string
		want string
	}{
		{&name, "name_zh=收銀台"},
		{nil, "name_zh=<nil>"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			logs.Reset()
			if _, err := svc.UpdateProject(ctx, "cli", "work", "WEB", service.UpdateProjectInput{NameZh: tc.name, NameZhSet: true}); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(logs.String(), tc.want) || strings.Contains(logs.String(), "0x") || strings.Count(logs.String(), "Project 已更新") != 1 {
				t.Fatalf("want %s without pointer address: %s", tc.want, logs.String())
			}
		})
	}
}

func TestProjectUpdateLogs(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "project.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	svc := service.New(db, slog.New(slog.NewJSONHandler(&logs, nil)))
	if _, err := svc.CreateWorkspace(ctx, "cli", "work", "Work"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateProject(ctx, "cli", "work", "WEB", "Web", nil); err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	name := "  收銀台 "
	english := " New Web "
	if _, err := svc.UpdateProject(ctx, "mcp:bot", "work", " web ", service.UpdateProjectInput{Name: &english, NameZh: &name, NameZhSet: true}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("records: %s", logs.String())
	}
	var record map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &record); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{"level": "INFO", "msg": "Project 已更新", "actor": "mcp:bot", "entity": "project", "workspace_key": "work", "key": "WEB", "name": "New Web", "name_zh": "收銀台", "public": false} {
		if record[key] != want {
			t.Fatalf("%s=%v want %v", key, record[key], want)
		}
	}
	logs.Reset()
	if _, err := db.Exec(`CREATE TRIGGER reject_project_update BEFORE UPDATE ON projects BEGIN SELECT RAISE(FAIL, 'unexpected UPDATE'); END`); err != nil {
		t.Fatal(err)
	}
	for _, in := range []service.UpdateProjectInput{
		{Name: &english}, {NameZh: &name, NameZhSet: true}, {Name: &english, NameZh: &name, NameZhSet: true},
	} {
		p, err := svc.UpdateProject(ctx, "cli", "work", "WEB", in)
		if err != nil || p.Name != "New Web" || p.NameZh == nil || *p.NameZh != "收銀台" {
			t.Fatalf("no-op: %+v %v", p, err)
		}
	}
	if _, err := db.Exec(`DROP TRIGGER reject_project_update`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateProject(ctx, "cli", "work", "WEB", service.UpdateProjectInput{NameZh: &name, NameZhSet: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateProject(ctx, "cli", "missing", "WEB", service.UpdateProjectInput{NameZhSet: true}); err == nil {
		t.Fatal("missing workspace accepted")
	}
	if logs.Len() != 0 {
		t.Fatalf("no-op/failure logged: %s", logs.String())
	}
	if _, err := svc.UpdateProject(ctx, "cli", "work", "WEB", service.UpdateProjectInput{NameZhSet: true}); err != nil {
		t.Fatal(err)
	}
	if strings.Count(logs.String(), "\n") != 1 {
		t.Fatal("clear must log once")
	}
	logs.Reset()
	if _, err := svc.UpdateProject(ctx, "cli", "work", "WEB", service.UpdateProjectInput{NameZhSet: true}); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"", " ", strings.Repeat("中", 101), string([]byte{0xff})} {
		if _, err := svc.CreateProject(ctx, "cli", "work", "NEW", "New", &invalid); err == nil {
			t.Fatal("create accepted invalid name")
		}
		if _, err := svc.UpdateProject(ctx, "cli", "work", "WEB", service.UpdateProjectInput{NameZh: &invalid, NameZhSet: true}); err == nil {
			t.Fatal("update accepted invalid name")
		}
	}
	if logs.Len() != 0 {
		t.Fatalf("null no-op/invalid logged: %s", logs.String())
	}
	next := " new "
	if _, err := svc.UpdateProject(ctx, "cli", "work", "WEB", service.UpdateProjectInput{Key: &next}); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(bytes.TrimSpace(logs.Bytes()), &record); err != nil {
		t.Fatal(err)
	}
	if record["old_key"] != "WEB" || record["key"] != "NEW" || record["msg"] != "Project 已更新" {
		t.Fatalf("rename log: %v", record)
	}
	logs.Reset()
	if _, err := db.Exec(`CREATE TRIGGER reject_project_update BEFORE UPDATE ON projects BEGIN SELECT RAISE(FAIL, 'unexpected UPDATE'); END`); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"WEB", "NEW"} {
		p, err := svc.UpdateProject(ctx, "cli", "work", path, service.UpdateProjectInput{Key: &next})
		if err != nil || p.Key != "NEW" {
			t.Fatalf("key no-op: %+v %v", p, err)
		}
	}
	var aliases int
	if err := db.QueryRow(`SELECT count(*) FROM project_key_aliases`).Scan(&aliases); err != nil || aliases != 1 || logs.Len() != 0 {
		t.Fatalf("key no-op wrote aliases/logs: %d %v %s", aliases, err, logs.String())
	}
}

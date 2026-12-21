package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/muchblack/lite-linear/internal/service"
	"github.com/muchblack/lite-linear/internal/store"
)

func TestRestoreRehearsal(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "live.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := service.New(db, logger)
	for _, workspace := range []string{"personal", "company"} {
		if _, err := svc.CreateWorkspace(ctx, "cli", workspace, workspace); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.CreateProject(ctx, "cli", workspace, "APP", "專案", nil); err != nil {
			t.Fatal(err)
		}
		label, err := svc.CreateLabel(ctx, "cli", workspace, "標籤", nil)
		if err != nil {
			t.Fatal(err)
		}
		parent, _, err := svc.CreateIssue(ctx, "cli", workspace, service.CreateIssueInput{ProjectKey: "APP", Title: "備份測試 nebula", LabelIDs: []string{strconv.FormatInt(label.ID, 10)}})
		if err != nil {
			t.Fatal(err)
		}
		parentID := strconv.FormatInt(parent.ID, 10)
		child, _, err := svc.CreateIssue(ctx, "cli", workspace, service.CreateIssueInput{ProjectKey: "APP", Title: "子票", ParentID: &parentID})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.AddRelation(ctx, "cli", workspace, service.RelationInput{IssueRef: parent.Identifier(), RelatedRef: child.Identifier(), Type: "blocks"}); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.CreateComment(ctx, "cli", workspace, parent.Identifier(), "還原留言"); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	config := writeConfig(t, dir, map[string]any{"database_path": path, "backup_dir": dir})
	var out, stderr bytes.Buffer
	if code := run([]string{"backup", "--config", config}, &out, &stderr); code != 0 {
		t.Fatalf("backup: %s", &stderr)
	}
	var backupPath string
	var size int64
	if _, err := fmt.Sscanf(out.String(), "%s\t%d", &backupPath, &size); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	restored := filepath.Join(t.TempDir(), "data.db")
	if err := os.WriteFile(restored, data, 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	stderr.Reset()
	if code := run([]string{"backup", "verify", "--file", restored}, &out, &stderr); code != 0 {
		t.Fatalf("verify: %s", &stderr)
	}
	recovered, err := store.Open(restored)
	if err != nil {
		t.Fatal(err)
	}
	defer recovered.Close()
	if err := store.Migrate(ctx, recovered, store.Migrations); err != nil {
		t.Fatal(err)
	}
	svc = service.New(recovered, logger)
	workspaces, err := svc.ListWorkspaces(ctx)
	if err != nil || len(workspaces) != 2 {
		t.Fatalf("workspaces %v %v", workspaces, err)
	}
	for _, workspace := range []string{"personal", "company"} {
		projects, err := svc.ListProjects(ctx, workspace)
		if err != nil || len(projects) != 1 {
			t.Fatalf("projects %v %v", projects, err)
		}
		labels, err := svc.ListLabels(ctx, workspace)
		if err != nil || len(labels) != 1 {
			t.Fatalf("labels %v %v", labels, err)
		}
		for _, query := range []string{"備份", "nebula"} {
			issues, _, err := svc.ListIssues(ctx, workspace, service.ListIssuesInput{Query: query, Limit: 50})
			if err != nil || len(issues) != 1 || issues[0].Identifier() != "APP-1" {
				t.Fatalf("search %s %v %v", query, issues, err)
			}
		}
		parent, err := svc.GetIssue(ctx, workspace, "APP-1")
		if err != nil {
			t.Fatal(err)
		}
		if len(parent.Labels) != 1 || len(parent.Children) != 1 || parent.Children[0].Identifier() != "APP-2" || len(parent.Blocks) != 1 || parent.Blocks[0].Identifier() != "APP-2" || len(parent.Comments) != 1 || parent.Comments[0].Body != "還原留言" {
			t.Fatalf("incomplete parent: %+v", parent)
		}
		child, err := svc.GetIssue(ctx, workspace, "APP-2")
		if err != nil || child.ParentID == nil || *child.ParentID != parent.ID || len(child.BlockedBy) != 1 {
			t.Fatalf("child %+v %v", child, err)
		}
		next, _, err := svc.CreateIssue(ctx, "cli", workspace, service.CreateIssueInput{ProjectKey: "APP", Title: "還原後新票"})
		if err != nil || next.Seq != 3 {
			t.Fatalf("sequence %+v %v", next, err)
		}
	}
}

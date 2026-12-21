package service_test

import (
	"context"
	"errors"
	"github.com/muchblack/lite-linear/internal/service"
	"github.com/muchblack/lite-linear/internal/store"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportPreservesCreateValidation(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "validation.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err = store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	_, _, err = service.New(db, nil).CreateIssue(ctx, "cli", "missing", service.CreateIssueInput{})
	if !errors.Is(err, service.ErrInvalidArgument) {
		t.Fatalf("normal create must validate before workspace lookup: %v", err)
	}
}

func TestImportAtomicReplay(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "import.db"))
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
	importer, ok := any(s).(interface {
		ImportIssue(context.Context, string, service.CreateIssueInput, string, *string, []string) (service.Issue, bool, error)
	})
	if !ok {
		t.Fatal("missing atomic import entry point")
	}
	id := "linear:uuid"
	archived := "2020-02-03 04:05:06"
	in := service.CreateIssueInput{ProjectKey: "PR", Title: "import", RequestID: &id}
	_, _, err = importer.ImportIssue(ctx, "work", in, "2020-01-02 03:04:05", &archived, []string{"ok", strings.Repeat("x", 20001)})
	if err == nil {
		t.Fatal("invalid comment accepted")
	}
	var count int
	db.QueryRow("SELECT count(*) FROM issues").Scan(&count)
	if count != 0 {
		t.Fatal("issue did not roll back")
	}
	i, replay, err := importer.ImportIssue(ctx, "work", in, "2020-01-02 03:04:05", &archived, []string{"original author at 2020-01-02T03:04:05Z\nbody"})
	if err != nil || replay || i.Seq != 1 || i.CreatedAt != "2020-01-02 03:04:05" || i.ArchivedAt == nil || *i.ArchivedAt != archived {
		t.Fatalf("import: %+v %v %v", i, replay, err)
	}
	if i.EstimateHours != nil || i.ActualHours != nil || i.StartedOn != nil || i.CompletedOn != nil {
		t.Fatalf("import time fields: %+v", i)
	}
	in.Title = "changed"
	_, replay, err = importer.ImportIssue(ctx, "work", in, "2020-01-02 03:04:05", nil, []string{"duplicate"})
	if err != nil || !replay {
		t.Fatalf("replay %v %v", replay, err)
	}
	db.QueryRow("SELECT count(*) FROM comments WHERE author='cli'").Scan(&count)
	if count != 1 {
		t.Fatalf("comments %d", count)
	}
	db.QueryRow("SELECT count(*) FROM activity WHERE actor='cli' AND field IN ('created','comment_added')").Scan(&count)
	if count != 2 {
		t.Fatalf("activity %d", count)
	}
	s.CreateWorkspace(ctx, "cli", "other", "Other")
	s.CreateProject(ctx, "cli", "other", "PR", "Project", nil)
	if _, _, err = importer.ImportIssue(ctx, "other", in, "2020-01-02 03:04:05", nil, nil); err == nil {
		t.Fatal("cross workspace replay accepted")
	}
}

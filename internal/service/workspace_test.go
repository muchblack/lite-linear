package service_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muchblack/lite-linear/internal/service"
	"github.com/muchblack/lite-linear/internal/store"
)

func TestCreateWorkspace(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "service.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	s := service.New(db, nil)
	w, err := s.CreateWorkspace(ctx, "operator", " Personal ", " 個人 ")
	if err != nil {
		t.Fatal(err)
	}
	if w.Key != "personal" || w.Name != "個人" || w.ID <= 0 || w.CreatedAt == "" {
		t.Fatalf("workspace not created/normalized: %+v", w)
	}
	var key, name string
	if err := db.QueryRow("SELECT key,name FROM workspaces WHERE id = ?", w.ID).Scan(&key, &name); err != nil || key != "personal" || name != "個人" {
		t.Fatalf("not persisted: %s %s %v", key, name, err)
	}
	if _, err := s.CreateWorkspace(ctx, "operator", "PERSONAL", "duplicate"); !errors.Is(err, service.ErrKeyExists) {
		t.Fatalf("duplicate error: %v", err)
	}
	for _, tc := range []struct{ key, name, field string }{
		{"1abc", "name", "key"}, {"a", "name", "key"}, {strings.Repeat("a", 31), "name", "key"}, {"ab_c", "name", "key"}, {"valid", " ", "name"}, {"valid", strings.Repeat("中", 101), "name"},
	} {
		if _, err := s.CreateWorkspace(ctx, "operator", tc.key, tc.name); err == nil || !strings.Contains(err.Error(), tc.field) {
			t.Fatalf("expected %s validation error: %v", tc.field, err)
		}
	}
	if _, err := s.CreateWorkspace(ctx, "operator", strings.Repeat("a", 30), strings.Repeat("中", 100)); err != nil {
		t.Fatalf("valid boundary rejected: %v", err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM workspaces").Scan(&count); err != nil || count != 2 {
		t.Fatalf("invalid requests wrote rows: %d %v", count, err)
	}
}

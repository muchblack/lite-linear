package main

import (
	"bytes"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muchblack/lite-linear/internal/store"
)

func TestProjectChineseCLI(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "cli.db")
	config := writeConfig(t, dir, map[string]any{"database_path": dbPath})
	var out, stderr bytes.Buffer
	if code := run([]string{"workspace", "create", "--config", config, "--key", "work", "--name", "Work"}, &out, &stderr); code != 0 {
		t.Fatalf("workspace: %s", stderr.String())
	}
	for i, tc := range []struct {
		value *string
		valid bool
	}{{nil, true}, {stringPointer("  收銀台 "), true}, {stringPointer(""), false}, {stringPointer("   "), false}, {stringPointer(strings.Repeat("中", 101)), false}, {stringPointer(strings.Repeat("中", 100)), true}, {stringPointer(string([]byte{0xff})), false}} {
		key := fmt.Sprintf("P%d", i)
		args := []string{"project", "create", "--config", config, "--workspace", "work", "--key", key, "--name", "Original"}
		if tc.value != nil {
			args = append(args, "--name-zh", *tc.value)
		}
		out.Reset()
		stderr.Reset()
		code := run(args, &out, &stderr)
		if (code == 0) != tc.valid {
			t.Fatalf("%d: exit=%d stderr=%s", i, code, stderr.String())
		}
		db, err := store.Open(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		var got *string
		var public bool
		err = db.QueryRow(`SELECT name_zh,public FROM projects WHERE key=?`, key).Scan(&got, &public)
		db.Close()
		if !tc.valid {
			if err != sql.ErrNoRows {
				t.Fatalf("invalid inserted: %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if public {
			t.Fatal("CLI created a public project")
		}
		if (got == nil) != (tc.value == nil) || got != nil && *got != strings.TrimSpace(*tc.value) {
			t.Fatalf("stored: %v", got)
		}
		if !strings.HasPrefix(out.String(), "work\t"+key+"\tOriginal") {
			t.Fatalf("columns: %q", out.String())
		}
	}
}

func stringPointer(v string) *string { return &v }

func TestWorkspaceCLICreationLog(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "cli.db")
	config := writeConfig(t, dir, map[string]any{"database_path": dbPath})
	var out, stderr bytes.Buffer
	args := []string{"workspace", "create", "--config", config, "--key", " Personal ", "--name", "個人"}
	if code := run(args, &out, &stderr); code != 0 {
		t.Fatalf("create exit=%d: %s", code, stderr.String())
	}
	if strings.Count(stderr.String(), "Workspace 已建立") != 1 || !strings.Contains(stderr.String(), "level=INFO") || !strings.Contains(stderr.String(), "actor=cli") || !strings.Contains(stderr.String(), "workspace_key=personal") || !strings.Contains(stderr.String(), "key=personal") || !strings.Contains(stderr.String(), "entity=workspace") || !strings.Contains(stderr.String(), "name=個人") {
		t.Fatalf("workspace creation log=%s", stderr.String())
	}
	if out.String() != "personal\t個人\n" {
		t.Fatalf("stdout=%q", out.String())
	}
	for _, key := range []string{"personal", "invalid_"} {
		stderr.Reset()
		out.Reset()
		if code := run([]string{"workspace", "create", "--config", config, "--key", key, "--name", "個人"}, &out, &stderr); code == 0 || out.Len() != 0 || strings.Contains(stderr.String(), "已建立") {
			t.Fatalf("failed creation log=%s", stderr.String())
		}
	}
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow("SELECT count(*) FROM activity").Scan(&count); err != nil || count != 0 {
		t.Fatalf("activity=%d %v", count, err)
	}
}

func TestProjectLabelCLI(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "cli.db")
	config := writeConfig(t, dir, map[string]any{"database_path": dbPath})
	var out, stderr bytes.Buffer
	call := func(args ...string) int {
		out.Reset()
		stderr.Reset()
		return run(append(args, "--config", config), &out, &stderr)
	}
	for _, workspace := range []string{"personal", "company"} {
		if code := call("workspace", "create", "--key", workspace, "--name", workspace); code != 0 {
			t.Fatalf("workspace exit=%d: %s", code, stderr.String())
		}
		for _, kind := range []string{"project", "label"} {
			args := []string{kind, "create", "--workspace", workspace, "--name", " 緊急 "}
			want := workspace + "\t緊急\t#6b7280\n"
			if kind == "project" {
				args = append(args, "--key", " web ")
				want = workspace + "\tWEB\t緊急\n"
			}
			if code := call(args...); code != 0 || out.String() != want {
				t.Fatalf("%s create exit=%d stdout=%q stderr=%s", kind, code, out.String(), stderr.String())
			}
			if strings.Count(stderr.String(), "已建立") != 1 || !strings.Contains(stderr.String(), "actor=cli") || !strings.Contains(stderr.String(), "entity="+kind) || !strings.Contains(stderr.String(), "workspace_key="+workspace) || !strings.Contains(stderr.String(), "name=緊急") || (kind == "project" && !strings.Contains(stderr.String(), "key=WEB")) {
				t.Fatalf("log: %s", stderr.String())
			}
			if code := call(args...); code == 0 || out.Len() != 0 || !strings.Contains(stderr.String(), "already exists") || strings.Contains(stderr.String(), "已建立") {
				t.Fatalf("duplicate exit=%d stderr=%s", code, stderr.String())
			}
		}
	}
	if code := call("label", "create", "--workspace", "personal", "--name", "彩色", "--color", "#AaBbCc"); code != 0 || out.String() != "personal\t彩色\t#aabbcc\n" {
		t.Fatalf("color: exit=%d stdout=%q stderr=%s", code, out.String(), stderr.String())
	}
	for _, tc := range []struct {
		args    []string
		message string
	}{
		{[]string{"project", "create", "--key", "OK", "--name", "ok"}, "workspace"},
		{[]string{"label", "create", "--name", "ok"}, "workspace"},
		{[]string{"project", "create", "--workspace", "", "--key", "OK", "--name", "ok"}, "workspace"},
		{[]string{"label", "create", "--workspace", "", "--name", "ok"}, "workspace"},
		{[]string{"project", "create", "--workspace", "personal", "--name", "ok"}, "key"},
		{[]string{"project", "create", "--workspace", "personal", "--key", "OK"}, "name"},
		{[]string{"label", "create", "--workspace", "personal"}, "name"},
		{[]string{"project", "create", "--workspace", "personal", "--key", "1A", "--name", "ok"}, "key"},
		{[]string{"project", "create", "--workspace", "personal", "--key", "OK", "--name", strings.Repeat("中", 101)}, "name"},
		{[]string{"label", "create", "--workspace", "personal", "--name", strings.Repeat("中", 51)}, "name"},
		{[]string{"label", "create", "--workspace", "personal", "--name", "ok", "--color", ""}, "color"},
		{[]string{"label", "create", "--workspace", "personal", "--name", "ok", "--color", "#xyzxyz"}, "color"},
	} {
		if code := call(tc.args...); code == 0 || out.Len() != 0 || !strings.Contains(stderr.String(), tc.message) || strings.Contains(stderr.String(), "已建立") {
			t.Fatalf("invalid %v: exit=%d stderr=%s", tc.args, code, stderr.String())
		}
	}
	for _, workspace := range []string{"missing", "PERSONAL", " personal "} {
		for _, kind := range []string{"project", "label"} {
			args := []string{kind, "create", "--workspace", workspace, "--name", "ok"}
			if kind == "project" {
				args = append(args, "--key", "OK")
			}
			if code := call(args...); code == 0 || out.Len() != 0 || !strings.Contains(stderr.String(), "not found") || strings.Contains(stderr.String(), "已建立") {
				t.Fatalf("unknown workspace exit=%d stderr=%s", code, stderr.String())
			}
		}
	}
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for table, want := range map[string]int{"projects": 2, "labels": 3, "activity": 0} {
		var count int
		if err := db.QueryRow(fmt.Sprintf("SELECT count(*) FROM %s", table)).Scan(&count); err != nil || count != want {
			t.Fatalf("%s count=%d want=%d err=%v", table, count, want, err)
		}
	}
	for _, workspace := range []string{"personal", "company"} {
		var key, name string
		if err := db.QueryRow("SELECT p.key,l.name FROM projects p JOIN workspaces w ON w.id=p.workspace_id JOIN labels l ON l.workspace_id=w.id WHERE w.key=? AND l.name=?", workspace, "緊急").Scan(&key, &name); err != nil || key != "WEB" || name != "緊急" {
			t.Fatalf("workspace isolation: %s %s %v", key, name, err)
		}
	}
}

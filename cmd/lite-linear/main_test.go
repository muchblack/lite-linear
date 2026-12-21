package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"golang.org/x/crypto/bcrypt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muchblack/lite-linear/internal/store"
)

func TestPasswordHash(t *testing.T) {
	for _, tc := range []struct {
		input string
		args  []string
		valid bool
	}{
		{"secret\nignored\n", nil, true}, {"secret\r\n", nil, true}, {"\n", nil, false}, {strings.Repeat("x", 73) + "\n", nil, false}, {"secret\n", []string{"secret"}, false},
	} {
		f, err := os.CreateTemp(t.TempDir(), "stdin")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		f.WriteString(tc.input)
		f.Seek(0, 0)
		old := os.Stdin
		os.Stdin = f
		var out, stderr bytes.Buffer
		code := run(append([]string{"password-hash"}, tc.args...), &out, &stderr)
		os.Stdin = old
		if tc.valid {
			if code != 0 || bcrypt.CompareHashAndPassword([]byte(strings.TrimSpace(out.String())), []byte("secret")) != nil {
				t.Fatalf("hash exit=%d: %s", code, stderr.String())
			}
			if strings.Count(out.String(), "\n") != 1 || stderr.Len() != 0 {
				t.Fatal("unexpected output")
			}
		} else if code != 1 || stderr.Len() == 0 {
			t.Fatalf("invalid password accepted: %d", code)
		}
		if strings.Contains(out.String()+stderr.String(), "secret") {
			t.Fatal("password leaked")
		}
	}
}

func TestPasswordLineEndings(t *testing.T) {
	for _, password := range []string{"secret\r", strings.Repeat("x", 72), "secret"} {
		f, err := os.CreateTemp(t.TempDir(), "password")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err = f.WriteString(password); err != nil {
			t.Fatal(err)
		}
		if _, err = f.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		var out, stderr bytes.Buffer
		if err = passwordHash(f, &out, &stderr); err != nil {
			t.Fatal(err)
		}
		if err = bcrypt.CompareHashAndPassword([]byte(strings.TrimSpace(out.String())), []byte(password)); err != nil {
			t.Fatal("password bytes changed")
		}
	}
}

func TestPasswordConfirmation(t *testing.T) {
	for _, tc := range []struct {
		second    string
		readError bool
		valid     bool
	}{{"same", false, true}, {"different", false, false}, {"same", true, false}} {
		reads := 0
		password, err := confirmedPassword(func(prompt string) ([]byte, error) {
			reads++
			if prompt == "" {
				t.Fatal("missing prompt")
			}
			if tc.readError {
				return nil, errors.New("read error")
			}
			if reads == 1 {
				return []byte("same"), nil
			}
			return []byte(tc.second), nil
		})
		if (err == nil) != tc.valid || (tc.valid && string(password) != "same") {
			t.Fatalf("confirmation result=%q err=%v", password, err)
		}
	}
}

func writeConfig(t *testing.T, dir string, values map[string]any) string {
	t.Helper()
	data, err := json.Marshal(values)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestServeStartup(t *testing.T) {
	latest, err := store.LatestVersion(store.Migrations)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"healthy", "migration failure", "newer database", "invalid config"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			dbPath := filepath.Join(dir, "serve.db")
			db, err := store.Open(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if mode == "migration failure" {
				if _, err := db.Exec("CREATE TABLE workspaces (broken TEXT)"); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "newer database" {
				if err := store.Migrate(context.Background(), db, store.Migrations); err != nil {
					t.Fatal(err)
				}
				if _, err := db.Exec("INSERT INTO schema_migrations(version) VALUES (?)", 99); err != nil {
					t.Fatal(err)
				}
			}
			values := map[string]any{"database_path": dbPath, "public_origin": "https://example.test", "password_hash": "$2b$" + strings.Repeat("x", 56), "backup_dir": dir}
			if mode == "invalid config" {
				delete(values, "public_origin")
			}
			path := writeConfig(t, dir, values)
			called := false
			listener := func(network, address string) (net.Listener, error) {
				called = true
				if network != "tcp" || address != "127.0.0.1:8080" {
					t.Fatalf("listen=%s %s", network, address)
				}
				var version int
				if err := db.QueryRow("SELECT max(version) FROM schema_migrations").Scan(&version); err != nil || version != latest {
					t.Fatalf("listener opened before migration: %d %v", version, err)
				}
				return nil, errors.New("listener test stop")
			}
			var out, stderr bytes.Buffer
			code := runWithListener([]string{"serve", "--config", path}, &out, &stderr, listener)
			if code == 0 {
				t.Fatal("startup error must exit non-zero")
			}
			if called != (mode == "healthy") {
				t.Fatalf("listener called=%v for %s: %s", called, mode, stderr.String())
			}
			switch mode {
			case "healthy":
				if !strings.Contains(stderr.String(), "listener test stop") {
					t.Fatalf("listener error lost: %s", stderr.String())
				}
			case "migration failure":
				if !strings.Contains(stderr.String(), "migration") {
					t.Fatalf("migration error lost: %s", stderr.String())
				}
				var count int
				if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = ?", "projects").Scan(&count); err != nil || count != 0 {
					t.Fatalf("partial schema survived: %d %v", count, err)
				}
			case "newer database":
				if !strings.Contains(stderr.String(), "database newer than binary") {
					t.Fatalf("newer error lost: %s", stderr.String())
				}
			case "invalid config":
				if !strings.Contains(stderr.String(), "public_origin") {
					t.Fatalf("config error lost: %s", stderr.String())
				}
			}
		})
	}
}

func TestWorkspaceCLI(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "cli.db")
	path := writeConfig(t, dir, map[string]any{"database_path": dbPath})
	var out, stderr bytes.Buffer
	call := func(key, name string) int {
		out.Reset()
		stderr.Reset()
		return run([]string{"workspace", "create", "--config", path, "--key", key, "--name", name}, &out, &stderr)
	}
	if code := call("personal", "個人"); code != 0 {
		t.Fatalf("create exit=%d: %s", code, stderr.String())
	}
	if !strings.Contains(out.String(), "personal") || !strings.Contains(out.String(), "個人") {
		t.Fatalf("missing success output: %s", out.String())
	}
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var name string
	if err := db.QueryRow("SELECT name FROM workspaces WHERE key = ?", "personal").Scan(&name); err != nil || name != "個人" {
		t.Fatalf("workspace missing: %q %v", name, err)
	}
	if code := call(" Personal ", "duplicate"); code == 0 || !strings.Contains(stderr.String(), "already exists") {
		t.Fatalf("duplicate exit=%d: %s", code, stderr.String())
	}
	if code := call(" Company ", " 公司 "); code != 0 {
		t.Fatalf("normalize exit=%d: %s", code, stderr.String())
	}
	if err := db.QueryRow("SELECT name FROM workspaces WHERE key = ?", "company").Scan(&name); err != nil || name != "公司" {
		t.Fatalf("normalization failed: %q %v", name, err)
	}
	for _, tc := range []struct{ key, name, field string }{
		{"1abc", "name", "key"}, {"a", "name", "key"}, {strings.Repeat("a", 31), "name", "key"}, {"ab_c", "name", "key"}, {"valid", "", "name"}, {"valid", strings.Repeat("中", 101), "name"},
	} {
		if code := call(tc.key, tc.name); code == 0 || !strings.Contains(stderr.String(), tc.field) {
			t.Fatalf("invalid %s exit=%d: %s", tc.field, code, stderr.String())
		}
	}
	for _, args := range [][]string{nil, {"unknown"}, {"workspace"}, {"workspace", "delete"}, {"workspace", "create", "--bogus"}, {"workspace", "create", "extra"}} {
		if code := run(args, &out, &stderr); code == 0 {
			t.Fatalf("invalid command accepted: %v", args)
		}
	}
}

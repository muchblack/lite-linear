package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muchblack/lite-linear/internal/store"
)

func TestBackupCLI(t *testing.T) {
	for _, mode := range []string{"good", "missing", "unwritable", "database"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			backups := filepath.Join(dir, "backups")
			if err := os.Mkdir(backups, 0700); err != nil {
				t.Fatal(err)
			}
			database := filepath.Join(dir, "data.db")
			switch mode {
			case "missing":
				backups = filepath.Join(dir, "missing")
			case "unwritable":
				os.Chmod(backups, 0500)
				defer os.Chmod(backups, 0700)
			case "database":
				database = filepath.Join(dir, "missing", "data.db")
			}
			config := writeConfig(t, dir, map[string]any{"database_path": database, "backup_dir": backups, "password_hash": "SECRET"})
			var out, stderr bytes.Buffer
			code := run([]string{"backup", "--config", config}, &out, &stderr)
			if mode == "good" {
				if code != 0 {
					t.Fatalf("exit=%d: %s", code, &stderr)
				}
				var path string
				var size int64
				if _, err := fmt.Sscanf(out.String(), "%s\t%d", &path, &size); err != nil {
					t.Fatal(err)
				}
				info, err := os.Stat(path)
				if err != nil || info.Size() != size {
					t.Fatalf("size %d %v", size, err)
				}
			} else {
				field := "backup_dir"
				if mode == "database" {
					field = "database_path"
				}
				if code != 1 || !strings.Contains(stderr.String(), field) {
					t.Fatalf("exit=%d %s", code, &stderr)
				}
			}
			if strings.Contains(out.String()+stderr.String(), "SECRET") {
				t.Fatal("secret leaked")
			}
		})
	}
	if _, err := os.Stat("/etc/lite-linear/config.json"); os.IsNotExist(err) {
		var out, stderr bytes.Buffer
		if code := run([]string{"backup"}, &out, &stderr); code != 1 || strings.Contains(stderr.String(), "usage:") {
			t.Fatalf("bare backup not dispatched: %d %s", code, &stderr)
		}
	}
}

type backupListener struct {
	net.Listener
	accept func() (net.Conn, error)
}

func (l backupListener) Accept() (net.Conn, error) { return l.accept() }
func (l backupListener) Close() error              { return nil }
func (l backupListener) Addr() net.Addr            { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)} }

type backupLog struct {
	bytes.Buffer
	recorded chan struct{}
}

func (w *backupLog) Write(p []byte) (int, error) {
	n, err := w.Buffer.Write(p)
	if bytes.Contains(p, []byte("result=")) {
		select {
		case w.recorded <- struct{}{}:
		default:
		}
	}
	return n, err
}
func TestServeBackupLifecycle(t *testing.T) {
	for _, mode := range []string{"success", "backup failure", "listen failure"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			backups := filepath.Join(dir, "backups")
			os.Mkdir(backups, 0700)
			path := writeConfig(t, dir, map[string]any{"database_path": filepath.Join(dir, "data.db"), "backup_dir": backups, "public_origin": "https://example.test", "password_hash": "$2b$" + strings.Repeat("x", 56)})
			var out bytes.Buffer
			stderr := &backupLog{recorded: make(chan struct{}, 1)}
			observed := false
			listen := func(string, string) (net.Listener, error) {
				if mode == "listen failure" {
					return nil, errors.New("listen failed")
				}
				if mode == "backup failure" {
					os.Remove(backups)
				}
				return backupListener{accept: func() (net.Conn, error) {
					select {
					case <-stderr.recorded:
						observed = true
					case <-time.After(time.Second):
					}
					return nil, errors.New("accept stopped")
				}}, nil
			}
			code := runWithListener([]string{"serve", "--config", path}, &out, stderr, listen)
			if code != 1 {
				t.Fatal(code)
			}
			matches, _ := filepath.Glob(filepath.Join(backups, "data-*.db"))
			if mode == "listen failure" {
				if observed || len(matches) != 0 {
					t.Fatal("scheduler ran before listen")
				}
				return
			}
			if !observed || !strings.Contains(stderr.String(), "accept stopped") {
				t.Fatalf("scheduler missing or stopped service: %s", stderr.String())
			}
			if mode == "success" && len(matches) != 1 {
				t.Fatal("catchup missing")
			}
			if mode == "backup failure" && !strings.Contains(stderr.String(), "result=failure") {
				t.Fatal(stderr.String())
			}
		})
	}
}

func TestBackupVerifyCLI(t *testing.T) {
	latest, err := store.LatestVersion(store.Migrations)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "verified.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(context.Background(), db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	db.Close()
	var out, stderr bytes.Buffer
	if code := run([]string{"backup", "verify", "--file", path}, &out, &stderr); code != 0 || out.String() != fmt.Sprintf("ok\t%d\n", latest) {
		t.Fatalf("exit=%d out=%s err=%s", code, &out, &stderr)
	}
	for _, args := range [][]string{{"backup", "verify"}, {"backup", "verify", "--file", filepath.Join(dir, "missing.db")}, {"backup", "verify", "--config", filepath.Join(dir, "missing.json"), "--file", path}} {
		out.Reset()
		stderr.Reset()
		if code := run(args, &out, &stderr); code != 1 || stderr.Len() == 0 {
			t.Fatalf("invalid args %v: %d %s", args, code, &stderr)
		}
	}
}

func TestBackupVerifyCLIRejectsInvalidFiles(t *testing.T) {
	for _, mode := range []string{"missing", "zero", "directory", "corrupt", "empty schema", "newer", "older", "unrelated"} {
		t.Run(mode, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "backup #?.db")
			want := ""
			switch mode {
			case "missing":
				want = "no such file"
			case "zero":
				os.WriteFile(path, nil, 0600)
				want = "non-empty"
			case "directory":
				os.Mkdir(path, 0700)
				want = "regular"
			case "corrupt":
				os.WriteFile(path, []byte("corrupt"), 0600)
				want = "not a database"
			default:
				db, err := store.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := store.Migrate(context.Background(), db, store.Migrations); err != nil {
					t.Fatal(err)
				}
				query := ""
				switch mode {
				case "empty schema":
					query = "DELETE FROM schema_migrations"
					want = "schema older than binary, needs migration"
				case "newer":
					query = "INSERT INTO schema_migrations(version) VALUES(999)"
					want = "schema newer than binary"
				case "older":
					query = "DELETE FROM schema_migrations WHERE version=(SELECT max(version) FROM schema_migrations)"
					want = "schema older than binary, needs migration"
				case "unrelated":
					query = "DROP TABLE schema_migrations"
					want = "not a lite-linear database"
				}
				if _, err := db.Exec(query); err != nil {
					t.Fatal(err)
				}
				db.Close()
			}
			before, _ := os.Stat(path)
			data, _ := os.ReadFile(path)
			var out, stderr bytes.Buffer
			if code := run([]string{"backup", "verify", "--file", path}, &out, &stderr); code != 1 || !strings.Contains(stderr.String(), want) || out.Len() != 0 {
				t.Fatalf("exit=%d want=%s stderr=%s", code, want, &stderr)
			}
			after, _ := os.Stat(path)
			afterData, _ := os.ReadFile(path)
			if !bytes.Equal(data, afterData) || (before != nil && (after == nil || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()))) {
				t.Fatal("file changed")
			}
			for _, suffix := range []string{"-wal", "-shm", "-journal"} {
				if _, err := os.Stat(path + suffix); !os.IsNotExist(err) {
					t.Fatalf("sidecar %s: %v", suffix, err)
				}
			}
		})
	}
}

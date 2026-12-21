package backup

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/muchblack/lite-linear/internal/service"
	"github.com/muchblack/lite-linear/internal/store"
)

func database(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(context.Background(), db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	return db
}
func TestConcurrentServiceWritesSnapshot(t *testing.T) {
	r := runner(t)
	ctx := context.Background()
	svc := service.New(r.DB, r.Logger)
	if _, err := svc.CreateWorkspace(ctx, "cli", "personal", "個人"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateProject(ctx, "cli", "personal", "APP", "專案", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.CreateIssue(ctx, "cli", "personal", service.CreateIssueInput{ProjectKey: "APP", Title: "baseline"}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	errorsCh := make(chan error, 4)
	written := make(chan struct{}, 4)
	for worker := 0; worker < 4; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for n := 0; n < 20; n++ {
				issue, _, err := svc.CreateIssue(ctx, "cli", "personal", service.CreateIssueInput{ProjectKey: "APP", Title: fmt.Sprintf("concurrent %d", n)})
				if err != nil {
					errorsCh <- err
					return
				}
				if _, err := svc.CreateComment(ctx, "cli", "personal", issue.Identifier(), "concurrent comment"); err != nil {
					errorsCh <- err
					return
				}
				if n == 0 {
					written <- struct{}{}
				}
			}
		}()
	}
	close(start)
	select {
	case <-written:
	case err := <-errorsCh:
		wg.Wait()
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("writers stalled")
	}
	result, err := r.Run(ctx)
	wg.Wait()
	close(errorsCh)
	for writeErr := range errorsCh {
		t.Fatal(writeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(ctx, result.Path); err != nil {
		t.Fatal(err)
	}
	snapshot, err := store.Open(result.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	for _, query := range []string{
		"SELECT count(*) FROM issues i LEFT JOIN projects p ON p.id=i.project_id WHERE p.id IS NULL",
		"SELECT count(*) FROM projects p WHERE p.next_seq <= (SELECT coalesce(max(seq),0) FROM issues WHERE project_id=p.id)",
		"SELECT count(*) FROM comments c LEFT JOIN issues i ON i.id=c.issue_id WHERE i.id IS NULL",
	} {
		var bad int
		if err := snapshot.QueryRow(query).Scan(&bad); err != nil || bad != 0 {
			t.Fatalf("inconsistent snapshot: %s = %d %v", query, bad, err)
		}
	}
	var count int
	if err := snapshot.QueryRow("SELECT count(*) FROM issues").Scan(&count); err != nil || count < 2 {
		t.Fatalf("snapshot empty: %d %v", count, err)
	}
}
func TestVerifyReadOnlySchema(t *testing.T) {
	for _, mode := range []string{"good", "empty table", "newer", "older", "missing table", "zero", "directory", "missing", "corrupt", "foreign key"} {
		t.Run(mode, func(t *testing.T) {
			r := runner(t)
			result, err := r.Run(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "restore #?.db")
			data, _ := os.ReadFile(result.Path)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "empty table", "newer", "older", "missing table", "foreign key":
				db, err := store.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				query := map[string]string{"empty table": "DELETE FROM schema_migrations", "newer": "INSERT INTO schema_migrations(version) VALUES(999)", "older": "DELETE FROM schema_migrations WHERE version=(SELECT max(version) FROM schema_migrations)", "missing table": "DROP TABLE schema_migrations", "foreign key": "PRAGMA foreign_keys=OFF; INSERT INTO projects(workspace_id,key,name) VALUES(999,'BAD','bad')"}[mode]
				if _, err := db.Exec(query); err != nil {
					t.Fatal(err)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
			case "zero":
				os.WriteFile(path, nil, 0600)
			case "corrupt":
				os.WriteFile(path, []byte("not sqlite"), 0600)
			case "missing":
				os.Remove(path)
			case "directory":
				os.Remove(path)
				os.Mkdir(path, 0700)
			}
			before, _ := os.Stat(path)
			beforeData, _ := os.ReadFile(path)
			version, err := Verify(context.Background(), path)
			if mode == "good" {
				latest, _ := store.LatestVersion(store.Migrations)
				if err != nil || version != latest {
					t.Fatalf("version=%d err=%v", version, err)
				}
			} else {
				if err == nil {
					t.Fatal("invalid backup accepted")
				}
				want := map[string]string{"empty table": "schema older than binary, needs migration", "older": "schema older than binary, needs migration", "newer": "schema newer than binary", "missing table": "not a lite-linear database", "foreign key": "foreign_key_check"}[mode]
				if want != "" && !strings.Contains(err.Error(), want) {
					t.Fatalf("want %s got %v", want, err)
				}
			}
			after, _ := os.Stat(path)
			afterData, _ := os.ReadFile(path)
			if !bytes.Equal(beforeData, afterData) || (before != nil && (after == nil || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()))) {
				t.Fatal("verified file changed")
			}
			for _, suffix := range []string{"-wal", "-shm", "-journal"} {
				if _, err := os.Stat(path + suffix); !os.IsNotExist(err) {
					t.Fatalf("sidecar %s: %v", suffix, err)
				}
			}
		})
	}
}
func TestConcurrentGuards(t *testing.T) {
	r := runner(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	r.Check = func(ctx context.Context, path string) (int, error) {
		close(entered)
		<-release
		return Verify(ctx, path)
	}
	done := make(chan error, 1)
	go func() { _, err := r.Run(context.Background()); done <- err }()
	<-entered
	if _, err := r.Run(context.Background()); !errors.Is(err, ErrRunning) {
		close(release)
		<-done
		t.Fatalf("same runner: %v", err)
	}
	// A rejected attempt must never reach verification.
	r2 := &Runner{DB: r.DB, Dir: r.Dir, Logger: r.Logger, Now: r.Now, Check: func(context.Context, string) (int, error) { return 0, errors.New("guard bypassed") }}
	_, err := r2.Run(context.Background())
	close(release)
	if firstErr := <-done; firstErr != nil {
		t.Fatal(firstErr)
	}
	if err == nil || !strings.Contains(err.Error(), "backup already running") {
		t.Fatalf("second: %v", err)
	}
	lock, err := os.OpenFile(filepath.Join(r.Dir, ".backup.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	if _, err = r2.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "backup already running") {
		t.Fatalf("external lock: %v", err)
	}
	entries, _ := os.ReadDir(r.Dir)
	if len(entries) != 2 {
		t.Fatalf("rejected run created files: %v", entries)
	}
}
func TestFailureRetentionAndLogs(t *testing.T) {
	for _, mode := range []string{"cancel", "check", "fk", "success"} {
		t.Run(mode, func(t *testing.T) {
			r := runner(t)
			var logs bytes.Buffer
			r.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
			names := []string{"data-2026-10-30.db", "data-2026-10-31.db", "data-2020-01-01.db.bak", "other.db", ".backup-old", "data-2026-13-45.db"}
			for _, name := range names {
				if err := os.WriteFile(filepath.Join(r.Dir, name), []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			outside := filepath.Join(t.TempDir(), "outside.db")
			os.WriteFile(outside, []byte("outside"), 0600)
			os.Symlink(outside, filepath.Join(r.Dir, "data-2020-01-01.db"))
			os.Mkdir(filepath.Join(r.Dir, "data-2020-01-02.db"), 0700)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "cancel" {
				cancel()
			}
			if mode == "check" || mode == "fk" {
				r.Check = func(context.Context, string) (int, error) { return 0, fmt.Errorf("injected %s failure", mode) }
			}
			result, err := r.Run(ctx)
			success := mode == "success"
			if (err == nil) != success {
				t.Fatalf("success=%v err=%v", success, err)
			}
			for i, name := range names {
				_, statErr := os.Stat(filepath.Join(r.Dir, name))
				if i == 0 && success {
					if !os.IsNotExist(statErr) {
						t.Fatal("old backup kept")
					}
				} else if statErr != nil {
					t.Fatalf("deleted %s", name)
				}
			}
			for _, path := range []string{outside, filepath.Join(r.Dir, "data-2020-01-01.db"), filepath.Join(r.Dir, "data-2020-01-02.db")} {
				if _, err := os.Lstat(path); err != nil {
					t.Fatal(err)
				}
			}
			entries, _ := os.ReadDir(r.Dir)
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), ".backup-") && e.Name() != ".backup-old" {
					t.Fatal("temp remains")
				}
			}
			if !success {
				matches, _ := filepath.Glob(filepath.Join(r.Dir, "data-2026-11-30*.db"))
				if len(matches) != 0 {
					t.Fatal("failed run installed backup")
				}
			}
			var record map[string]any
			decoder := json.NewDecoder(&logs)
			if err := decoder.Decode(&record); err != nil {
				t.Fatal(err)
			}
			var extra any
			if decoder.Decode(&extra) != io.EOF {
				t.Fatal("expected one log")
			}
			if record["duration"] == nil || record["last_success"] == nil {
				t.Fatal(record)
			}
			if success {
				if record["result"] != "success" || record["size"] != float64(result.Size) || record["file"] != filepath.Base(result.Path) || record["last_success"] == "" {
					t.Fatal(record)
				}
			} else if record["result"] != "failure" || record["level"] != "ERROR" || record["error"] == nil {
				t.Fatal(record)
			}
		})
	}
}
func TestSameDayNeverOverwrites(t *testing.T) {
	r := runner(t)
	ctx := context.Background()
	first, err := r.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(first.Path)
	second, err := r.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(second.Path) != "data-2026-11-30-180405.db" {
		t.Fatal(second)
	}
	if _, err = r.Run(ctx); err == nil {
		t.Fatal("third collision succeeded")
	}
	after, _ := os.ReadFile(first.Path)
	if !bytes.Equal(before, after) {
		t.Fatal("overwrote first backup")
	}
	entries, _ := os.ReadDir(r.Dir)
	for _, e := range entries {
		if e.Name()[0] == '.' && e.Name() != ".backup.lock" {
			t.Fatal("temp remains")
		}
	}
}

func TestInstalledBackupSurvivesCleanupFailure(t *testing.T) {
	for _, stage := range []string{"retention", "temp"} {
		t.Run(stage, func(t *testing.T) {
			r := runner(t)
			var logs bytes.Buffer
			r.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
			old := filepath.Join(r.Dir, "data-2026-10-30.db")
			if err := os.WriteFile(old, []byte("old backup"), 0600); err != nil {
				t.Fatal(err)
			}
			injected := errors.New("injected " + stage + " cleanup failure")
			r.remove = func(path string) error {
				if (stage == "retention" && path == old) || (stage == "temp" && strings.HasPrefix(filepath.Base(path), ".backup-")) {
					return injected
				}
				return os.Remove(path)
			}
			result, err := r.Run(context.Background())
			if err != nil {
				t.Fatalf("installed backup must succeed: %v", err)
			}
			info, err := os.Stat(result.Path)
			if err != nil || info.Size() != result.Size || result.Size == 0 {
				t.Fatalf("installed result %+v: %v", result, err)
			}
			if _, err := Verify(context.Background(), result.Path); err != nil {
				t.Fatal(err)
			}
			decoder := json.NewDecoder(&logs)
			successes, warnings := 0, 0
			for {
				var record map[string]any
				err := decoder.Decode(&record)
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				switch record["level"] {
				case "INFO":
					if record["result"] != "success" || record["file"] != filepath.Base(result.Path) || record["size"] != float64(result.Size) {
						t.Fatal(record)
					}
					successes++
				case "WARN":
					if record["error"] != injected.Error() {
						t.Fatal(record)
					}
					warnings++
				default:
					t.Fatalf("unexpected log: %v", record)
				}
			}
			if successes != 1 || warnings != 1 {
				t.Fatalf("success=%d warnings=%d", successes, warnings)
			}
			_, oldErr := os.Stat(old)
			if stage == "retention" && oldErr != nil {
				t.Fatal("failed deletion changed old backup")
			}
			if stage == "temp" && !os.IsNotExist(oldErr) {
				t.Fatal("retention did not run after successful install")
			}
		})
	}
}
func runner(t *testing.T) *Runner {
	return &Runner{DB: database(t), Dir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return time.Date(2026, 12, 1, 2, 4, 5, 0, time.FixedZone("east", 8*3600)) }}
}
func TestBackupSnapshot(t *testing.T) {
	r := runner(t)
	old := syscall.Umask(0022)
	defer syscall.Umask(old)
	got, err := r.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(got.Path) != "data-2026-11-30.db" || got.Size <= 0 {
		t.Fatalf("result: %+v", got)
	}
	info, err := os.Stat(got.Path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("mode %v", info.Mode())
	}
	db, err := store.Open(got.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var check string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&check); err != nil || check != "ok" {
		t.Fatalf("integrity: %s %v", check, err)
	}
	rows, err := db.Query("PRAGMA foreign_key_check")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if rows.Next() {
		t.Fatal("foreign key violation")
	}
	entries, _ := os.ReadDir(r.Dir)
	for _, e := range entries {
		if len(e.Name()) > 0 && e.Name()[0] == '.' && e.Name() != ".backup.lock" {
			t.Fatalf("temp left: %s", e.Name())
		}
	}
}

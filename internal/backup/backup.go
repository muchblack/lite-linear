package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"syscall"
	"time"

	"github.com/muchblack/lite-linear/internal/store"
)

type Result struct {
	Path string
	Size int64
}
type Runner struct {
	DB     *sql.DB
	Dir    string
	Logger *slog.Logger
	Now    func() time.Time
	Check  func(context.Context, string) (int, error)
	remove func(string) error
}

func (r *Runner) removeFile(path string) error {
	if r.remove != nil {
		return r.remove(path)
	}
	return os.Remove(path)
}

var processGuard sync.Mutex
var ErrRunning = errors.New("backup already running")

func (r *Runner) Run(ctx context.Context) (result Result, runErr error) {
	started := time.Now()
	now := time.Now()
	if r.Now != nil {
		now = r.Now()
	}
	now = now.UTC()
	logger := r.Logger
	if logger == nil {
		logger = slog.Default()
	}
	defer func() {
		attrs := []any{"duration", time.Since(started), "last_success", r.lastSuccess()}
		if runErr != nil {
			logger.Error("backup", append(attrs, "result", "failure", "error", runErr)...)
		} else {
			logger.Info("backup", append(attrs, "result", "success", "size", result.Size, "file", filepath.Base(result.Path))...)
		}
	}()
	if !processGuard.TryLock() {
		return Result{}, ErrRunning
	}
	defer processGuard.Unlock()
	lock, err := os.OpenFile(filepath.Join(r.Dir, ".backup.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return Result{}, err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return Result{}, ErrRunning
		}
		return Result{}, err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	f, err := os.CreateTemp(r.Dir, ".backup-*")
	if err != nil {
		return Result{}, err
	}
	temp := f.Name()
	defer func() {
		if err := r.removeFile(temp); err != nil && !errors.Is(err, os.ErrNotExist) {
			if result.Path != "" {
				logger.Warn("backup temp cleanup", "error", err)
			} else {
				runErr = errors.Join(runErr, err)
			}
		}
	}()
	if err = f.Close(); err != nil {
		return Result{}, err
	}
	if err = os.Remove(temp); err != nil {
		return Result{}, err
	}
	if _, err = r.DB.ExecContext(ctx, "VACUUM INTO ?", temp); err != nil {
		return Result{}, err
	}
	check := r.Check
	if check == nil {
		check = Verify
	}
	if _, err = check(ctx, temp); err != nil {
		return Result{}, err
	}
	if err = os.Chmod(temp, 0600); err != nil {
		return Result{}, err
	}
	info, err := os.Stat(temp)
	if err != nil {
		return Result{}, err
	}
	final := filepath.Join(r.Dir, "data-"+now.Format("2006-01-02")+".db")
	if err = os.Link(temp, final); errors.Is(err, os.ErrExist) {
		final = filepath.Join(r.Dir, "data-"+now.Format("2006-01-02-150405")+".db")
		err = os.Link(temp, final)
	}
	if err != nil {
		return Result{}, err
	}
	if err = r.retain(now); err != nil {
		logger.Warn("backup retention cleanup", "error", err)
	}
	return Result{final, info.Size()}, nil
}

var finalName = regexp.MustCompile(`^data-\d{4}-\d{2}-\d{2}(-\d{6})?\.db$`)

func finalDate(name string) (time.Time, bool) {
	if !finalName.MatchString(name) {
		return time.Time{}, false
	}
	date, err := time.Parse("2006-01-02", name[5:15])
	return date, err == nil
}
func (r *Runner) lastSuccess() string {
	entries, _ := os.ReadDir(r.Dir)
	var latest time.Time
	for _, e := range entries {
		if _, ok := finalDate(e.Name()); !ok {
			continue
		}
		info, err := os.Lstat(filepath.Join(r.Dir, e.Name()))
		if err == nil && info.Mode().IsRegular() && info.ModTime().After(latest) {
			latest = info.ModTime()
		}
	}
	if latest.IsZero() {
		return ""
	}
	return latest.UTC().Format(time.RFC3339Nano)
}
func (r *Runner) retain(now time.Time) error {
	entries, err := os.ReadDir(r.Dir)
	if err != nil {
		return err
	}
	cutoff := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -30)
	for _, e := range entries {
		date, ok := finalDate(e.Name())
		if !ok || !date.Before(cutoff) {
			continue
		}
		path := filepath.Join(r.Dir, e.Name())
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			if err := r.removeFile(path); err != nil {
				return err
			}
		}
	}
	return nil
}

func Verify(ctx context.Context, path string) (int, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return 0, errors.New("backup file must be regular and non-empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return 0, err
	}
	// 驗證對象是靜止的完成快照；immutable 避免 WAL 標頭觸發建立 sidecar。
	uri := (&url.URL{Scheme: "file", Path: abs, RawQuery: url.Values{"mode": {"ro"}, "immutable": {"1"}}.Encode()}).String()
	db, err := sql.Open("sqlite", uri)
	if err != nil {
		return 0, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, "PRAGMA integrity_check")
	if err != nil {
		return 0, err
	}
	count := 0
	for rows.Next() {
		var value string
		if err = rows.Scan(&value); err != nil {
			break
		}
		count++
		if value != "ok" {
			err = fmt.Errorf("integrity_check: %s", value)
			break
		}
	}
	rowErr := rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	if rowErr != nil {
		return 0, rowErr
	}
	if count != 1 {
		return 0, errors.New("integrity_check: expected one ok row")
	}
	rows, err = db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return 0, err
	}
	bad := rows.Next()
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	if bad {
		return 0, errors.New("foreign_key_check: violation")
	}
	var version int
	var exists int
	if err = db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name='schema_migrations'").Scan(&exists); err != nil {
		return 0, err
	}
	if exists == 0 {
		return 0, errors.New("not a lite-linear database")
	}
	if err = db.QueryRowContext(ctx, "SELECT coalesce(max(version),0) FROM schema_migrations").Scan(&version); err != nil {
		return 0, err
	}
	latest, err := store.LatestVersion(store.Migrations)
	if err != nil {
		return 0, err
	}
	if version > latest {
		return 0, errors.New("schema newer than binary")
	}
	if version < latest {
		return 0, errors.New("schema older than binary, needs migration")
	}
	return version, nil
}

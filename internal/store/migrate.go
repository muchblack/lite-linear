package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed migrations/*.sql
var Migrations embed.FS

var ErrDatabaseNewer = errors.New("database newer than binary")

type migration struct {
	version int
	path    string
}

func migrationFiles(fsys fs.FS) ([]migration, error) {
	var files []migration
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(name, ".sql") {
			return nil
		}
		prefix, _, ok := strings.Cut(path.Base(name), "_")
		version, err := strconv.Atoi(prefix)
		if !ok || err != nil || version < 1 {
			return fmt.Errorf("invalid migration filename: %s", name)
		}
		files = append(files, migration{version, name})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].version < files[j].version })
	for i := 1; i < len(files); i++ {
		if files[i].version == files[i-1].version {
			return nil, errors.New("duplicate migration version")
		}
	}
	return files, nil
}

func LatestVersion(fsys fs.FS) (int, error) {
	files, err := migrationFiles(fsys)
	if err != nil {
		return 0, err
	}
	if len(files) == 0 {
		return 0, errors.New("no migrations")
	}
	return files[len(files)-1].version, nil
}

func Migrate(ctx context.Context, db *sql.DB, fsys fs.FS) error {
	files, err := migrationFiles(fsys)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return errors.New("no migrations")
	}
	latest := files[len(files)-1].version
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY,
		applied_at TEXT NOT NULL DEFAULT (datetime('now'))
	)`); err != nil {
		return err
	}
	version, err := migrationVersion(ctx, db, latest)
	if err != nil {
		return err
	}
	for _, m := range files {
		if version >= m.version {
			continue
		}
		body, err := fs.ReadFile(fsys, m.path)
		if err != nil {
			return fmt.Errorf("migration %d: %w", m.version, err)
		}
		foreignKeysOff := strings.HasPrefix(string(body), "-- foreign_keys: off\n")
		err = migrationTx(ctx, db, foreignKeysOff, func(conn *sql.Conn) error {
			version, err := migrationVersion(ctx, conn, latest)
			if err != nil {
				return err
			}
			if version >= m.version {
				return nil
			}
			if _, err := conn.ExecContext(ctx, string(body)); err != nil {
				return err
			}
			if foreignKeysOff {
				rows, err := conn.QueryContext(ctx, "PRAGMA foreign_key_check")
				if err != nil {
					return err
				}
				violated := rows.Next()
				if err := errors.Join(rows.Err(), rows.Close()); err != nil {
					return err
				}
				if violated {
					return errors.New("foreign_key_check failed")
				}
			}
			_, err = conn.ExecContext(ctx, "INSERT INTO schema_migrations(version) VALUES (?)", m.version)
			return err
		})
		if err != nil {
			return fmt.Errorf("migration %d: %w", m.version, err)
		}
	}
	return nil
}

func migrationVersion(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, latest int) (int, error) {
	var version int
	if err := db.QueryRowContext(ctx, "SELECT coalesce(max(version),0) FROM schema_migrations").Scan(&version); err != nil {
		return 0, err
	}
	if version > latest {
		return 0, ErrDatabaseNewer
	}
	return version, nil
}

// Table rebuilds must disable foreign keys before BEGIN on the same connection.
func migrationTx(ctx context.Context, db *sql.DB, foreignKeysOff bool, fn func(*sql.Conn) error) (err error) {
	if !foreignKeysOff {
		return WithTx(ctx, db, fn)
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, restoreErr := conn.ExecContext(cleanup, "PRAGMA foreign_keys=ON")
		err = errors.Join(err, restoreErr)
		if restoreErr != nil {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
	}()
	if _, err = conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
		return err
	}
	return withConnTx(ctx, conn, fn)
}

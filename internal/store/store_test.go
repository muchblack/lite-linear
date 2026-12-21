package store_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/muchblack/lite-linear/internal/store"
)

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "data#?.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestOpen(t *testing.T) {
	db := openDB(t)
	for i := 0; i < 2; i++ {
		var mode string
		if err := db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
			t.Fatal(err)
		}
		if mode != "wal" {
			t.Fatalf("journal_mode = %s, want wal", mode)
		}
		for pragma, want := range map[string]int{"foreign_keys": 1, "busy_timeout": 5000} {
			var got int
			// pragma names are fixed test literals.
			if err := db.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Fatalf("%s=%d, want %d", pragma, got, want)
			}
		}
		if db.Stats().MaxOpenConnections != 1 {
			t.Fatal("pool must allow one connection")
		}
		// Force a new physical connection to verify DSN pragmas are reapplied.
		db.SetMaxIdleConns(0)
		conn, err := db.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if err := conn.Close(); err != nil {
			t.Fatal(err)
		}
		db.SetMaxIdleConns(1)
	}
}

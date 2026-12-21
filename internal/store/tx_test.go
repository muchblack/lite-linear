package store_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/muchblack/lite-linear/internal/store"
)

func TestTransactions(t *testing.T) {
	db := openDB(t)
	if _, err := db.Exec("CREATE TABLE tx_test (value TEXT)"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	marker := errors.New("callback failed")
	insert := func(conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, "INSERT INTO tx_test VALUES (?)", "value")
		return err
	}
	err := store.WithTx(ctx, db, func(conn *sql.Conn) error {
		if err := insert(conn); err != nil {
			return err
		}
		return marker
	})
	if !errors.Is(err, marker) {
		t.Fatalf("callback error lost: %v", err)
	}
	count := func(want int) {
		t.Helper()
		var got int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM tx_test").Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("rows=%d, want %d (rollback/commit)", got, want)
		}
	}
	count(0)
	if err := store.WithTx(ctx, db, insert); err != nil {
		t.Fatal(err)
	}
	count(1)
	func() {
		defer func() {
			if recover() != "panic marker" {
				t.Error("panic was swallowed")
			}
		}()
		_ = store.WithTx(ctx, db, func(conn *sql.Conn) error {
			if err := insert(conn); err != nil {
				t.Fatal(err)
			}
			panic("panic marker")
		})
	}()
	count(1)
	cancelCtx, cancelTx := context.WithCancel(context.Background())
	err = store.WithTx(cancelCtx, db, func(conn *sql.Conn) error {
		if _, err := conn.ExecContext(cancelCtx, "INSERT INTO tx_test VALUES (?)", "cancel"); err != nil {
			return err
		}
		cancelTx()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled commit: %v", err)
	}
	count(1)
	if err := store.WithTx(ctx, db, insert); err != nil {
		t.Fatalf("pool left in transaction: %v", err)
	}
	count(2)
}

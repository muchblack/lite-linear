package httpapi_test

import (
	"context"
	"database/sql"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/muchblack/lite-linear/internal/httpapi"
	"github.com/muchblack/lite-linear/internal/store"
)

func TestHealth(t *testing.T) {
	open := func() *sql.DB {
		t.Helper()
		db, err := store.Open(filepath.Join(t.TempDir(), "health.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	check := func(db *sql.DB, want int, body string) {
		t.Helper()
		r := httptest.NewRecorder()
		httpapi.New(db, httpapi.Options{}).ServeHTTP(r, httptest.NewRequest("GET", "/healthz", nil))
		if r.Code != want || r.Body.String() != body {
			t.Fatalf("health = %d %q, want %d %q", r.Code, r.Body.String(), want, body)
		}
		if r.Header().Get("Content-Type") != "application/json" {
			t.Fatal("missing JSON content type")
		}
	}
	db := open()
	if err := store.Migrate(context.Background(), db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	check(db, 200, `{"status":"ok"}`)
	if _, err := db.Exec("DELETE FROM schema_migrations"); err != nil {
		t.Fatal(err)
	}
	check(db, 503, `{"status":"unavailable"}`)
	if _, err := db.Exec("INSERT INTO schema_migrations(version) VALUES (?)", 99); err != nil {
		t.Fatal(err)
	}
	check(db, 503, `{"status":"unavailable"}`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	check(db, 503, `{"status":"unavailable"}`)
	check(open(), 503, `{"status":"unavailable"}`)
	busy := open()
	if err := store.Migrate(context.Background(), busy, store.Migrations); err != nil {
		t.Fatal(err)
	}
	conn, err := busy.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	start := time.Now()
	check(busy, 503, `{"status":"unavailable"}`)
	if time.Since(start) > 2*time.Second {
		t.Fatal("health deadline exceeds two seconds")
	}
}

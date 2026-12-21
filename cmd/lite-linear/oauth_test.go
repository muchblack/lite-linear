package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muchblack/lite-linear/internal/store"
)

func TestOAuthCLI(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "oauth.db")
	path := writeConfig(t, dir, map[string]any{"database_path": dbPath})
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := store.Migrate(context.Background(), db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	call := func(args ...string) int {
		out.Reset()
		stderr.Reset()
		return run(append(args, "--config", path), &out, &stderr)
	}
	if code := call("oauth", "list"); code != 0 || out.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("empty list: %d %q %s", code, out.String(), stderr.String())
	}
	access, refresh, grant := "raw-access-secret", "raw-refresh-secret", "private-grant-id"
	hash := func(value string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(value))) }
	if _, err := db.Exec(`INSERT INTO oauth_grants(id,grant_id,client_id,client_name,created_at,last_used_at) VALUES (1,?,'private-client','ChatGPT','2026-01-01 00:00:00',NULL),(2,'other','client','Dots','2026-01-02 00:00:00','2026-12-08 00:00:00'),(3,'inactive','client','expired','2026-01-03 00:00:00',NULL)`, grant); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO oauth_tokens(hash,grant_id,client_id,client_name,resource,expires_at) VALUES (?,?,'private-client','ChatGPT','resource','2099-01-01 00:00:00')`, hash(access), grant); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO oauth_refresh_tokens(hash,grant_id,client_id,client_name,resource,expires_at,created_at) VALUES (?,?,'private-client','ChatGPT','resource','2099-01-01 00:00:00','2026-01-01 00:00:00'),('other','other','client','Dots','resource','2099-01-01 00:00:00','2026-01-02 00:00:00')`, hash(refresh), grant); err != nil {
		t.Fatal(err)
	}
	if code := call("oauth", "list"); code != 0 || stderr.Len() != 0 || out.String() != "1\tChatGPT\t2026-01-01 00:00:00\t-\n2\tDots\t2026-01-02 00:00:00\t2026-12-08 00:00:00\n" {
		t.Fatalf("list: %d %q %s", code, out.String(), stderr.String())
	}
	for _, secret := range []string{access, refresh, hash(access), hash(refresh), grant, "private-client"} {
		if strings.Contains(out.String(), secret) {
			t.Fatal("CLI leaked secret")
		}
	}
	for _, args := range [][]string{
		{"oauth", "revoke"}, {"oauth", "revoke", "--id", "0"}, {"oauth", "revoke", "--id", "-1"}, {"oauth", "revoke", "--id", "abc"}, {"oauth", "revoke", "--id", "1.5"}, {"oauth", "revoke", "--id", "9223372036854775808"}, {"oauth", "revoke", "--id", "99"}, {"oauth", "revoke", "--id", "3"},
	} {
		if code := call(args...); code != 1 || out.Len() != 0 || stderr.Len() == 0 {
			t.Fatalf("invalid args %v: %d %q %s", args, code, out.String(), stderr.String())
		}
		if strings.Contains(stderr.String(), "sql: no rows") {
			t.Fatalf("raw SQL error for %v: %s", args, stderr.String())
		}
		if len(args) == 4 && (args[3] == "99" || args[3] == "3") {
			if strings.Contains(stderr.String(), "workspace") || !strings.Contains(stderr.String(), args[3]) {
				t.Fatalf("missing OAuth grant context for id %s: %s", args[3], stderr.String())
			}
		}
		var count int
		if err := db.QueryRow(`SELECT (SELECT count(*) FROM oauth_grants)+(SELECT count(*) FROM oauth_tokens)+(SELECT count(*) FROM oauth_refresh_tokens)`).Scan(&count); err != nil || count != 6 {
			t.Fatalf("invalid revoke changed DB: %d %v", count, err)
		}
	}
	if code := call("oauth", "revoke", "--id", "1"); code != 0 || out.String() != "revoked\t1\n" || stderr.Len() != 0 {
		t.Fatalf("revoke: %d %q %s", code, out.String(), stderr.String())
	}
	for _, table := range []string{"oauth_grants", "oauth_tokens", "oauth_refresh_tokens"} {
		var count int
		if err := db.QueryRow(`SELECT count(*) FROM `+table+` WHERE grant_id=?`, grant).Scan(&count); err != nil || count != 0 {
			t.Fatalf("revoke left %s: %d %v", table, count, err)
		}
	}
	if code := call("oauth", "list"); code != 0 || out.String() != "2\tDots\t2026-01-02 00:00:00\t2026-12-08 00:00:00\n" {
		t.Fatalf("other grant missing: %d %q", code, out.String())
	}
}

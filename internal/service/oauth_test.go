package service

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/muchblack/lite-linear/internal/store"
)

func TestOAuthGrants(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "oauth.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	s := New(db, nil)
	now := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	for _, q := range []string{
		`INSERT INTO oauth_grants(id,grant_id,client_id,client_name,created_at,last_used_at) VALUES (1,'a','client','A','2026-01-01 00:00:00',NULL),(2,'b','client','B','2026-01-02 00:00:00','2026-12-08 00:00:00'),(3,'c','client','expired','2026-01-01 00:00:00',NULL),(4,'d','client','used','2026-01-01 00:00:00',NULL)`,
		`INSERT INTO oauth_tokens(hash,grant_id,client_id,client_name,resource,expires_at) VALUES ('a','a','client','A','resource','2026-12-09 00:00:01'),('c','c','client','expired','resource','2026-12-09 00:00:00')`,
		`INSERT INTO oauth_refresh_tokens(hash,grant_id,client_id,client_name,resource,expires_at,created_at,used_at) VALUES ('a','a','client','A','resource','2026-12-09 00:00:00','2026-01-01 00:00:00',NULL),('b','b','client','B','resource','2026-12-10 00:00:00','2026-01-02 00:00:00',NULL),('d','d','client','used','resource','2026-12-10 00:00:00','2026-01-01 00:00:00','2026-12-08 00:00:00')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	// Assert the new behavior at runtime so RED does not rely on a compile failure.
	list, ok := any(s).(interface {
		ListOAuthGrants(context.Context) ([]OAuthGrant, error)
	})
	if !ok {
		t.Fatal("OAuth grant listing is missing")
	}
	grants, err := list.ListOAuthGrants(ctx)
	if err != nil || len(grants) != 2 {
		t.Fatalf("active grants: %+v %v", grants, err)
	}
	if grants[0].ID != 1 || grants[0].ClientName != "A" || grants[0].CreatedAt != "2026-01-01 00:00:00" || grants[0].LastUsedAt.Valid || grants[1].ID != 2 || grants[1].LastUsedAt.String != "2026-12-08 00:00:00" {
		t.Fatalf("grant fields/order: %+v", grants)
	}
	now = now.Add(time.Second)
	grants, err = list.ListOAuthGrants(ctx)
	if err != nil || len(grants) != 1 || grants[0].ID != 2 {
		t.Fatalf("clock/expiry: %+v %v", grants, err)
	}
	now = now.Add(-time.Second)
	api, ok := any(s).(interface {
		RevokeOAuthGrant(context.Context, int64) error
	})
	if !ok {
		t.Fatal("OAuth grant revocation is missing")
	}
	for _, id := range []int64{-1, 0, 3, 4, 99} {
		want := ErrNotFound
		if id <= 0 {
			want = ErrInvalidArgument
		}
		if err := api.RevokeOAuthGrant(ctx, id); !errors.Is(err, want) {
			t.Fatalf("revoke id %d: got %v, want %v", id, err, want)
		}
	}
	for _, table := range []string{"oauth_grants", "oauth_tokens", "oauth_refresh_tokens"} {
		var count int
		want := map[string]int{"oauth_grants": 4, "oauth_tokens": 2, "oauth_refresh_tokens": 3}[table]
		if err := db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&count); err != nil || count != want {
			t.Fatalf("invalid revoke changed %s: %d %v", table, count, err)
		}
	}
	if _, err := db.Exec(`CREATE TRIGGER fail_revoke BEFORE DELETE ON oauth_grants BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
		t.Fatal(err)
	}
	if err := api.RevokeOAuthGrant(ctx, 1); err == nil {
		t.Fatal("injected failure accepted")
	}
	for _, table := range []string{"oauth_grants", "oauth_tokens", "oauth_refresh_tokens"} {
		var count int
		if err := db.QueryRow(`SELECT count(*) FROM ` + table + ` WHERE grant_id='a'`).Scan(&count); err != nil || count != 1 {
			t.Fatalf("non-atomic revoke: %s %d %v", table, count, err)
		}
	}
	if _, err := db.Exec(`DROP TRIGGER fail_revoke`); err != nil {
		t.Fatal(err)
	}
	if err := api.RevokeOAuthGrant(ctx, 1); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"oauth_grants", "oauth_tokens", "oauth_refresh_tokens"} {
		var count int
		if err := db.QueryRow(`SELECT count(*) FROM ` + table + ` WHERE grant_id='a'`).Scan(&count); err != nil || count != 0 {
			t.Fatalf("revoke left %s: %d %v", table, count, err)
		}
	}
}

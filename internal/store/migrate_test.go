package store_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/muchblack/lite-linear/internal/store"
)

type migrationReadFS struct {
	fstest.MapFS
	read chan struct{}
}

func (f migrationReadFS) ReadFile(name string) ([]byte, error) {
	data, err := f.MapFS.ReadFile(name)
	if name == "0002_pending.sql" {
		close(f.read)
	}
	return data, err
}

func TestConcurrentMigrations(t *testing.T) {
	for _, mode := range []string{"ordinary", "foreign keys off", "newer database"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			path := filepath.Join(t.TempDir(), "concurrent.db")
			a, err := store.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			b, err := store.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			initial := fstest.MapFS{"0001_initial.sql": &fstest.MapFile{Data: []byte(`CREATE TABLE parent(id INTEGER PRIMARY KEY); CREATE TABLE child(parent_id INTEGER REFERENCES parent(id));`)}}
			if err := store.Migrate(ctx, a, initial); err != nil {
				t.Fatal(err)
			}
			body := `CREATE TABLE pending(id INTEGER PRIMARY KEY);`
			if mode == "foreign keys off" {
				body = "-- foreign_keys: off\n" + body
			}
			initial["0002_pending.sql"] = &fstest.MapFile{Data: []byte(body)}
			conn, err := b.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			exec := func(q string) {
				t.Helper()
				if _, err := conn.ExecContext(ctx, q); err != nil {
					t.Fatal(err)
				}
			}
			exec(`PRAGMA foreign_keys=OFF`)
			exec(`BEGIN IMMEDIATE`)
			defer conn.ExecContext(context.Background(), `ROLLBACK`)
			read := make(chan struct{})
			done := make(chan error, 1)
			go func() { done <- store.Migrate(ctx, a, migrationReadFS{MapFS: initial, read: read}) }()
			// Reading the pending body proves A has already read the old schema version.
			select {
			case <-read:
			case err := <-done:
				t.Fatalf("migration stopped before reading pending body: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			exec(body)
			exec(`INSERT INTO schema_migrations(version) VALUES (2)`)
			if mode == "foreign keys off" {
				exec(`INSERT INTO child VALUES (999)`)
			}
			if mode == "newer database" {
				exec(`INSERT INTO schema_migrations(version) VALUES (3)`)
			}
			exec(`COMMIT`)
			exec(`PRAGMA foreign_keys=ON`)
			select {
			case err := <-done:
				if mode == "newer database" {
					if !errors.Is(err, store.ErrDatabaseNewer) {
						t.Fatalf("want ErrDatabaseNewer, got %v", err)
					}
				} else if err != nil {
					t.Fatalf("concurrent migration: %v", err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if got := migrationRows(t, a, `SELECT count(*) FROM sqlite_master WHERE name='pending'`); got != `[[1]]` {
				t.Fatalf("pending tables=%s", got)
			}
			if got := migrationRows(t, a, `PRAGMA foreign_keys`); got != `[[1]]` {
				t.Fatalf("foreign_keys=%s", got)
			}
		})
	}
}

func TestProjectPublicMigration(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	old := fstest.MapFS{}
	entries, err := fs.ReadDir(store.Migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() >= "0011" {
			continue
		}
		body, err := fs.ReadFile(store.Migrations, "migrations/"+entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		old[entry.Name()] = &fstest.MapFile{Data: body}
	}
	if err := store.Migrate(ctx, db, old); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO workspaces(key,name) VALUES ('ws','Workspace'); INSERT INTO projects(id,workspace_id,key,name,name_zh,next_seq,created_at) VALUES (7,1,'AA','Original','原名',42,'2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	before := migrationRows(t, db, `SELECT id,workspace_id,key,name,name_zh,next_seq,created_at FROM projects`)
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	if after := migrationRows(t, db, `SELECT id,workspace_id,key,name,name_zh,next_seq,created_at FROM projects`); after != before {
		t.Fatalf("project changed: %s", after)
	}
	if got := migrationRows(t, db, `SELECT public FROM projects`); got != `[[0]]` {
		t.Fatal(got)
	}
	for _, value := range []string{"NULL", "2", "-1"} {
		if _, err := db.Exec(`UPDATE projects SET public=` + value); err == nil {
			t.Fatalf("accepted public=%s", value)
		}
	}
}

func TestIssuePausedMigration(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	old := fstest.MapFS{}
	entries, err := fs.ReadDir(store.Migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() >= "0010" {
			continue
		}
		body, err := fs.ReadFile(store.Migrations, "migrations/"+e.Name())
		if err != nil {
			t.Fatal(err)
		}
		old[e.Name()] = &fstest.MapFile{Data: body}
	}
	if err := store.Migrate(ctx, db, old); err != nil {
		t.Fatal(err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO workspaces(key,name) VALUES ('ws','workspace');
	INSERT INTO projects(workspace_id,key,name) VALUES (1,'AA','one'),(1,'BB','two');
	INSERT INTO issues(id,project_id,seq,title,description,status,priority,version,request_id,request_hash,archived_at,created_at,updated_at,estimate_hours,actual_hours,started_on,completed_on,tokens_claude,tokens_codex,tokens_agy)
	VALUES (1,1,1,'searchword parent','descriptionword','in_progress',2,7,'req','hash','2026-01-01','2025-01-01','2026-01-01',1.5,2.5,'2025-01-01',NULL,11,22,33);
	INSERT INTO issues(id,project_id,seq,title,description,status,parent_id) VALUES (2,1,2,'child','searchword','todo',1),(3,2,1,'other','descriptionword','done',NULL),(40,2,2,'deleted','','canceled',NULL);
	DELETE FROM issues WHERE id=40;
	INSERT INTO comments(issue_id,author,body) VALUES (2,'author','body');
	INSERT INTO activity(issue_id,actor,field,old_value,new_value) VALUES (1,'actor','status','todo','in_progress');
	INSERT INTO labels(workspace_id,name) VALUES (1,'label');
	INSERT INTO issue_labels VALUES (1,1),(2,1);
	INSERT INTO issue_relations VALUES (1,3,'blocks'),(2,3,'relates');`)
	queries := []string{
		`SELECT * FROM issues ORDER BY id`, `SELECT * FROM comments ORDER BY id`,
		`SELECT * FROM activity ORDER BY id`, `SELECT * FROM issue_labels ORDER BY issue_id,label_id`,
		`SELECT * FROM issue_relations ORDER BY issue_id,related_issue_id,type`,
		`SELECT seq FROM sqlite_sequence WHERE name='issues'`, `PRAGMA table_info(issues)`,
		`SELECT rowid FROM issues_fts WHERE issues_fts MATCH 'searchword' ORDER BY rowid`,
		`SELECT rowid FROM issues_fts WHERE issues_fts MATCH 'descriptionword' ORDER BY rowid`,
		`SELECT name,sql FROM sqlite_master WHERE name IN ('idx_issues_project_status','idx_issues_parent','issues_fts_insert','issues_fts_update','issues_fts_delete') ORDER BY name`,
	}
	before := make([]string, len(queries))
	for i, q := range queries {
		before[i] = migrationRows(t, db, q)
	}
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	for i, q := range queries {
		if after := migrationRows(t, db, q); after != before[i] {
			t.Fatalf("changed %s: before=%s after=%s", q, before[i], after)
		}
	}
	if got := migrationRows(t, db, `PRAGMA foreign_key_check`); got != "[]" {
		t.Fatalf("FK check=%s", got)
	}
	if got := migrationRows(t, db, `PRAGMA integrity_check`); got != `[["ok"]]` {
		t.Fatalf("integrity=%s", got)
	}
	if got := migrationRows(t, db, `PRAGMA foreign_keys`); got != `[[1]]` {
		t.Fatalf("FK=%s", got)
	}
	exec(`INSERT INTO issues(project_id,seq,title,status) VALUES (2,3,'freshword','paused')`)
	if got := migrationRows(t, db, `SELECT id FROM issues WHERE title='freshword'`); got != `[[41]]` {
		t.Fatalf("next id=%s", got)
	}
	if got := migrationRows(t, db, `SELECT rowid FROM issues_fts WHERE issues_fts MATCH 'freshword'`); got != `[[41]]` {
		t.Fatalf("insert FTS=%s", got)
	}
	exec(`UPDATE issues SET title='updatedword',description='newdescriptionword' WHERE id=41`)
	if got := migrationRows(t, db, `SELECT rowid FROM issues_fts WHERE issues_fts MATCH 'updatedword OR newdescriptionword'`); got != `[[41]]` {
		t.Fatalf("update FTS=%s", got)
	}
	if got := migrationRows(t, db, `SELECT rowid FROM issues_fts WHERE issues_fts MATCH 'freshword'`); got != `[]` {
		t.Fatalf("old FTS=%s", got)
	}
	for _, q := range []string{`INSERT INTO issues(project_id,seq,title,status) VALUES (2,4,'bad','paused2')`, `UPDATE issues SET status='paused2' WHERE id=41`} {
		if _, err := db.Exec(q); err == nil {
			t.Fatalf("unknown status accepted: %s", q)
		}
	}
	exec(`DELETE FROM issues WHERE id=41`)
	if got := migrationRows(t, db, `SELECT rowid FROM issues_fts WHERE issues_fts MATCH 'updatedword OR newdescriptionword'`); got != `[]` {
		t.Fatalf("delete FTS=%s", got)
	}
}

func migrationRows(t *testing.T, db *sql.DB, query string) string {
	t.Helper()
	rows, err := db.Query(query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	data := make([][]any, 0)
	for rows.Next() {
		values := make([]any, len(columns))
		ptrs := make([]any, len(columns))
		for i := range values {
			ptrs[i] = &values[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		data = append(data, values)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestMigrateSkipsAppliedForeignKeysOff(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, q := range []string{
		`PRAGMA foreign_keys=OFF`,
		`INSERT INTO comments(issue_id,author,body) VALUES (999,'test','unrelated orphan')`,
		`PRAGMA foreign_keys=ON`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatalf("already applied migration must be skipped: %v", err)
	}
	if got := migrationRows(t, db, `PRAGMA foreign_keys`); got != `[[1]]` {
		t.Fatalf("foreign_keys=%s", got)
	}
}

func TestMigrationForeignKeysOff(t *testing.T) {
	for _, body := range []string{
		`CREATE TABLE partial (parent_id INTEGER REFERENCES parent(id)); INSERT INTO partial VALUES (99);`,
		`CREATE TABLE partial (parent_id INTEGER REFERENCES parent(id)); INVALID SQL;`,
	} {
		t.Run(body, func(t *testing.T) {
			db := openDB(t)
			migrations := fstest.MapFS{
				"0001_parent.sql":  &fstest.MapFile{Data: []byte(`CREATE TABLE parent (id INTEGER PRIMARY KEY);`)},
				"0002_rebuild.sql": &fstest.MapFile{Data: []byte("-- foreign_keys: off\n" + body)},
			}
			if err := store.Migrate(context.Background(), db, migrations); err == nil {
				t.Fatal("invalid FK-off migration accepted")
			}
			for q, want := range map[string]string{
				`SELECT max(version) FROM schema_migrations`:              `[[1]]`,
				`SELECT count(*) FROM sqlite_master WHERE name='partial'`: `[[0]]`,
				`PRAGMA foreign_keys`:                                     `[[1]]`,
			} {
				if got := migrationRows(t, db, q); got != want {
					t.Fatalf("%s=%s want %s", q, got, want)
				}
			}
		})
	}
}

func TestOAuthGrantsMigration(t *testing.T) {
	db := openDB(t)
	old := fstest.MapFS{}
	entries, err := fs.ReadDir(store.Migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() >= "0008" {
			continue
		}
		data, err := fs.ReadFile(store.Migrations, "migrations/"+entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		old[entry.Name()] = &fstest.MapFile{Data: data}
	}
	ctx := context.Background()
	if err := store.Migrate(ctx, db, old); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ hash, grant, created string }{
		{"a2", "a", "2026-01-02 00:00:00"}, {"b1", "b", "2026-01-03 00:00:00"}, {"a1", "a", "2026-01-01 00:00:00"},
	} {
		if _, err := db.Exec(`INSERT INTO oauth_refresh_tokens(hash,grant_id,client_id,client_name,resource,expires_at,created_at) VALUES (?,?, 'client','name','resource','2099-01-01 00:00:00',?)`, row.hash, row.grant, row.created); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query(`SELECT id,grant_id,client_id,client_name,created_at,last_used_at FROM oauth_grants ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var id int
		var grant, client, name, created string
		var used any
		if err := rows.Scan(&id, &grant, &client, &name, &created, &used); err != nil {
			t.Fatal(err)
		}
		count++
		wantGrant, wantCreated := "a", "2026-01-01 00:00:00"
		if count == 2 {
			wantGrant, wantCreated = "b", "2026-01-03 00:00:00"
		}
		if id != count || grant != wantGrant || created != wantCreated || client != "client" || name != "name" || used != nil {
			t.Fatalf("backfill: %d %s %s %s %s %v", id, grant, client, name, created, used)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("grants=%d", count)
	}
}

func TestOAuthRefreshMigration(t *testing.T) {
	db := openDB(t)
	old := fstest.MapFS{}
	entries, err := fs.ReadDir(store.Migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() >= "0007" {
			continue
		}
		data, err := fs.ReadFile(store.Migrations, "migrations/"+entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		old[entry.Name()] = &fstest.MapFile{Data: data}
	}
	ctx := context.Background()
	if err := store.Migrate(ctx, db, old); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO oauth_tokens(hash,client_id,client_name,resource,expires_at) VALUES ('legacy','client','name','resource','2099-01-01 00:00:00')`); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	var hash string
	var grant any
	if err := db.QueryRow(`SELECT hash,grant_id FROM oauth_tokens WHERE hash='legacy'`).Scan(&hash, &grant); err != nil || hash != "legacy" || grant != nil {
		t.Fatalf("legacy token: %s %v %v", hash, grant, err)
	}
	if _, err := db.Exec(`INSERT INTO oauth_refresh_tokens(hash,grant_id,client_id,client_name,resource,expires_at,created_at) VALUES ('hash','grant','client','name','resource','2099-01-01 00:00:00','2026-01-01 00:00:00')`); err != nil {
		t.Fatal(err)
	}
	var version int
	latest, err := store.LatestVersion(store.Migrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT max(version) FROM schema_migrations`).Scan(&version); err != nil || version != latest {
		t.Fatalf("version=%d: %v", version, err)
	}
}

func TestMigrations(t *testing.T) {
	latest, err := store.LatestVersion(store.Migrations)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "migrate.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	var version, count int
	if err := db.QueryRow("SELECT max(version),count(*) FROM schema_migrations").Scan(&version, &count); err != nil {
		t.Fatalf("migration version missing: %v", err)
	}
	if version != latest || count != latest {
		t.Fatalf("version/count=%d/%d", version, count)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if err := db.QueryRow("SELECT count(*) FROM schema_migrations").Scan(&count); err != nil || count != latest {
		t.Fatalf("reran migration: count=%d, err=%v", count, err)
	}
	init, err := fs.ReadFile(store.Migrations, "migrations/0001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	failing := fstest.MapFS{
		"migrations/0001_init.sql": &fstest.MapFile{Data: init},
		"migrations/0098_fail.sql": &fstest.MapFile{Data: []byte("CREATE TABLE partial (id INTEGER); INSERT INTO partial VALUES (1); INVALID SQL;")},
	}
	if err := store.Migrate(ctx, db, failing); err == nil {
		t.Fatal("failing migration accepted")
	}
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = ?", "partial").Scan(&count); err != nil || count != 0 {
		t.Fatalf("partial migration survived: %d %v", count, err)
	}
	if err := db.QueryRow("SELECT max(version) FROM schema_migrations").Scan(&version); err != nil || version != latest {
		t.Fatalf("failed version recorded: %d %v", version, err)
	}
	if _, err := db.Exec("INSERT INTO schema_migrations(version) VALUES (?)", 99); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx, db, store.Migrations); !errors.Is(err, store.ErrDatabaseNewer) {
		t.Fatalf("newer DB must return distinct error: %v", err)
	}
	if err := db.QueryRow("SELECT count(*) FROM schema_migrations").Scan(&count); err != nil || count != latest+1 {
		t.Fatalf("newer database modified: %d %v", count, err)
	}
	// Numeric order, not lexical filename order; each migration records its version atomically.
	other := openDB(t)
	ordered := fstest.MapFS{
		"2_first.sql":   &fstest.MapFile{Data: []byte("CREATE TABLE ordered (id INTEGER);")},
		"10_second.sql": &fstest.MapFile{Data: []byte("INSERT INTO ordered VALUES (1);")},
	}
	if err := store.Migrate(ctx, other, ordered); err != nil {
		t.Fatalf("version order: %v", err)
	}
}

func TestIssueTokensMigration(t *testing.T) {
	db := openDB(t)
	old := fstest.MapFS{}
	for _, name := range []string{"0001_init.sql", "0002_documents.sql", "0003_project_name_zh.sql", "0004_issue_time_tracking.sql"} {
		data, err := fs.ReadFile(store.Migrations, "migrations/"+name)
		if err != nil {
			t.Fatal(err)
		}
		old[name] = &fstest.MapFile{Data: data}
	}
	ctx := context.Background()
	if err := store.Migrate(ctx, db, old); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`INSERT INTO workspaces(key,name) VALUES ('ws','workspace')`, `INSERT INTO projects(workspace_id,key,name) VALUES (1,'WEB','project')`, `INSERT INTO issues(project_id,seq,title,estimate_hours,actual_hours,started_on,completed_on) VALUES (1,1,'preserved',1.5,2,'2026-12-01','2026-12-07')`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	var count, version int
	if err := db.QueryRow(`SELECT count(*) FROM issues WHERE title='preserved' AND estimate_hours=1.5 AND actual_hours=2 AND started_on='2026-12-01' AND completed_on='2026-12-07' AND tokens_claude IS NULL AND tokens_codex IS NULL AND tokens_agy IS NULL`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("preserved=%d: %v", count, err)
	}
	latest, err := store.LatestVersion(store.Migrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT max(version) FROM schema_migrations`).Scan(&version); err != nil || version != latest {
		t.Fatalf("version=%d: %v", version, err)
	}
}

func TestIssueTimeMigration(t *testing.T) {
	db := openDB(t)
	old := fstest.MapFS{}
	for _, name := range []string{"0001_init.sql", "0002_documents.sql", "0003_project_name_zh.sql"} {
		data, err := fs.ReadFile(store.Migrations, "migrations/"+name)
		if err != nil {
			t.Fatal(err)
		}
		old[name] = &fstest.MapFile{Data: data}
	}
	ctx := context.Background()
	if err := store.Migrate(ctx, db, old); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`INSERT INTO workspaces(key,name) VALUES ('ws','workspace')`, `INSERT INTO projects(workspace_id,key,name) VALUES (1,'WEB','project')`, `INSERT INTO issues(project_id,seq,title) VALUES (1,1,'preserved')`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	var count, version int
	if err := db.QueryRow(`SELECT count(*) FROM issues WHERE title='preserved' AND estimate_hours IS NULL AND actual_hours IS NULL AND started_on IS NULL AND completed_on IS NULL`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("preserved=%d: %v", count, err)
	}
	latest, err := store.LatestVersion(store.Migrations)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT max(version) FROM schema_migrations`).Scan(&version); err != nil || version != latest {
		t.Fatalf("version=%d: %v", version, err)
	}
}

func TestProjectChineseMigration(t *testing.T) {
	db := openDB(t)
	old := fstest.MapFS{}
	for _, name := range []string{"0001_init.sql", "0002_documents.sql"} {
		data, err := fs.ReadFile(store.Migrations, "migrations/"+name)
		if err != nil {
			t.Fatal(err)
		}
		old[name] = &fstest.MapFile{Data: data}
	}
	ctx := context.Background()
	if err := store.Migrate(ctx, db, old); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{`INSERT INTO workspaces(key,name) VALUES ('ws','workspace')`, `INSERT INTO projects(id,workspace_id,key,name,next_seq,created_at) VALUES (7,1,'WEB','website',42,'2026-01-01 00:00:00')`} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM projects WHERE id=7 AND workspace_id=1 AND key='WEB' AND name='website' AND next_seq=42 AND created_at='2026-01-01 00:00:00' AND name_zh IS NULL`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("project preserved: %d %v", count, err)
	}
	latest, err := store.LatestVersion(store.Migrations)
	if err != nil {
		t.Fatal(err)
	}
	var version int
	if err := db.QueryRow(`SELECT max(version) FROM schema_migrations`).Scan(&version); err != nil || version != latest {
		t.Fatalf("version: %d %v", version, err)
	}
}

func TestDocumentMigrationUpgrade(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	initial, err := fs.ReadFile(store.Migrations, "migrations/0001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx, db, fstest.MapFS{"0001_init.sql": &fstest.MapFile{Data: initial}}); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`INSERT INTO workspaces(key,name) VALUES ('ws','workspace')`,
		`INSERT INTO projects(workspace_id,key,name) VALUES (1,'WEB','project')`,
		`INSERT INTO issues(project_id,seq,title) VALUES (1,1,'seedword')`,
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`SELECT count(*) FROM workspaces WHERE key='ws'`,
		`SELECT count(*) FROM projects WHERE key='WEB' AND next_seq=1`,
		`SELECT count(*) FROM issues WHERE title='seedword'`,
		`SELECT count(*) FROM issues_fts WHERE issues_fts MATCH 'seedword'`,
		`SELECT count(*) FROM schema_migrations WHERE version=2`,
	} {
		var count int
		if err := db.QueryRow(query).Scan(&count); err != nil || count != 1 {
			t.Fatalf("%s: %d %v", query, count, err)
		}
	}
}

package store_test

import (
	"context"
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/muchblack/lite-linear/internal/store"
)

func TestProjectKeyAliasMigration(t *testing.T) {
	db := openDB(t)
	old := fstest.MapFS{}
	entries, err := fs.ReadDir(store.Migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() >= "0009" {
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
	for _, query := range []string{
		`INSERT INTO workspaces(key,name) VALUES ('home','Home')`,
		`INSERT INTO projects(id,workspace_id,key,name,next_seq) VALUES (7,1,'AA','Original',42)`,
		`INSERT INTO issues(project_id,seq,title) VALUES (7,1,'Preserved')`,
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query string
		want  int
	}{
		{`SELECT count(*) FROM project_key_aliases`, 0},
		{`SELECT count(*) FROM projects WHERE id=7 AND key='AA' AND name='Original' AND next_seq=42`, 1},
		{`SELECT count(*) FROM issues WHERE project_id=7 AND seq=1 AND title='Preserved'`, 1},
	} {
		var count int
		if err := db.QueryRow(tc.query).Scan(&count); err != nil || count != tc.want {
			t.Fatalf("upgrade: %s: %d %v", tc.query, count, err)
		}
	}
}

func TestSchema(t *testing.T) {
	db := openDB(t)
	if err := store.Migrate(context.Background(), db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"workspaces", "projects", "project_key_aliases", "issues", "comments", "activity", "labels", "issue_labels", "issue_relations", "issues_fts", "documents", "document_revisions", "documents_fts", "oauth_codes", "oauth_tokens", "oauth_refresh_tokens"} {
		var count int
		if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = ?", table).Scan(&count); err != nil || count != 1 {
			t.Fatalf("missing table %s: %d %v", table, count, err)
		}
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM workspaces").Scan(&count); err != nil || count != 0 {
		t.Fatalf("default workspace created: %d %v", count, err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	reject := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err == nil {
			t.Fatalf("constraint accepted: %s", query)
		}
	}
	for _, key := range []string{"personal", "company"} {
		exec("INSERT INTO workspaces(key,name) VALUES (?,?)", key, key)
	}
	for _, id := range []int{1, 2} {
		exec("INSERT INTO projects(workspace_id,key,name) VALUES (?,?,?)", id, "WEB", "Web")
		exec("INSERT INTO labels(workspace_id,name) VALUES (?,?)", id, "緊急")
	}
	reject("INSERT INTO projects(workspace_id,key,name) VALUES (?,?,?)", 1, "WEB", "duplicate")
	exec("INSERT INTO project_key_aliases(workspace_id,key,project_id) VALUES (1,'OLD',1)")
	exec("INSERT INTO project_key_aliases(workspace_id,key,project_id) VALUES (2,'OLD',2)")
	reject("INSERT INTO project_key_aliases(workspace_id,key,project_id) VALUES (1,'OLD',2)")
	reject("INSERT INTO project_key_aliases(workspace_id,key,project_id) VALUES (1,'A',1)")
	reject("INSERT INTO project_key_aliases(workspace_id,key,project_id) VALUES (1,'ABCDEFGHIJK',1)")
	reject("INSERT INTO project_key_aliases(workspace_id,key,project_id) VALUES (1,'BAD',99)")
	reject("INSERT INTO project_key_aliases(workspace_id,key,project_id) VALUES (99,'BAD',1)")
	reject("INSERT INTO labels(workspace_id,name) VALUES (?,?)", 1, "緊急")
	reject("INSERT INTO projects(key,name) VALUES (?,?)", "NO", "missing workspace")
	reject("INSERT INTO labels(workspace_id,name) VALUES (?,?)", 99, "bad foreign key")
	exec("INSERT INTO issues(project_id,seq,title,description,request_id,request_hash) VALUES (?,?,?,?,?,?)", 1, 1, "oldword", "bodyword", "request-1", "hash")
	reject("INSERT INTO issues(project_id,seq,title,request_id) VALUES (?,?,?,?)", 2, 1, "duplicate", "request-1")
	match := func(word string, want int) {
		t.Helper()
		var got int
		if err := db.QueryRow("SELECT count(*) FROM issues_fts WHERE issues_fts MATCH ?", word).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("FTS %s = %d, want %d", word, got, want)
		}
	}
	match("oldword", 1)
	match("bodyword", 1)
	exec("UPDATE issues SET title = ?, description = ? WHERE id = ?", "newword", "newbody", 1)
	match("oldword", 0)
	match("bodyword", 0)
	match("newword", 1)
	match("newbody", 1)
	exec("UPDATE issues SET description = ? WHERE id = ?", "descriptionword", 1)
	match("newbody", 0)
	match("descriptionword", 1)
	exec("UPDATE issues SET status = ? WHERE id = ?", "done", 1)
	exec("INSERT INTO issues_fts(issues_fts) VALUES ('integrity-check')")
	match("newword", 1)
	match("descriptionword", 1)
	exec("INSERT INTO issues_fts(issues_fts) VALUES ('rebuild')")
	match("newword", 1)
	exec("DELETE FROM issues WHERE id = ?", 1)
	match("newword", 0)
	match("newbody", 0)
	match("descriptionword", 0)
	exec("INSERT INTO issues_fts(issues_fts,rank) VALUES ('integrity-check',1)")
}

func TestDocumentSchema(t *testing.T) {
	db := openDB(t)
	if err := store.Migrate(context.Background(), db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	exec := func(query string) {
		t.Helper()
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	match := func(word string, want int) {
		t.Helper()
		var count int
		if err := db.QueryRow(`SELECT count(*) FROM documents_fts WHERE documents_fts MATCH ?`, word).Scan(&count); err != nil || count != want {
			t.Fatalf("%s: %d %v", word, count, err)
		}
	}
	exec(`INSERT INTO workspaces(key,name) VALUES ('ws','workspace')`)
	exec(`INSERT INTO projects(workspace_id,key,name) VALUES (1,'WEB','project')`)
	exec(`INSERT INTO documents(project_id,title,body) VALUES (1,'oldword','bodyword')`)
	match("oldword", 1)
	match("bodyword", 1)
	exec(`UPDATE documents SET title='newword',body='newbody' WHERE id=1`)
	match("oldword", 0)
	match("bodyword", 0)
	match("newword", 1)
	match("newbody", 1)
	exec(`UPDATE documents SET body='changedbody' WHERE id=1`)
	match("newbody", 0)
	match("changedbody", 1)
	exec(`UPDATE documents SET version=2 WHERE id=1`)
	exec(`INSERT INTO documents_fts(documents_fts,rank) VALUES ('integrity-check',1)`)
	exec(`INSERT INTO document_revisions(document_id,version,title,body,actor) VALUES (1,1,'oldword','bodyword','user')`)
	exec(`DELETE FROM documents WHERE id=1`)
	match("newword", 0)
	match("changedbody", 0)
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM document_revisions`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("cascade: %d %v", count, err)
	}
}

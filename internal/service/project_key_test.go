package service_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/muchblack/lite-linear/internal/service"
	"github.com/muchblack/lite-linear/internal/store"
)

type projectKeyFixture struct {
	db       *sql.DB
	s        *service.Service
	project  service.Project
	issue    service.Issue
	document service.Document
}

func seedProjectKey(t *testing.T) projectKeyFixture {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "service.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	f := projectKeyFixture{db: db, s: service.New(db, nil)}
	for _, workspace := range []string{"home", "other"} {
		if _, err := f.s.CreateWorkspace(ctx, "operator", workspace, workspace); err != nil {
			t.Fatal(err)
		}
	}
	for _, seed := range []struct{ workspace, key string }{{"home", "AA"}, {"home", "BB"}, {"other", "AA"}, {"other", "ZZ"}} {
		nameZh := "原名"
		p, err := f.s.CreateProject(ctx, "operator", seed.workspace, seed.key, seed.key, &nameZh)
		if err != nil {
			t.Fatal(err)
		}
		i, _, err := f.s.CreateIssue(ctx, "operator", seed.workspace, service.CreateIssueInput{ProjectKey: seed.key, Title: "issue"})
		if err != nil {
			t.Fatal(err)
		}
		d, _, err := f.s.CreateDocument(ctx, "operator", seed.workspace, service.CreateDocumentInput{ProjectKey: seed.key, Title: "document"})
		if err != nil {
			t.Fatal(err)
		}
		if seed.workspace == "home" && seed.key == "AA" {
			f.project, f.issue, f.document = p, i, d
		}
	}
	if _, err := db.Exec(`UPDATE projects SET key='CC' WHERE id=?`, f.project.ID); err != nil {
		t.Fatal(err)
	}
	f.project.Key = "CC"
	if _, err := db.Exec(`INSERT INTO project_key_aliases(workspace_id,key,project_id) SELECT workspace_id,'AA',id FROM projects WHERE id=?`, f.project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE projects SET key='YY' WHERE workspace_id=(SELECT id FROM workspaces WHERE key='other') AND key='ZZ'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO project_key_aliases(workspace_id,key,project_id) SELECT workspace_id,'ZZ',id FROM projects WHERE key='YY'`); err != nil {
		t.Fatal(err)
	}
	return f
}

func checkProjectKeys(t *testing.T, targetID int64, resolve func(*testing.T, string) (int64, error)) {
	t.Helper()
	for _, tc := range []struct{ name, key string }{{"existing", " cc "}, {"alias", " aa "}, {"unknown", "XX"}, {"other_workspace", "ZZ"}, {"other_current", "YY"}} {
		t.Run(tc.name, func(t *testing.T) {
			id, err := resolve(t, tc.key)
			checkProjectKeyResult(t, tc.name == "existing" || tc.name == "alias", targetID, id, err)
		})
	}
}

func checkProjectKeyResult(t *testing.T, existing bool, targetID, id int64, err error) {
	t.Helper()
	if !existing {
		if !errors.Is(err, service.ErrNotFound) {
			t.Fatalf("got %v, want ErrNotFound", err)
		}
		return
	}
	if err != nil || id != targetID {
		t.Fatalf("project id=%d err=%v, want %d", id, err, targetID)
	}
}

func TestProjectKey(t *testing.T) {
	t.Run("create_issue", testProjectKeyCreateIssue)
	t.Run("get_issue", testProjectKeyGetIssue)
	t.Run("list_issues", testProjectKeyListIssues)
	t.Run("list_documents", testProjectKeyListDocuments)
	t.Run("create_document", testProjectKeyCreateDocument)
	t.Run("update_project", testProjectKeyUpdateProject)
}

func TestProjectUpdateByID(t *testing.T) {
	f := seedProjectKey(t)
	ctx := context.Background()
	id := strconv.FormatInt(f.project.ID, 10)
	name := " Updated "
	p, err := f.s.UpdateProjectByID(ctx, "operator", "home", id, service.UpdateProjectInput{Name: &name})
	if err != nil || p.ID != f.project.ID || p.Key != "CC" || p.Name != "Updated" || p.NameZh == nil || *p.NameZh != "原名" {
		t.Fatalf("update by id: %+v %v", p, err)
	}
	before, err := f.s.ListProjects(ctx, "home")
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{id, "", "abc", "CC", "AA", "0", "01", "-1", "999999"} {
		workspace := "home"
		if ref == id {
			workspace = "other"
		}
		if _, err := f.s.UpdateProjectByID(ctx, "operator", workspace, ref, service.UpdateProjectInput{Name: &name}); !errors.Is(err, service.ErrNotFound) {
			t.Fatalf("workspace=%s id=%q: got %v, want ErrNotFound", workspace, ref, err)
		}
		if _, err := f.s.UpdateProjectByID(ctx, "operator", workspace, ref, service.UpdateProjectInput{}); !errors.Is(err, service.ErrInvalidArgument) {
			t.Fatalf("empty update id=%q: got %v, want ErrInvalidArgument", ref, err)
		}
	}
	after, err := f.s.ListProjects(ctx, "home")
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("cross-workspace update changed project: before=%v after=%v err=%v", before, after, err)
	}
}

func TestProjectKeyRename(t *testing.T) {
	f := seedProjectKey(t) // AA → CC; AA is already an alias.
	ctx := context.Background()
	for _, next := range []string{" dd ", " aa "} {
		name, zh := " New ", " 新 "
		p, err := f.s.UpdateProject(ctx, "operator", "home", "CC", service.UpdateProjectInput{Key: &next, Name: &name, NameZh: &zh, NameZhSet: true})
		wantKey := strings.ToUpper(strings.TrimSpace(next))
		if err != nil || p.ID != f.project.ID || p.Key != wantKey || p.Name != "New" || p.NameZh == nil || *p.NameZh != "新" {
			t.Fatalf("rename: %+v %v", p, err)
		}
		for _, key := range []string{"aa", "cc", "dd"} {
			i, err := f.s.GetIssue(ctx, "home", key+"-1")
			if err != nil || i.ID != f.issue.ID || i.ProjectKey != wantKey {
				t.Fatalf("resolve %s: %+v %v", key, i, err)
			}
		}
		var aliases int
		if err := f.db.QueryRow(`SELECT count(*) FROM project_key_aliases WHERE project_id=?`, p.ID).Scan(&aliases); err != nil || aliases != 2 {
			t.Fatalf("flat aliases: %d %v", aliases, err)
		}
		if err := f.db.QueryRow(`SELECT count(*) FROM project_key_aliases WHERE workspace_id=? AND key=?`, p.WorkspaceID, p.Key).Scan(&aliases); err != nil || aliases != 0 {
			t.Fatalf("current key is still an alias: %d %v", aliases, err)
		}
	}
}

func TestProjectKeyCreateReservesAlias(t *testing.T) {
	f := seedProjectKey(t)
	ctx := context.Background()
	if _, err := f.s.CreateProject(ctx, "operator", "home", " aa ", "reuse", nil); !errors.Is(err, service.ErrKeyExists) {
		t.Fatalf("alias reuse: %v", err)
	}
	if _, err := f.s.CreateProject(ctx, "operator", "other", "CC", "allowed", nil); err != nil {
		t.Fatalf("current key in another workspace: %v", err)
	}
	if _, err := f.s.CreateWorkspace(ctx, "operator", "third", "Third"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.CreateProject(ctx, "operator", "third", "AA", "allowed", nil); err != nil {
		t.Fatalf("alias in another workspace: %v", err)
	}
}

func TestProjectKeyRenameRejectsWithoutWrites(t *testing.T) {
	f := seedProjectKey(t)
	ctx := context.Background()
	for _, tc := range []struct {
		key, name, zh string
		want          error
	}{
		{"BB", "valid", "valid", service.ErrKeyExists},
		{"ZZ", "valid", "valid", nil}, // Another workspace's alias is available.
		{"A", "valid", "valid", service.ErrInvalidArgument},
		{"1A", "valid", "valid", service.ErrInvalidArgument},
		{"A_B", "valid", "valid", service.ErrInvalidArgument},
		{"ABCDEFGHIJK", "valid", "valid", service.ErrInvalidArgument},
		{"", "valid", "valid", service.ErrInvalidArgument},
		{"DD", " ", "valid", service.ErrInvalidArgument},
		{"DD", "valid", " ", service.ErrInvalidArgument},
	} {
		p, err := f.s.UpdateProject(ctx, "operator", "home", "AA", service.UpdateProjectInput{Key: &tc.key, Name: &tc.name, NameZh: &tc.zh, NameZhSet: true})
		if tc.want == nil {
			if err != nil || p.Key != tc.key {
				t.Fatalf("other workspace alias: %+v %v", p, err)
			}
			continue
		}
		if !errors.Is(err, tc.want) {
			t.Fatalf("key=%q name=%q zh=%q: %v want %v", tc.key, tc.name, tc.zh, err, tc.want)
		}
	}
	// Reserve an alias belonging to a different project in the same workspace.
	next := "EE"
	if _, err := f.s.UpdateProject(ctx, "operator", "home", "BB", service.UpdateProjectInput{Key: &next}); err != nil {
		t.Fatal(err)
	}
	next = "BB"
	if _, err := f.s.UpdateProject(ctx, "operator", "home", "AA", service.UpdateProjectInput{Key: &next}); !errors.Is(err, service.ErrKeyExists) {
		t.Fatalf("other project's alias: %v", err)
	}
	var key, name, zh string
	if err := f.db.QueryRow(`SELECT key,name,name_zh FROM projects WHERE id=?`, f.project.ID).Scan(&key, &name, &zh); err != nil || key != "ZZ" || name != "valid" || zh != "valid" {
		t.Fatalf("failed requests changed project: %q %q %q %v", key, name, zh, err)
	}
	var count int
	if err := f.db.QueryRow(`SELECT count(*) FROM project_key_aliases WHERE project_id=?`, f.project.ID).Scan(&count); err != nil || count != 2 {
		t.Fatalf("failed requests changed aliases: %d %v", count, err)
	}
}

func TestProjectKeyRenameRollback(t *testing.T) {
	for _, trigger := range []string{
		`CREATE TRIGGER fail_write BEFORE UPDATE ON projects BEGIN SELECT RAISE(FAIL,'update failed'); END`,
		`CREATE TRIGGER fail_write BEFORE INSERT ON project_key_aliases BEGIN SELECT RAISE(FAIL,'insert failed'); END`,
		`CREATE TRIGGER fail_write AFTER DELETE ON project_key_aliases BEGIN SELECT RAISE(FAIL,'delete failed'); END`,
	} {
		t.Run(trigger, func(t *testing.T) {
			f := seedProjectKey(t)
			if _, err := f.db.Exec(trigger); err != nil {
				t.Fatal(err)
			}
			next, name := "AA", "changed"
			if _, err := f.s.UpdateProject(context.Background(), "operator", "home", "CC", service.UpdateProjectInput{Key: &next, Name: &name}); err == nil {
				t.Fatal("failed write accepted")
			}
			var key, storedName, alias string
			if err := f.db.QueryRow(`SELECT key,name FROM projects WHERE id=?`, f.project.ID).Scan(&key, &storedName); err != nil || key != "CC" || storedName != "AA" {
				t.Fatalf("project rollback: %q %q %v", key, storedName, err)
			}
			if err := f.db.QueryRow(`SELECT key FROM project_key_aliases WHERE project_id=?`, f.project.ID).Scan(&alias); err != nil || alias != "AA" {
				t.Fatalf("alias rollback: %q %v", alias, err)
			}
			var count int
			if err := f.db.QueryRow(`SELECT count(*) FROM project_key_aliases WHERE project_id=?`, f.project.ID).Scan(&count); err != nil || count != 1 {
				t.Fatalf("partial alias insert: %d %v", count, err)
			}
		})
	}
}

func testProjectKeyCreateIssue(t *testing.T) {
	f := seedProjectKey(t)
	checkProjectKeys(t, f.project.ID, func(t *testing.T, key string) (int64, error) {
		i, replayed, err := f.s.CreateIssue(context.Background(), "operator", "home", service.CreateIssueInput{ProjectKey: key, Title: "new issue"})
		if replayed {
			t.Fatal("unexpected replay")
		}
		return i.ProjectID, err
	})
}

func testProjectKeyGetIssue(t *testing.T) {
	f := seedProjectKey(t)
	checkProjectKeys(t, f.project.ID, func(t *testing.T, key string) (int64, error) {
		i, err := f.s.GetIssue(context.Background(), "home", strings.TrimSpace(key)+"-1")
		if err == nil && i.ID != f.issue.ID {
			t.Fatalf("wrong issue: %+v", i)
		}
		if err == nil && (i.ProjectKey != "CC" || i.Identifier() != "CC-1") {
			t.Fatalf("stale identifier: %+v", i)
		}
		return i.ProjectID, err
	})
	t.Run("unknown_sequence", func(t *testing.T) {
		if _, err := f.s.GetIssue(context.Background(), "home", "AA-999"); !errors.Is(err, service.ErrNotFound) {
			t.Fatalf("unknown sequence: %v", err)
		}
	})
}

func testProjectKeyListIssues(t *testing.T) {
	f := seedProjectKey(t)
	checkProjectKeys(t, f.project.ID, func(t *testing.T, key string) (int64, error) {
		items, _, err := f.s.ListIssues(context.Background(), "home", service.ListIssuesInput{ProjectKey: key})
		if err != nil {
			return 0, err
		}
		if len(items) != 1 || items[0].ID != f.issue.ID {
			t.Fatalf("wrong issues: %+v", items)
		}
		return items[0].ProjectID, nil
	})
}

func testProjectKeyListDocuments(t *testing.T) {
	f := seedProjectKey(t)
	checkProjectKeys(t, f.project.ID, func(t *testing.T, key string) (int64, error) {
		items, _, err := f.s.ListDocuments(context.Background(), "home", service.ListDocumentsInput{ProjectKey: key})
		if err != nil {
			return 0, err
		}
		if len(items) != 1 || items[0].ID != f.document.ID {
			t.Fatalf("wrong documents: %+v", items)
		}
		return items[0].ProjectID, nil
	})
}

func testProjectKeyCreateDocument(t *testing.T) {
	f := seedProjectKey(t)
	checkProjectKeys(t, f.project.ID, func(t *testing.T, key string) (int64, error) {
		d, replayed, err := f.s.CreateDocument(context.Background(), "operator", "home", service.CreateDocumentInput{ProjectKey: key, Title: "new document"})
		if replayed {
			t.Fatal("unexpected replay")
		}
		return d.ProjectID, err
	})
}

func testProjectKeyUpdateProject(t *testing.T) {
	f := seedProjectKey(t)
	checkProjectKeys(t, f.project.ID, func(t *testing.T, key string) (int64, error) {
		nameZh := "新名"
		p, err := f.s.UpdateProject(context.Background(), "operator", "home", key, service.UpdateProjectInput{NameZh: &nameZh, NameZhSet: true})
		if err != nil {
			return p.ID, err
		}
		want := f.project
		want.NameZh = &nameZh
		if !reflect.DeepEqual(p, want) {
			t.Fatalf("updated project: %+v, want %+v", p, want)
		}
		checkProjectKeyNames(t, f, "home", nameZh)
		checkProjectKeyNames(t, f, "other", nameZh)
		return p.ID, nil
	})
}

func checkProjectKeyNames(t *testing.T, f projectKeyFixture, workspace, nameZh string) {
	t.Helper()
	projects, err := f.s.ListProjects(context.Background(), workspace)
	if err != nil {
		t.Fatal(err)
	}
	for _, project := range projects {
		wantName := "原名"
		if project.ID == f.project.ID {
			wantName = nameZh
		}
		if project.NameZh == nil || *project.NameZh != wantName {
			t.Fatalf("wrong project updated: %+v", project)
		}
	}
}

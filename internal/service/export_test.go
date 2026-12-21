package service_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/muchblack/lite-linear/internal/service"
	"github.com/muchblack/lite-linear/internal/store"
)

func exportSetup(t *testing.T) (*service.Service, *sql.DB) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "export.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err = store.Migrate(context.Background(), db, store.Migrations); err != nil {
		t.Fatal(err)
	}
	return service.New(db, slog.New(slog.NewTextHandler(io.Discard, nil))), db
}

func exportMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func exportID(id int64) string { return strconv.FormatInt(id, 10) }
func exportIDs(d service.ExportSnapshot) map[string][]string {
	ids := map[string][]string{}
	for _, p := range d.Projects {
		ids["projects"] = append(ids["projects"], exportID(p.ID))
	}
	for _, i := range d.Issues {
		ids["issues"] = append(ids["issues"], exportID(i.ID))
	}
	for _, l := range d.Labels {
		ids["labels"] = append(ids["labels"], exportID(l.ID))
	}
	for _, c := range d.Comments {
		ids["comments"] = append(ids["comments"], exportID(c.ID))
	}
	for _, a := range d.Activity {
		ids["activity"] = append(ids["activity"], exportID(a.ID))
	}
	for _, doc := range d.Documents {
		ids["documents"] = append(ids["documents"], exportID(doc.ID))
	}
	return ids
}

func TestExportContentIsolation(t *testing.T) {
	s, db := exportSetup(t)
	ctx := context.Background()
	expected := map[string]map[string][]string{}
	issues := map[string][]service.Issue{}
	labels := map[string]service.Label{}
	for _, key := range []string{"aa", "bb"} {
		w, err := s.CreateWorkspace(ctx, "tester", key, key)
		exportMust(t, err)
		p, err := s.CreateProject(ctx, "tester", key, "ZZ", "First", nil)
		exportMust(t, err)
		q, err := s.CreateProject(ctx, "tester", key, "AA", "Second", nil)
		exportMust(t, err)
		l, err := s.CreateLabel(ctx, "tester", key, "same", nil)
		exportMust(t, err)
		labels[key] = l
		doc, _, err := s.CreateDocument(ctx, "tester", key, service.CreateDocumentInput{ProjectKey: p.Key, Title: key + " old", Body: key + " body", RequestID: &key})
		exportMust(t, err)
		for version := int64(1); version <= 2; version++ {
			title, body, archived := fmt.Sprintf("%s title %d", key, version), fmt.Sprintf("%s body %d", key, version), version == 2
			doc, err = s.UpdateDocument(ctx, "editor", key, exportID(doc.ID), service.UpdateDocumentInput{Version: version, Title: &title, Body: &body, Archived: &archived})
			exportMust(t, err)
		}
		plain, _, err := s.CreateDocument(ctx, "tester", key, service.CreateDocumentInput{ProjectKey: q.Key, Title: "plain"})
		exportMust(t, err)
		rid := "request-" + key
		parent, _, err := s.CreateIssue(ctx, "tester", key, service.CreateIssueInput{ProjectKey: p.Key, Title: "parent", Description: "description", Priority: 2, RequestID: &rid, LabelIDs: []string{exportID(l.ID)}})
		exportMust(t, err)
		pid := exportID(parent.ID)
		child, _, err := s.CreateIssue(ctx, "tester", key, service.CreateIssueInput{ProjectKey: p.Key, Title: "child", ParentID: &pid})
		exportMust(t, err)
		other, _, err := s.CreateIssue(ctx, "tester", key, service.CreateIssueInput{ProjectKey: q.Key, Title: "archived"})
		exportMust(t, err)
		for _, kind := range []string{"blocks", "relates"} {
			_, err = s.AddRelation(ctx, "tester", key, service.RelationInput{IssueRef: pid, RelatedRef: exportID(other.ID), Type: kind})
			exportMust(t, err)
		}
		archived := true
		_, err = s.UpdateIssue(ctx, "tester", key, exportID(other.ID), service.UpdateIssueInput{Version: other.Version, Archived: &archived})
		exportMust(t, err)
		c, err := s.CreateComment(ctx, "tester", key, pid, "comment")
		exportMust(t, err)
		issues[key] = []service.Issue{parent, child, other}
		var activityIDs []string
		rows, err := db.Query("SELECT a.id FROM activity a JOIN issues i ON i.id=a.issue_id JOIN projects p ON p.id=i.project_id WHERE p.workspace_id=? ORDER BY a.id", w.ID)
		exportMust(t, err)
		for rows.Next() {
			var id int64
			exportMust(t, rows.Scan(&id))
			activityIDs = append(activityIDs, exportID(id))
		}
		exportMust(t, rows.Err())
		rows.Close()
		expected[key] = map[string][]string{"projects": {exportID(p.ID), exportID(q.ID)}, "issues": {pid, exportID(child.ID), exportID(other.ID)}, "labels": {exportID(l.ID)}, "comments": {exportID(c.ID)}, "activity": activityIDs}
		expected[key]["documents"] = []string{exportID(doc.ID), exportID(plain.ID)}
	}
	_, err := db.Exec("INSERT INTO issue_labels(issue_id,label_id) VALUES (?,?)", issues["aa"][0].ID, labels["bb"].ID)
	exportMust(t, err)
	_, err = db.Exec("INSERT INTO issue_relations(issue_id,related_issue_id,type) VALUES (?,?,'blocks')", issues["aa"][0].ID, issues["bb"][0].ID)
	exportMust(t, err)
	latest, err := store.LatestVersion(store.Migrations)
	exportMust(t, err)
	for _, key := range []string{"aa", "bb"} {
		d, err := s.ExportWorkspace(ctx, key)
		exportMust(t, err)
		if d.SchemaVersion != int64(latest) {
			t.Fatalf("versions: %#v", d)
		}
		ids := exportIDs(d)
		for collection, want := range expected[key] {
			got := ids[collection]
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%s %s ids=%v want=%v", key, collection, got, want)
			}
		}
		ps := d.Projects
		if ps[0].NextSeq != 3 || ps[1].NextSeq != 2 {
			t.Fatalf("next_seq: %v", ps)
		}
		is := d.Issues
		if is[0].Identifier != "ZZ-1" || is[0].RequestID == nil || *is[0].RequestID != "request-"+key || is[0].ParentID != nil || is[1].ParentID == nil || *is[1].ParentID != is[0].ID || is[2].ArchivedAt == nil {
			t.Fatalf("issue fields: %v", is)
		}
		il := d.IssueLabels
		if len(il) != 1 || il[0].IssueID != is[0].ID || il[0].LabelID != labels[key].ID {
			t.Fatalf("labels: %v", il)
		}
		rs := d.Relations
		if len(rs) != 2 || rs[0].Type != "blocks" || rs[1].Type != "relates" {
			t.Fatalf("relations: %v", rs)
		}
		for _, r := range rs {
			if r.IssueID != is[0].ID || r.RelatedIssueID != is[2].ID {
				t.Fatalf("relation leaked: %v", r)
			}
		}
		checkExportConsistency(t, d)
		doc := d.Documents[0]
		if doc.ProjectID != ps[0].ID || doc.ProjectKey != "ZZ" || doc.Title != key+" title 2" || doc.Body != key+" body 2" || doc.ArchivedAt == nil || doc.RequestID == nil || *doc.RequestID != key {
			t.Fatalf("document fields: %+v", doc)
		}
		for n, revision := range doc.Revisions {
			wantTitle, wantBody := key+" old", key+" body"
			if n == 1 {
				wantTitle, wantBody = key+" title 1", key+" body 1"
			}
			if revision.Title != wantTitle || revision.Body != wantBody || revision.Actor != "editor" || revision.ID == 0 || revision.CreatedAt == "" {
				t.Fatalf("revision fields: %+v", revision)
			}
		}
		plain := d.Documents[1]
		if plain.Revisions == nil || len(plain.Revisions) != 0 || plain.RequestID != nil || plain.ArchivedAt != nil {
			t.Fatalf("plain document: %+v", plain)
		}
	}
	_, err = s.CreateWorkspace(ctx, "tester", "empty", "Empty")
	exportMust(t, err)
	d, err := s.ExportWorkspace(ctx, "empty")
	exportMust(t, err)
	if d.Documents == nil || len(d.Documents) != 0 {
		t.Fatalf("empty documents: %+v", d.Documents)
	}
	if d.Projects == nil || len(d.Projects) != 0 || d.Issues == nil || len(d.Issues) != 0 || d.Comments == nil || len(d.Comments) != 0 || d.Activity == nil || len(d.Activity) != 0 || d.Labels == nil || len(d.Labels) != 0 || d.IssueLabels == nil || len(d.IssueLabels) != 0 || d.Relations == nil || len(d.Relations) != 0 {
		t.Fatalf("empty collections must be non-nil slices: %+v", d)
	}
	if _, err = s.ExportWorkspace(ctx, "missing"); !errors.Is(err, service.ErrNotFound) {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = s.ExportWorkspace(canceled, "aa"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	deadline, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_, err = s.ExportWorkspace(deadline, "aa")
	exportMust(t, err)
}

func checkExportConsistency(t *testing.T, d service.ExportSnapshot) {
	t.Helper()
	projects := map[int64]service.ExportProject{}
	counts := map[int64]int64{}
	maxSeq := map[int64]int64{}
	for _, p := range d.Projects {
		projects[p.ID] = p
	}
	for _, doc := range d.Documents {
		if _, ok := projects[doc.ProjectID]; !ok {
			t.Fatal("missing document project")
		}
		if int64(len(doc.Revisions)) != doc.Version-1 {
			t.Fatalf("inconsistent document revisions: %+v", doc)
		}
		for n, revision := range doc.Revisions {
			if revision.DocumentID != doc.ID || revision.Version != int64(n+1) {
				t.Fatalf("dangling or unordered revision: %+v", revision)
			}
		}
	}
	issues := map[int64]bool{}
	created := map[int64]bool{}
	comments := map[string]int64{}
	added := map[string]int64{}
	for _, i := range d.Issues {
		pid := i.ProjectID
		if _, ok := projects[pid]; !ok {
			t.Fatal("missing project")
		}
		issues[i.ID] = true
		counts[pid]++
		if seq := i.Seq; seq > maxSeq[pid] {
			maxSeq[pid] = seq
		}
	}
	for id, p := range projects {
		next := p.NextSeq
		if next <= maxSeq[id] || next-1 != counts[id] {
			t.Fatalf("inconsistent sequence: %v", p)
		}
	}
	for _, c := range d.Comments {
		comments[exportID(c.ID)] = c.IssueID
	}
	for _, a := range d.Activity {
		if a.Field == "created" {
			created[a.IssueID] = true
		}
		if a.Field == "comment_added" {
			var id string
			if a.NewValue == nil {
				t.Fatal("comment_added missing new_value")
			}
			exportMust(t, json.Unmarshal([]byte(*a.NewValue), &id))
			added[id] = a.IssueID
		}
	}
	if !reflect.DeepEqual(comments, added) {
		t.Fatalf("comment/activity mismatch: %v %v", comments, added)
	}
	for id := range issues {
		if !created[id] {
			t.Fatalf("missing created activity: %v", id)
		}
	}
	for _, c := range d.Comments {
		if !issues[c.IssueID] {
			t.Fatalf("dangling comment: %v", c)
		}
	}
	for _, a := range d.Activity {
		if !issues[a.IssueID] {
			t.Fatalf("dangling activity: %v", a)
		}
	}
	for _, il := range d.IssueLabels {
		if !issues[il.IssueID] {
			t.Fatalf("dangling issue_label: %v", il)
		}
	}
	for _, r := range d.Relations {
		if !issues[r.IssueID] || !issues[r.RelatedIssueID] {
			t.Fatalf("dangling relation: %v", r)
		}
	}
}

func TestExportConcurrentSnapshot(t *testing.T) {
	s, _ := exportSetup(t)
	ctx := context.Background()
	_, err := s.CreateWorkspace(ctx, "tester", "aa", "AA")
	exportMust(t, err)
	_, err = s.CreateProject(ctx, "tester", "aa", "AA", "AA", nil)
	exportMust(t, err)
	var wg sync.WaitGroup
	start := make(chan struct{})
	failures := make(chan error, 2)
	for worker := 0; worker < 2; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for n := 0; n < 30; n++ {
				i, _, err := s.CreateIssue(ctx, "tester", "aa", service.CreateIssueInput{ProjectKey: "AA", Title: fmt.Sprint(n)})
				if err != nil {
					failures <- err
					return
				}
				if _, err = s.CreateComment(ctx, "tester", "aa", exportID(i.ID), "comment"); err != nil {
					failures <- err
					return
				}
				doc, _, err := s.CreateDocument(ctx, "tester", "aa", service.CreateDocumentInput{ProjectKey: "AA", Title: fmt.Sprint(n)})
				if err != nil {
					failures <- err
					return
				}
				for version := int64(1); version <= 2; version++ {
					body := fmt.Sprint(version)
					if _, err = s.UpdateDocument(ctx, "editor", "aa", exportID(doc.ID), service.UpdateDocumentInput{Version: version, Body: &body}); err != nil {
						failures <- err
						return
					}
				}
			}
		}()
	}
	close(start)
	for n := 0; n < 30; n++ {
		d, err := s.ExportWorkspace(ctx, "aa")
		if err != nil {
			wg.Wait()
			t.Fatal(err)
		}
		checkExportConsistency(t, d)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		exportMust(t, err)
	}
	d, err := s.ExportWorkspace(ctx, "aa")
	exportMust(t, err)
	checkExportConsistency(t, d)
	if len(d.Issues) != 60 {
		t.Fatal("writers did not finish")
	}
	if len(d.Documents) != 60 {
		t.Fatal("document writers did not finish")
	}
	for _, doc := range d.Documents {
		if doc.Version != 3 {
			t.Fatalf("document updates did not finish: %+v", doc)
		}
	}
}
